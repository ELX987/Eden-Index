// oxlint-disable react/only-export-components -- shared combat presentation components and formatters
import { useMemo, useState } from 'react'
import { Link, NavLink } from 'react-router-dom'
import { Area, Bar, CartesianGrid, ComposedChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api } from '../../api.js'
import { useApi } from '../../hooks.js'
import { ago, isk, iskFull, num } from '../../format.js'
import { Card, Empty, ErrorBox, Loading, SortTable, Stat, TypeLink } from '../../components/ui.jsx'
import { fillTimelineGaps, impactTier, shipClassLabel } from './combatLogic.js'
import '../../combat.css'

export function fmtTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? '—' : d.toLocaleString()
}

export function fmtDate(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? '—' : d.toLocaleDateString()
}

export function fmtShortDate(iso) {
  if (!iso) return '—'
  const s = String(iso)
  if (/^\d{4}-\d{2}-\d{2}/.test(s)) return s.slice(5, 10)
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return s
  return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' })
}

export function fmtAgo(iso) {
  return ago(iso)
}

export function fmtIsk(value, digits = 2) {
  return isk(value, digits)
}

export function fmtIskFull(value) {
  return iskFull(value)
}

export function fmtCount(value) {
  return value === null || value === undefined || Number.isNaN(Number(value)) ? '—' : num(Number(value))
}

export function fmtPctValue(value, digits = 1) {
  if (value === null || value === undefined || Number.isNaN(Number(value))) return '—'
  return `${Number(value).toFixed(digits)}%`
}

export function confidencePercent(value) {
  if (value === null || value === undefined || Number.isNaN(Number(value))) return null
  const n = Number(value)
  const pct = n <= 1 ? n * 100 : n
  return Math.max(0, Math.min(100, pct))
}

export function fmtConfidence(value) {
  const p = confidencePercent(value)
  return p === null ? '—' : `${Math.round(p)}%`
}

export function fmtWindow(days) {
  if (days === null || days === undefined) return '—'
  return `${days}d`
}

export function sourceLabel(source) {
  if (!source) return 'unknown'
  const s = String(source).toLowerCase()
  if (s === 'zkill') return 'zKillboard'
  if (s === 'zkill-related' || s === 'related') return 'Related (zKillboard)'
  if (s === 'zkill-archive') return 'zKillboard archive'
  if (s === 'esi') return 'ESI'
  if (s === 'manual-payload' || s === 'manual-csv' || s === 'manual') return 'Manual'
  if (s === 'reference') return 'Reference'
  if (s === 'auto') return 'Auto'
  return String(source)
}

export function jobIsTerminal(status) {
  const s = String(status ?? '').toLowerCase()
  return s === 'completed' || s === 'failed'
}

export function CombatSubNav() {
  const cls = ({ isActive }) => `tab${isActive ? ' active' : ''}`
  return (
    <nav className="tabs combat-subnav" aria-label="Combat sections">
      <NavLink to="/combat" end className={cls}>Overview</NavLink>
      <NavLink to="/combat/battles" className={cls}>Battles</NavLink>
      <NavLink to="/combat/import" className={cls}>Import</NavLink>
    </nav>
  )
}

export function ImpactBadge({ score, showMeter = true }) {
  if (score === null || score === undefined || Number.isNaN(Number(score))) return <span className="muted">—</span>
  const info = impactTier(score)
  const v = info.score
  return (
    <span className="combat-impact" title={`Impact score ${v.toFixed(1)} · ${info.label}`}>
      <span className={`pill combat-impact-pill impact-${info.tier}`}>{info.label}</span>
      {showMeter && (
        <span className="meter combat-meter" role="img" aria-label={`Impact ${Math.round(v)} of 100`}>
          <i style={{ width: `${v}%`, background: info.color }} />
        </span>
      )}
      <b className="combat-impact-score">{v.toFixed(0)}</b>
    </span>
  )
}

