// Pure helpers for contract pages and their unit tests. No React, no API.

export const OPPORTUNITY_SORTS = [
  { value: 'score', column: 'score', dir: 'desc', label: 'Score' },
  { value: 'profit', column: 'net_profit', dir: 'desc', label: 'Net profit' },
  { value: 'risk_adjusted', column: 'profit_1sigma', dir: 'desc', label: 'Profit @1σ' },
  { value: 'margin', column: 'margin_pct', dir: 'desc', label: 'Margin' },
  { value: 'ttl', column: 'ttl_days', dir: 'asc', label: 'Fastest to sell' },
  { value: 'expires', column: 'hours_left', dir: 'asc', label: 'Ending soonest' },
  { value: 'value', column: 'value', dir: 'desc', label: 'Jita value' },
]

const SORT_BY_VALUE = Object.fromEntries(OPPORTUNITY_SORTS.map((s) => [s.value, s]))
const SORT_BY_COLUMN = Object.fromEntries(OPPORTUNITY_SORTS.map((s) => [s.column, s]))

export function opportunitySort(sort) {
  return SORT_BY_VALUE[sort] ?? SORT_BY_VALUE.score
}

// opportunitySortForColumn maps a clicked table header to the server sort
// option whose ordering matches that column.
export function opportunitySortForColumn(column) {
  return SORT_BY_COLUMN[column]?.value
}

export function courierFilter(o, f) {
  return (!f.maxVolume || o.volume <= f.maxVolume) &&
    (!f.maxCollateral || o.collateral <= f.maxCollateral * 1e6) &&
    (!f.maxJumps || (o.jumps != null && o.jumps <= f.maxJumps)) &&
    (!f.minReward || o.reward >= f.minReward * 1e6)
}

export function courierQuery(f) {
  return {
    type: 'courier',
    region: f.region || undefined,
    min_profit: f.minReward ? f.minReward * 1e6 : undefined,
    sort: 'profit',
    limit: 2000,
  }
}

const fmt2 = (v) => (v == null || !Number.isFinite(Number(v)) ? '' : Number(v).toFixed(2))
const raw = (v) => (v == null ? '' : String(v))
const csvCell = (v) => {
  const s = raw(v)
  return /[",\r\n]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s
}

export const COURIER_CSV_HEADER = [
  'contract_id', 'type', 'region', 'title', 'main_item', 'items', 'cost', 'value_sell', 'value_buy',
  'net_profit', 'margin_pct', 'profit_1sigma', 'ttl_days', 'volatility_pct', 'risk', 'confidence',
  'score', 'classification', 'tags', 'expires', 'start', 'end', 'reward', 'collateral', 'volume_m3',
  'isk_per_jump',
]

export function courierCsv(rows) {
  const lines = [COURIER_CSV_HEADER.join(',')]
  for (const o of rows ?? []) {
    lines.push([
      raw(o.contract_id), raw(o.type), raw(o.region_name), raw(o.title), raw(o.top_type_name),
      raw(o.items), fmt2(o.cost), fmt2(o.value_sell), fmt2(o.value_buy), fmt2(o.net_profit),
      fmt2(o.margin_pct), fmt2(o.profit_1sigma), fmt2(o.ttl_days), fmt2(o.volatility), fmt2(o.risk),
      fmt2(o.confidence), fmt2(o.score), raw(o.classification), (o.tags ?? []).join(' '),
      raw(o.date_expired), raw(o.start_name), raw(o.end_name), fmt2(o.reward), fmt2(o.collateral),
      fmt2(o.volume), fmt2(o.isk_per_jump),
    ].map(csvCell).join(','))
  }
  return lines.join('\n') + '\n'
}

export function overviewIsEmpty(d) {
  return !!(d && d.totals && !d.totals.active)
}

export function overviewCategoryRows(rows, limit = 12) {
  return (Array.isArray(rows) ? rows : []).filter((r) => r && r.price_index).slice(0, limit)
}

// bpcSummary aggregates the additive modelled BPC fields on contract detail
// responses. Canonical value still excludes BPCs; this is a separate,
// confidence-tagged modelling layer.
export function bpcSummary(lines, value, opportunity) {
  const list = Array.isArray(lines) ? lines : []
  const num = (v) => (v === null || v === undefined || v === '' || Number.isNaN(Number(v)) ? null : Number(v))
  const bpcLines = list.filter((l) => l && (
    l.bpc_modelled_value != null ||
    l.bpc_research_premium != null ||
    l.bpc_modelled_confidence != null ||
    l.bpc_modelled_note != null
  ))
  let lineTotal = 0
  let weightedConf = 0
  let weight = 0
  let confSum = 0
  let confCount = 0
  let premium = 0
  for (const l of bpcLines) {
    const v = num(l.bpc_modelled_value)
    const c = num(l.bpc_modelled_confidence)
    if (v != null) {
      lineTotal += v
      if (c != null) {
        weightedConf += v * c
        weight += Math.abs(v)
      }
    }
    if (c != null) {
      confSum += c
      confCount += 1
    }
    const p = num(l.bpc_research_premium)
    if (p != null) premium += p
  }
  const totalRaw = num(value?.bpc_modelled_total)
  const lineOrTotal = bpcLines.length > 0 ? lineTotal : null
  const total = totalRaw ?? lineOrTotal
  const count = num(value?.bpc_modelled_lines) ?? (bpcLines.length || num(value?.bpcs) || 0)
  const confidence = weight > 0 ? weightedConf / weight : confCount > 0 ? confSum / confCount : null
  const notes = [...new Set(
    bpcLines.map((l) => l.bpc_modelled_note).filter((n) => typeof n === 'string' && n.trim()).map((n) => n.trim()),
  )]
  const oppTotal = num(opportunity?.bpc_modelled_value)
  const valueWithBpc = num(value?.value_sell_with_bpc) ?? num(opportunity?.value_sell_with_bpc)
  const profitWithBpc = num(opportunity?.net_profit_with_bpc)
  const marginWithBpc = num(opportunity?.margin_pct_with_bpc)
  const hasModel = bpcLines.length > 0 || totalRaw != null || valueWithBpc != null || oppTotal != null || profitWithBpc != null || marginWithBpc != null
  const hasBpc = hasModel || (num(value?.bpcs) ?? 0) > 0 || list.some((l) => l?.is_blueprint_copy)
  return {
    hasBpc,
    hasModel,
    lineCount: bpcLines.length,
    lines: bpcLines,
    total: total ?? oppTotal ?? 0,
    opportunityTotal: oppTotal,
    count,
    confidence,
    premium,
    hasPremium: premium > 0,
    notes,
    valueWithBpc,
    profitWithBpc,
    marginWithBpc,
  }
}
