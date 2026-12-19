// Personal data that lives only in this browser (localStorage): the watchlist
// and price alerts. Only item type IDs are sent in public price/index requests;
// no account, name or personal data is uploaded.
import { useEffect, useState } from 'react'

const WATCH_KEY = 'eden.watchlist'
const ALERT_KEY = 'eden.alerts'
const EVENT = 'eden-local'
export const MAX_WATCH = 200
const MAX_ALERTS = 200

function read(key) {
  try {
    const v = JSON.parse(localStorage.getItem(key))
    return Array.isArray(v) ? v : []
  } catch { return [] }
}
function write(key, list) {
  try { localStorage.setItem(key, JSON.stringify(list)) } catch { /* storage full or blocked */ }
  window.dispatchEvent(new CustomEvent(EVENT, { detail: key }))
}

function useLocalList(key) {
  const [list, setList] = useState(() => read(key))
  useEffect(() => {
    const on = (e) => { if (!e.detail || e.detail === key || e.key === key) setList(read(key)) }
    window.addEventListener(EVENT, on)
    window.addEventListener('storage', on) // other tabs
    return () => { window.removeEventListener(EVENT, on); window.removeEventListener('storage', on) }
  }, [key])
  return list
}

// ---------------------------------------------------------------------------
// Watchlist: [{ type_id, name, added_at }]

export const useWatchlist = () => useLocalList(WATCH_KEY)
export const watchlist = {
  list: () => read(WATCH_KEY),
  has: (id) => read(WATCH_KEY).some((w) => w.type_id === id),
  add(types) {
    const cur = read(WATCH_KEY)
    const seen = new Set(cur.map((w) => w.type_id))
    const now = new Date().toISOString()
    let added = 0
    for (const t of types) {
      if (!t?.type_id || seen.has(t.type_id) || cur.length >= MAX_WATCH) continue
      seen.add(t.type_id)
      cur.push({ type_id: t.type_id, name: String(t.name ?? '').slice(0, 120), added_at: now })
      added++
    }
    write(WATCH_KEY, cur)
    return added
  },
  remove: (id) => write(WATCH_KEY, read(WATCH_KEY).filter((w) => w.type_id !== id)),
  clear: () => write(WATCH_KEY, []),
  toCSV: () => 'type_id,name\n' + read(WATCH_KEY).map((w) => `${w.type_id},"${String(w.name).replaceAll('"', '""')}"`).join('\n') + '\n',
  max: MAX_WATCH,
}

// ---------------------------------------------------------------------------
// Price alerts: [{ id, type_id, type_name, location_id, metric, op, threshold,
// note, created_at, triggered, triggered_at, last_value, checked_at }]

export const ALERT_METRICS = [['sell_p5', 'Sell (p5)'], ['sell_min', 'Sell min'], ['buy_max', 'Best buy']]
export const useLocalAlerts = () => useLocalList(ALERT_KEY)
export const alerts = {
  list: () => read(ALERT_KEY),
  add(a) {
    const cur = read(ALERT_KEY)
    if (cur.length >= MAX_ALERTS) throw new Error(`At most ${MAX_ALERTS} alerts per browser`)
    const id = Date.now().toString(36) + Math.random().toString(36).slice(2, 6)
    cur.unshift({ ...a, id, note: String(a.note ?? '').slice(0, 200), created_at: new Date().toISOString(), triggered: false })
    write(ALERT_KEY, cur)
    return id
  },
  remove: (id) => write(ALERT_KEY, read(ALERT_KEY).filter((a) => a.id !== id)),
  save: (list) => write(ALERT_KEY, list),
}

// evaluateAlerts prices every alert from the public /prices endpoint and
// returns [updatedList, newlyFired]. fetchPrices(types, locations) must
// resolve to snapshot rows ({ type_id, region_id, sell_p5, sell_min, buy_max }).
export async function evaluateAlerts(list, fetchPrices) {
  if (!list.length) return [list, []]
  const types = [...new Set(list.map((a) => a.type_id))]
  const locations = [...new Set(list.map((a) => a.location_id))]
  const rows = []
  for (let i = 0; i < types.length; i += 200) rows.push(...await fetchPrices(types.slice(i, i + 200), locations))
  const byKey = new Map(rows.map((r) => [`${r.type_id}:${r.region_id}`, r]))
  const now = new Date().toISOString()
  const fired = []
  const next = list.map((a) => {
    const snap = byKey.get(`${a.type_id}:${a.location_id}`)
    const v = snap?.[a.metric] ?? null
    const hit = v != null && (a.op === 'below' ? v <= a.threshold : v >= a.threshold)
    const out = { ...a, last_value: v, checked_at: now, triggered: hit, triggered_at: hit ? (a.triggered ? a.triggered_at : now) : a.triggered_at }
    if (hit && !a.triggered) fired.push(out)
    return out
  })
  return [next, fired]
}
