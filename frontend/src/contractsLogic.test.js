import test from 'node:test'
import assert from 'node:assert/strict'
import {
  COURIER_CSV_HEADER,
  OPPORTUNITY_SORTS,
  bpcSummary,
  courierCsv,
  courierFilter,
  courierQuery,
  opportunitySort,
  opportunitySortForColumn,
  overviewCategoryRows,
  overviewIsEmpty,
} from './contractsLogic.js'

test('every opportunity sort option maps to a unique server column and direction', () => {
  const values = new Set()
  const columns = new Set()
  for (const s of OPPORTUNITY_SORTS) {
    assert.ok(s.label)
    assert.ok(s.dir === 'asc' || s.dir === 'desc')
    values.add(s.value)
    columns.add(s.column)
    assert.equal(opportunitySort(s.value).column, s.column)
    assert.equal(opportunitySortForColumn(s.column), s.value)
  }
  assert.equal(values.size, OPPORTUNITY_SORTS.length)
  assert.equal(columns.size, OPPORTUNITY_SORTS.length)
  assert.equal(opportunitySortForColumn('name'), undefined)
  assert.equal(opportunitySort('unknown').column, 'score')
})

test('each opportunity sort option produces the expected order for sample rows', () => {
  const rows = [
    { contract_id: 1, score: 10, net_profit: 500, profit_1sigma: -100, margin_pct: 25, ttl_days: 5, hours_left: 12, value: 900 },
    { contract_id: 2, score: 90, net_profit: 900, profit_1sigma: 200, margin_pct: 15, ttl_days: 12, hours_left: 4, value: 200 },
    { contract_id: 3, score: 50, net_profit: 100, profit_1sigma: 300, margin_pct: 40, ttl_days: 1, hours_left: 30, value: 500 },
  ]
  const expected = {
    score: [2, 3, 1],
    profit: [2, 1, 3],
    risk_adjusted: [3, 2, 1],
    margin: [3, 1, 2],
    ttl: [3, 1, 2],
    expires: [2, 1, 3],
    value: [1, 3, 2],
  }
  for (const s of OPPORTUNITY_SORTS) {
    const sorted = [...rows].sort((a, b) => {
      const c = a[s.column] - b[s.column]
      return s.dir === 'asc' ? c : -c
    }).map((r) => r.contract_id)
    assert.deepEqual(sorted, expected[s.value], s.value)
  }
})

test('courier filter and CSV use the same visible row set and filters', () => {
  const f = { maxVolume: 1000, maxCollateral: 10, maxJumps: 5, minReward: 2, region: 10000002 }
  const rows = [
    { contract_id: 1, type: 'courier', region_name: 'The Forge', title: 'A, "quoted"', top_type_name: 'Tritanium', items: 1, cost: 0, value_sell: 10, value_buy: 9, net_profit: 5e6, margin_pct: 100, profit_1sigma: 4e6, ttl_days: null, volatility: 1, risk: 2, confidence: 3, score: 4, classification: 'x', tags: ['a', 'b'], date_expired: 'd', start_name: 'S', end_name: 'E', reward: 5e6, collateral: 5e6, volume: 100, isk_per_jump: 1e6, jumps: 4 },
    { contract_id: 2, type: 'courier', region_name: 'The Forge', title: 'Too heavy', top_type_name: 'Pyerite', reward: 5e6, collateral: 5e6, volume: 5000, jumps: 1 },
    { contract_id: 3, type: 'courier', region_name: 'The Forge', title: 'Too risky', top_type_name: 'Mexallon', reward: 5e6, collateral: 20e6, volume: 10, jumps: 1 },
    { contract_id: 4, type: 'courier', region_name: 'The Forge', title: 'Low pay', top_type_name: 'Isogen', reward: 1e6, collateral: 1e6, volume: 10, jumps: 1 },
  ]
  const visible = rows.filter((o) => courierFilter(o, f))
  assert.deepEqual(visible.map((o) => o.contract_id), [1])

  const csv = courierCsv(visible)
  const lines = csv.trimEnd().split('\n')
  assert.equal(lines[0], COURIER_CSV_HEADER.join(','))
  assert.equal(lines.length - 1, visible.length)
  assert.match(lines[1], /^1,courier,The Forge,"A, ""quoted"""/)
  assert.equal(courierQueryCheck(f), true)
})

function courierQueryCheck(f) {
  const q = courierQuery(f)
  return q.type === 'courier' && q.region === 10000002 && q.min_profit === 2e6 && q.sort === 'profit' && q.limit === 2000
}

test('overview guards nil categories and empty/courier-only overviews', () => {
  assert.equal(overviewIsEmpty(null), false)
  assert.equal(overviewIsEmpty({}), false)
  assert.equal(overviewIsEmpty({ totals: { active: 0 } }), true)
  assert.equal(overviewIsEmpty({ totals: { active: 12 } }), false)

  assert.deepEqual(overviewCategoryRows(null), [])
  assert.deepEqual(overviewCategoryRows(undefined), [])
  assert.deepEqual(overviewCategoryRows([{ category: 'Courier', price_index: null }]), [])
  assert.deepEqual(overviewCategoryRows([null, { category: 'A', price_index: 100 }]), [{ category: 'A', price_index: 100 }])
})

test('bpcSummary aggregates modelled BPC fields separately from canonical value', () => {
  const lines = [
    { record_id: 1, bpc_modelled_value: 1e6, bpc_modelled_confidence: 80, bpc_modelled_note: 'uses ME10', bpc_research_premium: 100 },
    { record_id: 2, bpc_modelled_value: 3e6, bpc_modelled_confidence: 60, bpc_modelled_note: 'uses ME10', bpc_research_premium: 50 },
    { record_id: 3, type_id: 5 },
  ]
  const s = bpcSummary(
    lines,
    { bpc_modelled_total: 4e6, bpc_modelled_lines: 2, value_sell_with_bpc: 9e6, bpcs: 2 },
    { bpc_modelled_value: 4e6, net_profit_with_bpc: 5e6, margin_pct_with_bpc: 12.5 },
  )
  assert.equal(s.hasBpc, true)
  assert.equal(s.hasModel, true)
  assert.equal(s.total, 4e6)
  assert.equal(s.lineCount, 2)
  assert.equal(s.count, 2)
  assert.equal(s.confidence, 65)
  assert.equal(s.premium, 150)
  assert.equal(s.hasPremium, true)
  assert.deepEqual(s.notes, ['uses ME10'])
  assert.equal(s.valueWithBpc, 9e6)
  assert.equal(s.profitWithBpc, 5e6)
  assert.equal(s.marginWithBpc, 12.5)

  const bare = bpcSummary([], {}, {})
  assert.equal(bare.hasBpc, false)
  assert.equal(bare.hasModel, false)
  assert.equal(bare.total, 0)
  assert.equal(bare.confidence, null)

  const oldBackend = bpcSummary([{ is_blueprint_copy: true }], { bpcs: 1 }, null)
  assert.equal(oldBackend.hasBpc, true)
  assert.equal(oldBackend.hasModel, false)
  assert.equal(oldBackend.count, 1)
})
