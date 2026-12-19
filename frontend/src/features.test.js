import { test } from 'node:test'
import assert from 'node:assert/strict'
import { confidenceBand, formatScore, gapDirection, marketSignal, pctChange, scoreColor, tierColor, tierMeta, TIERS } from './features.js'

test('confidenceBand classifies 65+ as high', () => {
  assert.deepEqual(confidenceBand(65), { level: 'high', label: 'High' })
  assert.deepEqual(confidenceBand(100), { level: 'high', label: 'High' })
})

test('confidenceBand classifies 40-64.9 as medium', () => {
  assert.deepEqual(confidenceBand(40), { level: 'medium', label: 'Medium' })
  assert.deepEqual(confidenceBand(64.9), { level: 'medium', label: 'Medium' })
})

test('confidenceBand classifies below 40 as low', () => {
  assert.deepEqual(confidenceBand(39.9), { level: 'low', label: 'Low' })
  assert.deepEqual(confidenceBand(0), { level: 'low', label: 'Low' })
  assert.deepEqual(confidenceBand(null), { level: 'low', label: 'Low' })
})

test('tierMeta matches the backend score boundaries', () => {
  assert.deepEqual(tierMeta(75), { label: 'Critical', color: '#e05a5a' })
  assert.deepEqual(tierMeta(55), { label: 'High', color: '#e88a3c' })
  assert.deepEqual(tierMeta(35), { label: 'Elevated', color: '#e0b34a' })
  assert.deepEqual(tierMeta(20), { label: 'Watch', color: '#7fb3d5' })
  assert.deepEqual(tierMeta(19.9), { label: 'Stable', color: '#6fbf8f' })
  assert.deepEqual(tierMeta(0), { label: 'Stable', color: '#6fbf8f' })
  assert.deepEqual(tierMeta(100), { label: 'Critical', color: '#e05a5a' })
})

test('tierMeta accepts tier names as well as scores', () => {
  for (const name of TIERS) {
    assert.equal(tierMeta(name).label, name)
    assert.equal(tierColor(name), tierMeta(name).color)
  }
  assert.equal(tierMeta('Critical').color, tierColor(100))
  assert.equal(tierMeta('bogus').label, 'Stable')
})

test('gapDirection follows the sign of (region - hub) / hub', () => {
  assert.equal(gapDirection(12).label, 'Buy hub → sell region')
  assert.equal(gapDirection(-8).label, 'Buy region → sell hub')
  assert.equal(gapDirection(0).label, 'No gap')
  assert.equal(gapDirection(null).label, 'No gap')
})

test('scoreColor follows tierMeta', () => {
  assert.equal(scoreColor(80), '#e05a5a')
  assert.equal(scoreColor(60), '#e88a3c')
  assert.equal(scoreColor(10), '#6fbf8f')
})

test('marketSignal picks the profitable side', () => {
  assert.deepEqual(marketSignal(12, 1500), { label: 'Buy hub / sell region', cls: 'good' })
  assert.deepEqual(marketSignal(-8, 900), { label: 'Buy region / sell hub', cls: 'good' })
})

test('marketSignal is flat when fees eat the profit', () => {
  assert.deepEqual(marketSignal(30, 0), { label: 'Below fees', cls: 'flat' })
  assert.deepEqual(marketSignal(-30, -120), { label: 'Below fees', cls: 'flat' })
  assert.deepEqual(marketSignal(0, 1), { label: 'Below fees', cls: 'flat' })
})

test('pctChange computes the growth from a positive base', () => {
  assert.ok(Math.abs(pctChange(100, 120) - 20) < 1e-9)
  assert.equal(pctChange(100, 0), -100)
  assert.ok(Math.abs(pctChange(50, 52.5) - 5) < 1e-9)
  assert.equal(pctChange(0, 100), null)
  assert.equal(pctChange(undefined, 100), null)
})

test('formatScore rounds to one decimal', () => {
  assert.equal(formatScore(75), '75.0')
  assert.equal(formatScore(75.04), '75.0')
  assert.equal(formatScore(72.37), '72.4')
})