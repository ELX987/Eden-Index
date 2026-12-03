// Pure helpers shared by the new analysis pages. No React, no DOM.

// confidenceBand maps a 0..100 confidence score to a display level.
export function confidenceBand(c) {
  const v = Number(c)
  if (!Number.isFinite(v)) return { level: 'low', label: 'Low' }
  if (v >= 65) return { level: 'high', label: 'High' }
  if (v >= 40) return { level: 'medium', label: 'Medium' }
  return { level: 'low', label: 'Low' }
}

// tierMeta maps a vulnerability score (0..100) to the backend's tier label and colour.
export function tierMeta(score) {
  const v = Number(score)
  if (v >= 75) return { label: 'Critical', color: '#e05a5a' }
  if (v >= 55) return { label: 'High', color: '#e88a3c' }
  if (v >= 35) return { label: 'Elevated', color: '#e0b34a' }
  if (v >= 20) return { label: 'Watch', color: '#7fb3d5' }
  return { label: 'Stable', color: '#6fbf8f' }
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

// pctChange returns the percentage change from -> to, or null when the base is not positive.
export function pctChange(from, to) {
  if (from === null || from === undefined || from <= 0) return null
  return ((to / from) - 1) * 100
}

// formatScore formats a score for display, one decimal place.
export function formatScore(s) {
  return Number(s).toFixed(1)
}