import { test } from 'node:test'
import assert from 'node:assert/strict'
import { BUBBLES, defaultConfig, exportConfig, importConfig, moveBubble, sanitizeConfig } from './dashboardConfig.js'
import { ceilCent, iskCents } from './format.js'

test('sanitizeConfig repairs stored layouts', () => {
  const c = sanitizeConfig({
    activeTab: 'missing',
    tabs: [{ id: 'a', name: '  Trading ', bubbles: [{ id: 'movers', size: 2, hidden: true }, { id: 'movers' }, { id: 'nope' }, { id: 'hub-board', size: 3 }], state: { movers: { region: 1 }, nope: {} } }],
  })
  assert.equal(c.activeTab, 'a')
  const t = c.tabs[0]
  assert.equal(t.name, 'Trading')
  assert.deepEqual(t.bubbles.slice(0, 2), [
    { id: 'movers', size: 2, hidden: true, collapsed: false },
    { id: 'hub-board', size: 4, hidden: false, collapsed: false },
  ])
  assert.equal(t.bubbles.length, BUBBLES.length, 'bubbles missing from the layout are appended')
  assert.deepEqual(t.state, { movers: { region: 1 } })
  assert.deepEqual(sanitizeConfig(null).tabs.length, 1)
})

test('config export round-trips and imports are validated', () => {
  const c = defaultConfig()
  assert.deepEqual(importConfig(exportConfig(c)), c)
  assert.throws(() => importConfig('{'), /valid JSON/)
  assert.throws(() => importConfig('{"tabs":[]}'), /dashboard config/)
  assert.throws(() => importConfig('{"kind":"dashboard","version":99,"tabs":[]}'), /newer/)
})

test('moveBubble reorders by target or step', () => {
  const b = [{ id: 'a' }, { id: 'b' }, { id: 'c' }]
  assert.deepEqual(moveBubble(b, 'c', { target: 'a' }).map((x) => x.id), ['c', 'a', 'b'])
  assert.deepEqual(moveBubble(b, 'a', { delta: 1 }).map((x) => x.id), ['b', 'a', 'c'])
  assert.equal(moveBubble(b, 'a', { delta: -1 }), b)
})

test('ICW prices round up to the next cent', () => {
  assert.equal(ceilCent(1.1), 1.1)
  assert.equal(ceilCent(1.001), 1.01)
  assert.equal(ceilCent(12.345), 12.35)
  assert.equal(iskCents(null), '—')
})
