import { Link } from 'react-router-dom'
import { api } from '../../api.js'
import { useApi } from '../../hooks.js'
import { Card, ErrorBox, Loading, SortTable, Stat } from '../../components/ui.jsx'
import {
  BattleTable,
  CombatSubNav,
  ImpactBadge,
  JobStatusPill,
  Warnings,
  fmtCount,
  fmtIsk,
  fmtTime,
  sourceLabel,
} from './shared.jsx'

function rollupCount(rows) {
  if (Array.isArray(rows)) return rows.length
  return rows
}

function progressText(job) {
  const p = Number(job?.progress)
  if (!Number.isFinite(p)) return ''
  const pct = p <= 1 ? p * 100 : p
  return `${Math.round(Math.max(0, Math.min(100, pct)))}%`
}

export default function CombatOverview() {
  const res = useApi((signal) => api.combat.overview({ window: 30 }, signal), [], { pollMs: 60000 })
  const d = res.data
  const t = d?.totals ?? {}
  const recentBattles = Array.isArray(d?.recent_battles) ? d.recent_battles : []
  const topRegions = Array.isArray(d?.top_regions) ? d.top_regions : []
  const recentImports = Array.isArray(d?.recent_imports) ? d.recent_imports : []
  const warnings = Array.isArray(d?.warnings) ? d.warnings : []
  const insurance = d?.insurance ?? {}
  const rollup = d?.rollup ?? {}

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Combat &amp; battle intelligence</h1>
          <p>
            Imported battle clusters and killmail activity valued against regional markets, with insurance-adjusted net losses,
            replacement demand and regional absorption context. Public data only, no login.
          </p>
        </div>
        <div className="controls">
          <Link className="btn-link" to="/combat/battles">Browse battles</Link>
          <Link className="btn-link primary" to="/combat/import">Import battle</Link>
        </div>
      </div>
      <CombatSubNav />

      <ErrorBox error={res.error} />
      {res.loading && !d ? <Loading label="Loading combat overview…" /> : d && (
        <>
          <div className="grid grid-6">
            <Stat label="Battles" value={fmtCount(t.battles)} sub={`${fmtCount(t.regions_with_battles)} regions with battles`} />
            <Stat label="Kills" value={fmtCount(t.kills)} sub={`${fmtCount(t.imported_killmails)} imported killmails`} />
            <Stat label="ISK destroyed" value={fmtIsk(t.destroyed_isk)} sub={`dropped ${fmtIsk(t.dropped_isk)}`} />
            <Stat label="ISK dropped" value={fmtIsk(t.dropped_isk)} sub="loot surviving destruction" />
            <Stat label="Replacement demand" value={fmtIsk(t.replacement_demand_isk)} sub="hulls and fits to replace" />
            <Stat label="Imported killmails" value={fmtCount(t.imported_killmails)} sub={`as of ${fmtTime(d.as_of)}`} />
          </div>

          <Warnings warnings={warnings} />

          {!t.battles && !recentBattles.length && (
            <div className="notice">
              No battles have been imported yet. Start on the <Link to="/combat/import">Import</Link> page with a battle URL, killmail IDs, or a killmail CSV.
            </div>
          )}

          <Card
            title="Recent battles"
            subtitle="Latest imported battle clusters, newest first."
            actions={<Link to="/combat/battles">All battles →</Link>}
          >
            <BattleTable rows={recentBattles} compact pageSize={10} empty="No battles imported yet." />
          </Card>

          <div className="grid grid-2">
            <Card
              title="Top regions"
              subtitle="Regions ranked by combat impact in imported battles."
              actions={<Link to="/combat/battles">Find battles →</Link>}
            >
              <SortTable
                rows={topRegions}
                rowKey={(r) => r.region_id}
                initialSort="max_impact"
                pageSize={12}
                empty="No regional battle activity yet."
                columns={[
                  {
                    key: 'region_name',
                    label: 'Region',
                    className: 'name',
                    render: (r) => <Link to={`/regions/${r.region_id}`}>{r.region_name || `Region #${r.region_id}`}</Link>,
                  },
                  { key: 'battles', label: 'Battles', num: true, render: (r) => fmtCount(r.battles) },
                  { key: 'kills', label: 'Kills', num: true, render: (r) => fmtCount(r.kills) },
                  { key: 'isk_destroyed', label: 'Destroyed', num: true, render: (r) => fmtIsk(r.isk_destroyed) },
                  { key: 'max_impact', label: 'Max impact', num: true, render: (r) => <ImpactBadge score={r.max_impact} showMeter={false} /> },
                  {
                    key: 'open',
                    label: '',
                    sortable: false,
                    render: (r) => <Link to={`/combat/battles?region=${r.region_id}`}>Battles →</Link>,
                  },
                ]}
              />
            </Card>

            <Card
              title="Recent imports"
              subtitle="Import jobs and their outcome."
              actions={<Link to="/combat/import">New import →</Link>}
            >
              <SortTable
                rows={recentImports}
                rowKey={(j) => j.job_id ?? `${j.requested_at}-${j.reference}`}
                initialSort="requested_at"
                initialDir="desc"
                pageSize={12}
                empty="No import jobs recorded yet."
                columns={[
                  {
                    key: 'reference',
                    label: 'Import',
                    className: 'name',
                    value: (j) => j.title || j.reference || j.job_id || '',
                    render: (j) => (
                      <span className="combat-import-cell">
                        <span>{j.title || j.reference || j.job_id || 'Import job'}</span>
                        <span className="small muted">{sourceLabel(j.source)}{j.killmail_count != null ? ` · ${fmtCount(j.killmail_count)} killmails` : ''}{progressText(j) ? ` · ${progressText(j)}` : ''}</span>
                      </span>
                    ),
                  },
                  {
                    key: 'status',
                    label: 'Status',
                    value: (j) => j.status ?? '',
                    render: (j) => (
                      <span title={j.error || (Array.isArray(j.warnings) && j.warnings.length ? j.warnings.join(' · ') : undefined)}>
                        <JobStatusPill status={j.status} />
                      </span>
                    ),
                  },
                  { key: 'requested_at', label: 'Requested', render: (j) => fmtTime(j.requested_at) },
                  {
                    key: 'result',
                    label: 'Result',
                    sortable: false,
                    render: (j) => (j.result_battle_id ? <Link to={`/combat/battles/${j.result_battle_id}`}>Battle #{j.result_battle_id} →</Link> : <span className="muted">{j.error ? 'failed' : '—'}</span>),
                  },
                ]}
              />
            </Card>
          </div>

          <div className="grid grid-2">
            <Card title="Insurance reference" subtitle="Ship insurance payouts used for insurance-adjusted net loss estimates.">
              <div className="grid grid-3">
                <Stat label="Ship types" value={fmtCount(insurance.types)} sub="insured hull types" />
                <Stat label="Fetched" value={insurance.fetched_at ? fmtTime(insurance.fetched_at) : '—'} sub={insurance.stale ? 'stale — refresh pending' : 'fresh'} />
                <Stat
                  label="Status"
                  value={insurance.stale ? <span className="pill failed">stale</span> : <span className="pill ok">fresh</span>}
                  sub="insurance table"
                />
              </div>
            </Card>
            <Card title="Daily rollups" subtitle="Regional combat rollups behind the series and baselines.">
              <div className="grid grid-3">
                <Stat label="Rollup rows" value={fmtCount(rollupCount(rollup.rows))} sub="stored regional days" />
                <Stat label="Latest day" value={rollup.latest_day || '—'} sub="most recent rollup" />
                <Stat label="As of" value={fmtTime(d.as_of)} sub="overview snapshot" />
              </div>
            </Card>
          </div>
        </>
      )}
    </>
  )
}
