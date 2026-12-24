import test from 'node:test'
import assert from 'node:assert/strict'
import {
  DEFAULT_BATTLE_FILTERS,
  analyzeImportText,
  battleFiltersToSearchParams,
  buildBattleParams,
  buildImportPayload,
  detectInputKind,
  fillTimelineGaps,
  hasImportInputs,
  impactTier,
  normalizeImportSource,
  parseBattleFilters,
  parseKillmailCsv,
  parseKillmailJson,
  parseReferenceLines,
  shipClassLabel,
  validateImportFileSize,
} from './combatLogic.js'

test('buildBattleParams emits only active filters and typed numbers', () => {
  assert.deepEqual(buildBattleParams({}), {})
  const params = buildBattleParams({
    q: '  hellcamp ',
    region: '10000002',
    system: 30000142,
    from: '2026-01-01',
    to: '2026-01-31',
    source: 'zkill',
    ship_class: 'capital',
    type_id: '11987',
    min_value: '1000000',
    max_value: 'bad',
    min_impact: '40',
    min_confidence: '60',
    sort: 'impact',
    limit: '500',
    offset: '50',
  })
  assert.deepEqual(params, {
    q: 'hellcamp',
    region: 10000002,
    system: 30000142,
    type_id: 11987,
    from: '2026-01-01',
    to: '2026-01-31',
    source: 'zkill',
    ship_class: 'capital',
    min_value: 1000000,
    min_impact: 40,
    min_confidence: 60,
    sort: 'impact',
    limit: 200,
    offset: 50,
  })
  assert.equal(buildBattleParams({ ship_class: 'any', sort: 'bogus', limit: 'x' }).ship_class, undefined)
  assert.equal(buildBattleParams({ ship_class: 'any', sort: 'bogus', limit: 'x' }).sort, undefined)
  assert.equal(buildBattleParams({ includeSkirmishes: true }).skirmish, undefined)
  assert.equal(buildBattleParams({ includeSkirmishes: false }).skirmish, 'false')
})

test('parseBattleFilters and URL serialisation round-trip', () => {
  const parsed = parseBattleFilters(
    '?region=10000002&system=30000142&sort=destroyed&limit=50&offset=100&min_value=5000000&ship_class=capital&skirmish=false&q=gate+camp&type_id=587',
  )
  assert.equal(parsed.region, '10000002')
  assert.equal(parsed.system, '30000142')
  assert.equal(parsed.sort, 'destroyed')
  assert.equal(parsed.limit, 50)
  assert.equal(parsed.offset, 100)
  assert.equal(parsed.min_value, '5000000')
  assert.equal(parsed.ship_class, 'capital')
  assert.equal(parsed.includeSkirmishes, false)
  assert.equal(parsed.q, 'gate camp')
  assert.equal(parsed.type_id, '587')

  const fallback = parseBattleFilters(new URLSearchParams('?sort=nope&limit=-4&offset=abc'))
  assert.equal(fallback.sort, DEFAULT_BATTLE_FILTERS.sort)
  assert.equal(fallback.limit, 25)
  assert.equal(fallback.offset, 0)
  assert.equal(fallback.includeSkirmishes, true)

  const sp = battleFiltersToSearchParams(parsed)
  assert.equal(sp.get('region'), '10000002')
  assert.equal(sp.get('sort'), 'destroyed')
  assert.equal(sp.get('limit'), '50')
  assert.equal(sp.get('offset'), '100')
  assert.equal(sp.get('skirmish'), 'false')
  assert.equal(sp.get('q'), 'gate camp')
  assert.deepEqual(parseBattleFilters(sp), parsed)

  const defaults = battleFiltersToSearchParams({ sort: 'recent', limit: 25, offset: 0, includeSkirmishes: true })
  assert.equal(defaults.toString(), '')
})

