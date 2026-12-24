import test from 'node:test'
import assert from 'node:assert/strict'
import {
  DEFAULT_CARGO_M3,
  DEFAULT_FREIGHT_ISK_PER_M3,
  PLAN_CSV_HEADER,
  base64Encode,
  buildCalculatorShareQuery,
  buildMarginQuery,
  buildPlanQuery,
  buildSourcingParams,
  cleanOverrides,
  collectExpandableKeys,
  costTreeSummary,
  countCostTreeNodes,
  decodeBase64Json,
  encodeProfileCode,
  flattenCostTree,
  formatM3,
  haircutPct,
  liquidityDiscountPct,
  parseCalculatorQuery,
  parseMarginQuery,
  parsePlanImport,
  parsePlanQuery,
  parseProfileImport,
  planShoppingCsv,
} from './industryLogic.js'

test('calculator share links round-trip full state and legacy base64 overrides', () => {
  const state = {
    typeId: 587,
    mode: 'optimal',
    regionId: 10000002,
    profileId: 'npc-max',
    quantity: 5,
    runs: 3,
    freight: 1200,
    cargo: 50000,
    overrides: { me: 8, te: 10, required_skill_level: 4, price_basis: 'sell_min' },
    view: 'tree',
  }
  const qs = buildCalculatorShareQuery(state)
  const parsed = parseCalculatorQuery(`?${qs}`)
  assert.equal(parsed.typeId, 587)
  assert.equal(parsed.mode, 'optimal')
  assert.equal(parsed.regionId, 10000002)
  assert.equal(parsed.profileId, 'npc-max')
  assert.equal(parsed.quantity, 5)
  assert.equal(parsed.runs, 3)
  assert.equal(parsed.freight, 1200)
  assert.equal(parsed.cargo, 50000)
  assert.equal(parsed.view, 'tree')
  assert.equal(parsed.overrides.me, 8)
  assert.equal(parsed.overrides.required_skill_level, 4)
  assert.equal(parsed.overrides.price_basis, 'sell_min')

  const legacyCode = base64Encode(JSON.stringify({ me: 10, te: 20, required_skill_level: 2 }))
  const legacy = parseCalculatorQuery(`?p=${encodeURIComponent(legacyCode)}`)
  assert.equal(legacy.overrides.me, 10)
  assert.equal(legacy.overrides.te, 20)
  assert.equal(legacy.overrides.required_skill_level, 2)
  assert.equal(legacy.mode, null)

  const structuredCode = base64Encode(JSON.stringify({
    type_id: 42, mode: 'full_chain', region_id: 10000043, overrides: { me: 5 },
  }))
  const structured = parseCalculatorQuery(`?p=${encodeURIComponent(structuredCode)}`)
  assert.equal(structured.typeId, 42)
  assert.equal(structured.mode, 'full_chain')
  assert.equal(structured.regionId, 10000043)
  assert.equal(structured.overrides.me, 5)

  assert.deepEqual(decodeBase64Json(legacyCode).required_skill_level, 2)
  assert.equal(decodeBase64Json('not-base64!!'), null)
  assert.deepEqual(parseCalculatorQuery(''), {
    typeId: null, overrides: null, mode: null, regionId: null, profileId: null,
    quantity: null, runs: null, freight: null, cargo: null, view: null,
  })
})

test('cleanOverrides clamps numeric fields and drops invalid keys', () => {
  const cleaned = cleanOverrides({
    me: 99, te: -3, required_skill_level: 9, runs: 0,
    structure: 'raitaru', price_basis: 'nonsense', include_invention: 0,
    facility_tax_pct: 0.5, bogus: 1,
  })
  assert.equal(cleaned.me, 10)
  assert.equal(cleaned.te, 0)
  assert.equal(cleaned.required_skill_level, 5)
  assert.equal(cleaned.runs, 1)
  assert.equal(cleaned.structure, 'raitaru')
  assert.equal('price_basis' in cleaned, false)
  assert.equal(cleaned.include_invention, false)
  assert.equal(cleaned.facility_tax_pct, 0.5)
  assert.equal('bogus' in cleaned, false)
  assert.equal(cleanOverrides({ bogus: true }), null)
  assert.equal(cleanOverrides(null), null)
})

test('parseProfileImport accepts share links, codes and JSON wrappers', () => {
  const code = encodeProfileCode({ me: 7, required_skill_level: 3 })
  const fromCode = parseProfileImport(code)
  assert.equal(fromCode.overrides.me, 7)
  assert.equal(fromCode.overrides.required_skill_level, 3)

  const qs = buildCalculatorShareQuery({ typeId: 587, mode: 'optimal', quantity: 4, overrides: { me: 6 } })
  const fromUrl = parseProfileImport(`https://example.test/industry/calculator/587?${qs}`)
  assert.equal(fromUrl.overrides.me, 6)
  assert.equal(fromUrl.state.mode, 'optimal')
  assert.equal(fromUrl.state.quantity, 4)

  const fromJson = parseProfileImport(JSON.stringify({ name: 'My fit', overrides: { me: 4, te: 8 } }))
  assert.equal(fromJson.name, 'My fit')
  assert.equal(fromJson.overrides.te, 8)

  assert.equal(parseProfileImport(''), null)
  assert.equal(parseProfileImport('%%%not valid%%%'), null)
})

