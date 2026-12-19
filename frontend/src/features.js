// Pure helpers shared by the new analysis pages. No React, no DOM.

const TIER_COLORS = {
  Critical: '#e05a5a',
  High: '#e88a3c',
  Elevated: '#e0b34a',
  Watch: '#7fb3d5',
  Stable: '#6fbf8f',
}
export const TIERS = ['Critical', 'High', 'Elevated', 'Watch', 'Stable']

function tierName(scoreOrName) {
  if (typeof scoreOrName === 'string' && TIER_COLORS[scoreOrName]) return scoreOrName
  const v = Number(scoreOrName)
  if (!Number.isFinite(v)) return 'Stable'
  if (v >= 75) return 'Critical'
  if (v >= 55) return 'High'
  if (v >= 35) return 'Elevated'
  if (v >= 20) return 'Watch'
  return 'Stable'
}

// confidenceBand maps a 0..100 confidence score to a display level.
export function confidenceBand(c) {
  const v = Number(c)
  if (!Number.isFinite(v)) return { level: 'low', label: 'Low' }
  if (v >= 65) return { level: 'high', label: 'High' }
  if (v >= 40) return { level: 'medium', label: 'Medium' }
  return { level: 'low', label: 'Low' }
}

// tierMeta maps a vulnerability score (0..100) or tier name to the backend's
// tier label and colour.
export function tierMeta(scoreOrName) {
  const label = tierName(scoreOrName)
  return { label, color: TIER_COLORS[label] }
}

// tierColor returns the CSS colour for a tier name (or score).
export function tierColor(scoreOrName) {
  return tierMeta(scoreOrName).color
}

// scoreColor is the CSS colour for a vulnerability score.
export function scoreColor(score) {
  return tierMeta(score).color
}

// marketSignal describes the better side of a region-vs-hub gap.
// profitUnit is ISK after sales tax and broker fee, before haul costs.
export function marketSignal(gapPct, profitUnit) {
  if (profitUnit > 0 && gapPct > 0) return { label: 'Buy hub / sell region', cls: 'good' }
  if (profitUnit > 0 && gapPct < 0) return { label: 'Buy region / sell hub', cls: 'good' }
  return { label: 'Below fees', cls: 'flat' }
}

// gapDirection explains the sign of (region - hub) / hub * 100 without
// regard to fees, so a gap can be read even when it is not profitable.
export function gapDirection(gapPct) {
  const v = Number(gapPct)
  if (!Number.isFinite(v) || Math.abs(v) < 0.005) return { label: 'No gap', cls: 'flat' }
  if (v > 0) return { label: 'Buy hub → sell region', cls: 'good' }
  return { label: 'Buy region → sell hub', cls: 'good' }
}

// pctChange returns the percentage change from -> to, or null when the base is not positive.
export function pctChange(from, to) {
  if (from === null || from === undefined || from <= 0) return null
  return ((to / from) - 1) * 100
}

// formatScore formats a score for display, one decimal place.
export function formatScore(s) {
  return Number(s).toFixed(1)
}
