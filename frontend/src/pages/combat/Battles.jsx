import { useMemo } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { api } from '../../api.js'
import { useApi, useRegions } from '../../hooks.js'
import { Card, ErrorBox, Loading, RegionSelect, Stat } from '../../components/ui.jsx'
import {
  BATTLE_SORTS,
  SHIP_CLASS_FILTERS,
  battleFiltersToSearchParams,
  buildBattleParams,
  parseBattleFilters,
  shipClassLabel,
} from './combatLogic.js'
import { BattleTable, CombatSubNav, fmtCount, fmtIsk, fmtTime } from './shared.jsx'

const SOURCE_OPTIONS = [
  ['', 'Any source'],
  ['auto', 'Auto'],
  ['esi', 'ESI'],
  ['zkill', 'zKillboard'],
  ['zkill-related', 'Related (zKillboard)'],
  ['zkill-archive', 'zKillboard archive'],
  ['manual', 'Manual'],
  ['reference', 'Reference'],
]

const SORT_LABELS = {
  recent: 'Most recent',
  destroyed: 'Destroyed ISK',
  impact: 'Impact score',
  confidence: 'Confidence',
  kills: 'Kill count',
}

export default function CombatBattles() {
  const [searchParams, setSearchParams] = useSearchParams()
  const regions = useRegions()
  const filters = useMemo(() => parseBattleFilters(searchParams), [searchParams])

  const update = (patch) => {
    const next = { ...filters, ...patch }
    if (!('offset' in patch)) next.offset = 0
    setSearchParams(battleFiltersToSearchParams(next), { replace: true })
  }
  const clear = () => setSearchParams(new URLSearchParams(), { replace: true })

  const apiParams = useMemo(() => buildBattleParams(filters), [filters])
  const queryKey = JSON.stringify(apiParams)
  const res = useApi((signal) => api.combat.battles(apiParams, signal), [queryKey], { pollMs: 120000 })
  const d = res.data
  const rows = Array.isArray(d?.battles) ? d.battles : []
  const summary = d?.summary ?? {}
  const total = Number.isFinite(Number(d?.total)) ? Number(d.total) : rows.length
  const limit = Number.isFinite(Number(d?.limit)) ? Number(d.limit) : filters.limit
  const offset = Number.isFinite(Number(d?.offset)) ? Number(d.offset) : filters.offset
  const end = offset + rows.length
  const activeCount = battleFiltersToSearchParams(filters).toString()
  const regionValue = filters.region === '' ? null : /^\d+$/.test(filters.region) ? Number(filters.region) : filters.region

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Battles</h1>
          <p>Search imported battle clusters by region, system, date, source, ship class, value, impact and confidence.</p>
        </div>
        <div className="controls">
          <Link className="btn-link" to="/combat">Overview</Link>
          <Link className="btn-link primary" to="/combat/import">Import battle</Link>
        </div>
      </div>
      <CombatSubNav />

      <Card>
        <form className="combat-filter-grid" onSubmit={(e) => e.preventDefault()}>
          <label className="field combat-filter-wide">Search
            <input type="search" value={filters.q} onChange={(e) => update({ q: e.target.value })} placeholder="Title, system, notes…" />
          </label>
          <RegionSelect label="Region" regions={regions} value={regionValue} includeEmpty emptyLabel="All regions" onlyActive={false} onChange={(v) => update({ region: v === null || v === undefined ? '' : String(v) })} />
          <label className="field">System ID
            <input type="number" min="0" value={filters.system} onChange={(e) => update({ system: e.target.value })} placeholder="Any" />
          </label>
          <label className="field">From
            <input type="date" value={filters.from} onChange={(e) => update({ from: e.target.value })} />
          </label>
          <label className="field">To
            <input type="date" value={filters.to} onChange={(e) => update({ to: e.target.value })} />
          </label>
          <label className="field">Source
            <select value={filters.source} onChange={(e) => update({ source: e.target.value })}>
              {SOURCE_OPTIONS.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
            </select>
          </label>
          <label className="field">Ship class
            <select value={filters.ship_class || 'any'} onChange={(e) => update({ ship_class: e.target.value === 'any' ? '' : e.target.value })}>
              {SHIP_CLASS_FILTERS.map((c) => <option key={c} value={c}>{shipClassLabel(c)}</option>)}
            </select>
          </label>
          <label className="field">Min ISK destroyed
            <input type="number" min="0" step="any" value={filters.min_value} onChange={(e) => update({ min_value: e.target.value })} placeholder="Any" />
          </label>
          <label className="field">Min impact
            <input type="number" min="0" max="100" step="any" value={filters.min_impact} onChange={(e) => update({ min_impact: e.target.value })} placeholder="0" />
          </label>
          <label className="field">Min confidence %
            <input type="number" min="0" max="100" step="any" value={filters.min_confidence} onChange={(e) => update({ min_confidence: e.target.value })} placeholder="0" />
          </label>
          <label className="field">Sort
            <select value={filters.sort} onChange={(e) => update({ sort: e.target.value })}>
              {BATTLE_SORTS.map((s) => <option key={s} value={s}>{SORT_LABELS[s] ?? s}</option>)}
            </select>
          </label>
          <label className="field">Per page
            <select value={filters.limit} onChange={(e) => update({ limit: Number(e.target.value) })}>
              {[25, 50, 100].map((n) => <option key={n} value={n}>{n}</option>)}
            </select>
          </label>
          <label className="row small combat-filter-check">
            <input type="checkbox" checked={filters.includeSkirmishes !== false} onChange={(e) => update({ includeSkirmishes: e.target.checked })} />
            Include skirmishes
          </label>
          <div className="combat-filter-actions">
            <button type="button" className="ghost" onClick={clear} disabled={!activeCount && filters.includeSkirmishes !== false}>Clear filters</button>
          </div>
        </form>
      </Card>

      {filters.type_id && (
        <div className="notice row spread">
          <span>Filtered to killmails involving item <Link to={`/item/${filters.type_id}`}>#{filters.type_id}</Link>.</span>
          <button type="button" className="ghost" onClick={() => update({ type_id: '' })}>Clear item filter</button>
        </div>
      )}

      <ErrorBox error={res.error} />

      {res.loading && !d ? <Loading label="Loading battles…" /> : d && (
        <>
          <div className="grid grid-6">
            <Stat label="Matching battles" value={fmtCount(total)} sub={d ? `${fmtCount(d.count)} on this page` : 'filtered results'} />
            <Stat label="Killmails" value={fmtCount(summary.killmail_count)} sub="in matching battles" />
            <Stat label="Destroyed ISK" value={fmtIsk(summary.destroyed_isk)} sub={`dropped ${fmtIsk(summary.dropped_isk)}`} />
            <Stat label="Dropped ISK" value={fmtIsk(summary.dropped_isk)} />
            <Stat label="Average impact" value={summary.avg_impact != null ? Number(summary.avg_impact).toFixed(1) : '—'} sub="0-100 score" />
            <Stat label="Max impact" value={summary.max_impact != null ? Number(summary.max_impact).toFixed(1) : '—'} sub="highest matching battle" />
          </div>

          <Card
            title="Battle results"
            subtitle={d ? `${fmtCount(total)} battles · showing ${total ? offset + 1 : 0}–${Math.min(end, total)}${res.loading ? ' · refreshing…' : ''}` : 'Loading…'}
            actions={res.loading && d ? <span className="small muted"><span className="spinner" /> Refreshing</span> : null}
          >
            <BattleTable
              rows={rows}
              pageSize={0}
              empty={activeCount || filters.includeSkirmishes === false ? 'No battles match these filters.' : 'No battles imported yet.'}
              sortKey={filters.sort}
              sortDir="desc"
              onSortChange={(key) => update({ sort: key })}
              disableLocalSort
            />
            <div className="row spread combat-pager">
              <span className="small muted">
                {total ? `Showing ${offset + 1}–${Math.min(end, total)} of ${fmtCount(total)} battles` : 'No rows'}
                {d ? ` · sorted by ${SORT_LABELS[filters.sort] ?? filters.sort}` : ''}
              </span>
              <div className="row">
                <button type="button" className="ghost" disabled={offset <= 0 || res.loading} onClick={() => update({ offset: Math.max(0, offset - limit) })}>← Prev</button>
                <button type="button" className="ghost" disabled={end >= total || res.loading} onClick={() => update({ offset: offset + limit })}>Next →</button>
              </div>
            </div>
            {!rows.length && !res.loading && (
              <div className="row" style={{ marginTop: 10 }}>
                {activeCount ? <button type="button" className="ghost" onClick={clear}>Reset to all battles</button> : <Link className="btn-link" to="/combat/import">Import a battle</Link>}
                {res.updatedAt ? <span className="small muted">Last updated {fmtTime(new Date(res.updatedAt).toISOString())}</span> : null}
              </div>
            )}
          </Card>
        </>
      )}
    </>
  )
}
