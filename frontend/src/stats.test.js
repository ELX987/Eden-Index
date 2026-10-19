import { test } from 'node:test'
import assert from 'node:assert/strict'
import { movingAverage, parseCompact, weekdayProfile } from './stats.js'
import { divergeColor, isk, monthLabel, num, pct } from './format.js'

test('movingAverage is a trailing mean that skips gaps', () => {
  const rows = [1, 2, 3, null, 4, 5].map((v, i) => ({ i, a: v }))
  const out = movingAverage(rows, ['a'], 3)
  assert.deepEqual(out.map((r) => r.a_ma), [null, null, 2, 2, 3, 4])
  assert.equal(rows[0].a_ma, undefined, 'input rows are not mutated')
})

test('weekdayProfile finds a weekend dip and ignores trend', () => {
  const rows = []
  const start = Date.UTC(2026, 0, 5) // a Monday
  for (let d = 0; d < 7 * 8; d++) {
    const day = new Date(start + d * 86400000).toISOString().slice(0, 10)
    const dow = d % 7
    const trend = 100 * (1 + d / 100) // steady inflation
    rows.push({ day, average: trend * (dow >= 5 ? 0.9 : 1.0), volume: dow >= 5 ? 200 : 100 })
  }
  const p = weekdayProfile(rows)
  assert.equal(p.length, 7)
  assert.ok(p[5].price_pct < -5 && p[6].price_pct < -5, 'weekend cheaper')
  assert.ok(Math.abs(p[2].price_pct) < 4, 'midweek near the weekly mean')
  assert.ok(p[5].volume_pct > 30, 'weekend busier')
  assert.equal(weekdayProfile(rows.slice(0, 14)), null, 'too few weeks')
})

test('parseCompact understands k/m/b suffixes', () => {
  assert.equal(parseCompact('1.5b'), 1.5e9)
  assert.equal(parseCompact('700M'), 7e8)
  assert.equal(parseCompact('12k'), 12000)
  assert.equal(parseCompact('1,000,000'), 1e6)
  assert.ok(Number.isNaN(parseCompact('abc')))
  assert.ok(Number.isNaN(parseCompact('')))
})

test('format helpers', () => {
  assert.equal(isk(1234567), '1.23M')
  assert.equal(isk(4.5), '4.50')
  assert.equal(isk(null), '—')
  assert.equal(isk(-2.5e9), '-2.50B')
  assert.equal(num(15300), '15.3K')
  assert.equal(num(0.03), '0.03')
  assert.equal(num(1234.4), '1,234')
  assert.equal(pct(3.14159), '+3.1%')
  assert.equal(pct(-2, 0), '-2%')
  assert.equal(pct(undefined), '—')
  assert.match(monthLabel('2026-03'), /2026/)
  assert.equal(divergeColor(null), 'var(--surface-3)')
  assert.equal(divergeColor(0), 'rgb(56,56,53)')
})
