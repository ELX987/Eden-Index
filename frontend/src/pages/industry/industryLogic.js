// Pure helpers for industry pages and their unit tests. No React, no API.

export const DEFAULT_FREIGHT_ISK_PER_M3 = 1000
export const DEFAULT_CARGO_M3 = 60000
export const DEFAULT_REGION_ID = 10000002

export const INDUSTRY_MODES = ['direct', 'full_chain', 'optimal']
export const PRICE_BASES = ['sell_p5', 'sell_min', 'buy_max', 'average']
export const MARGIN_SORTS = [
  ['margin', 'Margin %'],
  ['roi', 'ROI %'],
  ['profit', 'Profit per job'],
  ['isk_per_hour', 'ISK per hour'],
  ['liquidity', 'Liquidity score'],
  ['confidence', 'Confidence'],
]

// ---------------------------------------------------------------------------
// Small encoding / parsing helpers

export function base64Encode(text) {
  const str = String(text ?? '')
  if (typeof btoa === 'function') {
    if (typeof TextEncoder === 'function') {
      const bytes = new TextEncoder().encode(str)
      let bin = ''
      for (const b of bytes) bin += String.fromCharCode(b)
      return btoa(bin)
    }
    return btoa(unescape(encodeURIComponent(str)))
  }
  return Buffer.from(str, 'utf8').toString('base64')
}

export function base64Decode(text) {
  const raw = String(text ?? '').trim().replace(/-/g, '+').replace(/_/g, '/')
  if (!raw) return null
  const padded = raw + '='.repeat((4 - (raw.length % 4)) % 4)
  try {
    if (typeof atob === 'function') {
      const bin = atob(padded)
      if (typeof TextDecoder === 'function') {
        const bytes = Uint8Array.from(bin, (c) => c.charCodeAt(0))
        return new TextDecoder().decode(bytes)
      }
      return decodeURIComponent(escape(bin))
    }
    return Buffer.from(padded, 'base64').toString('utf8')
  } catch {
    return null
  }
}

export function decodeBase64Json(text) {
  const decoded = base64Decode(text)
  if (!decoded) return null
  try {
    const parsed = JSON.parse(decoded)
    return parsed && typeof parsed === 'object' ? parsed : null
  } catch {
    return null
  }
}

export function encodeProfileCode(edit) {
  return base64Encode(JSON.stringify(edit ?? {}))
}

function numOrNull(value) {
  if (value === null || value === undefined) return null
  if (typeof value === 'string' && value.trim() === '') return null
  const n = Number(value)
  return Number.isFinite(n) ? n : null
}

function clampNum(n, min, max) {
  let v = n
  if (min !== null && min !== undefined && v < min) v = min
  if (max !== null && max !== undefined && v > max) v = max
  return v
}

function posInt(value) {
  const n = numOrNull(value)
  if (n === null || n < 1) return null
  return Math.floor(n)
}

function nonNegInt(value) {
  const n = numOrNull(value)
  if (n === null || n < 0) return null
  return Math.floor(n)
}

function allowedMode(value) {
  return INDUSTRY_MODES.includes(value) ? value : null
}

export function cleanOverrides(input) {
  if (!input || typeof input !== 'object' || Array.isArray(input)) return null
  const out = {}
  const numFields = {
    me: [0, 10],
    te: [0, 20],
    runs: [1, 1000000],
    industry_level: [0, 5],
    advanced_industry_level: [0, 5],
    reactions_level: [0, 5],
    required_skill_level: [0, 5],
    rig_mat_bonus: [null, null],
    rig_time_bonus: [null, null],
    implant_time_bonus: [0, 0.5],
    facility_tax_pct: [0, null],
    scc_surcharge_pct: [0, null],
    alpha_tax_pct: [0, null],
    exordium_surcharge_pct: [0, null],
    sales_tax_pct: [0, null],
    broker_fee_pct: [0, null],
    invention_skill_factor: [0.5, 2],
    copy_cost: [0, null],
  }
  for (const [key, [min, max]] of Object.entries(numFields)) {
    if (!(key in input)) continue
    const n = numOrNull(input[key])
    if (n === null) continue
    out[key] = clampNum(n, min, max)
  }
  if ('structure' in input && typeof input.structure === 'string' && input.structure) out.structure = input.structure
  if ('price_basis' in input && PRICE_BASES.includes(input.price_basis)) out.price_basis = input.price_basis
  if ('include_invention' in input) out.include_invention = Boolean(input.include_invention)
  return Object.keys(out).length ? out : null
}

