import test from 'node:test'
import assert from 'node:assert/strict'
import { ALERT_LEASE_MS, leaseHeldByOther, newLease } from './alertLease.js'

test('lease is held only by a different, unexpired owner', () => {
  const raw = newLease('tab-a', 1000, ALERT_LEASE_MS)
  assert.equal(leaseHeldByOther(raw, 'tab-b', 1001), true)
  assert.equal(leaseHeldByOther(raw, 'tab-a', 1001), false)
  assert.equal(leaseHeldByOther(raw, 'tab-b', 1000 + ALERT_LEASE_MS), false)
  assert.equal(leaseHeldByOther(raw, 'tab-b', 2000), true)
})

test('invalid or empty lease values are ignored', () => {
  assert.equal(leaseHeldByOther(null, 'tab-b'), false)
  assert.equal(leaseHeldByOther('not json', 'tab-b'), false)
  assert.equal(leaseHeldByOther(JSON.stringify({ owner: 'tab-a' }), 'tab-b'), false)
})
