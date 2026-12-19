import test from 'node:test'
import assert from 'node:assert/strict'
import { parseRetryAfter } from './api.js'
import { appraisalTooLarge, formatBytes, MAX_APPRAISAL_BYTES, textBytes } from './appraisal.js'

test('parseRetryAfter handles seconds, HTTP dates and invalid values', () => {
  assert.equal(parseRetryAfter(null), null)
  assert.equal(parseRetryAfter(''), null)
  assert.equal(parseRetryAfter('nonsense'), null)
  assert.equal(parseRetryAfter('3'), 3000)
  assert.equal(parseRetryAfter('1.5'), 1500)
  const now = Date.UTC(2026, 0, 1, 0, 0, 0)
  assert.equal(parseRetryAfter('Thu, 01 Jan 2026 00:00:10 GMT', now), 10000)
  assert.equal(parseRetryAfter('Wed, 31 Dec 2025 23:59:55 GMT', now), 0)
})

test('appraisal size cap uses byte length and reports helpers', () => {
  assert.equal(MAX_APPRAISAL_BYTES, 262144)
  assert.equal(textBytes('abc'), 3)
  assert.equal(textBytes('é'), 2)
  assert.equal(appraisalTooLarge('a'.repeat(MAX_APPRAISAL_BYTES)), false)
  assert.equal(appraisalTooLarge('a'.repeat(MAX_APPRAISAL_BYTES + 1)), true)
  assert.equal(appraisalTooLarge('é'.repeat(MAX_APPRAISAL_BYTES / 2 + 1)), true)
  assert.equal(formatBytes(512), '512 B')
  assert.equal(formatBytes(2048), '2.0 KB')
})
