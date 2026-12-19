// Background price-alert checks for the alerts stored in this browser.
import { api } from './api.js'
import { ALERT_METRICS, alerts as store, evaluateAlerts } from './local.js'
import { isk } from './format.js'
import { toast } from './toast.js'
import { ALERT_LEASE_KEY, leaseHeldByOther, newLease } from './alertLease.js'

const TAB_ID = (typeof crypto !== 'undefined' && crypto.randomUUID) ? crypto.randomUUID() : `${Date.now()}-${Math.random()}`
const channel = typeof BroadcastChannel !== 'undefined' ? new BroadcastChannel('eden-alerts') : null

const fetchPrices = (types, regions) => api.prices({ types, regions })

function readLease() {
  try { return localStorage.getItem(ALERT_LEASE_KEY) } catch { return null }
}
function acquireLease() {
  try {
    if (leaseHeldByOther(readLease(), TAB_ID)) return false
    localStorage.setItem(ALERT_LEASE_KEY, newLease(TAB_ID))
    return !leaseHeldByOther(readLease(), TAB_ID)
  } catch {
    return true
  }
}
function ownsLease() {
  try {
    const lease = JSON.parse(readLease())
    return !!lease && lease.owner === TAB_ID
  } catch {
    return false
  }
}
function releaseLease() {
  if (!ownsLease()) return
  try { localStorage.removeItem(ALERT_LEASE_KEY) } catch { /* storage unavailable */ }
}

async function withLease(fn) {
  if (typeof navigator !== 'undefined' && navigator.locks?.request) {
    return navigator.locks.request(ALERT_LEASE_KEY, { ifAvailable: true, mode: 'exclusive' }, async (lock) => {
      if (!lock) return null
      return fn()
    })
  }
  if (!acquireLease()) return null
  try { return await fn() } finally { releaseLease() }
}

function announceFired(fired) {
  for (const a of fired) {
    const msg = `🔔 ${a.type_name}: ${ALERT_METRICS.find((m) => m[0] === a.metric)?.[1]} ${a.op === 'below' ? '≤' : '≥'} ${isk(a.threshold)} (now ${isk(a.last_value)})`
    toast(msg)
    try { if (Notification?.permission === 'granted') new Notification('Eden Index price alert', { body: msg, tag: a.id }) } catch { /* unsupported */ }
  }
}

let inflight = null
let announce = false

// checkLocalAlerts re-prices this browser's alerts and announces new hits.
// Concurrent calls in one tab share a single request; across tabs a Web Lock
// (or localStorage lease fallback) ensures only one tab checks and notifies.
export function checkLocalAlerts({ quiet = false } = {}) {
  if (inflight) {
    if (!quiet) announce = true
    return inflight
  }
  announce = !quiet
  inflight = withLease(async () => {
    const [next, fired] = await evaluateAlerts(store.list(), fetchPrices)
    store.save(next)
    if (channel) {
      try { channel.postMessage({ type: 'checked', fired: fired.map((a) => a.id) }) } catch { /* channel closed */ }
    }
    if (announce) announceFired(fired)
    return fired
  }).then((fired) => fired ?? []).catch((err) => {
    inflight = null
    throw err
  }).finally(() => {
    inflight = null
    announce = false
  })
  return inflight
}
