package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseEnvAssignments(t *testing.T) {
	got, err := parseEnvAssignments([]string{"A=1", "B=x=y", "C="})
	if err != nil {
		t.Fatalf("parseEnvAssignments: %v", err)
	}
	if got["A"] != "1" || got["B"] != "x=y" || got["C"] != "" {
		t.Errorf("unexpected values: %#v", got)
	}
	for _, bad := range []string{"NOEQUALS", "=v", "1BAD=x"} {
		if _, err := parseEnvAssignments([]string{bad}); err == nil {
			t.Errorf("parseEnvAssignments(%q) accepted an invalid pair", bad)
		}
	}
}

func TestLoadEnvFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "env")
	content := `# comment
A=1

export B="two words"
C='three'
D=
`
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := loadEnvFile(file)
	if err != nil {
		t.Fatalf("loadEnvFile: %v", err)
	}
	want := map[string]string{"A": "1", "B": "two words", "C": "three", "D": ""}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if err := os.WriteFile(file, []byte("BROKEN LINE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadEnvFile(file); err == nil {
		t.Error("broken env file was accepted")
	}
}

func TestResolvePackEnv(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte("services:\n  x:\n    image: alpine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := resolvePackEnv(dir, "", ""); err != nil || got != "prod" {
		t.Errorf("zero-config env = %q, %v; want prod", got, err)
	}
	if got, err := resolvePackEnv(dir, "", "other"); err != nil || got != "other" {
		t.Errorf("explicit env = %q, %v", got, err)
	}

	cfg := `{"products":{"app":{"composeFiles":{"dev":"docker-compose.yml"}}}}`
	if err := os.WriteFile(filepath.Join(dir, ConfigFileName), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := resolvePackEnv(dir, "app", ""); err != nil || got != "dev" {
		t.Errorf("single env = %q, %v; want dev", got, err)
	}
	cfg = `{"products":{"app":{"composeFiles":{"dev":"docker-compose.yml","test":"docker-compose.yml"}}}}`
	if err := os.WriteFile(filepath.Join(dir, ConfigFileName), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := resolvePackEnv(dir, "app", ""); err == nil || !strings.Contains(err.Error(), "-env") {
		t.Errorf("ambiguous envs should ask for -env, got %v", err)
	}
}

func TestJobSink(t *testing.T) {
	var buf bytes.Buffer
	j := NewJob("pack", &buf)
	j.Logf("hello %s", "world")
	if !strings.Contains(buf.String(), "hello world") {
		t.Errorf("sink missing log line: %q", buf.String())
	}
	status, lines, total := j.Snapshot(0)
	if status != "running" || len(lines) != 1 || total != 1 {
		t.Errorf("snapshot = %q %v %d", status, lines, total)
	}
}
