// Dashboard layout model: tabs of "bubbles" (the dashboard's cards and stat
// tiles), each with an order, width, hidden/collapsed flag and the selections
// made inside it. Kept in localStorage and exportable as a JSON config file.

export const DASHBOARD_KEY = 'eden.dashboard'
export const CONFIG_VERSION = 1
export const SIZES = [1, 2, 4] // columns of the 4-column dashboard grid

// BUBBLES lists every bubble in its default order and width.
export const BUBBLES = [
  { id: 'stat-regions', title: 'Regions with live markets', size: 1 },
  { id: 'stat-orders', title: 'Live orders indexed', size: 1 },
  { id: 'stat-inflation', title: 'Jita basket inflation', size: 1 },
  { id: 'stat-history', title: 'History rows', size: 1 },
  { id: 'eden-index', title: 'The Eden Index', size: 4 },
  { id: 'index-trend', title: 'Index over time', size: 2 },
  { id: 'basket', title: 'Jita basket price level', size: 2 },
  { id: 'movers', title: 'Top movers', size: 4 },
  { id: 'hub-board', title: 'Hub board', size: 4 },
]
const BY_ID = Object.fromEntries(BUBBLES.map((b) => [b.id, b]))
export const bubbleTitle = (id) => BY_ID[id]?.title ?? id

const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v)

export function newId() {
  return 't' + Date.now().toString(36) + Math.random().toString(36).slice(2, 6)
}

export function defaultBubbles() {
  return BUBBLES.map((b) => ({ id: b.id, size: b.size, hidden: false, collapsed: false }))
}

export function newTab(name = 'Overview', id = newId()) {
  return { id, name, bubbles: defaultBubbles(), state: {} }
}

export function defaultConfig() {
  const tab = newTab('Overview', 'main')
  return { version: CONFIG_VERSION, activeTab: tab.id, tabs: [tab] }
}

// sanitizeTab keeps known bubbles once each (in the stored order), appends
// bubbles added since the tab was saved, and drops anything malformed.
export function sanitizeTab(t, i = 0) {
  if (!isObj(t)) return null
  const seen = new Set()
  const bubbles = []
  for (const b of Array.isArray(t.bubbles) ? t.bubbles : []) {
    if (!isObj(b) || !BY_ID[b.id] || seen.has(b.id)) continue
    seen.add(b.id)
    bubbles.push({
      id: b.id,
      size: SIZES.includes(b.size) ? b.size : BY_ID[b.id].size,
      hidden: b.hidden === true,
      collapsed: b.collapsed === true,
    })
  }
  for (const b of defaultBubbles()) if (!seen.has(b.id)) bubbles.push(b)
  const state = {}
  if (isObj(t.state)) {
    for (const [k, v] of Object.entries(t.state)) if (BY_ID[k] && isObj(v)) state[k] = v
  }
  const name = typeof t.name === 'string' && t.name.trim() ? t.name.trim().slice(0, 40) : `Tab ${i + 1}`
  const id = typeof t.id === 'string' && /^[\w-]{1,40}$/.test(t.id) ? t.id : newId()
  return { id, name, bubbles, state }
}

// sanitizeConfig turns anything (stored or imported) into a valid config.
export function sanitizeConfig(c) {
  if (!isObj(c) || !Array.isArray(c.tabs)) return defaultConfig()
  const tabs = []
  const ids = new Set()
  c.tabs.slice(0, 50).forEach((t, i) => {
    const tab = sanitizeTab(t, i)
    if (!tab) return
    if (ids.has(tab.id)) tab.id = newId()
    ids.add(tab.id)
    tabs.push(tab)
  })
  if (!tabs.length) return defaultConfig()
  const activeTab = tabs.some((t) => t.id === c.activeTab) ? c.activeTab : tabs[0].id
  return { version: CONFIG_VERSION, activeTab, tabs }
}

export function loadConfig() {
  try {
    const raw = localStorage.getItem(DASHBOARD_KEY)
    return raw ? sanitizeConfig(JSON.parse(raw)) : defaultConfig()
  } catch { return defaultConfig() }
}

export function saveConfig(c) {
  try { localStorage.setItem(DASHBOARD_KEY, JSON.stringify(c)) } catch { /* storage unavailable */ }
}

// exportConfig wraps the config in a file envelope that importConfig checks.
export function exportConfig(c) {
  return JSON.stringify({ app: 'eden-index', kind: 'dashboard', exported_at: new Date().toISOString(), ...c }, null, 2)
}

// importConfig parses a config file; it throws a readable error when the file
// is not an Eden Index dashboard config.
export function importConfig(text) {
  let data
  try { data = JSON.parse(text) } catch { throw new Error('The file is not valid JSON.') }
  if (!isObj(data) || data.kind !== 'dashboard' || !Array.isArray(data.tabs)) {
    throw new Error('The file is not an Eden Index dashboard config.')
  }
  if (typeof data.version === 'number' && data.version > CONFIG_VERSION) {
    throw new Error(`The config is from a newer Eden Index (version ${data.version}).`)
  }
  return sanitizeConfig(data)
}

// moveBubble moves bubble id to the position of target (or by delta steps).
export function moveBubble(bubbles, id, { target, delta } = {}) {
  const from = bubbles.findIndex((b) => b.id === id)
  if (from < 0) return bubbles
  let to = target != null ? bubbles.findIndex((b) => b.id === target) : from + delta
  if (to < 0 || to >= bubbles.length || to === from) return bubbles
  const out = bubbles.slice()
  const [b] = out.splice(from, 1)
  out.splice(to, 0, b)
  return out
}