export function ConfidenceBadge({ value, showMeter = true }) {
  const p = confidencePercent(value)
  if (p === null) return <span className="muted">—</span>
  const level = p >= 70 ? 'high' : p >= 40 ? 'medium' : 'low'
  return (
    <span className={`combat-conf conf-${level}`} title={`Confidence ${p.toFixed(0)}%`}>
      <span className={`pill combat-conf-pill conf-${level}`}>{level}</span>
      {showMeter && (
        <span className="meter combat-meter" role="img" aria-label={`Confidence ${Math.round(p)}%`}>
          <i style={{ width: `${p}%` }} />
        </span>
      )}
      <span className="small muted">{Math.round(p)}%</span>
    </span>
  )
}

export function JobStatusPill({ status }) {
  const s = String(status ?? 'queued').toLowerCase()
  const tone = s === 'completed' ? 'ok' : s === 'failed' ? 'failed' : 'running'
  return (
    <span className={`pill ${tone} combat-job-pill`}>
      {!jobIsTerminal(s) && <span className="spinner combat-pill-spin" aria-hidden="true" />}
      {s.replaceAll('_', ' ')}
    </span>
  )
}

export function Warnings({ warnings }) {
  const list = Array.isArray(warnings) ? warnings.filter(Boolean) : []
  if (!list.length) return null
  return (
    <div className="notice combat-warnings" role="status">
      <b>Warnings</b>
      <ul className="warn-list">
        {list.map((w, i) => <li key={`${i}-${typeof w === 'string' ? w : JSON.stringify(w)}`}>{typeof w === 'string' ? w : JSON.stringify(w)}</li>)}
      </ul>
    </div>
  )
}

function battleColumns(compact) {
  const cols = [
    {
      key: 'recent',
      label: 'Battle',
      className: 'name',
      value: (b) => b.started_at ?? '',
      render: (b) => (
        <span className="combat-battle-cell">
          <Link to={`/combat/battles/${b.id}`} className="combat-battle-link">{b.title || `Battle #${b.id}`}</Link>
          <span className="small muted">
            {fmtTime(b.started_at)}{b.source ? ` · ${sourceLabel(b.source)}` : ''}{b.is_skirmish ? ' · skirmish' : ''}
          </span>
        </span>
      ),
    },
    {
      key: 'location',
      label: 'Location',
      sortable: false,
      value: (b) => `${b.region_name ?? ''} ${b.system_name ?? ''}`,
      render: (b) => (
        <span className="combat-location-cell">
          <span>
            {b.system_id ? <Link to={`/combat/systems/${b.system_id}`}>{b.system_name || `System #${b.system_id}`}</Link> : (b.system_name || '—')}
          </span>
          <span className="small muted">
            {b.region_id ? <Link to={`/regions/${b.region_id}`}>{b.region_name || `Region #${b.region_id}`}</Link> : (b.region_name || '—')}
          </span>
        </span>
      ),
    },
    { key: 'kills', label: 'Kills', num: true, value: (b) => b.killmail_count ?? 0, render: (b) => fmtCount(b.killmail_count) },
    { key: 'destroyed', label: 'Destroyed', num: true, value: (b) => b.destroyed_isk ?? 0, render: (b) => isk(b.destroyed_isk) },
  ]
  if (!compact) {
    cols.push({ key: 'dropped', label: 'Dropped', num: true, sortable: false, value: (b) => b.dropped_isk ?? 0, render: (b) => isk(b.dropped_isk) })
    cols.push({ key: 'net_loss', label: 'Net loss', num: true, sortable: false, value: (b) => b.net_loss_isk ?? 0, render: (b) => isk(b.net_loss_isk) })
  }
  cols.push({ key: 'impact', label: 'Impact', num: true, value: (b) => b.impact_score ?? 0, render: (b) => <ImpactBadge score={b.impact_score} showMeter={!compact} /> })
  if (!compact) {
    cols.push({ key: 'confidence', label: 'Confidence', num: true, value: (b) => b.confidence ?? 0, render: (b) => <ConfidenceBadge value={b.confidence} showMeter={false} /> })
  }
  return cols
}

