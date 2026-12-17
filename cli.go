package main

// Command-line mode: the same pack/install engines as the web UI, driven by
// subcommands. The server stays the default when no subcommand is given, so
// existing deployments are unaffected.
//
//	compose-installer pack    [flags]           build a bundle
//	compose-installer install [flags] <bundle>  install locally or over SSH
//	compose-installer manifest [flags] <bundle> print a bundle's manifest
//	compose-installer doctor                    diagnose the docker host
//	compose-installer version                   print the version
//
// CLI passwords are read from stdin (prompted without echo on a terminal)
// instead of command-line flags, keeping them out of shell history and ps.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/term"
)

// defaultInstallerImage is the docker/compose offline materials image used
// when packing and no explicit image is requested (the web UI carries the same
// default). Override it for mirrors; pass -installer-image ” to ship a bundle
// without docker materials.
const defaultInstallerImage = "ghcr.io/linuxsuren/compose-installer/docker-offline:27.5.1-dind"

// cliStdin buffers non-interactive secret input across multiple reads.
var cliStdin = bufio.NewReader(os.Stdin)

// stringList collects repeatable string flags.
type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// runCLI dispatches a subcommand and returns the process exit code.
func runCLI(args []string) int {
	if len(args) == 0 {
		cliUsage(os.Stderr)
		return 2
	}
	switch args[0] {
	case "pack":
		return runPackCommand(args[1:])
	case "install":
		return runInstallCommand(args[1:])
	case "manifest":
		return runManifestCommand(args[1:])
	case "version":
		fmt.Println("compose-installer", displayVersion())
		return 0
	case "help", "-h", "--help":
		cliUsage(os.Stdout)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", args[0])
		cliUsage(os.Stderr)
		return 2
	}
}

func cliUsage(w io.Writer) {
	fmt.Fprint(w, `compose-installer — pack and install docker compose products

Usage:
  compose-installer [flags]                     start the web UI (default)
  compose-installer pack [flags]                build a bundle on a docker host
  compose-installer install [flags] <bundle>    install a bundle (local or SSH)
  compose-installer manifest [flags] <bundle>   print a bundle's manifest
  compose-installer doctor                      diagnose the docker host
  compose-installer version                     print the version

Run "compose-installer <command> -h" for command-specific flags.
`)
}

// cliContext cancels pack/install on Ctrl-C / SIGTERM so cleanup (temporary
// files, remote sessions, sudo credential files) runs before exit.
func cliContext() (context.Context, context.CancelFunc) {
	signals := []os.Signal{os.Interrupt}
	if runtime.GOOS != "windows" {
		signals = append(signals, syscall.SIGTERM)
	}
	return signal.NotifyContext(context.Background(), signals...)
}

// readSecret reads a password. On a terminal it prompts without echo; for
// piped input it consumes one line (so `printf '%s\n' "$PW" | ...` works).
func readSecret(prompt string) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		if prompt != "" {
			fmt.Fprint(os.Stderr, prompt)
		}
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	line, err := cliStdin.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" && errors.Is(err, io.EOF) {
		return "", io.EOF
	}
	return line, nil
}

// readRequiredSecret prompts/reads a secret that cannot be empty.
func readRequiredSecret(prompt, what string) (string, error) {
	v, err := readSecret(prompt)
	if err != nil {
		return "", fmt.Errorf("failed to read %s from stdin: %w (pipe it or run interactively)", what, err)
	}
	if v == "" {
		return "", fmt.Errorf("%s must not be empty", what)
	}
	return v, nil
}

// parseEnvAssignments turns repeated KEY=VALUE flags into a map.
func parseEnvAssignments(pairs []string) (map[string]string, error) {
	out := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		k, v, ok := strings.Cut(pair, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("invalid -env %q: expected KEY=VALUE", pair)
		}
		if !envKeyRe.MatchString(k) {
			return nil, fmt.Errorf("invalid environment variable name %q", k)
		}
		out[k] = v
	}
	return out, nil
}

