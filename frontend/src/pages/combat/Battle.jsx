import { useMemo, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import {
  Area,
  Bar,
  BarChart,
  CartesianGrid,
  Cell,
  ComposedChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import { api } from '../../api.js'
import { useApi } from '../../hooks.js'
import { ago, isk, iskFull, num, SERIES } from '../../format.js'
import { Card, ChartTooltip, ErrorBox, Loading, SortTable, Stat, TypeLink } from '../../components/ui.jsx'
import { fillTimelineGaps, shipClassLabel } from './combatLogic.js'
import {
  CombatSubNav,
  ConfidenceBadge,
  ImpactBadge,
  KillmailTable,
  Warnings,
  fmtConfidence,
  fmtCount,
  fmtIsk,
  fmtPctValue,
  fmtTime,
  sourceLabel,
} from './shared.jsx'

function timelineTick(value) {
  const dt = new Date(value)
  if (Number.isNaN(dt.getTime())) return String(value)
  return dt.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
}

function TimelineTooltip({ active, payload }) {
  if (!active || !payload?.length) return null
  const row = payload[0]?.payload ?? {}
  return (
    <div className="tt">
      <div className="tt-title">{fmtTime(row.time)}</div>
      <div className="tt-row"><span>Kills</span><b>{fmtCount(row.kills)}</b></div>
      <div className="tt-row"><span>Destroyed</span><b>{iskFull(row.destroyed_isk)}</b></div>
      <div className="tt-row"><span>Dropped</span><b>{iskFull(row.dropped_isk)}</b></div>
    </div>
  )
}

function ProvenanceBlock({ provenance }) {
  if (!provenance) return null
  let content
  if (typeof provenance === 'string') {
    content = provenance
  } else {
    try {
      content = JSON.stringify(provenance, null, 2)
    } catch {
      content = String(provenance)
    }
  }
  return (
    <details className="combat-provenance">
      <summary>Provenance &amp; source data</summary>
      <pre>{content}</pre>
    </details>
  )
}

function RawValue({ value }) {
  if (value === null || value === undefined) return <span className="muted">—</span>
  if (typeof value === 'object') {
    let text
    try {
      text = JSON.stringify(value)
    } catch {
      text = String(value)
    }
    return <code>{text}</code>
  }
  return <span>{String(value)}</span>
}

function RawComponentsTable({ components }) {
  if (!components || typeof components !== 'object' || Array.isArray(components)) {
    return <div className="small muted">No raw impact component payload recorded.</div>
  }
  const entries = Object.entries(components)
  if (!entries.length) return <div className="small muted">No raw impact component payload recorded.</div>
  return (
    <div className="table-wrap">
      <table>
        <thead><tr><th>Component</th><th>Value</th></tr></thead>
        <tbody>
          {entries.map(([k, v]) => (
            <tr key={k}>
              <td>{k.replaceAll('_', ' ')}</td>
              <td><RawValue value={v} /></td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function impactBarWidth(value, kind) {
  const n = Number(value)
  if (!Number.isFinite(n)) return 0
  const pct = kind === 'share' && Math.abs(n) <= 1 ? n * 100 : n
  return Math.max(0, Math.min(100, pct))
}

function impactBarText(value, kind) {
  const n = Number(value)
  if (!Number.isFinite(n)) return '—'
  if (kind === 'share') return `${(Math.abs(n) <= 1 ? n * 100 : n).toFixed(1)}%`
  if (kind === 'pct') return `${n.toFixed(2)}%`
  return n.toFixed(1)
}

function ImpactBars({ impact }) {
  if (!impact) return <div className="small muted">No impact assessment recorded.</div>
  const bars = [
    ['Impact score', impact.impact_score, 'score'],
    ['Scale', impact.scale_score, 'score'],
    ['Absorption', impact.absorption_score, 'score'],
    ['Production', impact.production_score, 'score'],
    ['Tempo', impact.tempo_score, 'score'],
    ['Strategic share', impact.strategic_share, 'share'],
    ['Rarity percentile', impact.rarity_pct, 'pct'],
    ['Trade absorption', impact.trade_absorption_pct, 'pct'],
    ['Production pressure', impact.production_pct, 'pct'],
  ]
  return (
    <div className="combat-bar-list">
      {bars.map(([label, value, kind]) => (
        <div className="combat-bar-row" key={label}>
          <span>{label}</span>
          <span className="combat-bar-track" aria-hidden="true"><i style={{ width: `${impactBarWidth(value, kind)}%` }} /></span>
          <b>{impactBarText(value, kind)}</b>
        </div>
      ))}
    </div>
  )
}

function participantShips(ships) {
  if (!Array.isArray(ships) || !ships.length) return '—'
  return ships.map((s) => {
    if (typeof s === 'string') return s
    if (!s || typeof s !== 'object') return '?'
    return s.name || s.ship_name || s.type_name || (s.type_id ? `Type #${s.type_id}` : '?')
  }).join(', ')
}

export default function CombatBattle() {
  const { id } = useParams()
  const res = useApi((signal) => api.combat.battle(id, signal), [id])
  const [revalueBusy, setRevalueBusy] = useState(false)
  const [revalueError, setRevalueError] = useState(null)
  const [exportBusy, setExportBusy] = useState(false)
  const [exportError, setExportError] = useState(null)
  const [kmSort, setKmSort] = useState('time')
  const [kmOrder, setKmOrder] = useState('desc')
  const [kmLimit, setKmLimit] = useState(25)
  const [kmOffset, setKmOffset] = useState(0)
  const kmRes = useApi(
    (signal) => (id ? api.combat.killmails(id, { sort: kmSort, order: kmOrder, limit: kmLimit, offset: kmOffset }, signal) : Promise.resolve(null)),
    [id, kmSort, kmOrder, kmLimit, kmOffset],
  )

  const d = res.data
  const battle = d?.battle ?? d
  const valuation = d?.valuation ?? battle?.valuation
  const impact = d?.impact
  const breakdown = valuation?.breakdown ?? {}
  const provenance = d?.provenance ?? battle?.provenance
  const timelineRows = useMemo(() => fillTimelineGaps(Array.isArray(d?.timeline) ? d.timeline : []), [d])
  const ships = Array.isArray(d?.ship_breakdown) ? d.ship_breakdown : []
  const shipChart = [...ships].sort((a, b) => (b?.destroyed_isk ?? 0) - (a?.destroyed_isk ?? 0)).slice(0, 10)
  const items = Array.isArray(d?.item_breakdown) ? d.item_breakdown : []
  const participants = Array.isArray(d?.participants) ? d.participants : []
  const basisMix = Array.isArray(breakdown.basis_mix) ? breakdown.basis_mix : []
  const topItems = Array.isArray(breakdown.top_items) ? breakdown.top_items : []
  const valuationHistory = Array.isArray(d?.valuation_history) ? d.valuation_history : []
  const regional = d?.regional_context ?? null
  const regionalWarnings = Array.isArray(regional?.warnings) ? regional.warnings : []

  const kmData = kmRes.data
  const kmRows = Array.isArray(kmData?.killmails) ? kmData.killmails : (Array.isArray(d?.killmails) ? d.killmails : [])
  const kmTotal = kmData?.total ?? d?.killmail_total ?? kmRows.length

  async function onRevalue() {
    setRevalueBusy(true)
    setRevalueError(null)
    try {
      await api.combat.revalue(id)
      res.reload()
    } catch (e) {
      setRevalueError(e)
    } finally {
      setRevalueBusy(false)
    }
  }

  async function onExportJson() {
    setExportBusy(true)
    setExportError(null)
    try {
      const data = await api.combat.battleExport(id, 'json')
      const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `battle-${id}.json`
      document.body.appendChild(a)
      a.click()
      a.remove()
      URL.revokeObjectURL(url)
    } catch (e) {
      setExportError(e)
    } finally {
      setExportBusy(false)
    }
  }

  if (res.loading && !d) return <Loading label="Loading battle…" />
  if (res.error && !d) {
    return (
      <>
        <CombatSubNav />
        <ErrorBox error={res.error} />
        <Link to="/combat/battles">← Back to battles</Link>
      </>
    )
  }
  if (!d || !battle) {
    return (
      <>
        <CombatSubNav />
        <div className="empty">Battle #{id} was not found. <Link to="/combat/battles">All battles</Link></div>
      </>
    )
  }

  const insuredBasic = valuation?.insurance_basic_isk ?? breakdown.insurance?.basic
  const insuredExpected = valuation?.insurance_expected_isk ?? breakdown.insurance?.expected
  const insuredMax = valuation?.insurance_max_isk ?? breakdown.insurance?.max
  const destroyed = valuation?.destroyed_isk ?? battle.destroyed_isk
  const dropped = valuation?.dropped_isk ?? battle.dropped_isk
  const gross = valuation?.gross_loss_isk ?? battle.gross_loss_isk
  const net = valuation?.net_loss_isk ?? battle.net_loss_isk
  const replacement = valuation?.replacement_demand_isk ?? battle.replacement_demand_isk
  const impactScore = battle.impact_score ?? impact?.impact_score
  const impactConfidence = battle.confidence ?? valuation?.confidence ?? impact?.confidence
  const homeRegionId = battle.region_id ?? regional?.region_id ?? impact?.region_id
  const homeRegionName = battle.region_name || regional?.region_name || (homeRegionId ? `Region #${homeRegionId}` : '')
  const topItemRows = topItems.map((t, i) => ({
    ...t,
    _key: `${t?.type_id ?? t?.name ?? 'item'}-${i}`,
    _name: t?.name || t?.item_name || (t?.type_id ? `Type #${t.type_id}` : 'Unknown item'),
    _value: t?.isk ?? t?.value ?? t?.isk_destroyed ?? t?.total_value ?? t?.isk_dropped ?? 0,
    _share: t?.share_pct ?? t?.share ?? null,
  }))
  const historyRows = valuationHistory.map((h, i) => ({ ...h, _key: h?.id ?? `${h?.as_of ?? 'asof'}-${i}` }))
  const valuationMetrics = [
    ['Destroyed ISK', isk(destroyed)],
    ['Dropped ISK', isk(dropped)],
    ['Gross loss ISK', isk(gross)],
    ['Insurance basic', isk(insuredBasic)],
    ['Insurance expected', isk(insuredExpected)],
    ['Insurance max', isk(insuredMax)],
    ['Net loss ISK', isk(net)],
    ['Replacement demand', isk(replacement)],
  ]
  const coverageText = breakdown.coverage_pct != null
    ? fmtPctValue(breakdown.coverage_pct, 1)
    : fmtConfidence(valuation?.coverage ?? breakdown.coverage)
  const valuationLag = valuation?.lag_days ?? breakdown.lag_days

  return (
    <>
      <div className="crumbs">
        <Link to="/combat">Combat</Link> / <Link to="/combat/battles">Battles</Link> / {battle.id ?? id}
      </div>
      <div className="page-head">
        <div>
          <h1>
            {battle.title || `Battle #${battle.id ?? id}`}
            {battle.is_skirmish && <> <span className="pill">skirmish</span></>}
          </h1>
          <p>
            {fmtTime(battle.started_at)}{battle.ended_at && battle.ended_at !== battle.started_at ? ` – ${fmtTime(battle.ended_at)}` : ''}
            {' · '}
            {battle.system_id
              ? <Link to={`/combat/systems/${battle.system_id}`}>{battle.system_name || `System #${battle.system_id}`}</Link>
              : (battle.system_name || 'Unknown system')}
            {' · '}
            {battle.region_id
              ? <Link to={`/regions/${battle.region_id}`}>{battle.region_name || `Region #${battle.region_id}`}</Link>
              : (battle.region_name || 'Unknown region')}
            {battle.security != null ? ` · security ${Number(battle.security).toFixed(2)}` : ''}{battle.security_band ? ` (${battle.security_band})` : ''}
            {battle.constellation ? ` · ${battle.constellation}` : ''}
          </p>
          <p className="small muted">
            Source: {battle.source_url
              ? <a href={battle.source_url} target="_blank" rel="noreferrer">{sourceLabel(battle.source)}</a>
              : sourceLabel(battle.source)}
            {battle.source_id ? ` · id ${battle.source_id}` : ''}
            {battle.grouping_method ? ` · grouping ${battle.grouping_method}` : ''}
            {battle.grouping_confidence != null ? <> · grouping confidence <ConfidenceBadge value={battle.grouping_confidence} showMeter={false} /></> : null}
            {battle.scope ? ` · scope ${battle.scope}` : ''}
            {battle.imported_at ? ` · imported ${ago(battle.imported_at)}` : ''}
          </p>
        </div>
        <div className="controls">
          <button type="button" className="ghost" onClick={onRevalue} disabled={revalueBusy}>{revalueBusy ? 'Revaluing…' : 'Revalue'}</button>
          <a className="btn-link" href={api.combat.battleCsvUrl(id)}>Export CSV</a>
          <button type="button" className="btn-link" onClick={onExportJson} disabled={exportBusy}>{exportBusy ? 'Exporting…' : 'Export JSON'}</button>
        </div>
      </div>
      <CombatSubNav />
      <ProvenanceBlock provenance={provenance} />
      <ErrorBox error={revalueError || exportError} />
      <ErrorBox error={res.error} />

      <div className="grid grid-4">
        <Stat label="Destroyed ISK" value={fmtIsk(destroyed)} sub={`gross loss ${fmtIsk(gross)}`} />
        <Stat label="Dropped ISK" value={fmtIsk(dropped)} sub="loot surviving destruction" />
        <Stat label="Gross loss ISK" value={fmtIsk(gross)} sub={`${fmtCount(battle.killmail_count ?? kmTotal)} killmails`} />
        <Stat
          label="Insurance (basic / expected / max)"
          value={fmtIsk(insuredExpected)}
          sub={`basic ${fmtIsk(insuredBasic)} · max ${fmtIsk(insuredMax)}`}
        />
        <Stat label="Net loss ISK" value={fmtIsk(net)} sub="after expected insurance" />
        <Stat label="Replacement demand" value={fmtIsk(replacement)} sub="market demand to replace losses" />
        <Stat
          label="Impact & confidence"
          value={<ImpactBadge score={impactScore} />}
          sub={<ConfidenceBadge value={impactConfidence} />}
        />
        <Stat label="Killmails" value={fmtCount(battle.killmail_count ?? kmTotal)} sub={battle.is_skirmish ? 'skirmish battle' : 'in this battle cluster'} />
      </div>

      <Card title="Timeline" subtitle="Kills and ISK destroyed across the battle window. Sparse series are gap-filled with zero buckets.">
        {timelineRows.length ? (
          <ResponsiveContainer width="100%" height={280}>
            <ComposedChart data={timelineRows} margin={{ top: 10, right: 8, left: 0, bottom: 0 }}>
              <defs>
                <linearGradient id={`battle-timeline-${id}`} x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor="var(--series-1)" stopOpacity={0.45} />
                  <stop offset="100%" stopColor="var(--series-1)" stopOpacity={0.02} />
                </linearGradient>
              </defs>
              <CartesianGrid stroke="var(--border)" vertical={false} />
              <XAxis dataKey="time" tickFormatter={timelineTick} stroke="var(--text-muted)" fontSize={11} minTickGap={34} />
              <YAxis yAxisId="left" tickFormatter={(v) => isk(v, 0)} stroke="var(--text-muted)" fontSize={11} width={56} />
              <YAxis yAxisId="right" orientation="right" allowDecimals={false} tickFormatter={(v) => num(v)} stroke="var(--text-muted)" fontSize={11} width={36} />
              <Tooltip content={<TimelineTooltip />} />
              <Area yAxisId="left" type="monotone" dataKey="destroyed_isk" name="Destroyed ISK" stroke="var(--series-1)" strokeWidth={2} fill={`url(#battle-timeline-${id})`} isAnimationActive={false} />
              <Area yAxisId="left" type="monotone" dataKey="dropped_isk" name="Dropped ISK" stroke="var(--series-4)" strokeWidth={1.5} fillOpacity={0.12} fill="var(--series-4)" isAnimationActive={false} />
              <Bar yAxisId="right" dataKey="kills" name="Kills" fill="var(--series-2)" fillOpacity={0.4} maxBarSize={18} radius={[3, 3, 0, 0]} isAnimationActive={false} />
            </ComposedChart>
          </ResponsiveContainer>
        ) : <div className="empty">No timeline points recorded for this battle.</div>}
      </Card>

      <Card
        title={`Killmails${kmTotal ? ` (${fmtCount(kmTotal)})` : ''}`}
        subtitle="Expand a row to inspect items and attackers. Sort by time or destroyed value."
        actions={
          <label className="field combat-inline-field">Per page
            <select value={kmLimit} onChange={(e) => { setKmLimit(Number(e.target.value)); setKmOffset(0) }} aria-label="Killmails per page">
              {[25, 50, 100].map((n) => <option key={n} value={n}>{n}</option>)}
            </select>
          </label>
        }
      >
        <ErrorBox error={kmRes.error} />
        <KillmailTable
          rows={kmRows}
          total={kmTotal}
          limit={kmLimit}
          offset={kmOffset}
          onOffsetChange={setKmOffset}
          sortKey={kmSort}
          sortDir={kmOrder}
          onSortChange={(key, dir) => { setKmSort(key); setKmOrder(dir); setKmOffset(0) }}
          server
          loading={kmRes.loading && !kmData}
          empty="No killmails recorded for this battle."
        />
      </Card>

      <div className="grid grid-2">
        <Card title={`Ships (${ships.length})`} subtitle="Victim hulls lost in this battle, valued at destroyed ISK.">
          {shipChart.length > 0 && (
            <ResponsiveContainer width="100%" height={Math.max(140, shipChart.length * 24 + 34)}>
              <BarChart data={shipChart} layout="vertical" margin={{ top: 6, right: 24, left: 8, bottom: 4 }} barCategoryGap={3} maxBarSize={20}>
                <CartesianGrid stroke="var(--border)" horizontal={false} />
                <XAxis type="number" tickFormatter={(v) => isk(v, 0)} stroke="var(--text-muted)" fontSize={11} />
                <YAxis type="category" dataKey="name" width={140} stroke="var(--text-muted)" fontSize={11} interval={0} />
                <Tooltip cursor={{ fill: 'rgba(255,255,255,0.04)' }} content={<ChartTooltip valueFormat={(v) => `${isk(v)} ISK`} />} />
                <Bar dataKey="destroyed_isk" name="Destroyed ISK" radius={[0, 4, 4, 0]} isAnimationActive={false}>
                  {shipChart.map((s, i) => <Cell key={s.type_id ?? i} fill={SERIES[i % SERIES.length]} />)}
                </Bar>
              </BarChart>
            </ResponsiveContainer>
          )}
          <SortTable
            rows={ships}
            rowKey={(s) => s.type_id}
            initialSort="destroyed_isk"
            pageSize={12}
            empty="No ship losses recorded."
            columns={[
              { key: 'name', label: 'Hull', className: 'name', render: (s) => s.type_id ? <TypeLink id={s.type_id} name={s.name || `Type #${s.type_id}`} size={20} /> : (s.name || '—') },
              { key: 'ship_class', label: 'Class', render: (s) => shipClassLabel(s.ship_class) },
              { key: 'losses', label: 'Losses', num: true, render: (s) => fmtCount(s.losses) },
              { key: 'destroyed_isk', label: 'Destroyed', num: true, render: (s) => fmtIsk(s.destroyed_isk) },
            ]}
          />
        </Card>
        <Card title={`Items (${items.length})`} subtitle="Destroyed and dropped items across the battle.">
          <SortTable
            rows={items}
            rowKey={(it) => it.type_id ?? it.name}
            initialSort="isk_destroyed"
            pageSize={15}
            empty="No item breakdown recorded."
            columns={[
              { key: 'name', label: 'Item', className: 'name', render: (it) => it.type_id ? <TypeLink id={it.type_id} name={it.name || `Type #${it.type_id}`} size={20} /> : (it.name || '—') },
              { key: 'quantity_destroyed', label: 'Destroyed qty', num: true, render: (it) => fmtCount(it.quantity_destroyed) },
              { key: 'quantity_dropped', label: 'Dropped qty', num: true, render: (it) => fmtCount(it.quantity_dropped) },
              { key: 'isk_destroyed', label: 'ISK destroyed', num: true, render: (it) => fmtIsk(it.isk_destroyed) },
              { key: 'isk_dropped', label: 'ISK dropped', num: true, render: (it) => fmtIsk(it.isk_dropped) },
            ]}
          />
        </Card>
      </div>

      <Card title={`Participants (${participants.length})`} subtitle="Pilots, corporations and alliances involved, with kills, losses and value.">
        <SortTable
          rows={participants}
          rowKey={(p) => `${p.entity_type}-${p.entity_id}-${p.role}`}
          initialSort="isk_destroyed"
          pageSize={20}
          empty="No participant breakdown recorded."
          columns={[
            {
              key: 'name',
              label: 'Entity',
              className: 'name',
              value: (p) => p.name ?? '',
              render: (p) => (
                <span className="combat-entity-cell">
                  <span>{p.name || `#${p.entity_id}`}</span>
                  <span className="small muted">{p.entity_type || 'entity'}</span>
                </span>
              ),
            },
            { key: 'role', label: 'Role', render: (p) => <span className="pill">{p.role || '—'}</span> },
            { key: 'kills', label: 'Kills', num: true, render: (p) => fmtCount(p.kills) },
            { key: 'losses', label: 'Losses', num: true, render: (p) => fmtCount(p.losses) },
            { key: 'isk_destroyed', label: 'ISK destroyed', num: true, render: (p) => fmtIsk(p.isk_destroyed) },
            { key: 'isk_lost', label: 'ISK lost', num: true, render: (p) => fmtIsk(p.isk_lost) },
            {
              key: 'ships',
              label: 'Ships',
              sortable: false,
              render: (p) => <span className="small muted combat-ships-cell" title={participantShips(p.ships)}>{participantShips(p.ships)}</span>,
            },
          ]}
        />
      </Card>

      <Card
        title="Valuation & assumptions"
        subtitle={valuation
          ? `Methodology ${valuation.methodology_version ?? '—'} · valued as of ${fmtTime(valuation.as_of)} · ${valuation.market_basis || breakdown.market_basis || 'market basis unknown'}`
          : 'Valuation detail was not included in this response.'}
      >
        <div className="grid grid-2 combat-panel-grid">
          <div>
            <h3 className="combat-section-title">Loss and insurance</h3>
            <div className="table-wrap">
              <table>
                <thead><tr><th>Metric</th><th className="num">ISK</th></tr></thead>
                <tbody>
                  {valuationMetrics.map(([label, value]) => (
                    <tr key={label}><td>{label}</td><td className="num">{value}</td></tr>
                  ))}
                </tbody>
              </table>
            </div>
            <dl className="kv combat-valuation-kv">
              <dt>Coverage</dt><dd>{coverageText}</dd>
              <dt>Price lag</dt><dd>{valuationLag != null ? `${valuationLag} days` : '—'}</dd>
              <dt>Confidence</dt><dd><ConfidenceBadge value={valuation?.confidence ?? breakdown.confidence} /></dd>
              <dt>Priced items</dt>
              <dd>
                {breakdown.priced_items != null || breakdown.item_count != null
                  ? `${fmtCount(breakdown.priced_items)} of ${fmtCount(breakdown.item_count)}${breakdown.unpriced_items ? ` · ${fmtCount(breakdown.unpriced_items)} unpriced` : ''}`
                  : '—'}
              </dd>
              <dt>Assumed insurance level</dt><dd>{breakdown.insurance?.assumed_level_probability != null ? fmtPctValue(Number(breakdown.insurance.assumed_level_probability) * 100, 0) : '—'}</dd>
            </dl>
          </div>
          <div>
            <h3 className="combat-section-title">Basis mix</h3>
            {basisMix.length ? (
              <div className="combat-bar-list">
                {basisMix.map((b, i) => {
                  const share = Math.max(0, Math.min(100, Number(b?.share_pct) || 0))
                  return (
                    <div className="combat-bar-row" key={`${b?.basis ?? 'basis'}-${i}`}>
                      <span>{b?.basis || '—'}</span>
                      <span className="combat-bar-track" aria-hidden="true"><i style={{ width: `${share}%`, background: SERIES[i % SERIES.length] }} /></span>
                      <b title={iskFull(b?.isk)}>{fmtIsk(b?.isk)} · {fmtPctValue(b?.share_pct, 1)}</b>
                    </div>
                  )
                })}
              </div>
            ) : <div className="small muted">No basis mix recorded.</div>}
            <h3 className="combat-section-title">Top items</h3>
            <SortTable
              rows={topItemRows}
              rowKey={(t) => t._key}
              initialSort="_value"
              pageSize={8}
              empty="No top items recorded."
              columns={[
                { key: '_name', label: 'Item', className: 'name', render: (t) => t.type_id ? <TypeLink id={t.type_id} name={t._name} size={18} /> : t._name },
                { key: '_value', label: 'ISK', num: true, render: (t) => fmtIsk(t._value) },
                { key: '_share', label: 'Share', num: true, render: (t) => (t._share != null ? fmtPctValue(t._share, 1) : '—') },
              ]}
            />
          </div>
        </div>

        <h3 className="combat-section-title">Valuation history</h3>
        <SortTable
          rows={historyRows}
          rowKey={(h) => h._key}
          initialSort="as_of"
          initialDir="desc"
          pageSize={6}
          empty="No previous valuations recorded."
          columns={[
            { key: 'as_of', label: 'As of', render: (h) => fmtTime(h.as_of) },
            { key: 'destroyed_isk', label: 'Destroyed', num: true, render: (h) => fmtIsk(h.destroyed_isk) },
            { key: 'dropped_isk', label: 'Dropped', num: true, render: (h) => fmtIsk(h.dropped_isk) },
            { key: 'gross_loss_isk', label: 'Gross', num: true, render: (h) => fmtIsk(h.gross_loss_isk) },
            { key: 'net_loss_isk', label: 'Net', num: true, render: (h) => fmtIsk(h.net_loss_isk) },
            { key: 'confidence', label: 'Confidence', num: true, render: (h) => <ConfidenceBadge value={h.confidence} showMeter={false} /> },
            { key: 'lag_days', label: 'Lag (d)', num: true, render: (h) => (h.lag_days != null ? fmtCount(h.lag_days) : '—') },
            { key: 'market_basis', label: 'Basis', sortable: false, render: (h) => <span className="small muted">{h.market_basis || '—'}</span> },
          ]}
        />
        <Warnings warnings={breakdown.warnings ?? valuation?.warnings ?? []} />
      </Card>

      <Card
        title="Regional context & impact"
        subtitle={homeRegionName ? `Impact score components and regional absorption for ${homeRegionName}.` : 'Impact score components and regional absorption.'}
        actions={
          <div className="controls">
            {homeRegionId && <Link className="btn-link" to={`/regions/${homeRegionId}`}>Region page →</Link>}
            {homeRegionId && <Link className="btn-link" to={`/combat/battles?region=${homeRegionId}`}>Region battles →</Link>}
            {battle.system_id && <Link className="btn-link" to={`/combat/systems/${battle.system_id}`}>System combat →</Link>}
          </div>
        }
      >
        <div className="grid grid-2 combat-panel-grid">
          <div>
            <h3 className="combat-section-title">Impact components</h3>
            <ImpactBars impact={impact} />
            {impact && (
              <div className="small muted" style={{ marginTop: 8 }}>
                Computed {fmtTime(impact.computed_at)}{impact.confidence != null ? ` · confidence ${fmtConfidence(impact.confidence)}` : ''}
              </div>
            )}
            <h3 className="combat-section-title">Raw components</h3>
            <RawComponentsTable components={impact?.components} />
          </div>
          <div>
            <h3 className="combat-section-title">Baseline</h3>
            <dl className="kv">
              <dt>Window</dt><dd>{impact?.baseline_window ?? regional?.baseline?.window_days ?? '—'} days</dd>
              <dt>Sample</dt><dd>{fmtCount(impact?.baseline_sample ?? regional?.baseline?.sample_n)} battles</dd>
              <dt>Source</dt><dd>{impact?.baseline_source || regional?.baseline?.source_mix || '—'}</dd>
            </dl>
            {regional?.baseline && (
              <div className="table-wrap" style={{ marginTop: 8 }}>
                <table>
                  <thead><tr><th>p50</th><th className="num">p75</th><th className="num">p90</th><th className="num">p95</th><th className="num">p99</th><th className="num">Max</th></tr></thead>
                  <tbody>
                    <tr>
                      <td>{isk(regional.baseline.p50)}</td><td className="num">{isk(regional.baseline.p75)}</td>
                      <td className="num">{isk(regional.baseline.p90)}</td><td className="num">{isk(regional.baseline.p95)}</td>
                      <td className="num">{isk(regional.baseline.p99)}</td><td className="num">{isk(regional.baseline.max_value)}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
            )}
            <h3 className="combat-section-title">Absorption &amp; production pressure</h3>
            <div className="grid grid-2">
              <Stat label="Trade absorption" value={fmtPctValue(impact?.trade_absorption_pct, 2)} sub={regional?.context?.trade_absorption_pct != null ? `region ${fmtPctValue(regional.context.trade_absorption_pct, 2)}` : 'share of daily trade'} />
              <Stat label="Production pressure" value={fmtPctValue(impact?.production_pct, 2)} sub={regional?.context?.production_pressure_pct != null ? `region ${fmtPctValue(regional.context.production_pressure_pct, 2)}` : 'share of monthly production'} />
              <Stat label="Daily trade" value={fmtIsk(regional?.context?.trade_daily_isk)} sub={regional?.context?.trade_source || 'regional MER trade'} />
              <Stat label="Monthly produced" value={fmtIsk(regional?.context?.monthly_produced_value)} sub={regional?.context?.production_source || 'regional production'} />
            </div>
            <Warnings warnings={regionalWarnings} />
          </div>
        </div>
      </Card>

      <Warnings warnings={d?.warnings ?? battle?.warnings ?? []} />
    </>
  )
}
