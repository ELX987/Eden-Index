// Formatting helpers for traded volume figures.
import { num } from './format.js'

export const TRADE_PERIODS = [['week', 'Weekly (7 days)'], ['month', 'Monthly (30 days)'], ['quarter', 'Quarterly (91 days)'], ['year', 'Yearly (365 days)']]
export const periodWord = (p) => TRADE_PERIODS.find((x) => x[0] === p)?.[1].split(' ')[0].toLowerCase() ?? p

export const m3 = (v) => (v == null ? '—' : v >= 1e9 ? `${(v / 1e9).toFixed(2)}b m³` : v >= 1e6 ? `${(v / 1e6).toFixed(2)}m m³` : `${num(Math.round(v))} m³`)
export const units = (v) => (v == null ? '—' : v >= 1e12 ? `${(v / 1e12).toFixed(2)}t` : v >= 1e9 ? `${(v / 1e9).toFixed(2)}b` : v >= 1e6 ? `${(v / 1e6).toFixed(2)}m` : num(v))
export const share = (v, total) => (v && total ? `${((v / total) * 100).toFixed(v / total < 0.001 ? 4 : 2)}%` : '—')