// ---------------------------------------------------------------------------
// Calculator share links / profile import

// parseCalculatorQuery understands both the legacy `?p=<base64 overrides>` link
// and the newer readable parameters (+ optional `p` for the full overrides).
export function parseCalculatorQuery(search) {
  const sp = new URLSearchParams(String(search ?? '').replace(/^\?/, ''))
  const out = {
    typeId: null,
    overrides: null,
    mode: null,
    regionId: null,
    profileId: null,
    quantity: null,
    runs: null,
    freight: null,
    cargo: null,
    view: null,
  }
  let embedded = null
  const p = sp.get('p')
  if (p) {
    const raw = p.trim()
    let parsed = null
    if (raw.startsWith('{')) {
      try { parsed = JSON.parse(raw) } catch { parsed = null }
    }
    if (!parsed) parsed = decodeBase64Json(raw)
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      if (parsed.overrides && typeof parsed.overrides === 'object') {
        out.overrides = cleanOverrides(parsed.overrides)
        embedded = parsed
      } else if (parsed.edit && typeof parsed.edit === 'object') {
        out.overrides = cleanOverrides(parsed.edit)
        embedded = parsed
      } else {
        out.overrides = cleanOverrides(parsed)
      }
    }
  }
  const pick = (...keys) => {
    for (const k of keys) {
      const v = sp.get(k)
      if (v !== null && v !== '') return v
    }
    return null
  }
  const embeddedValue = (...keys) => {
    if (!embedded) return null
    for (const k of keys) {
      if (embedded[k] !== undefined && embedded[k] !== null && embedded[k] !== '') return embedded[k]
    }
    return null
  }
  out.typeId = posInt(pick('type_id', 'type')) ?? posInt(embeddedValue('type_id', 'typeId', 'type'))
  out.mode = allowedMode(pick('mode')) ?? allowedMode(embeddedValue('mode'))
  out.regionId = posInt(pick('region', 'region_id')) ?? posInt(embeddedValue('region_id', 'regionId'))
  out.profileId = pick('profile', 'profile_id') ?? embeddedValue('profile', 'profileId') ?? null
  out.quantity = posInt(pick('qty', 'quantity')) ?? posInt(embeddedValue('quantity', 'qty'))
  out.runs = nonNegInt(pick('runs')) ?? nonNegInt(embeddedValue('runs'))
  out.freight = numOrNull(pick('freight', 'freight_isk_per_m3')) ?? numOrNull(embeddedValue('freight', 'freight_isk_per_m3'))
  out.cargo = numOrNull(pick('cargo', 'cargo_m3')) ?? numOrNull(embeddedValue('cargo', 'cargo_m3'))
  const view = pick('view')
  out.view = view === 'tree' || view === 'summary' ? view : null
  return out
}

