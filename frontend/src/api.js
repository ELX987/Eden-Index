// Thin client for the Eden Index REST API (backend/internal/api).
const BASE = import.meta.env.VITE_API_BASE ?? '/api/v1'

async function request(path, opts = {}) {
  const headers = { ...(opts.headers ?? {}) }
  if (opts.body) headers['Content-Type'] = 'application/json'
  // The admin session is an HttpOnly same-origin cookie; nothing secret is
  // kept in JavaScript-readable storage.
  const res = await fetch(BASE + path, { credentials: 'same-origin', ...opts, headers })
  if (!res.ok) {
    let msg = res.statusText
    try { msg = (await res.json()).error ?? msg } catch { /* not json */ }
    const err = new Error(msg)
    err.status = res.status
    throw err
  }
  return res.json()
}

export function localStorageGet(key) {
  try { return localStorage.getItem(key) } catch { return null }
}
export function localStorageSet(key, value) {
  try {
    if (value == null) localStorage.removeItem(key)
    else localStorage.setItem(key, value)
  } catch { /* storage unavailable */ }
}

const qs = (params) => {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null || v === '') continue
    p.set(k, Array.isArray(v) ? v.join(',') : v)
  }
  const s = p.toString()
  return s ? `?${s}` : ''
}

export const csvUrl = (path, params = {}) => BASE + path + qs({ ...params, format: 'csv' })

export const api = {
  status: () => request('/status'),
  regions: () => request('/regions'),
  regionTrade: (period) => request(`/regions/trade${qs({ period })}`),
  resolveTypes: (text) => request('/types/resolve', { method: 'POST', body: JSON.stringify({ text }) }),
  economics: {
    summary: () => request('/economics/summary'),
    series: (params) => request(`/economics/series${qs(params)}`),
  },
  admin: {
    session: () => request('/admin/session'),
    login: (username, password) => request('/admin/login', { method: 'POST', body: JSON.stringify({ username, password }) }),
    logout: () => request('/admin/logout', { method: 'POST' }),
    status: () => request('/admin/status'),
    logs: (params) => request(`/admin/logs${qs(params)}`),
    importBasket: (text, replace = false) => request('/tracked/import', { method: 'POST', body: JSON.stringify({ text, replace }) }),
  },
  months: () => request('/months'),
  groups: () => request('/groups'),
  groupTrend: (id, params) => request(`/groups/${id}/trend${qs(params)}`),
  group: (id, params) => request(`/groups/${id}${qs(params)}`),
  search: (q, limit = 15) => request(`/types/search${qs({ q, limit })}`),
  types: (ids) => request(`/types${qs({ ids })}`),
  type: (id) => request(`/types/${id}`),
  compare: (id) => request(`/types/${id}/compare`),
  history: (id, params) => request(`/types/${id}/history${qs(params)}`),
  monthly: (id, params) => request(`/types/${id}/monthly${qs(params)}`),
  snapshots: (id, params) => request(`/types/${id}/snapshots${qs(params)}`),
  hubs: () => request('/hubs'),
  prices: (params) => request(`/prices${qs(params)}`),
  movers: (params) => request(`/movers${qs(params)}`),
  heatmap: (params) => request(`/heatmap${qs(params)}`),
  arbitrage: (params) => request(`/arbitrage${qs(params)}`),
  index: (params) => request(`/index${qs(params)}`),
  tracked: () => request('/tracked'),
  track: (typeId) => request('/tracked', { method: 'POST', body: JSON.stringify({ type_id: typeId }) }),
  untrack: (typeId) => request(`/tracked/${typeId}`, { method: 'DELETE' }),
  alerts: () => request('/alerts'),
  createAlert: (a) => request('/alerts', { method: 'POST', body: JSON.stringify(a) }),
  deleteAlert: (id) => request(`/alerts/${id}`, { method: 'DELETE' }),
  runJob: (name) => request(`/admin/jobs/${name}/run`, { method: 'POST' }),
  appraisal: (text, location, opts = {}) => request('/appraisal', { method: 'POST', body: JSON.stringify({ text, location, ...opts }) }),
  appraisalHistory: (text, location, opts = {}) => request('/appraisal/history', { method: 'POST', body: JSON.stringify({ text, location, ...opts }) }),
  crossMarketGap: (params) => request(`/crossmarket/gap${qs(params)}`),
  crossMarketGaps: (params) => request(`/crossmarket/gaps${qs(params)}`),
  systemVulnerability: (id) => request(`/system/vulnerability/${id}`),
  systemVulnerabilities: (params) => request(`/system/vulnerability${qs(params)}`),
  prediction: (typeId, regionId) => request(`/prediction/${typeId}/${regionId}`),
  predictions: (params) => request(`/predictions${qs(params)}`),
  contracts: {
    config: () => request('/contracts/config'),
    overview: (params) => request(`/contracts/overview${qs(params)}`),
    opportunities: (params) => request(`/contracts/opportunities${qs(params)}`),
    index: (params) => request(`/contracts/index${qs(params)}`),
    items: (params) => request(`/contracts/items${qs(params)}`),
    liquidity: (params) => request(`/contracts/liquidity${qs(params)}`),
    detail: (id, params) => request(`/contracts/${id}${qs(params)}`),
  },
}

export const FORGE = 10000002
export const PLEX_REGION = 19000001
export const PLEX_TYPE_ID = 44992