export function BattleTable({
  rows,
  compact = false,
  pageSize = 0,
  empty = 'No battles yet.',
  sortKey,
  sortDir,
  onSortChange,
  disableLocalSort = false,
}) {
  const list = Array.isArray(rows) ? rows : []
  return (
    <SortTable
      rows={list}
      rowKey={(b) => b.id ?? `${b.source}-${b.source_id}`}
      initialSort="recent"
      initialDir="desc"
      sortKey={sortKey}
      sortDir={sortDir}
      onSortChange={onSortChange}
      disableLocalSort={disableLocalSort}
      pageSize={pageSize}
      empty={empty}
      filterKey={(b) => `${b.title ?? ''} ${b.system_name ?? ''} ${b.region_name ?? ''} ${b.source ?? ''}`}
      filterPlaceholder="Filter battles…"
      columns={battleColumns(compact)}
    />
  )
}

export function BattleCard({ battle, compact = false }) {
  const b = battle ?? {}
  return (
    <article className={`card combat-battle-card${compact ? ' compact' : ''}`}>
      <div className="row spread" style={{ alignItems: 'flex-start', flexWrap: 'nowrap' }}>
        <Link to={`/combat/battles/${b.id}`} className="combat-battle-link">{b.title || `Battle #${b.id}`}</Link>
        {b.is_skirmish && <span className="pill">skirmish</span>}
      </div>
      <div className="small muted combat-battle-card-meta">
        {fmtTime(b.started_at)} · {b.system_name || 'Unknown system'} · {b.region_name || 'Unknown region'}
      </div>
      <div className="row combat-battle-card-stats">
        <span>{fmtCount(b.killmail_count)} kills</span>
        <span>{isk(b.destroyed_isk)} ISK destroyed</span>
        <ImpactBadge score={b.impact_score} showMeter={false} />
        <ConfidenceBadge value={b.confidence} showMeter={false} />
      </div>
    </article>
  )
}

function attackerLabel(a, index) {
  if (!a) return `Attacker #${index + 1}`
  if (typeof a === 'string') return a
  return a.name || a.character_name || a.entity_name || a.corporation_name || a.alliance_name || (a.character_id ? `Character #${a.character_id}` : `Attacker #${index + 1}`)
}

function attackerShip(a) {
  if (!a || typeof a === 'string') return '—'
  return a.ship_name || a.ship_type_name || a.victim_ship_name || (a.ship_type_id ? `Type #${a.ship_type_id}` : '—')
}

function itemLineValue(it) {
  const qty = (Number(it?.quantity_destroyed) || 0) + (Number(it?.quantity_dropped) || 0)
  const unit = Number(it?.unit_value)
  return Number.isFinite(unit) && qty > 0 ? unit * qty : null
}

