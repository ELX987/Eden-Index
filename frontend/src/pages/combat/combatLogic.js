// Pure helpers for the Combat & Battle Intelligence pages.
// No React, no DOM: safe to import from node:test.

export const SHIP_CLASS_FILTERS = [
  'any',
  'frigate',
  'cruiser',
  'battleship',
  'capital',
  'supercapital',
  'structure',
  'freighter',
]

const SHIP_CLASS_LABELS = {
  any: 'Any ship class',
  frigate: 'Frigate',
  destroyer: 'Destroyer',
  cruiser: 'Cruiser',
  battlecruiser: 'Battlecruiser',
  battleship: 'Battleship',
  capital: 'Capital',
  supercapital: 'Supercapital',
  super_capital: 'Supercapital',
  titan: 'Titan',
  structure: 'Structure',
  freighter: 'Freighter',
  industrial: 'Industrial',
  mining: 'Mining',
  hauler: 'Hauler',
  other: 'Other',
}

// shipClassLabel normalises backend ship class slugs for display.
export function shipClassLabel(cls) {
  if (cls === null || cls === undefined) return '—'
  const key = String(cls).trim().toLowerCase()
  if (!key) return '—'
  if (SHIP_CLASS_LABELS[key]) return SHIP_CLASS_LABELS[key]
  return key
    .split(/[_\s-]+/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(' ')
}

export const IMPACT_TIERS = [
  { tier: 'minor', label: 'Minor', min: 0, color: '#7fb3d5' },
  { tier: 'notable', label: 'Notable', min: 25, color: '#6fbf8f' },
  { tier: 'major', label: 'Major', min: 45, color: '#e0b34a' },
  { tier: 'massive', label: 'Massive', min: 65, color: '#e88a3c' },
  { tier: 'historic', label: 'Historic', min: 85, color: '#e05a5a' },
]

// impactTier maps a 0-100 impact score to a labelled tier and colour.
export function impactTier(score) {
  if (score === null || score === undefined || score === '' || Number.isNaN(Number(score))) {
    return { tier: 'unknown', label: 'Unknown', min: 0, color: '#6f7e8c', score: null }
  }
  const v = Number(score)
  if (!Number.isFinite(v)) return { tier: 'unknown', label: 'Unknown', min: 0, color: '#6f7e8c', score: null }
  const clamped = Math.max(0, Math.min(100, v))
  let out = IMPACT_TIERS[0]
  for (const t of IMPACT_TIERS) if (clamped >= t.min) out = t
  return { ...out, score: clamped }
}

export const BATTLE_SORTS = ['recent', 'destroyed', 'impact', 'confidence', 'kills']

export const DEFAULT_BATTLE_FILTERS = {
  q: '',
  region: '',
  system: '',
  from: '',
  to: '',
  source: '',
  ship_class: '',
  type_id: '',
  min_value: '',
  max_value: '',
  min_impact: '',
  max_impact: '',
  min_confidence: '',
  includeSkirmishes: true,
  sort: 'recent',
  limit: 25,
  offset: 0,
}

function clean(value) {
  return value === null || value === undefined ? '' : String(value).trim()
}

function maybeNumberString(value) {
  const s = clean(value)
  if (!s) return ''
  const n = Number(s)
  return Number.isFinite(n) ? String(n) : ''
}

function maybeId(value) {
  const s = clean(value)
  if (!s) return ''
  return /^\d+$/.test(s) ? Number(s) : s
}

// buildBattleParams turns the Battles page filter state into GET /battles query
// parameters. Empty values are omitted. includeSkirmishes=true means "no
// restriction"; unchecked sends skirmish=false so the server excludes them.
export function buildBattleParams(filters = {}) {
  const f = filters ?? {}
  const params = {}
  const q = clean(f.q)
  if (q) params.q = q
  for (const key of ['region', 'system', 'type_id']) {
    const v = maybeId(f[key])
    if (v !== '') params[key] = v
  }
  for (const key of ['from', 'to', 'source', 'ship_class']) {
    const v = clean(f[key])
    if (v && !(key === 'ship_class' && v.toLowerCase() === 'any')) params[key] = v
  }
  for (const key of ['min_value', 'max_value', 'min_impact', 'max_impact', 'min_confidence']) {
    const v = clean(f[key])
    if (v !== '') {
      const n = Number(v)
      if (Number.isFinite(n)) params[key] = n
    }
  }
  if (f.skirmish !== undefined && f.skirmish !== null && f.skirmish !== '') {
    params.skirmish = f.skirmish === false || f.skirmish === 'false' ? 'false' : 'true'
  } else if (f.includeSkirmishes === false) {
    params.skirmish = 'false'
  }
  const sort = clean(f.sort)
  if (BATTLE_SORTS.includes(sort)) params.sort = sort
  const limit = Number(f.limit)
  if (Number.isFinite(limit) && limit > 0) params.limit = Math.min(200, Math.max(1, Math.round(limit)))
  const offset = Number(f.offset)
  if (Number.isFinite(offset) && offset > 0) params.offset = Math.round(offset)
  return params
}

function paramGet(search, key) {
  if (!search) return ''
  if (typeof search.get === 'function') return search.get(key) ?? ''
  const v = search[key]
  if (Array.isArray(v)) return v[0] ?? ''
  return v ?? ''
}

// parseBattleFilters reads filter state from a URLSearchParams (or a plain
// object/string) so /combat/battles links like ?region=10000002 work.
export function parseBattleFilters(search) {
  let sp = search
  if (typeof search === 'string') {
    const q = search.startsWith('?') ? search.slice(1) : search
    sp = new URLSearchParams(q)
  }
  const get = (key) => clean(paramGet(sp, key))
  const limitRaw = Number(get('limit'))
  const limit = Number.isFinite(limitRaw) && limitRaw > 0 ? Math.min(200, Math.max(1, Math.round(limitRaw))) : DEFAULT_BATTLE_FILTERS.limit
  const offsetRaw = Number(get('offset'))
  const offset = Number.isFinite(offsetRaw) && offsetRaw > 0 ? Math.round(offsetRaw) : 0
  const sortRaw = get('sort')
  const sort = BATTLE_SORTS.includes(sortRaw) ? sortRaw : DEFAULT_BATTLE_FILTERS.sort
  const skirmishRaw = get('skirmish').toLowerCase()
  const includeSkirmishes = !['false', '0', 'no', 'exclude'].includes(skirmishRaw)
  return {
    ...DEFAULT_BATTLE_FILTERS,
    q: get('q'),
    region: get('region'),
    system: get('system'),
    from: get('from'),
    to: get('to'),
    source: get('source'),
    ship_class: get('ship_class'),
    type_id: get('type_id'),
    min_value: maybeNumberString(get('min_value')),
    max_value: maybeNumberString(get('max_value')),
    min_impact: maybeNumberString(get('min_impact')),
    max_impact: maybeNumberString(get('max_impact')),
    min_confidence: maybeNumberString(get('min_confidence')),
    includeSkirmishes,
    sort,
    limit,
    offset,
  }
}

// battleFiltersToSearchParams serialises non-default filters for URL sync.
export function battleFiltersToSearchParams(filters = {}) {
  const f = { ...DEFAULT_BATTLE_FILTERS, ...(filters ?? {}) }
  const sp = new URLSearchParams()
  const set = (key, value) => {
    const v = clean(value)
    if (v) sp.set(key, v)
  }
  set('q', f.q)
  set('region', f.region)
  set('system', f.system)
  set('from', f.from)
  set('to', f.to)
  set('source', f.source)
  if (clean(f.ship_class).toLowerCase() !== 'any') set('ship_class', f.ship_class)
  set('type_id', f.type_id)
  for (const key of ['min_value', 'max_value', 'min_impact', 'max_impact', 'min_confidence']) {
    set(key, maybeNumberString(f[key]))
  }
  if (f.includeSkirmishes === false) sp.set('skirmish', 'false')
  if (BATTLE_SORTS.includes(f.sort) && f.sort !== DEFAULT_BATTLE_FILTERS.sort) sp.set('sort', f.sort)
  const limit = Number(f.limit)
  if (Number.isFinite(limit) && limit > 0 && Math.round(limit) !== DEFAULT_BATTLE_FILTERS.limit) sp.set('limit', String(Math.min(200, Math.max(1, Math.round(limit)))))
  const offset = Number(f.offset)
  if (Number.isFinite(offset) && offset > 0) sp.set('offset', String(Math.round(offset)))
  return sp
}

// fillTimelineGaps inserts zero-value buckets between sparse timeline points.
// bucket may be 'hour' (default inference: smallest gap, fallback hour) or
// 'day' / 'minute'.
export function fillTimelineGaps(timeline, options = {}) {
  const rows = Array.isArray(timeline) ? timeline : []
  const points = rows
    .map((p) => ({ p, t: Date.parse(p?.time) }))
    .filter((x) => Number.isFinite(x.t))
    .sort((a, b) => a.t - b.t)
  if (!points.length) return []

  const bucket = options.bucket
  let step = bucket === 'day' ? 86400000 : bucket === 'hour' ? 3600000 : bucket === 'minute' ? 60000 : 0
  if (!step) {
    const diffs = []
    for (let i = 1; i < points.length; i++) {
      const d = points[i].t - points[i - 1].t
      if (d > 0) diffs.push(d)
    }
    const minDiff = diffs.length ? Math.min(...diffs) : 0
    const span = points[points.length - 1].t - points[0].t
    if (minDiff > 0 && minDiff < 3600000) step = minDiff
    else if (span > 14 * 86400000) step = 86400000
    else step = 3600000
  }

  const buckets = new Map()
  for (const { p, t } of points) {
    const b = Math.floor(t / step) * step
    const cur = buckets.get(b)
    if (!cur) {
      buckets.set(b, {
        ...p,
        time: new Date(b).toISOString(),
        kills: Number(p?.kills) || 0,
        destroyed_isk: Number(p?.destroyed_isk) || 0,
        dropped_isk: Number(p?.dropped_isk) || 0,
      })
    } else {
      cur.kills += Number(p?.kills) || 0
      cur.destroyed_isk += Number(p?.destroyed_isk) || 0
      cur.dropped_isk += Number(p?.dropped_isk) || 0
    }
  }

  const fromRaw = options.from ? Date.parse(options.from) : NaN
  const toRaw = options.to ? Date.parse(options.to) : NaN
  const start = Math.floor((Number.isFinite(fromRaw) ? fromRaw : points[0].t) / step) * step
  const end = Math.max(
    Math.floor((Number.isFinite(toRaw) ? toRaw : points[points.length - 1].t) / step) * step,
    buckets.size ? Math.max(...buckets.keys()) : start,
  )
  if (!(end >= start)) return [...buckets.values()].sort((a, b) => a.time.localeCompare(b.time))
  const count = Math.floor((end - start) / step) + 1
  if (count > 2000) return points.map((x) => ({ ...x.p, time: new Date(x.t).toISOString() }))

  const out = []
  for (let t = start; t <= end; t += step) {
    const hit = buckets.get(t)
    if (hit) out.push(hit)
    else out.push({ time: new Date(t).toISOString(), kills: 0, destroyed_isk: 0, dropped_isk: 0 })
  }
  return out
}

export const IMPORT_SOURCES = ['auto', 'esi', 'zkill', 'manual', 'related']
export const MAX_IMPORT_FILE_BYTES = 512 * 1024

export function normalizeImportSource(source) {
  const s = clean(source).toLowerCase()
  return IMPORT_SOURCES.includes(s) ? s : 'auto'
}

export function validateImportFileSize(size) {
  const n = Number(size)
  if (!Number.isFinite(n) || n < 0) return 'Unknown file size.'
  if (n > MAX_IMPORT_FILE_BYTES) return `File is too large (${(n / 1024).toFixed(0)} KiB). The maximum is 512 KiB.`
  return null
}

// detectInputKind classifies pasted or uploaded content.
export function detectInputKind(text, fileName = '') {
  const raw = text === null || text === undefined ? '' : String(text)
  const t = raw.trim()
  if (!t) return 'empty'
  if (t.startsWith('{') || t.startsWith('[')) return 'json'
  const lines = t.split(/\r?\n/).map((l) => l.trim()).filter(Boolean)
  if (lines.length) {
    const header = lines[0].toLowerCase()
    if (/^killmail_?id\s*,\s*hash\s*(,|$)/i.test(lines[0])) return 'csv'
    if (
      /^killmail_?id\s*,/i.test(lines[0]) &&
      /(occurred_at|killmail_time)/.test(header) &&
      /system_id/.test(header) &&
      /victim_ship_type_id/.test(header)
    ) {
      return 'csv'
    }
    let csvPairs = 0
    let other = 0
    for (const line of lines) {
      if (/^\d+\s*,\s*[0-9a-fA-F]{16,}\s*$/.test(line)) csvPairs++
      else other++
    }
    if (csvPairs > 0 && other === 0) return 'csv'
  }
  const lower = clean(fileName).toLowerCase()
  if (lower.endsWith('.csv')) return 'csv'
  if (lower.endsWith('.json')) return 'json'
  return 'text'
}

// parseKillmailCsv reads killmail_id,hash rows. Header and malformed rows are
// skipped; duplicate ids are returned once.
export function parseKillmailCsv(text) {
  const killmail_ids = []
  const killmail_hashes = []
  const seen = new Set()
  const lines = String(text ?? '').replace(/^\uFEFF/, '').split(/\r?\n/)
  for (const raw of lines) {
    const line = raw.trim()
    if (!line) continue
    const cells = line.split(',').map((c) => c.trim().replace(/^"|"$/g, ''))
    const idText = cells[0] ?? ''
    const hash = cells[1] ?? ''
    if (!/^\d+$/.test(idText)) continue
    if (!/^[0-9a-fA-F]{16,}$/.test(hash)) continue
    const id = Number(idText)
    if (!Number.isSafeInteger(id) || seen.has(id)) continue
    seen.add(id)
    killmail_ids.push(id)
    killmail_hashes.push(hash.toLowerCase())
  }
  return { killmail_ids, killmail_hashes }
}

// parseKillmailJson accepts a killmail payload, an array of payloads, or an
// object with killmail_payloads / killmails / ids / hashes / references.
export function parseKillmailJson(text) {
  let parsed
  try {
    parsed = JSON.parse(String(text ?? ''))
  } catch {
    return null
  }
  const out = { payloads: [], killmail_ids: [], killmail_hashes: [], references: [] }
  const addId = (v) => {
    const n = Number(v)
    if (Number.isSafeInteger(n) && n > 0 && !out.killmail_ids.includes(n)) out.killmail_ids.push(n)
  }
  const addHash = (v) => {
    const h = clean(v).toLowerCase()
    if (h && !out.killmail_hashes.includes(h)) out.killmail_hashes.push(h)
  }
  const addRef = (v) => {
    const r = clean(v)
    if (r && !out.references.includes(r)) out.references.push(r)
  }
  const addPayload = (p) => {
    if (p && typeof p === 'object' && !Array.isArray(p)) out.payloads.push(p)
  }
  if (Array.isArray(parsed)) {
    for (const item of parsed) addPayload(item)
    return out.payloads.length ? out : null
  }
  if (!parsed || typeof parsed !== 'object') return null
  if (Array.isArray(parsed.killmail_payloads)) parsed.killmail_payloads.forEach(addPayload)
  if (Array.isArray(parsed.killmails)) parsed.killmails.forEach(addPayload)
  if (Array.isArray(parsed.payloads)) parsed.payloads.forEach(addPayload)
  if (Array.isArray(parsed.killmail_ids)) parsed.killmail_ids.forEach(addId)
  if (Array.isArray(parsed.killmail_hashes)) parsed.killmail_hashes.forEach(addHash)
  if (Array.isArray(parsed.references)) parsed.references.forEach(addRef)
  if (out.payloads.length || out.killmail_ids.length || out.killmail_hashes.length || out.references.length) return out
  if (
    parsed.killmail_id !== undefined ||
    parsed.killmail_hash ||
    parsed.victim ||
    parsed.solar_system_id ||
    parsed.victim_ship_type_id
  ) {
    addPayload(parsed)
    return out
  }
  return null
}

// parseReferenceLines extracts zkill/ESI URLs, killmail ids and freeform
// references from the textarea. Long bare numbers (9+ digits) are killmail ids;
// shorter numeric references and URLs stay in references.
export function parseReferenceLines(text) {
  const references = []
  const killmail_ids = []
  const killmail_hashes = []
  const add = (list, value) => {
    if (value !== '' && value !== undefined && value !== null && !list.includes(value)) list.push(value)
  }
  const tokens = String(text ?? '').split(/[\s,;]+/)
  for (const rawToken of tokens) {
    const token = rawToken.trim().replace(/^[<("'[]+|[>)"'\]]+$/g, '')
    if (!token) continue
    const esi = token.match(/\/killmails\/(\d+)\/([0-9a-fA-F]{16,})/i)
    if (esi) {
      add(references, token)
      continue
    }
    const zkillKill = token.match(/zkillboard\.com\/kill\/(\d+)/i)
    if (zkillKill) {
      const id = Number(zkillKill[1])
      if (Number.isSafeInteger(id) && id > 0) add(killmail_ids, id)
      continue
    }
    if (/^\d+$/.test(token)) {
      if (token.length >= 9) {
        const id = Number(token)
        if (Number.isSafeInteger(id) && id > 0) add(killmail_ids, id)
      } else {
        add(references, token)
      }
      continue
    }
    add(references, token)
  }
  return { references, killmail_ids, killmail_hashes }
}

// analyzeImportText classifies one blob of input and extracts its parts.
export function analyzeImportText(text, fileName = '') {
  const raw = String(text ?? '')
  const kind = detectInputKind(raw, fileName)
  const empty = { kind, payloads: [], killmail_ids: [], killmail_hashes: [], references: [], csv: '', error: null }
  if (kind === 'empty') return empty
  if (kind === 'json') {
    const parsed = parseKillmailJson(raw)
    if (!parsed) return { ...empty, error: 'Invalid JSON input. Expected killmail payloads or an object with killmail_payloads.' }
    return { ...empty, ...parsed, error: null }
  }
  if (kind === 'csv') {
    const parsed = parseKillmailCsv(raw)
    return { ...empty, ...parsed, csv: raw.trim(), error: null }
  }
  const parsed = parseReferenceLines(raw)
  return { ...empty, ...parsed, error: null }
}

// buildImportPayload builds the POST /battles/import body from the Import form.
export function buildImportPayload(form = {}) {
  const f = form ?? {}
  const parts = []
  if (f.fileText) parts.push(analyzeImportText(f.fileText, f.fileName ?? ''))
  if (f.text) parts.push(analyzeImportText(f.text, f.textFileName ?? ''))
  const payloads = []
  const ids = []
  const hashes = []
  const references = []
  let csv = ''
  const add = (list, value) => {
    if (value === undefined || value === null || value === '') return
    if (!list.includes(value)) list.push(value)
  }
  for (const part of parts) {
    for (const p of part.payloads ?? []) payloads.push(p)
    const partIds = part.killmail_ids ?? []
    const partHashes = part.killmail_hashes ?? []
    for (const id of partIds) add(ids, id)
    for (const h of partHashes) add(hashes, h)
    for (const r of part.references ?? []) add(references, r)
    if (part.csv && !csv && !partIds.length && !partHashes.length) csv = part.csv
  }
  if (Array.isArray(f.killmail_ids)) f.killmail_ids.forEach((id) => add(ids, Number(id)))
  if (Array.isArray(f.killmail_hashes)) f.killmail_hashes.forEach((h) => add(hashes, clean(h).toLowerCase()))
  if (Array.isArray(f.killmail_payloads)) f.killmail_payloads.forEach((p) => payloads.push(p))
  if (Array.isArray(f.references)) f.references.forEach((r) => add(references, clean(r)))
  if (typeof f.csv === 'string' && f.csv.trim() && !csv) csv = f.csv.trim()

  const out = {
    source: normalizeImportSource(f.source),
    group: !(f.group === false || f.group === 'false'),
    scope: clean(f.scope) || 'system',
  }
  const reference = clean(f.reference) || references[0] || ''
  if (reference) out.reference = reference
  const title = clean(f.title)
  if (title) out.title = title
  const sourceUrl = clean(f.sourceUrl ?? f.source_url)
  if (sourceUrl) out.source_url = sourceUrl
  if (references.length) out.references = references
  if (ids.length) out.killmail_ids = ids
  if (hashes.length) out.killmail_hashes = hashes
  if (payloads.length) out.killmail_payloads = payloads
  if (csv) out.csv = csv
  const startedAt = clean(f.startedAt ?? f.started_at)
  if (startedAt) out.started_at = startedAt
  const endedAt = clean(f.endedAt ?? f.ended_at)
  if (endedAt) out.ended_at = endedAt
  const idempotencyKey = clean(f.idempotencyKey ?? f.idempotency_key)
  if (idempotencyKey) out.idempotency_key = idempotencyKey
  return out
}

// hasImportInputs says whether the payload contains anything the backend can
// turn into a battle.
export function hasImportInputs(payload) {
  if (!payload) return false
  return Boolean(
    payload.reference ||
    payload.references?.length ||
    payload.killmail_ids?.length ||
    payload.killmail_hashes?.length ||
    payload.killmail_payloads?.length ||
    payload.csv,
  )
}