const sampleTree = {
  type_id: 1, type_name: 'Ship', decision: 'build', activity: 'manufacturing',
  quantity: 1, unit_cost: 100, total_cost: 100, share_pct: 100, priced: true,
  confidence: 80, materials_unit: 70, job_fee_unit: 5, invention_unit: 2, volume_m3: 1000,
  priced_children: 1, total_children: 2,
  alternative_decision: 'buy', alternative_cost: 120, savings: 20,
  children: [
    {
      type_id: 2, type_name: 'Hull', decision: 'build', activity: 'manufacturing',
      quantity: 1, unit_cost: 60, total_cost: 60, share_pct: 60, priced: true, confidence: 70,
      children: [
        { type_id: 3, type_name: 'Ore', decision: 'buy', quantity: 10, unit_cost: 3, total_cost: 30, share_pct: 30, priced: true, confidence: 60 },
      ],
    },
    { type_id: 4, type_name: 'Module', decision: 'buy', quantity: 1, unit_cost: 20, total_cost: 20, share_pct: 20, priced: false, confidence: 10 },
  ],
}

test('flattenCostTree expands, filters and restricts to the build path', () => {
  assert.deepEqual(flattenCostTree(sampleTree, {}).map((r) => r.node.type_name), ['Ship'])
  assert.deepEqual(
    flattenCostTree(sampleTree, { expanded: new Set(['0']) }).map((r) => r.node.type_name),
    ['Ship', 'Hull', 'Module'],
  )
  assert.deepEqual(
    flattenCostTree(sampleTree, { expanded: new Set(['0', '0.0']) }).map((r) => `${r.depth}:${r.node.type_name}`),
    ['0:Ship', '1:Hull', '2:Ore', '1:Module'],
  )
  const searched = flattenCostTree(sampleTree, { query: 'ore' })
  assert.deepEqual(searched.map((r) => r.node.type_name), ['Ship', 'Hull', 'Ore'])
  assert.deepEqual(searched.map((r) => r.match), [false, false, true])
  assert.deepEqual(flattenCostTree(sampleTree, { query: 'module' }).map((r) => r.node.type_name), ['Ship', 'Module'])
  assert.deepEqual(flattenCostTree(sampleTree, { query: 'nothing-has-this' }), [])
  const buildPath = flattenCostTree(sampleTree, { expanded: new Set(['0', '0.0']), buildOnly: true })
  assert.deepEqual(buildPath.map((r) => r.node.type_name), ['Ship', 'Hull'])
  const buildSearch = flattenCostTree(sampleTree, { query: 'ore', buildOnly: true })
  assert.deepEqual(buildSearch, [])
  assert.deepEqual(collectExpandableKeys(sampleTree), ['0', '0.0'])
  assert.deepEqual(collectExpandableKeys(sampleTree, { buildOnly: true }), ['0'])
  assert.deepEqual(collectExpandableKeys(null), [])
  assert.equal(countCostTreeNodes(sampleTree), 4)
  assert.deepEqual(costTreeSummary(sampleTree), {
    nodes: 4, buildNodes: 2, buyNodes: 2, unpriced: 1, buildSavings: 20,
  })
})

test('buildSourcingParams forwards editable freight, cargo and optional runs', () => {
  const params = buildSourcingParams({
    typeId: 587, regionId: 10000002, profileId: 'npc-max', mode: 'direct', quantity: 5,
    runs: 0, me: 10, te: 20, priceBasis: 'sell_p5', freight: 1000, cargo: 60000, limit: 12,
  })
  assert.deepEqual(params, {
    type_id: 587, region: 10000002, profile: 'npc-max', mode: 'direct', quantity: 5,
    me: 10, te: 20, price_basis: 'sell_p5', freight: 1000, cargo: 60000, limit: 12,
  })
  assert.equal(buildSourcingParams({ typeId: 1, runs: 3 }).runs, 3)
  const defaults = buildSourcingParams({ typeId: 1, freight: DEFAULT_FREIGHT_ISK_PER_M3, cargo: DEFAULT_CARGO_M3 })
  assert.equal(defaults.freight, 1000)
  assert.equal(defaults.cargo, 60000)
})

