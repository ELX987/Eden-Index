import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const srcDir = fileURLToPath(new URL('./', import.meta.url))

function jsxFiles(dir) {
  const out = []
  for (const name of readdirSync(dir)) {
    const full = join(dir, name)
    if (statSync(full).isDirectory()) out.push(...jsxFiles(full))
    else if (full.endsWith('.jsx')) out.push(full)
  }
  return out
}

test('no anchor/link wraps a button (nested interactive elements)', () => {
  for (const file of jsxFiles(srcDir)) {
    const text = readFileSync(file, 'utf8')
    assert.equal(/<(?:Link|a)\b[^>]*>\s*<button\b/.test(text), false, `nested button in ${file}`)
  }
})

test('sortable table headers use buttons and prices use buttons', () => {
  const ui = readFileSync(join(srcDir, 'components', 'ui.jsx'), 'utf8')
  assert.match(ui, /<button type="button" className="th-sort"/)
  assert.match(ui, /<button type="button" className="price price-btn"/)
  assert.doesNotMatch(ui, /<th[^>]*onClick=/)
})

test('focus outlines are not suppressed for inputs/selects and off-canvas sidebar is inert', () => {
  const css = readFileSync(join(srcDir, 'index.css'), 'utf8')
  assert.doesNotMatch(css, /select:focus-visible,\s*input:focus-visible\s*\{\s*outline:\s*none/)
  const layout = readFileSync(join(srcDir, 'components', 'Layout.jsx'), 'utf8')
  assert.match(layout, /inert=\{compact && !open\}/)
})