// loadEnvFile reads KEY=VALUE lines (blank lines and # comments ignored,
// surrounding quotes stripped). It is a convenience for requiredEnv values;
// -env flags override file entries.
func loadEnvFile(file string) (map[string]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for line := 1; scanner.Scan(); line++ {
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		raw = strings.TrimPrefix(raw, "export ")
		k, v, ok := strings.Cut(raw, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("%s:%d: expected KEY=VALUE", file, line)
		}
		if !envKeyRe.MatchString(k) {
			return nil, fmt.Errorf("%s:%d: invalid environment variable name %q", file, line, k)
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 {
			if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
				v = v[1 : len(v)-1]
			}
		}
		out[k] = v
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// resolvePackEnv picks the environment when -env is omitted: "prod" when the
// product defines it, otherwise the only available environment.
func resolvePackEnv(projectDir, product, env string) (string, error) {
	if env != "" {
		return env, nil
	}
	dir, err := resolveProjectDir(projectDir)
	if err != nil {
		return "", err
	}
	cfg, err := loadInstallerConfig(dir)
	if err != nil {
		return "", err
	}
	p, err := cfg.Product(product)
	if err != nil {
		return "", err
	}
	envs := p.Envs()
	for _, e := range envs {
		if e == "prod" {
			return "prod", nil
		}
	}
	if len(envs) == 1 {
		return envs[0], nil
	}
	return "", fmt.Errorf("environment is required: pass -env (available: %s)", strings.Join(envs, ", "))
}

// runPackCommand implements "compose-installer pack".
func runPackCommand(args []string) int {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	project := fs.String("project", ".", "compose project directory")
	product := fs.String("product", "", "product from compose-installer.json (default: configured default)")
	env := fs.String("env", "", "environment from the product (default: prod, or the only environment)")
	version := fs.String("version", "", "major version from the version manifest (default: latest)")
	platform := fs.String("platform", "", "target platform: linux/amd64, linux/arm64; empty/auto follows this machine")
	online := fs.Bool("online", false, "build an online bundle (no images, no docker materials)")
	installerImage := fs.String("installer-image", defaultInstallerImage, "docker/compose offline installer image (empty = ship no docker materials)")
	installerPath := fs.String("installer-path", "", "materials path inside the installer image (default /offline)")
	output := fs.String("output", "", "output bundle path (default <project>/dist/<auto-name>.tar.gz)")
	registry := fs.String("registry", "", "image registry for docker login (empty = Docker Hub / existing login state)")
	registryUser := fs.String("registry-user", "", "image registry username")
	registryPwStdin := fs.Bool("registry-password-stdin", false, "read the registry password from stdin (prompted without echo on a terminal)")
	var profiles stringList
	fs.Var(&profiles, "profile", "compose profile to bake into the bundle (repeatable)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: compose-installer pack [flags]")
		fmt.Fprintln(os.Stderr, "\nBuild a bundle on a machine with docker and network access.\n\nFlags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "pack takes no positional arguments (got %q)\n", fs.Arg(0))
		fs.Usage()
		return 2
	}
	resolvedEnv, err := resolvePackEnv(*project, *product, *env)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pack: %v\n", err)
		return 1
	}
	req := PackRequest{
		ProjectDir:     *project,
		Product:        *product,
		Env:            resolvedEnv,
		Version:        *version,
		Profiles:       profiles,
		InstallerImage: *installerImage,
		InstallerPath:  *installerPath,
		Output:         *output,
		Registry:       *registry,
		RegistryUser:   *registryUser,
		Online:         *online,
		Platform:       *platform,
	}
	if *registryUser != "" {
		if *registryPwStdin {
			pw, err := readRequiredSecret("Registry password: ", "registry password")
			if err != nil {
				fmt.Fprintf(os.Stderr, "pack: %v\n", err)
				return 1
			}
			req.RegistryPassword = pw
		} else if term.IsTerminal(int(os.Stdin.Fd())) {
			pw, err := readRequiredSecret("Registry password: ", "registry password")
			if err != nil {
				fmt.Fprintf(os.Stderr, "pack: %v\n", err)
				return 1
			}
			req.RegistryPassword = pw
		} else {
			fmt.Fprintln(os.Stderr, "pack: -registry-user needs a password: pass -registry-password-stdin")
			return 2
		}
	}
	ctx, stop := cliContext()
	defer stop()
	if err := runPack(ctx, NewJob("pack", os.Stdout), req); err != nil {
		fmt.Fprintf(os.Stderr, "pack failed: %v\n", err)
		return 1
	}
	return 0
}

// runInstallCommand implements "compose-installer install".
func runInstallCommand(args []string) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	bundle := fs.String("bundle", "", "bundle tar.gz (alternative to the positional argument)")
	installDir := fs.String("dir", "", "install directory on the target (default /opt/<name> for root, ~/<name> otherwise)")
	mode := fs.String("mode", "", "install mode: local or remote (default: remote when -host is set, else local)")
	host := fs.String("host", "", "SSH host for a remote install")
	port := fs.Int("port", 22, "SSH port")
	user := fs.String("user", "", "SSH user (default root)")
	sshKey := fs.String("ssh-key", "", "SSH private key file (default: ~/.ssh keys and the SSH agent)")
	sshPwStdin := fs.Bool("ssh-password-stdin", false, "read the SSH password from stdin (prompted without echo on a terminal)")
	sudoPwStdin := fs.Bool("sudo-password-stdin", false, "read the sudo password from stdin (prompted without echo on a terminal)")
	envFile := fs.String("env-file", "", "file with KEY=VALUE requiredEnv values")
	registry := fs.String("registry", "", "image registry for online bundles (empty = Docker Hub / existing login state)")
	registryUser := fs.String("registry-user", "", "image registry username for online bundles")
	registryPwStdin := fs.Bool("registry-password-stdin", false, "read the registry password from stdin (prompted without echo on a terminal)")
	dockerInstall := fs.String("docker-install", "", "docker install policy: auto, offline, skip (default auto)")
	dockerForce := fs.Bool("docker-force", false, "reinstall docker even when a healthy one exists")
	natFix := fs.String("nat-fix", "", "NAT fix policy: restart, manual, skip (default restart)")
	installScript := fs.String("install-script", "", "docker-offline entry point (default install.sh)")
	var scriptArgs, envPairs stringList
	fs.Var(&scriptArgs, "install-script-arg", "argument for the install script (repeatable; default --yes)")
	fs.Var(&envPairs, "env", "requiredEnv value KEY=VALUE (repeatable)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: compose-installer install [flags] <bundle.tar.gz>")
		fmt.Fprintln(os.Stderr, "\nInstall a bundle on this machine (default) or over SSH.\n\nFlags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	bundlePath := *bundle
	switch {
	case bundlePath != "" && fs.NArg() > 0:
		fmt.Fprintln(os.Stderr, "install: pass the bundle either as the positional argument or via -bundle, not both")
		return 2
	case bundlePath == "" && fs.NArg() == 1:
		bundlePath = fs.Arg(0)
	case bundlePath == "" && fs.NArg() > 1:
		fmt.Fprint(os.Stderr, "install: exactly one bundle path is required\n")
		return 2
	}
	if bundlePath == "" {
		fs.Usage()
		return 2
	}
	modeVal := *mode
	if modeVal == "" {
		if *host != "" {
			modeVal = "remote"
		} else {
			modeVal = "local"
		}
	}
	if modeVal != "local" && modeVal != "remote" {
		fmt.Fprintf(os.Stderr, "install: unsupported -mode %q (local|remote)\n", modeVal)
		return 2
	}
	if modeVal == "remote" && *host == "" {
		fmt.Fprintln(os.Stderr, "install: -host is required for a remote install")
		return 2
	}

	sshCfg := SSHConfig{Host: *host, Port: *port, User: *user, KeyFile: *sshKey}
	if modeVal == "remote" {
		switch {
		case *sshPwStdin:
			pw, err := readRequiredSecret("SSH password: ", "SSH password")
			if err != nil {
				fmt.Fprintf(os.Stderr, "install: %v\n", err)
				return 1
			}
			sshCfg.Password = pw
		case *sshKey == "" && term.IsTerminal(int(os.Stdin.Fd())):
			// Keys/agent are tried even when this is left empty.
			pw, err := readSecret("SSH password (Enter to use ~/.ssh keys / agent): ")
			if err == nil {
				sshCfg.Password = pw
			}
		}
	}
	req := InstallRequest{
		Mode:              modeVal,
		SSH:               sshCfg,
		BundlePath:        bundlePath,
		InstallDir:        *installDir,
		DockerInstall:     *dockerInstall,
		DockerForce:       *dockerForce,
		InstallScript:     *installScript,
		InstallScriptArgs: scriptArgs,
		Registry:          *registry,
		RegistryUser:      *registryUser,
		NATFixPolicy:      *natFix,
	}
	if *sudoPwStdin {
		pw, err := readRequiredSecret("Sudo password: ", "sudo password")
		if err != nil {
			fmt.Fprintf(os.Stderr, "install: %v\n", err)
			return 1
		}
		req.SudoPassword = pw
	}
	if *registryUser != "" {
		if *registryPwStdin {
			pw, err := readRequiredSecret("Registry password: ", "registry password")
			if err != nil {
				fmt.Fprintf(os.Stderr, "install: %v\n", err)
				return 1
			}
			req.RegistryPassword = pw
		} else if term.IsTerminal(int(os.Stdin.Fd())) {
			pw, err := readRequiredSecret("Registry password: ", "registry password")
			if err != nil {
				fmt.Fprintf(os.Stderr, "install: %v\n", err)
				return 1
			}
			req.RegistryPassword = pw
		} else {
			fmt.Fprintln(os.Stderr, "install: -registry-user needs a password: pass -registry-password-stdin")
			return 2
		}
	}
	envs := map[string]string{}
	if *envFile != "" {
		fileEnv, err := loadEnvFile(*envFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "install: %v\n", err)
			return 1
		}
		for k, v := range fileEnv {
			envs[k] = v
		}
	}
	flagEnv, err := parseEnvAssignments(envPairs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "install: %v\n", err)
		return 2
	}
	for k, v := range flagEnv {
		envs[k] = v
	}
	if len(envs) > 0 {
		req.EnvVars = envs
	}

	ctx, stop := cliContext()
	defer stop()
	if err := runInstall(ctx, NewJob("install", os.Stdout), NewJobStore(), req); err != nil {
		fmt.Fprintf(os.Stderr, "install failed: %v\n", err)
		return 1
	}
	return 0
}

