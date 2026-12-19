import test from 'node:test'
import assert from 'node:assert/strict'
import { evaluateAlerts, MAX_WATCH } from './local.js'

test('watchlist max matches the 200-id API limit', () => {
  assert.equal(MAX_WATCH, 200)
})

test('evaluateAlerts fires once per crossing and re-arms after going false', async () => {
  const alert = {
    id: 'a1', type_id: 34, type_name: 'Tritanium', location_id: 60003760,
    metric: 'sell_p5', op: 'below', threshold: 5, triggered: false, triggered_at: null,
  }
  const prices = { value: 4 }
  const fetchPrices = async () => [{ type_id: 34, region_id: 60003760, sell_p5: prices.value }]

  const [first, fired1] = await evaluateAlerts([alert], fetchPrices)
  assert.equal(first[0].triggered, true)
  assert.equal(fired1.length, 1)
  assert.equal(fired1[0].id, 'a1')
  assert.ok(first[0].triggered_at)
  assert.ok(first[0].checked_at)

  const [second, fired2] = await evaluateAlerts(first, fetchPrices)
  assert.equal(second[0].triggered, true)
  assert.equal(fired2.length, 0, 'already triggered alert must not fire again')
  assert.equal(second[0].triggered_at, first[0].triggered_at)

  prices.value = 9
  const [third, fired3] = await evaluateAlerts(second, fetchPrices)
  assert.equal(third[0].triggered, false)
  assert.equal(fired3.length, 0)

  prices.value = 4
  const [fourth, fired4] = await evaluateAlerts(third, fetchPrices)
  assert.equal(fired4.length, 1, 're-armed alert fires on next crossing')
  assert.equal(fourth[0].triggered, true)
})

test('evaluateAlerts batches requests by 200 type ids', async () => {
  const alerts = Array.from({ length: 205 }, (_, i) => ({
    id: `a${i}`, type_id: i + 1, location_id: 1, metric: 'sell_p5', op: 'above', threshold: 10, triggered: false,
  }))
  const calls = []
  const fetchPrices = async (types) => { calls.push(types.length); return [] }
  await evaluateAlerts(alerts, fetchPrices)
  assert.deepEqual(calls, [200, 5])
})
