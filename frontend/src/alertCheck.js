// Background price-alert checks for the alerts stored in this browser.
import { api } from './api.js'
import { ALERT_METRICS, alerts as store, evaluateAlerts } from './local.js'
import { isk } from './format.js'
import { toast } from './toast.js'

const fetchPrices = (types, regions) => api.prices({ types, regions })

// checkLocalAlerts re-prices this browser's alerts and announces new hits.
export async function checkLocalAlerts({ quiet = false } = {}) {
  const [next, fired] = await evaluateAlerts(store.list(), fetchPrices)
  store.save(next)
  if (!quiet) {
    for (const a of fired) {
      const msg = `🔔 ${a.type_name}: ${ALERT_METRICS.find((m) => m[0] === a.metric)?.[1]} ${a.op === 'below' ? '≤' : '≥'} ${isk(a.threshold)} (now ${isk(a.last_value)})`
      toast(msg)
      try { if (Notification?.permission === 'granted') new Notification('Eden Index price alert', { body: msg, tag: a.id }) } catch { /* unsupported */ }
    }
  }
  return fired
}