function KillmailDetails({ km }) {
  const items = Array.isArray(km?.items) ? km.items : []
  const attackers = Array.isArray(km?.attackers) ? km.attackers : []
  return (
    <div className="combat-km-details">
      <div className="combat-km-meta small muted">
        <span>Killmail ID {km?.killmail_id ?? '—'}</span>
        {km?.source && <span>Source {sourceLabel(km.source)}</span>}
        {km?.valuation_as_of && <span>Valued {fmtTime(km.valuation_as_of)}{km.valuation_lag_days != null ? ` (${km.valuation_lag_days}d lag)` : ''}</span>}
        {km?.price_coverage != null && <span>Coverage {fmtConfidence(km.price_coverage)}</span>}
        {km?.total_value_isk != null && <span title={iskFull(km.total_value_isk)}>Total value {isk(km.total_value_isk)}</span>}
      </div>
      <h4 className="combat-km-subhead">Items ({items.length})</h4>
      {items.length ? (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Item</th><th className="num">Destroyed</th><th className="num">Dropped</th>
                <th className="num">Unit value</th><th className="num">Line value</th><th>Basis</th><th>Flags</th>
              </tr>
            </thead>
            <tbody>
              {items.map((it, i) => {
                const line = itemLineValue(it)
                const flags = [
                  it.singleton ? 'singleton' : '',
                  it.is_bpc ? 'BPC' : '',
                  it.is_hull ? 'hull' : '',
                  it.flag != null ? `flag ${it.flag}` : '',
                ].filter(Boolean).join(' · ')
                return (
                  <tr key={it.item_index ?? `${it.type_id}-${i}`}>
                    <td className="name">
                      {it.type_id ? <TypeLink id={it.type_id} name={it.name || `Type #${it.type_id}`} size={18} /> : (it.name || '—')}
                    </td>
                    <td className="num">{fmtCount(it.quantity_destroyed)}</td>
                    <td className="num">{fmtCount(it.quantity_dropped)}</td>
                    <td className="num">{it.unit_value != null ? isk(it.unit_value) : '—'}</td>
                    <td className="num">{line != null ? isk(line) : '—'}</td>
                    <td className="small muted">{it.value_basis || '—'}</td>
                    <td className="small muted">{flags || '—'}</td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      ) : <div className="small muted">Item breakdown not loaded for this killmail.</div>}
      <h4 className="combat-km-subhead">Attackers ({attackers.length || km?.attacker_count || 0})</h4>
      {attackers.length ? (
        <div className="table-wrap">
          <table>
            <thead>
              <tr><th>Attacker</th><th>Ship</th><th className="num">Damage</th><th>Final blow</th></tr>
            </thead>
            <tbody>
              {attackers.map((a, i) => (
                <tr key={`${a?.character_id ?? a?.entity_id ?? i}-${i}`}>
                  <td className="name">
                    {attackerLabel(a, i)}
                    {a?.corporation_name && <span className="small muted"> · {a.corporation_name}</span>}
                    {a?.alliance_name && <span className="small muted"> · {a.alliance_name}</span>}
                  </td>
                  <td>{attackerShip(a)}</td>
                  <td className="num">{a?.damage_done != null ? fmtCount(a.damage_done) : '—'}</td>
                  <td>{a?.final_blow ? 'yes' : '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : <div className="small muted">Attacker details are not available for this killmail.</div>}
    </div>
  )
}

const EMPTY_ROWS = []

export function KillmailTable({
  rows,
  total,
  limit = 25,
  offset = 0,
  onOffsetChange,
  sortKey,
  sortDir,
  onSortChange,
  loading = false,
  empty = 'No killmails recorded.',
  server = false,
  showPagination = true,
}) {
  const list = Array.isArray(rows) ? rows : EMPTY_ROWS
  const controlled = sortKey !== undefined
  const [innerSort, setInnerSort] = useState('time')
  const [innerDir, setInnerDir] = useState('desc')
  const [expanded, setExpanded] = useState({})
  const sort = controlled ? sortKey : innerSort
  const dir = sortDir ?? innerDir

  const sorted = (controlled || server) ? list : [...list].sort((a, b) => {
    const valueOf = (km) => sort === 'value'
      ? Number(km?.destroyed_isk ?? km?.total_value_isk ?? km?.gross_loss_isk ?? 0)
      : Date.parse(km?.occurred_at ?? km?.time ?? '') || 0
    return (valueOf(a) - valueOf(b)) * (dir === 'asc' ? 1 : -1)
  })

  const pageRows = server || !limit ? sorted : sorted.slice(offset, offset + limit)
  const effectiveTotal = total ?? sorted.length
  const start = effectiveTotal ? offset + 1 : 0
  const end = Math.min(effectiveTotal, offset + pageRows.length)

  const clickSort = (key) => {
    const nextDir = sort === key ? (dir === 'asc' ? 'desc' : 'asc') : 'desc'
    if (controlled || onSortChange) {
      onSortChange?.(key, nextDir)
      return
    }
    setInnerSort(key)
    setInnerDir(nextDir)
  }

  const toggle = (id) => setExpanded((s) => ({ ...s, [id]: !s[id] }))

  if (loading && !list.length) return <Loading label="Loading killmails…" />
  if (!list.length) return <Empty>{empty}</Empty>

  const columns = [
    { key: 'expand', label: '', sortable: false, cls: 'combat-km-col-expand' },
    { key: 'time', label: 'Time', sortable: true, cls: '' },
    { key: 'victim', label: 'Victim', sortable: false, cls: '' },
    { key: 'ship', label: 'Ship', sortable: false, cls: '' },
    { key: 'attackers', label: 'Attackers', sortable: false, cls: 'num' },
    { key: 'value', label: 'Destroyed', sortable: true, cls: 'num' },
    { key: 'dropped', label: 'Dropped', sortable: false, cls: 'num' },
    { key: 'confidence', label: 'Confidence', sortable: false, cls: 'num' },
  ]

  return (
    <div className="combat-km-wrap">
      {loading && <div className="small muted combat-km-refreshing"><span className="spinner" /> Refreshing…</div>}
      <div className="table-wrap">
        <table className="combat-km-table">
          <thead>
            <tr>
              {columns.map((c) => (
                <th key={c.key} scope="col" className={`${c.cls} ${c.sortable ? 'sortable' : ''}`}
                  aria-sort={c.sortable && sort === c.key ? (dir === 'asc' ? 'ascending' : 'descending') : undefined}>
                  {c.sortable ? (
                    <button type="button" className="th-sort" onClick={() => clickSort(c.key)}>
                      {c.label}{sort === c.key ? (dir === 'asc' ? ' ↑' : ' ↓') : ''}
                    </button>
                  ) : c.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {pageRows.map((km) => {
              const key = km.killmail_id ?? `${km.occurred_at}-${km.victim_character_id}`
              const isOpen = Boolean(expanded[key])
              return (
                <KmRows key={key} km={km} rowId={`km-${key}`} open={isOpen} onToggle={() => toggle(key)} />
              )
            })}
          </tbody>
        </table>
      </div>
      {showPagination && effectiveTotal > 0 && (
        <div className="row spread combat-pager">
          <span className="small muted">Showing {start}–{end} of {fmtCount(effectiveTotal)} killmails</span>
          {onOffsetChange && (
            <div className="row">
              <button type="button" className="ghost" disabled={offset <= 0 || loading} onClick={() => onOffsetChange(Math.max(0, offset - limit))}>← Prev</button>
              <button type="button" className="ghost" disabled={end >= effectiveTotal || loading} onClick={() => onOffsetChange(offset + limit)}>Next →</button>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

function KmRows({ km, rowId, open, onToggle }) {
  return (
    <>
      <tr className={`combat-km-row${open ? ' open' : ''}`}>
        <td className="combat-km-col-expand">
          <button type="button" className="caret" aria-expanded={open} aria-controls={rowId} aria-label={`${open ? 'Collapse' : 'Expand'} killmail ${km?.killmail_id ?? ''}`} onClick={onToggle}>
            {open ? '▾' : '▸'}
          </button>
        </td>
        <td>{fmtTime(km?.occurred_at)}{km?.system_id ? <span className="small muted"> · system #{km.system_id}</span> : null}</td>
        <td className="name">
          <span className="combat-km-victim">{km?.victim_character_name || 'Unknown pilot'}</span>
          {(km?.victim_corporation_name || km?.victim_alliance_name) && (
            <span className="small muted combat-km-sub">
              {[km.victim_corporation_name, km.victim_alliance_name].filter(Boolean).join(' · ')}
            </span>
          )}
        </td>
        <td>
          {km?.victim_ship_type_id
            ? <TypeLink id={km.victim_ship_type_id} name={km.victim_ship_name || `Type #${km.victim_ship_type_id}`} size={18} />
            : (km?.victim_ship_name || '—')}
          <span className="small muted combat-km-sub">{shipClassLabel(km?.victim_ship_class)}</span>
        </td>
        <td className="num">{fmtCount(km?.attacker_count ?? km?.attackers?.length)}</td>
        <td className="num">{isk(km?.destroyed_isk)}</td>
        <td className="num">{isk(km?.dropped_isk)}</td>
        <td className="num"><ConfidenceBadge value={km?.confidence} showMeter={false} /></td>
      </tr>
      {open && (
        <tr className="combat-km-expand" id={rowId}>
          <td colSpan={8}><KillmailDetails km={km} /></td>
        </tr>
      )}
    </>
  )
}

const REGION_WINDOWS = [[7, '7d'], [30, '30d'], [90, '90d'], [180, '180d']]

function RegionTrendTooltip({ active, payload }) {
  if (!active || !payload?.length) return null
  const row = payload[0]?.payload ?? {}
  return (
    <div className="tt">
      <div className="tt-title">{fmtShortDate(row.time)}</div>
      <div className="tt-row"><span>Kills</span><b>{fmtCount(row.kills)}</b></div>
      <div className="tt-row"><span>Destroyed</span><b>{iskFull(row.isk_destroyed)}</b></div>
      <div className="tt-row"><span>Dropped</span><b>{iskFull(row.isk_dropped)}</b></div>
      <div className="tt-row"><span>Battles</span><b>{fmtCount(row.battles)}</b></div>
      <div className="tt-row"><span>Unique pilots</span><b>{fmtCount(row.unique_pilots)}</b></div>
      {(row.capital_losses || row.structure_losses) ? (
        <div className="tt-row"><span>Cap / structure losses</span><b>{fmtCount(row.capital_losses)} / {fmtCount(row.structure_losses)}</b></div>
      ) : null}
    </div>
  )
}

function RegionTrendChart({ rows, height = 240, gradientId }) {
  if (!rows.length) return <div className="empty">No daily combat data in this window.</div>
  return (
    <ResponsiveContainer width="100%" height={height}>
      <ComposedChart data={rows} margin={{ top: 10, right: 8, left: 0, bottom: 0 }}>
        <defs>
          <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="var(--series-1)" stopOpacity={0.45} />
            <stop offset="100%" stopColor="var(--series-1)" stopOpacity={0.02} />
          </linearGradient>
        </defs>
        <CartesianGrid stroke="var(--border)" vertical={false} />
        <XAxis dataKey="time" tickFormatter={(v) => String(v).slice(5, 10)} stroke="var(--text-muted)" fontSize={11} minTickGap={26} />
        <YAxis yAxisId="left" tickFormatter={(v) => isk(v, 0)} stroke="var(--text-muted)" fontSize={11} width={54} />
        <YAxis yAxisId="right" orientation="right" allowDecimals={false} tickFormatter={(v) => num(v)} stroke="var(--text-muted)" fontSize={11} width={38} />
        <Tooltip content={<RegionTrendTooltip />} />
        <Area yAxisId="left" type="monotone" dataKey="isk_destroyed" name="Destroyed ISK" stroke="var(--series-1)" strokeWidth={2} fill={`url(#${gradientId})`} isAnimationActive={false} />
        <Bar yAxisId="right" dataKey="kills" name="Kills" fill="var(--series-2)" fillOpacity={0.45} radius={[3, 3, 0, 0]} maxBarSize={18} isAnimationActive={false} />
      </ComposedChart>
    </ResponsiveContainer>
  )
}

function BaselineCard({ baseline }) {
  const b = baseline ?? {}
  return (
    <div className="combat-subcard">
      <h3>Battle size baseline</h3>
      <div className="small muted">Last {b.window_days ?? '—'} days · {fmtCount(b.sample_n)} sample battles{b.source_mix ? ` · ${b.source_mix}` : ''}</div>
      <div className="table-wrap" style={{ marginTop: 8 }}>
        <table>
          <thead><tr><th>p50</th><th className="num">p75</th><th className="num">p90</th><th className="num">p95</th><th className="num">p99</th><th className="num">Max</th></tr></thead>
          <tbody>
            <tr>
              <td>{isk(b.p50)}</td><td className="num">{isk(b.p75)}</td><td className="num">{isk(b.p90)}</td>
              <td className="num">{isk(b.p95)}</td><td className="num">{isk(b.p99)}</td><td className="num">{isk(b.max_value)}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  )
}

function ContextCard({ context, sources }) {
  const c = context ?? {}
  const s = sources ?? {}
  return (
    <div className="combat-subcard">
      <h3>Regional absorption context</h3>
      <dl className="kv">
        <dt>Daily trade</dt><dd>{isk(c.trade_daily_isk)} ISK{c.trade_source ? ` · ${c.trade_source}` : ''}</dd>
        <dt>Trade absorption</dt><dd>{fmtPctValue(c.trade_absorption_pct, 2)}</dd>
        <dt>Monthly produced value</dt><dd>{isk(c.monthly_produced_value)} ISK{c.production_source ? ` · ${c.production_source}` : ''}</dd>
        <dt>Production pressure</dt><dd>{fmtPctValue(c.production_pressure_pct, 2)}</dd>
        <dt>Sources</dt><dd>MER {s.mer ? 'available' : 'none'} · imported {s.imported ? 'available' : 'none'}</dd>
      </dl>
    </div>
  )
}

export function RegionCombatPanel({ regionId, compact = false, initialWindow = 30 }) {
  const [windowDays, setWindowDays] = useState(initialWindow)
  const res = useApi(
    (signal) => (regionId ? api.combat.region(regionId, { window: windowDays }, signal) : Promise.resolve(null)),
    [regionId, windowDays],
  )
  const d = res.data
  const s = d?.summary ?? {}
  const systems = Array.isArray(d?.systems) ? d.systems : []
  const hulls = Array.isArray(d?.top_hulls) ? d.top_hulls : []
  const battles = Array.isArray(d?.battles) ? d.battles : []
  const warnings = d?.warnings ?? []
  const chartRows = useMemo(() => {
    const raw = Array.isArray(d?.series) ? d.series : []
    return fillTimelineGaps(raw.map((p) => ({ ...p, time: p.day ?? p.time })), { bucket: 'day' })
  }, [d])

  const hasData = Boolean(
    (s.battles ?? 0) > 0 || (s.kills ?? 0) > 0 || systems.length || battles.length || chartRows.length || (s.imported_kills ?? 0) > 0,
  )

  return (
    <div id={compact ? 'region-combat' : undefined}>
      <Card
        title={compact ? 'Region combat' : 'Region combat intelligence'}
        subtitle={d ? `Last ${d.window_days ?? windowDays} days · as of ${fmtTime(d.as_of)}${d.confidence != null ? ` · confidence ${fmtConfidence(d.confidence)}` : ''}` : 'Battle clusters and killmail activity in this region.'}
        actions={
          <div className="controls">
            <label className="field combat-inline-field">Window
              <select value={windowDays} onChange={(e) => setWindowDays(Number(e.target.value))} aria-label="Combat window">
                {REGION_WINDOWS.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
              </select>
            </label>
            {regionId && <Link className="btn-link" to={`/combat/battles?region=${regionId}`}>{compact ? 'Battles →' : 'All battles in region →'}</Link>}
          </div>
        }
      >
        <ErrorBox error={res.error} />
        {res.loading && !d ? <Loading label="Loading region combat…" /> : !d ? (
          <Empty>No combat data for this region yet.</Empty>
        ) : !hasData ? (
          <div className="combat-soft-empty">
            <span className="muted">No imported battles or regional combat activity in the last {d.window_days ?? windowDays} days yet.</span>
            <Link className="btn-link" to="/combat/import">Import a battle</Link>
          </div>
        ) : (
          <div className="combat-panel-body">
            <div className="grid grid-4">
              <Stat label="Battles" value={fmtCount(s.battles)} sub={`${fmtCount(s.unique_pilots)} unique pilots`} />
              <Stat label="Kills" value={fmtCount(s.kills)} sub={s.imported_kills != null ? `${fmtCount(s.imported_kills)} imported` : 'killmails in region'} />
              <Stat label="ISK destroyed" value={isk(s.destroyed_isk)} sub={`${isk(s.dropped_isk)} dropped`} />
              <Stat label="Replacement demand" value={isk(s.replacement_demand_isk)} sub={s.avg_impact != null ? `avg impact ${Number(s.avg_impact).toFixed(0)}` : 'hull replacement'} />
              {!compact && (
                <>
                  <Stat label="Dropped ISK" value={isk(s.dropped_isk)} sub="loot surviving destruction" />
                  <Stat label="Unique pilots" value={fmtCount(s.unique_pilots)} />
                  <Stat label="Capital losses" value={fmtCount(s.capital_losses)} sub={`${fmtCount(s.structure_losses)} structure losses`} />
                  <Stat label="Structure losses" value={fmtCount(s.structure_losses)} />
                  <Stat label="Imported kills" value={fmtCount(s.imported_kills)} sub={s.imported_isk_destroyed != null ? `${isk(s.imported_isk_destroyed)} ISK` : ''} />
                  <Stat label="MER kills (30d)" value={fmtCount(s.mer_kills)} sub={s.mer_isk_destroyed != null ? `${isk(s.mer_isk_destroyed)} ISK` : ''} />
                  <Stat label="Average impact" value={s.avg_impact != null ? Number(s.avg_impact).toFixed(0) : '—'} sub={s.max_impact != null ? `max ${Number(s.max_impact).toFixed(0)}` : ''} />
                  <Stat label="Max impact" value={s.max_impact != null ? Number(s.max_impact).toFixed(0) : '—'} />
                </>
              )}
            </div>

            <h3 className="combat-section-title">Destruction and kill trend</h3>
            <RegionTrendChart rows={chartRows} height={compact ? 210 : 280} gradientId={`combat-region-trend-${regionId ?? 'x'}-${windowDays}`} />

            <h3 className="combat-section-title">Systems</h3>
            <SortTable
              rows={systems}
              rowKey={(r) => r.system_id}
              initialSort="kills"
              pageSize={compact ? 6 : 15}
              empty="No system activity in this window."
              columns={[
                { key: 'system_name', label: 'System', className: 'name', render: (r) => <Link to={`/combat/systems/${r.system_id}`}>{r.system_name || `System #${r.system_id}`}</Link> },
                { key: 'kills', label: 'Kills', num: true, render: (r) => fmtCount(r.kills) },
                { key: 'isk_destroyed', label: 'Destroyed', num: true, render: (r) => isk(r.isk_destroyed) },
                { key: 'battles', label: 'Battles', num: true, render: (r) => fmtCount(r.battles) },
              ]}
            />

            {!compact && (
              <>
                <div className="grid grid-2 combat-panel-grid">
                  <div>
                    <h3 className="combat-section-title">Top hulls lost</h3>
                    <SortTable
                      rows={hulls}
                      rowKey={(r) => r.type_id}
                      initialSort="losses"
                      pageSize={15}
                      empty="No hull losses recorded."
                      columns={[
                        { key: 'name', label: 'Hull', className: 'name', render: (r) => r.type_id ? <TypeLink id={r.type_id} name={r.name || `Type #${r.type_id}`} size={20} /> : (r.name || '—') },
                        { key: 'ship_class', label: 'Class', render: (r) => shipClassLabel(r.ship_class) },
                        { key: 'losses', label: 'Losses', num: true, render: (r) => fmtCount(r.losses) },
                        { key: 'isk_destroyed', label: 'Destroyed', num: true, render: (r) => isk(r.isk_destroyed) },
                      ]}
                    />
                  </div>
                  <div>
                    <h3 className="combat-section-title">Recent battles</h3>
                    <BattleTable rows={battles} compact pageSize={10} empty="No imported battles in this window." />
                  </div>
                </div>

                <div className="grid grid-2 combat-panel-grid">
                  <BaselineCard baseline={d.baseline} />
                  <ContextCard context={d.context} sources={d.sources} />
                </div>
              </>
            )}

            <Warnings warnings={warnings} />
          </div>
        )}
      </Card>
    </div>
  )
}