export function buildCalculatorShareQuery(state = {}) {
  const sp = new URLSearchParams()
  const typeId = posInt(state.typeId ?? state.type_id)
  if (typeId) sp.set('type_id', String(typeId))
  if (allowedMode(state.mode)) sp.set('mode', state.mode)
  const regionId = posInt(state.regionId ?? state.region_id)
  if (regionId) sp.set('region', String(regionId))
  if (state.profileId) sp.set('profile', String(state.profileId))
  const qty = posInt(state.quantity)
  if (qty) sp.set('qty', String(qty))
  const runs = nonNegInt(state.runs)
  if (runs) sp.set('runs', String(runs))
  const freight = numOrNull(state.freight)
  if (freight !== null) sp.set('freight', String(freight))
  const cargo = numOrNull(state.cargo)
  if (cargo !== null) sp.set('cargo', String(cargo))
  if (state.overrides && typeof state.overrides === 'object') {
    sp.set('p', base64Encode(JSON.stringify(state.overrides)))
  }
  if (state.view === 'tree') sp.set('view', 'tree')
  return sp.toString()
}

// parseProfileImport accepts a share URL, a base64 profile code, a saved
// profile JSON wrapper ({name, overrides}) or a raw overrides object.
export function parseProfileImport(text) {
  let raw = String(text ?? '').trim()
  if (!raw) return null
  if (/^https?:\/\//i.test(raw) || raw.includes('?')) {
    const candidate = /^https?:\/\//i.test(raw) ? raw : `https://local.invalid/?${raw.replace(/^\?/, '')}`
    try {
      const u = new URL(candidate)
      const state = parseCalculatorQuery(u.search)
      if (state.overrides || state.profileId || state.mode || state.regionId || state.quantity !== null || state.runs !== null) {
        return { name: null, overrides: state.overrides, state }
      }
    } catch { /* fall through */ }
  }
  let obj = null
  if (raw.startsWith('{') || raw.startsWith('[')) {
    try { obj = JSON.parse(raw) } catch { obj = null }
  }
  if (obj === null) obj = decodeBase64Json(raw)
  if (obj === null && raw.includes('p=')) {
    const state = parseCalculatorQuery(raw.startsWith('p=') ? raw : raw.slice(raw.indexOf('p=')))
    if (state.overrides) return { name: null, overrides: state.overrides, state }
  }
  if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return null
  if (obj.overrides && typeof obj.overrides === 'object') {
    const overrides = cleanOverrides(obj.overrides)
    if (!overrides) return null
    return { name: typeof obj.name === 'string' ? obj.name : null, overrides, state: null }
  }
  if (obj.edit && typeof obj.edit === 'object') {
    const overrides = cleanOverrides(obj.edit)
    if (!overrides) return null
    return { name: typeof obj.name === 'string' ? obj.name : null, overrides, state: null }
  }
  const overrides = cleanOverrides(obj)
  if (!overrides) return null
  return { name: typeof obj.name === 'string' ? obj.name : null, overrides, state: null }
}

// ---------------------------------------------------------------------------
// Chain explorer (production cost tree)

export function costTreeKey(parentKey, index) {
  return parentKey ? `${parentKey}.${index}` : String(index)
}

export function matchesCostNode(node, query) {
  const q = String(query ?? '').trim().toLowerCase()
  if (!q) return true
  const hay = [
    node?.type_name,
    node?.decision,
    node?.activity,
    node?.price_source,
    node?.alternative_decision,
  ].filter(Boolean).join(' ').toLowerCase()
  return q.split(/\s+/).every((term) => hay.includes(term))
}

function isExpandedKey(key, expanded) {
  if (!expanded) return false
  if (typeof expanded.has === 'function') return expanded.has(key)
  if (Array.isArray(expanded)) return expanded.includes(key)
  return Boolean(expanded[key])
}

// flattenCostTree returns visible rows for the collapsible tree explorer.
// Rows are { key, node, depth, hasChildren, expanded, match }.
function nodeHasVisibleChildren(node, buildOnly) {
  const children = node?.children ?? []
  if (!children.length) return false
  if (!buildOnly) return true
  if (node.decision !== 'build') return false
  return children.some((ch) => ch?.decision === 'build')
}