test('detectInputKind and CSV killmail_id,hash parsing', () => {
  assert.equal(detectInputKind('   '), 'empty')
  assert.equal(detectInputKind('https://zkillboard.com/battle/123456/'), 'text')
  assert.equal(detectInputKind('{"killmail_id": 123}'), 'json')
  assert.equal(detectInputKind('[{"killmail_id": 1}]'), 'json')
  assert.equal(detectInputKind('killmail_id,hash\n123456789,abcdef0123456789abcdef0123456789'), 'csv')
  assert.equal(detectInputKind('123456789,abcdef0123456789abcdef0123456789'), 'csv')
  assert.equal(detectInputKind('123456789, 987654321'), 'text')

  const csv = 'killmail_id,hash\n123456789,ABCDEF0123456789abcdef0123456789\nnot-a-row,zzz\n123456789,abcdef0123456789abcdef0123456789\n987654321,"00112233445566778899aabbccddeeff"\n'
  assert.deepEqual(parseKillmailCsv(csv), {
    killmail_ids: [123456789, 987654321],
    killmail_hashes: ['abcdef0123456789abcdef0123456789', '00112233445566778899aabbccddeeff'],
  })
  const noHeader = parseKillmailCsv('123456789,abcdef0123456789abcdef0123456789\n')
  assert.deepEqual(noHeader.killmail_ids, [123456789])
})

test('JSON killmail input parsing accepts payloads and wrapped lists', () => {
  const single = parseKillmailJson('{"killmail_id":123,"killmail_hash":"abc","victim":{}}')
  assert.equal(single.payloads.length, 1)
  assert.equal(single.payloads[0].killmail_id, 123)
  const list = parseKillmailJson('[{"killmail_id":1},{"killmail_id":2}]')
  assert.equal(list.payloads.length, 2)
  const wrapped = parseKillmailJson('{"killmail_ids":[1234567890],"killmail_hashes":["abcdef"],"references":["https://zkillboard.com/battle/1/"]}')
  assert.deepEqual(wrapped.killmail_ids, [1234567890])
  assert.deepEqual(wrapped.killmail_hashes, ['abcdef'])
  assert.deepEqual(wrapped.references, ['https://zkillboard.com/battle/1/'])
  assert.equal(parseKillmailJson('{broken'), null)
  assert.equal(parseKillmailJson('{"unrelated":true}'), null)
})

test('parseReferenceLines extracts URLs, IDs and hashes', () => {
  const parsed = parseReferenceLines([
    'https://zkillboard.com/battle/12345678/',
    'https://zkillboard.com/kill/123456789/',
    'https://esi.evetech.net/latest/killmails/987654321/ABCDEF0123456789abcdef0123456789/',
    '1234567890, 42',
  ].join('\n'))
  assert.deepEqual(parsed.references, ['https://zkillboard.com/battle/12345678/', '42'])
  assert.deepEqual(parsed.killmail_ids, [123456789, 987654321, 1234567890])
  assert.deepEqual(parsed.killmail_hashes, ['abcdef0123456789abcdef0123456789'])
})

test('analyzeImportText reports invalid JSON and preserves CSV', () => {
  const bad = analyzeImportText('{"oops"')
  assert.equal(bad.kind, 'json')
  assert.match(bad.error, /Invalid JSON/)
  const csv = analyzeImportText('killmail_id,hash\n123456789,abcdef0123456789abcdef0123456789', 'kills.csv')
  assert.equal(csv.kind, 'csv')
  assert.deepEqual(csv.killmail_ids, [123456789])
  assert.match(csv.csv, /^killmail_id,hash/)
  const text = analyzeImportText('https://zkillboard.com/battle/55/')
  assert.deepEqual(text.references, ['https://zkillboard.com/battle/55/'])
})