test('industry opportunity URL params parse, validate and rebuild', () => {
  const qs = buildMarginQuery({ regionId: 10000043, profileId: 'raitaru', sort: 'liquidity', category: 'Ships', limit: 200 }).toString()
  assert.deepEqual(parseMarginQuery(qs), {
    regionId: 10000043, profileId: 'raitaru', sort: 'liquidity', category: 'Ships', limit: 200,
  })
  const defaults = parseMarginQuery('')
  assert.equal(defaults.regionId, 10000002)
  assert.equal(defaults.profileId, 'npc-max')
  assert.equal(defaults.sort, 'margin')
  assert.equal(defaults.category, 'all')
  assert.equal(defaults.limit, 100)
  assert.equal(parseMarginQuery('sort=bogus&limit=9999').sort, 'margin')
  assert.equal(parseMarginQuery('limit=9999').limit, 500)
  assert.equal(parseMarginQuery('limit=2').limit, 10)
  assert.equal(buildMarginQuery({ regionId: 10000002, profileId: 'npc-max', sort: 'margin', category: 'all', limit: 100 }).toString(), 'region=10000002&profile=npc-max')
})

test('plan URL params and JSON import round-trip saved, exported and request-only plans', () => {
  const state = {
    typeId: 587, quantity: 10, profileId: 'npc-max', mode: 'full_chain', regionId: 10000002,
    deadlineDays: 3, budget: 1000000, me: 5, te: 10, runs: 4, cargo: 45000, freight: 1500,
  }
  const parsed = parsePlanQuery(`?${buildPlanQuery(state).toString()}`)
  assert.deepEqual(parsed, state)
  assert.equal(parsePlanQuery('').typeId, null)
  assert.equal(parsePlanQuery('type=abc').typeId, null)

  const request = {
    type_id: 587, quantity: 10, mode: 'direct', profile: 'npc-max', region_id: 10000002,
    deadline_days: 7, budget_isk: 0, cargo_m3: 50000, freight_isk_per_m3: 1200,
    overrides: { me: 8, te: 10, runs: 5 },
  }
  const result = {
    type_id: 587, type_name: 'Rifter', output_quantity: 10, total_cost: 1e6,
    shopping_list: [{ type_id: 34, type_name: 'Tritanium', quantity: 100, packaged_volume: 0.01, volume_m3: 1, unit_price: 5, total_cost: 500, priced: true }],
  }
  const saved = parsePlanImport(JSON.stringify({ version: 1, request, result }))
  assert.equal(saved.request.type_id, 587)
  assert.equal(saved.result.type_name, 'Rifter')
  assert.equal(saved.name, 'Rifter × 10')

  const exported = parsePlanImport(JSON.stringify({ version: 1, exported_at: 'now', request, result }))
  assert.equal(exported.name, 'Rifter × 10')

  const bare = parsePlanImport(JSON.stringify(result))
  assert.equal(bare.result.type_id, 587)
  assert.equal(bare.request.quantity, 10)
  assert.equal(bare.request.profile, 'npc-max')
  assert.equal(bare.request.region_id, 10000002)

  const requestOnly = parsePlanImport(JSON.stringify(request))
  assert.equal(requestOnly.result, null)
  assert.equal(requestOnly.request.quantity, 10)

  assert.equal(parsePlanImport('not json'), null)
  assert.equal(parsePlanImport('{}'), null)
})

test('planShoppingCsv includes volume columns and escapes names', () => {
  const csv = planShoppingCsv([
    { type_id: 34, type_name: 'Trit, "quoted"', quantity: 100, packaged_volume: 0.01, volume_m3: 1, unit_price: 5, total_cost: 500, priced: true, thin: false, fallback: 'sell_p5' },
    { type_id: 35, type_name: 'Pyerite', quantity: 50, packaged_volume: 0.01, volume_m3: 0.5, unit_price: 10, total_cost: 500, priced: false },
  ])
  const lines = csv.trimEnd().split('\n')
  assert.equal(lines[0], PLAN_CSV_HEADER.join(','))
  assert.equal(lines.length, 3)
  assert.equal(lines[1], '34,"Trit, ""quoted""",100,0.01,1,5,500,true,false,sell_p5')
  assert.equal(lines[2], '35,Pyerite,50,0.01,0.5,10,500,false,,')
  assert.equal(planShoppingCsv(null), `${PLAN_CSV_HEADER.join(',')}\n`)
})

test('formatting helpers handle volumes and model factors', () => {
  assert.equal(formatM3(12.5), '12.5 m³')
  assert.equal(formatM3(1500), '1.50K m³')
  assert.equal(formatM3(2.5e6), '2.50M m³')
  assert.equal(formatM3(null), '—')
  assert.equal(haircutPct(0.15), 15)
  assert.equal(haircutPct(15), 15)
  assert.equal(liquidityDiscountPct(0.8), 20)
  assert.equal(liquidityDiscountPct(20), 20)
  assert.equal(haircutPct(null), null)
})