export function flattenCostTree(tree, { expanded = null, query = '', buildOnly = false } = {}) {
  if (!tree) return []
  const q = String(query ?? '').trim().toLowerCase()
  if (q) {
    const visitQuery = (node, depth, key) => {
      if (!node) return { matched: false, rows: [] }
      if (buildOnly && depth > 0 && node.decision !== 'build') return { matched: false, rows: [] }
      const hasChildren = nodeHasVisibleChildren(node, buildOnly)
      const selfMatch = matchesCostNode(node, q)
      let childRows = []
      let childMatched = false
      if (hasChildren) {
        node.children.forEach((ch, i) => {
          const res = visitQuery(ch, depth + 1, costTreeKey(key, i))
          if (res.matched) {
            childMatched = true
            childRows = childRows.concat(res.rows)
          }
        })
      }
      if (!selfMatch && !childMatched) return { matched: false, rows: [] }
      return {
        matched: true,
        rows: [{ key, node, depth, hasChildren, expanded: true, match: selfMatch }].concat(childRows),
      }
    }
    return visitQuery(tree, 0, costTreeKey('', 0)).rows
  }
  const rows = []
  const visit = (node, depth, key) => {
    if (!node) return
    if (buildOnly && depth > 0 && node.decision !== 'build') return
    const hasChildren = nodeHasVisibleChildren(node, buildOnly)
    const open = isExpandedKey(key, expanded)
    rows.push({ key, node, depth, hasChildren, expanded: open, match: false })
    if (!hasChildren || !open) return
    node.children.forEach((ch, i) => visit(ch, depth + 1, costTreeKey(key, i)))
  }
  visit(tree, 0, costTreeKey('', 0))
  return rows
}

export function collectExpandableKeys(tree, { buildOnly = false } = {}) {
  const keys = []
  if (!tree) return keys
  const walk = (node, depth, key) => {
    if (!node) return
    if (buildOnly && depth > 0 && node.decision !== 'build') return
    if (!nodeHasVisibleChildren(node, buildOnly)) return
    keys.push(key)
    node.children.forEach((ch, i) => walk(ch, depth + 1, costTreeKey(key, i)))
  }
  walk(tree, 0, costTreeKey('', 0))
  return keys
}

export function countCostTreeNodes(tree) {
  if (!tree) return 0
  let n = 1
  for (const ch of tree.children ?? []) n += countCostTreeNodes(ch)
  return n
}

export function costTreeSummary(tree) {
  const out = { nodes: 0, buildNodes: 0, buyNodes: 0, unpriced: 0, buildSavings: 0 }
  const walk = (node) => {
    if (!node) return
    out.nodes += 1
    if (node.decision === 'build') out.buildNodes += 1
    else if (node.decision === 'buy') out.buyNodes += 1
    if (node.priced === false) out.unpriced += 1
    const sav = Number(node.savings)
    if (Number.isFinite(sav) && sav > 0) out.buildSavings += sav
    for (const ch of node.children ?? []) walk(ch)
  }
  walk(tree)
  return out
}

// ---------------------------------------------------------------------------
// Sourcing panel params

export function buildSourcingParams(state = {}) {
  const params = {
    type_id: state.typeId,
    region: state.regionId,
    profile: state.profileId,
    mode: state.mode,
    quantity: state.quantity,
    me: state.me,
    te: state.te,
    price_basis: state.priceBasis,
    freight: state.freight,
    cargo: state.cargo,
    limit: state.limit,
  }
  if (state.runs != null && state.runs > 0) params.runs = state.runs
  for (const k of Object.keys(params)) {
    if (params[k] === undefined || params[k] === null || params[k] === '') delete params[k]
  }
  return params
}

// ---------------------------------------------------------------------------
// Industry opportunities URL params