test('buildImportPayload merges textarea and file input and defaults', () => {
  const payload = buildImportPayload({
    source: 'ZKILL',
    text: 'https://zkillboard.com/battle/12345678/\n1234567890',
    fileText: 'killmail_id,hash\n123456789,ABCDEF0123456789abcdef0123456789',
    fileName: 'kills.csv',
    title: '  Big fight  ',
    sourceUrl: 'https://zkillboard.com/battle/12345678/',
    group: true,
    scope: 'region',
    startedAt: '2026-01-01T00:00:00Z',
    idempotencyKey: 'abc-123',
  })
  assert.equal(payload.source, 'zkill')
  assert.equal(payload.reference, 'https://zkillboard.com/battle/12345678/')
  assert.equal(payload.title, 'Big fight')
  assert.equal(payload.source_url, 'https://zkillboard.com/battle/12345678/')
  assert.equal(payload.group, true)
  assert.equal(payload.scope, 'region')
  assert.deepEqual(payload.references, ['https://zkillboard.com/battle/12345678/'])
  assert.deepEqual(payload.killmail_ids, [123456789, 1234567890])
  assert.deepEqual(payload.killmail_hashes, ['abcdef0123456789abcdef0123456789'])
  assert.match(payload.csv, /^killmail_id,hash/)
  assert.equal(payload.started_at, '2026-01-01T00:00:00Z')
  assert.equal(payload.idempotency_key, 'abc-123')
  assert.equal(hasImportInputs(payload), true)

  const minimal = buildImportPayload({ source: 'unknown', group: false })
  assert.deepEqual(minimal, { source: 'auto', group: false, scope: 'system' })
  assert.equal(hasImportInputs(minimal), false)
  assert.equal(normalizeImportSource('esi'), 'esi')
  assert.equal(normalizeImportSource('nope'), 'auto')
})

test('file size cap and impact tiers', () => {
  assert.equal(validateImportFileSize(1024), null)
  assert.match(validateImportFileSize(513 * 1024), /too large/i)
  assert.match(validateImportFileSize(-1), /Unknown/)
  assert.equal(impactTier(null).tier, 'unknown')
  assert.equal(impactTier(0).tier, 'minor')
  assert.equal(impactTier(24.9).label, 'Minor')
  assert.equal(impactTier(25).tier, 'notable')
  assert.equal(impactTier(45).tier, 'major')
  assert.equal(impactTier(65).tier, 'massive')
  assert.equal(impactTier(100).label, 'Historic')
  assert.equal(impactTier(150).score, 100)
})

test('fillTimelineGaps inserts zero buckets between points', () => {
  const points = [
    { time: '2026-01-01T10:00:00Z', kills: 2, destroyed_isk: 100, dropped_isk: 5 },
    { time: '2026-01-01T12:00:00Z', kills: 4, destroyed_isk: 300, dropped_isk: 10 },
  ]
  const filled = fillTimelineGaps(points, { bucket: 'hour' })
  assert.equal(filled.length, 3)
  assert.deepEqual(filled.map((p) => p.time), [
    '2026-01-01T10:00:00.000Z',
    '2026-01-01T11:00:00.000Z',
    '2026-01-01T12:00:00.000Z',
  ])
  assert.equal(filled[1].kills, 0)
  assert.equal(filled[1].destroyed_isk, 0)
  assert.equal(filled[2].destroyed_isk, 300)

  const inferred = fillTimelineGaps(points.map((p) => ({ ...p, time: p.time.replace('Z', '.000Z') })))
  assert.equal(inferred.length, 3)
  assert.deepEqual(fillTimelineGaps([]), [])
  assert.deepEqual(fillTimelineGaps(points, { from: '2026-01-01T09:00:00Z', to: '2026-01-01T12:00:00Z', bucket: 'hour' }).length, 4)
})

test('shipClassLabel normalises class slugs', () => {
  assert.equal(shipClassLabel('supercapital'), 'Supercapital')
  assert.equal(shipClassLabel('shuttle'), 'Shuttle')
  assert.equal(shipClassLabel('force_recon'), 'Force Recon')
  assert.equal(shipClassLabel(''), '—')
  assert.equal(shipClassLabel(null), '—')
})
