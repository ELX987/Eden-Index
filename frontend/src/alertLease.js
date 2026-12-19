// Pure lease helpers for coordinating browser-local alert checks across tabs.
export const ALERT_LEASE_KEY = 'eden.alerts.check'
export const ALERT_LEASE_MS = 30_000

export function leaseHeldByOther(raw, tabId, now = Date.now()) {
  if (!raw) return false
  try {
    const lease = JSON.parse(raw)
    if (!lease || lease.owner === tabId) return false
    return Number.isFinite(lease.expiresAt) && lease.expiresAt > now
  } catch {
    return false
  }
}

export function newLease(tabId, now = Date.now(), ms = ALERT_LEASE_MS) {
  return JSON.stringify({ owner: tabId, expiresAt: now + ms })
}
