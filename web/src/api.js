// Optional access token: the server may require a bearer token for /api.
// The first visit carries it as ?token=…; keep it out of the address bar
// afterwards and send it as a header on every request.
const TOKEN_KEY = 'compose-installer.token'

function takeTokenFromURL () {
  if (typeof window === 'undefined') return
  try {
    const url = new URL(window.location.href)
    const token = url.searchParams.get('token')
    if (!token) return
    sessionStorage.setItem(TOKEN_KEY, token)
    url.searchParams.delete('token')
    window.history.replaceState(null, '', url.pathname + url.search + url.hash)
  } catch { /* storage or history unavailable: ignore */ }
}

function token () {
  try { return sessionStorage.getItem(TOKEN_KEY) || '' } catch { return '' }
}

takeTokenFromURL()

async function request (method, url, body) {
  const headers = { 'Content-Type': 'application/json' }
  const t = token()
  if (t) headers.Authorization = `Bearer ${t}`
  const opt = { method, headers }
  if (body !== undefined) opt.body = JSON.stringify(body)
  const res = await fetch(url, opt)
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(data.error || `${method} ${url} -> ${res.status}`)
  return data
}

export const api = {
  health: () => request('GET', '/api/health'),
  hostInfo: () => request('GET', '/api/host-info'),
  project: projectDir =>
    request('GET', `/api/project?projectDir=${encodeURIComponent(projectDir || '')}`),
  bundleManifest: path =>
    request('GET', `/api/bundle-manifest?path=${encodeURIComponent(path)}`),
  pack: body => request('POST', '/api/pack', body),
  install: body => request('POST', '/api/install', body),
  job: (id, offset) => request('GET', `/api/jobs/${id}?offset=${offset}`),
  fs: path =>
    request('GET', `/api/fs${path ? `?path=${encodeURIComponent(path)}` : ''}`),
  defaultInstallDir: (name, mode, user) =>
    request('GET', `/api/default-install-dir?name=${encodeURIComponent(name || '')}&mode=${encodeURIComponent(mode || 'remote')}&user=${encodeURIComponent(user || '')}`)
}
