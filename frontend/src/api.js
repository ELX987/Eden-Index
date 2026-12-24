// Thin client for the Eden Index REST API (backend/internal/api).
const BASE = import.meta?.env?.VITE_API_BASE ?? '/api/v1'

export function parseRetryAfter(value, now = Date.now()) {
  if (value == null) return null
  const s = String(value).trim()
  if (!s) return null
  if (/^\d+(?:\.\d+)?$/.test(s)) return Math.max(0, Math.round(Number(s) * 1000))
  const at = Date.parse(s)
  if (!Number.isNaN(at)) return Math.max(0, at - now)
  return null
}

async function request(path, opts = {}) {
  const { timeoutMs = 45000, signal: externalSignal, ...fetchOpts } = opts
  const controller = new AbortController()
  let timedOut = false
  const onExternalAbort = () => controller.abort(externalSignal?.reason)
  if (externalSignal) {
    if (externalSignal.aborted) controller.abort(externalSignal.reason)
    else externalSignal.addEventListener('abort', onExternalAbort, { once: true })
  }
  const timer = setTimeout(() => { timedOut = true; controller.abort() }, timeoutMs)
  try {
    const headers = { ...(fetchOpts.headers ?? {}) }
    if (fetchOpts.body) headers['Content-Type'] = 'application/json'
    // The admin session is an HttpOnly same-origin cookie; nothing secret is
    // kept in JavaScript-readable storage.
    const res = await fetch(BASE + path, { credentials: 'same-origin', ...fetchOpts, headers, signal: controller.signal })
    if (!res.ok) {
      let msg = res.statusText
      try { msg = (await res.json()).error ?? msg } catch { /* not json */ }
      const err = new Error(msg)
      err.status = res.status
      const retryAfterMs = parseRetryAfter(res.headers?.get?.('Retry-After'))
      if (retryAfterMs != null) {
        err.retryAfterMs = retryAfterMs
        err.retryAfter = Math.ceil(retryAfterMs / 1000)
      }
      throw err
    }
    return res.json()
  } catch (err) {
    if (timedOut) {
      const timeout = new Error('Request timed out')
      timeout.code = 'TIMEOUT'
      timeout.timeout = true
      throw timeout
    }
    throw err
  } finally {
    clearTimeout(timer)
    externalSignal?.removeEventListener?.('abort', onExternalAbort)
  }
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

const qs = (params = {}) => {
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
  status: (signal) => request('/status', { signal }),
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
    status: (signal) => request('/admin/status', { signal }),
    logs: (params, signal) => request(`/admin/logs${qs(params)}`, { signal }),
    importBasket: (text, replace = false) => request('/tracked/import', { method: 'POST', body: JSON.stringify({ text, replace }) }),
  },
  months: () => request('/months'),
  groups: () => request('/groups'),
  groupTrend: (id, params) => request(`/groups/${id}/trend${qs(params)}`),
  group: (id, params) => request(`/groups/${id}${qs(params)}`),
  queueGroupHistory: (id, params, signal) => request(`/groups/${id}/history${qs(params)}`, { method: 'POST', signal }),
  queueMarketHistory: (params, signal) => request(`/market/history${qs(params)}`, { method: 'POST', signal }),
  search: (q, limit = 15) => request(`/types/search${qs({ q, limit })}`),
  types: (ids) => request(`/types${qs({ ids })}`),
  type: (id) => request(`/types/${id}`),
  compare: (id) => request(`/types/${id}/compare`),
  history: (id, params, signal) => request(`/types/${id}/history${qs(params)}`, { signal }),
  queueHistory: (id, params, signal) => request(`/types/${id}/history${qs(params)}`, { method: 'POST', signal }),
  monthly: (id, params, signal) => request(`/types/${id}/monthly${qs(params)}`, { signal }),
  snapshots: (id, params) => request(`/types/${id}/snapshots${qs(params)}`),
  hubs: () => request('/hubs'),
  prices: (params, signal) => request(`/prices${qs(params)}`, { signal }),
  movers: (params) => request(`/movers${qs(params)}`),
  heatmap: (params) => request(`/heatmap${qs(params)}`),
  arbitrage: (params) => request(`/arbitrage${qs(params)}`),
  index: (params, signal) => request(`/index${qs(params)}`, { signal }),
  tracked: () => request('/tracked'),
  track: (typeId) => request('/tracked', { method: 'POST', body: JSON.stringify({ type_id: typeId }) }),
  untrack: (typeId) => request(`/tracked/${typeId}`, { method: 'DELETE' }),
  alerts: () => request('/alerts'),
  createAlert: (a) => request('/alerts', { method: 'POST', body: JSON.stringify(a) }),
  deleteAlert: (id) => request(`/alerts/${id}`, { method: 'DELETE' }),
  runJob: (name) => request(`/admin/jobs/${name}/run`, { method: 'POST' }),
  appraisal: (text, location, opts = {}, signal) => request('/appraisal', { method: 'POST', body: JSON.stringify({ text, location, ...opts }), signal }),
  appraisalHistory: (text, location, opts = {}, signal) => request('/appraisal/history', { method: 'POST', body: JSON.stringify({ text, location, ...opts }), signal }),
  crossMarketGap: (params, signal) => request(`/crossmarket/gap${qs(params)}`, { signal }),
  crossMarketGaps: (params, signal) => request(`/crossmarket/gaps${qs(params)}`, { signal }),
  systemVulnerability: (id) => request(`/system/vulnerability/${id}`),
  systemVulnerabilities: (params) => request(`/system/vulnerability${qs(params)}`),
  prediction: (typeId, regionId) => request(`/prediction/${typeId}/${regionId}`),
  predictions: (params) => request(`/predictions${qs(params)}`),
  contracts: {
    config: (signal) => request('/contracts/config', { signal }),
    overview: (params, signal) => request(`/contracts/overview${qs(params)}`, { signal }),
    opportunities: (params, signal) => request(`/contracts/opportunities${qs(params)}`, { signal }),
    index: (params) => request(`/contracts/index${qs(params)}`),
    items: (params) => request(`/contracts/items${qs(params)}`),
    liquidity: (params) => request(`/contracts/liquidity${qs(params)}`),
    detail: (id, params) => request(`/contracts/${id}${qs(params)}`),
  },
  industry: {
    profiles: () => request('/industry/profiles'),
    overview: (params) => request(`/industry/overview${qs(params)}`),
    region: (params) => request(`/industry/region${qs(params)}`),
    recipes: (params) => request(`/industry/recipes${qs(params)}`),
    item: (typeId) => request(`/industry/items/${typeId}`),
    cost: (body) => request('/industry/cost', { method: 'POST', body: JSON.stringify(body) }),
    tree: (body) => request('/industry/tree', { method: 'POST', body: JSON.stringify(body) }),
    margin: (params) => request(`/industry/margin${qs(params)}`),
    history: (params) => request(`/industry/history${qs(params)}`),
    forecast: (params) => request(`/industry/forecast${qs(params)}`),
    plan: (body) => request('/industry/plan', { method: 'POST', body: JSON.stringify(body) }),
    basket: (body) => request('/industry/basket', { method: 'POST', body: JSON.stringify(body) }),
    bpcValue: (blueprintId, params) => request(`/industry/blueprints/${blueprintId}/bpc-value${qs(params)}`),
    sourcing: (params, signal) => request(`/industry/sourcing${qs(params)}`, { signal }),
  },
  combat: {
    overview: (params, signal) => request(`/combat/overview${qs(params)}`, { signal }),
    battles: (params, signal) => request(`/battles${qs(params)}`, { signal }),
    battle: (id, signal) => request(`/battles/${id}`, { signal }),
    killmails: (id, params, signal) => request(`/battles/${id}/killmails${qs(params)}`, { signal }),
    importBattle: (body, signal) => request('/battles/import', { method: 'POST', body: JSON.stringify(body), signal, timeoutMs: 60000 }),
    importStatus: (jobId, signal) => request(`/battles/import/${encodeURIComponent(jobId)}`, { signal }),
    revalue: (id) => request(`/battles/${id}/revalue`, { method: 'POST', body: JSON.stringify({}), timeoutMs: 120000 }),
    region: (regionId, params, signal) => request(`/regions/${regionId}/combat${qs(params)}`, { signal }),
    system: (systemId, params, signal) => request(`/combat/systems/${systemId}${qs(params)}`, { signal }),
    killmail: (id, signal) => request(`/killmails/${id}`, { signal }),
    battleCsvUrl: (id) => csvUrl(`/battles/${id}/export`),
    battleExport: (id, format = 'json', signal) => request(`/battles/${id}/export${qs({ format })}`, { signal }),
  },
}

export const FORGE = 10000002
export const PLEX_REGION = 19000001
export const PLEX_TYPE_ID = 44992
