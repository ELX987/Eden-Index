// Formatting helpers for ISK values, percentages and dates.

export function isk(v, digits = 2) {
  if (v === null || v === undefined || Number.isNaN(v)) return '—'
  const a = Math.abs(v)
  if (a >= 1e12) return (v / 1e12).toFixed(digits) + 'T'
  if (a >= 1e9) return (v / 1e9).toFixed(digits) + 'B'
  if (a >= 1e6) return (v / 1e6).toFixed(digits) + 'M'
  if (a >= 1e4) return (v / 1e3).toFixed(digits) + 'K'
  if (a >= 100) return v.toFixed(0)
  return v.toFixed(2)
}

export function iskFull(v) {
  if (v === null || v === undefined) return '—'
  return v.toLocaleString(undefined, { maximumFractionDigits: v < 100 ? 2 : 0 }) + ' ISK'
}

// ceilCent rounds an ISK value up to the next 0.01 ISK (toFixed first so
// float noise such as 1.1 * 100 = 110.00000000000001 does not add a cent).
export const ceilCent = (v) => Math.ceil(Number((v * 100).toFixed(6))) / 100

// iskCents shows an ISK value in full, rounded up to the cent.
export function iskCents(v) {
  if (v === null || v === undefined || Number.isNaN(v)) return '—'
  return ceilCent(v).toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })
}

export function num(v) {
  if (v === null || v === undefined) return '—'
  const a = Math.abs(v)
  if (a >= 1e9) return (v / 1e9).toFixed(1) + 'B'
  if (a >= 1e6) return (v / 1e6).toFixed(1) + 'M'
  if (a >= 1e4) return (v / 1e3).toFixed(1) + 'K'
  if (a > 0 && a < 10 && !Number.isInteger(v)) return v.toLocaleString(undefined, { maximumFractionDigits: 2 })
  return Math.round(v).toLocaleString()
}

export function pct(v, digits = 1) {
  if (v === null || v === undefined || Number.isNaN(v)) return '—'
  return (v > 0 ? '+' : '') + v.toFixed(digits) + '%'
}

export function ago(iso) {
  if (!iso) return 'never'
  const t = new Date(iso).getTime()
  const s = Math.round((Date.now() - t) / 1000)
  if (s < 0) return 'in ' + dur(-s)
  return dur(s) + ' ago'
}

export function dur(s) {
  if (s < 60) return `${s}s`
  if (s < 3600) return `${Math.round(s / 60)}m`
  if (s < 86400) return `${(s / 3600).toFixed(1)}h`
  return `${(s / 86400).toFixed(1)}d`
}

export function monthLabel(m) {
  if (!m) return ''
  const [y, mo] = m.split('-').map(Number)
  return new Date(Date.UTC(y, mo - 1, 1)).toLocaleDateString(undefined, { month: 'short', year: 'numeric', timeZone: 'UTC' })
}

// ttl formats a time-to-liquidate in days.
export function ttl(d) {
  if (d === null || d === undefined || Number.isNaN(d)) return '—'
  if (d >= 365) return '1y+'
  if (d * 24 < 2) return '<2h'
  if (d < 1) return `${Math.round(d * 24)}h`
  if (d < 14) return `${d.toFixed(1)}d`
  if (d < 60) return `${(d / 7).toFixed(1)}w`
  return `${(d / 30).toFixed(1)}mo`
}

// hoursLeft formats the time until a contract expires.
export function hoursLeft(h) {
  if (h === null || h === undefined) return '—'
  if (h <= 0) return 'expired'
  if (h < 1) return `${Math.max(1, Math.round(h * 60))}m`
  if (h < 48) return `${Math.round(h)}h`
  return `${Math.round(h / 24)}d`
}

export const CONTRACT_TYPES = { item_exchange: 'Item exchange', auction: 'Auction', courier: 'Courier' }

export const SERIES = Array.from({ length: 8 }, (_, i) => `var(--series-${i + 1})`)

export const typeIcon = (id, size = 32) => `https://images.evetech.net/types/${id}/icon?size=${size >= 64 ? 64 : 32}`

export const SPACE_CLASSES = ['Empire', 'NPC Null', 'Sov Null', 'Pochven', 'Zarzakh', 'Wormhole', 'Global']

// Diverging colour for an index value: cheaper than Jita -> blue, pricier -> red.
export function divergeColor(v, span = 30) {
  if (v === null || v === undefined) return 'var(--surface-3)'
  const t = Math.max(-1, Math.min(1, v / span))
  const mid = [56, 56, 53]
  const pole = t < 0 ? [57, 135, 229] : [230, 103, 103]
  const a = Math.abs(t)
  const c = mid.map((m, i) => Math.round(m + (pole[i] - m) * a))
  return `rgb(${c.join(',')})`
}

