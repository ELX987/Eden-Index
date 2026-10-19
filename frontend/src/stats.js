// Pure time-series helpers used by the item page. No React, so they can be
// unit-tested with `node --test`.

// movingAverage adds `${key}_ma` to each row: the trailing mean of the last
// `window` non-null values of row[key]. Rows are assumed sorted by time.
export function movingAverage(rows, keys, window = 7) {
  const out = rows.map((r) => ({ ...r }))
  for (const key of keys) {
    const buf = []
    let sum = 0
    for (const r of out) {
      const v = r[key]
      if (v != null && !Number.isNaN(v)) {
        buf.push(v)
        sum += v
        if (buf.length > window) sum -= buf.shift()
      }
      r[key + '_ma'] = buf.length >= Math.min(window, 3) ? sum / buf.length : null
    }
  }
  return out
}

const WEEKDAYS = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']

// weekdayProfile measures day-of-week seasonality from daily history rows
// ({ day: 'YYYY-MM-DD', average, volume }). Each day is compared with the
// mean of its own ISO week so long-term trends cancel out. Returns one entry
// per weekday with the average % price and volume deviation, or null when
// there are fewer than `minWeeks` complete-ish weeks of data.
export function weekdayProfile(rows, minWeeks = 4) {
  const weeks = {}
  for (const r of rows) {
    if (!(r.average > 0)) continue
    const d = new Date(r.day + 'T00:00:00Z')
    const dow = (d.getUTCDay() + 6) % 7 // Monday = 0
    const monday = new Date(d.getTime() - dow * 86400000).toISOString().slice(0, 10)
    ;(weeks[monday] ??= []).push({ dow, price: r.average, volume: r.volume ?? 0 })
  }
  const acc = WEEKDAYS.map(() => ({ price: 0, volume: 0, n: 0 }))
  let used = 0
  for (const days of Object.values(weeks)) {
    if (days.length < 5) continue // need most of the week to have a fair mean
    used++
    const mp = days.reduce((s, x) => s + x.price, 0) / days.length
    const mv = days.reduce((s, x) => s + x.volume, 0) / days.length
    for (const x of days) {
      const a = acc[x.dow]
      a.price += (x.price / mp - 1) * 100
      a.volume += mv > 0 ? (x.volume / mv - 1) * 100 : 0
      a.n++
    }
  }
  if (used < minWeeks) return null
  return WEEKDAYS.map((day, i) => ({
    day,
    price_pct: acc[i].n ? acc[i].price / acc[i].n : null,
    volume_pct: acc[i].n ? acc[i].volume / acc[i].n : null,
    samples: acc[i].n,
  }))
}

// parseCompact turns "1.5b", "250m", "12k", "1,000,000" into a number.
export function parseCompact(s) {
  if (typeof s === 'number') return s
  const m = String(s ?? '').trim().toLowerCase().replace(/[,\s_]/g, '').match(/^(\d*\.?\d+)([kmbt]?)$/)
  if (!m) return NaN
  const mult = { '': 1, k: 1e3, m: 1e6, b: 1e9, t: 1e12 }[m[2]]
  return Number(m[1]) * mult
}
