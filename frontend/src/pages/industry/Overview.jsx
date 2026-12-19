import { useState } from 'react'
import { Link } from 'react-router-dom'
import { api, FORGE } from '../../api.js'
import { useApi, useRegions } from '../../hooks.js'
import { ago, isk, num, pct } from '../../format.js'
import { Card, ErrorBox, Loading, Price, RegionSelect, SortTable, TypeLink } from '../../components/ui.jsx'
import { Confidence, IndustryGate, ProfileSelect } from './shared.jsx'

function OppTable({ title, subtitle, rows }) {
  return (
    <Card title={title} subtitle={subtitle}>
      <SortTable
        rows={rows ?? []}
        rowKey={(r) => `${r.type_id}-${r.blueprint_type_id}`}
        initialSort="margin_pct"
        pageSize={20}
        empty="No ranked buildables yet."
        columns={[
          { key: 'type_name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.type_name || `#${r.type_id}`} size={20} /> },
          { key: 'unit_cost', label: 'Build cost', num: true, render: (r) => <Price value={r.unit_cost} /> },
          { key: 'sell_p5', label: 'Sell p5', num: true, render: (r) => <Price value={r.sell_p5} /> },
          { key: 'margin_pct', label: 'Margin', num: true, render: (r) => <span style={{ color: r.margin_pct >= 0 ? 'var(--good)' : 'var(--bad)' }}>{pct(r.margin_pct)}</span> },
          { key: 'roi_pct', label: 'ROI', num: true, render: (r) => pct(r.roi_pct) },
          { key: 'profit_per_job', label: 'Profit/job', num: true, render: (r) => isk(r.profit_per_job) },
          { key: 'isk_per_hour', label: 'ISK/h', num: true, render: (r) => isk(r.isk_per_hour) },
          { key: 'confidence', label: 'Confidence', num: true, render: (r) => <Confidence value={r.confidence} /> },
        ]}
      />
    </Card>
  )
}

export default function IndustryOverview() {
  const regions = useRegions()
  const [regionId, setRegionId] = useState(FORGE)
  const [profileId, setProfileId] = useState('npc-max')
  const profiles = useApi(() => api.industry.profiles(), [])
  const ov = useApi(() => api.industry.overview({ region: regionId, profile: profileId, limit: 15 }), [regionId, profileId])
  const d = ov.data
  const best = d?.best_roi?.[0]

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Industry intelligence</h1>
          <p>
            Build costs, job fees, invention estimates and margins from CCP&apos;s static data export and live Eden Index order books.
            Rankings use a transparent direct-material cost model; the calculator can expand components, compare build vs buy and model research value.
          </p>
        </div>
      </div>

      <Card>
        <form className="controls" onSubmit={(e) => e.preventDefault()}>
          <RegionSelect label="Market region" regions={regions} value={regionId} onChange={(v) => setRegionId(v ?? FORGE)} onlyActive={false} />
          <ProfileSelect profiles={profiles.data?.profiles} value={profileId} onChange={setProfileId} />
          <Link className="btn-link primary" to="/industry/calculator">Open cost calculator</Link>
          <Link className="btn-link" to="/industry/opportunities">All opportunities</Link>
        </form>
      </Card>

      <ErrorBox error={ov.error} />
      {ov.loading && !d ? <Loading label="Loading industry overview…" /> : d && (
        <IndustryGate sde={d.sde}>
          <div className="grid grid-4">
            <div className="stat">
              <div className="stat-label">SDE build</div>
              <div className="stat-value" style={{ fontSize: 16 }}>{d.sde?.import?.build || 'not imported'}</div>
              <div className="stat-sub">{d.sde?.import ? `${num(d.sde.import.blueprint_count)} blueprints · ${num(d.sde.import.recipe_count)} recipes` : 'run the sde job to load recipes'}</div>
            </div>
            <div className="stat">
              <div className="stat-label">Recipe types</div>
              <div className="stat-value">{num(d.sde?.import?.type_count ?? 0)}</div>
              <div className="stat-sub">imported {d.sde?.import ? ago(d.sde.import.imported_at) : '—'}</div>
            </div>
            <div className="stat">
              <div className="stat-label">Cost indices</div>
              <div className="stat-value">{num(d.system_index?.rows ?? 0)}</div>
              <div className="stat-sub">{d.system_index?.fetched_at ? `updated ${ago(d.system_index.fetched_at)}` : 'run the industry job for live SCI'}</div>
            </div>
            <div className="stat">
              <div className="stat-label">Best margin opportunity</div>
              <div className="stat-value" style={{ fontSize: 18 }}>{best ? pct(best.margin_pct) : '—'}</div>
              <div className="stat-sub">{best ? <TypeLink id={best.type_id} name={best.type_name || `#${best.type_id}`} size={16} /> : 'no ranked rows yet'}</div>
            </div>
          </div>

          <div className="grid grid-3 ind-links">
            <Link to="/industry/calculator" className="card ind-link"><h2>Cost calculator</h2><p>Full cost breakdown, editable ME/TE/skills/structure/fees, build-vs-buy tree, margin, history and sensitivities.</p></Link>
            <Link to="/industry/opportunities" className="card ind-link"><h2>Margins &amp; opportunities</h2><p>Rank buildable items by margin, ROI, profit per job or ISK/hour for a region and assumption profile.</p></Link>
            <Link to="/industry/blueprints" className="card ind-link"><h2>Blueprints &amp; BPCs</h2><p>Recipe explorer and a conservative model for blueprint copy value, replacement cost and research premium.</p></Link>
            <Link to="/industry/plans" className="card ind-link"><h2>Production plans</h2><p>Shopping list, job count, build time, budget and deadline checks for a target quantity.</p></Link>
          </div>

          <OppTable title="Top margins" subtitle={`${profileId} · ${regions.find((r) => r.region_id === regionId)?.name ?? regionId} · direct material cost model`} rows={d.top_margin} />
          <OppTable title="Top ROI" subtitle="Profit per job divided by job capital; small cheap items can dominate this view." rows={d.top_roi} />
          <OppTable title="Top profit per job" subtitle="Best absolute ISK opportunity per production job." rows={d.top_profit} />
        </IndustryGate>
      )}
    </>
  )
}