export function parseMarginQuery(search, defaults = {}) {
  const sp = new URLSearchParams(String(search ?? '').replace(/^\?/, ''))
  const fallback = {
    regionId: DEFAULT_REGION_ID,
    profileId: 'npc-max',
    sort: 'margin',
    category: 'all',
    limit: 100,
    ...defaults,
  }
  const sort = sp.get('sort')
  const category = sp.get('category')
  const regionId = posInt(sp.get('region')) ?? fallback.regionId
  const limitRaw = numOrNull(sp.get('limit'))
  const limit = limitRaw === null ? fallback.limit : Math.max(10, Math.min(500, Math.round(limitRaw)))
  return {
    regionId,
    profileId: sp.get('profile') || fallback.profileId,
    sort: MARGIN_SORTS.some(([v]) => v === sort) ? sort : fallback.sort,
    category: category && category !== 'all' ? category : 'all',
    limit,
  }
}

export function buildMarginQuery(state = {}) {
  const sp = new URLSearchParams()
  if (state.regionId) sp.set('region', String(state.regionId))
  if (state.profileId) sp.set('profile', String(state.profileId))
  if (state.sort && state.sort !== 'margin') sp.set('sort', state.sort)
  if (state.category && state.category !== 'all') sp.set('category', state.category)
  if (state.limit && Number(state.limit) !== 100) sp.set('limit', String(state.limit))
  return sp
}

// ---------------------------------------------------------------------------
// Plans helpers

export function parsePlanQuery(search) {
  const sp = new URLSearchParams(String(search ?? '').replace(/^\?/, ''))
  const pick = (...keys) => {
    for (const k of keys) {
      const v = sp.get(k)
      if (v !== null && v !== '') return v
    }
    return null
  }
  return {
    typeId: posInt(pick('type', 'type_id')),
    quantity: posInt(pick('qty', 'quantity')),
    profileId: pick('profile', 'profile_id'),
    mode: allowedMode(pick('mode')),
    regionId: posInt(pick('region', 'region_id')),
    deadlineDays: nonNegInt(pick('deadline', 'deadline_days')),
    budget: numOrNull(pick('budget', 'budget_isk')),
    me: numOrNull(pick('me')),
    te: numOrNull(pick('te')),
    runs: posInt(pick('runs')),
    cargo: numOrNull(pick('cargo', 'cargo_m3')),
    freight: numOrNull(pick('freight', 'freight_isk_per_m3')),
  }
}

export function buildPlanQuery(state = {}) {
  const sp = new URLSearchParams()
  const typeId = posInt(state.typeId ?? state.type_id)
  if (typeId) sp.set('type', String(typeId))
  const qty = posInt(state.quantity ?? state.qty)
  if (qty) sp.set('qty', String(qty))
  if (state.profileId) sp.set('profile', String(state.profileId))
  if (allowedMode(state.mode)) sp.set('mode', state.mode)
  const regionId = posInt(state.regionId ?? state.region_id)
  if (regionId) sp.set('region', String(regionId))
  const deadline = nonNegInt(state.deadlineDays ?? state.deadline_days)
  if (deadline) sp.set('deadline', String(deadline))
  const budget = numOrNull(state.budget ?? state.budget_isk)
  if (budget) sp.set('budget', String(budget))
  const me = numOrNull(state.me)
  if (me !== null) sp.set('me', String(me))
  const te = numOrNull(state.te)
  if (te !== null) sp.set('te', String(te))
  const runs = posInt(state.runs)
  if (runs) sp.set('runs', String(runs))
  const cargo = numOrNull(state.cargo ?? state.cargo_m3)
  if (cargo !== null) sp.set('cargo', String(cargo))
  const freight = numOrNull(state.freight ?? state.freight_isk_per_m3)
  if (freight !== null) sp.set('freight', String(freight))
  return sp
}