// runManifestCommand implements "compose-installer manifest".
func runManifestCommand(args []string) int {
	fs := flag.NewFlagSet("manifest", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "print the raw manifest JSON")
	bundle := fs.String("bundle", "", "bundle tar.gz (alternative to the positional argument)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: compose-installer manifest [flags] <bundle.tar.gz>")
		fmt.Fprintln(os.Stderr, "\nPrint the manifest embedded in a bundle.\n\nFlags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	bundlePath := *bundle
	if bundlePath == "" && fs.NArg() == 1 {
		bundlePath = fs.Arg(0)
	}
	if bundlePath == "" || fs.NArg() > 1 {
		fs.Usage()
		return 2
	}
	m, err := readBundleManifest(bundlePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "manifest: %v\n", err)
		return 1
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(m); err != nil {
			fmt.Fprintf(os.Stderr, "manifest: %v\n", err)
			return 1
		}
		return 0
	}
	fmt.Printf("bundle:       %s\n", bundlePath)
	fmt.Printf("product:      %s\n", m.Product)
	fmt.Printf("environment:  %s\n", m.Env)
	fmt.Printf("version:      %s\n", emptyDash(m.Version))
	fmt.Printf("platform:     %s\n", emptyDash(m.Platform))
	fmt.Printf("online:       %t\n", m.Online)
	fmt.Printf("install dir:  %s\n", m.DirName())
	fmt.Printf("images (%d):\n", len(m.Images))
	for _, img := range m.Images {
		fmt.Printf("  - %s\n", img)
	}
	if len(m.RequiredEnv) > 0 {
		fmt.Printf("required env: %s\n", strings.Join(m.RequiredEnv, ", "))
	}
	return 0
}

func emptyDash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}