function csvCell(v) {
  const s = v === null || v === undefined ? '' : String(v)
  return /[",\r\n]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s
}

export const PLAN_CSV_HEADER = [
  'type_id', 'type_name', 'quantity', 'packaged_volume', 'volume_m3',
  'unit_price', 'total_cost', 'priced', 'thin', 'price_source',
]

export function planShoppingCsv(shoppingList) {
  const lines = [PLAN_CSV_HEADER.join(',')]
  for (const r of shoppingList ?? []) {
    lines.push([
      r.type_id, r.type_name, r.quantity, r.packaged_volume, r.volume_m3,
      r.unit_price, r.total_cost, r.priced === undefined ? '' : r.priced,
      r.thin === undefined ? '' : !!r.thin, r.fallback ?? r.price_source ?? '',
    ].map(csvCell).join(','))
  }
  return lines.join('\n') + '\n'
}

// parsePlanImport accepts a saved plan wrapper, an exported plan file, or a
// bare plan request. Returns { name, request, result } or null.
export function parsePlanImport(text) {
  const raw = String(text ?? '').trim()
  if (!raw) return null
  let obj = null
  try { obj = JSON.parse(raw) } catch { return null }
  if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return null
  const name = typeof obj.name === 'string' && obj.name.trim() ? obj.name.trim() : null
  if (obj.request && typeof obj.request === 'object' && obj.result && typeof obj.result === 'object') {
    return {
      name: name ?? `${obj.result.type_name ?? 'Plan'} × ${obj.request.quantity ?? obj.result.output_quantity ?? ''}`.trim(),
      request: obj.request,
      result: obj.result,
    }
  }
  if (obj.result && typeof obj.result === 'object') {
    const request = obj.request && typeof obj.request === 'object' ? obj.request : planRequestFromResult(obj.result)
    return {
      name: name ?? `${obj.result.type_name ?? 'Plan'} × ${request?.quantity ?? obj.result.output_quantity ?? ''}`.trim(),
      request,
      result: obj.result,
    }
  }
  if (Array.isArray(obj.shopping_list) && obj.type_id) {
    const request = planRequestFromResult(obj)
    return {
      name: name ?? `${obj.type_name ?? 'Plan'} × ${request?.quantity ?? obj.output_quantity ?? ''}`.trim(),
      request,
      result: obj,
    }
  }
  if (obj.type_id && !Array.isArray(obj.shopping_list)) {
    return { name, request: obj, result: null }
  }
  return null
}

function planRequestFromResult(result) {
  if (!result || typeof result !== 'object') return null
  const req = result._request && typeof result._request === 'object' ? result._request : {}
  const summary = result.summary && typeof result.summary === 'object' ? result.summary : {}
  return {
    type_id: result.type_id,
    quantity: req.quantity ?? result.output_quantity ?? 1,
    mode: req.mode ?? summary.mode ?? 'direct',
    profile: req.profile ?? result.profile?.id ?? summary.profile?.id ?? 'npc-max',
    region_id: req.region_id ?? summary.region_id ?? DEFAULT_REGION_ID,
    deadline_days: req.deadline_days ?? 0,
    budget_isk: req.budget_isk ?? 0,
  }
}

export function formatM3(v) {
  if (v === null || v === undefined || Number.isNaN(Number(v))) return '—'
  const n = Number(v)
  if (Math.abs(n) >= 1e6) return `${(n / 1e6).toFixed(2)}M m³`
  if (Math.abs(n) >= 1e3) return `${(n / 1e3).toFixed(2)}K m³`
  return `${n.toLocaleString(undefined, { maximumFractionDigits: 2 })} m³`
}

// haircutPct / liquidityDiscountPct turn model factors into display percentages.
// A haircut of 0.15 means 15%; a liquidity multiplier of 0.8 means a 20% discount.
const round6 = (v) => Math.round(v * 1e6) / 1e6

export function haircutPct(v) {
  if (v === null || v === undefined || !Number.isFinite(Number(v))) return null
  const n = Number(v)
  return round6(n >= 0 && n <= 1 ? n * 100 : n)
}

export function liquidityDiscountPct(v) {
  if (v === null || v === undefined || !Number.isFinite(Number(v))) return null
  const n = Number(v)
  return round6(n >= 0 && n <= 1 ? (1 - n) * 100 : n)
}
