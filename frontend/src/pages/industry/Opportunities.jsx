import { useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { api, csvUrl, FORGE } from '../../api.js'
import { useApi, useRegions } from '../../hooks.js'
import { ago, isk, num, pct } from '../../format.js'
import { Card, ErrorBox, Loading, Price, RegionSelect, SortTable, TypeLink } from '../../components/ui.jsx'
import { Confidence, ProfileSelect } from './shared.jsx'

export default function IndustryOpportunities() {
  const regions = useRegions()
  const [search] = useSearchParams()
  const profiles = useApi(() => api.industry.profiles(), [])
  const [regionId, setRegionId] = useState(() => Number(search.get('region')) || FORGE)
  const [profileId, setProfileId] = useState('npc-max')
  const [categoryFilter, setCategoryFilter] = useState('all')
  const [sortBy, setSortBy] = useState('margin')
  const [limit, setLimit] = useState(100)
  const [refresh, setRefresh] = useState(0)
  const [recomputing, setRecomputing] = useState(false)
  const [msg, setMsg] = useState('')

  const categoryParam = categoryFilter === 'all' ? undefined : categoryFilter
  const data = useApi(() => api.industry.margin({ region: regionId, profile: profileId, sort: sortBy, limit, category: categoryParam }), [regionId, profileId, sortBy, limit, categoryFilter, refresh])
  const rows = data.data?.opportunities ?? []
  const categories = data.data?.categories ?? []
  const visibleRows = rows
  const best = visibleRows[0]

  const recompute = async () => {
    setRecomputing(true); setMsg('')
    try {
      await api.industry.margin({ region: regionId, profile: profileId, sort: sortBy, limit, category: categoryParam, recompute: 1 })
      setMsg('Ranking refreshed from current snapshots.')
      setRefresh((n) => n + 1)
    } catch (e) { setMsg(e.message) } finally { setRecomputing(false) }
  }

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Margins &amp; opportunities</h1>
          <p>
            Regularly buildable items ranked for a region and assumption profile: T1/T2/T3 ships (including capitals and supercapitals),
            T1/T2 modules, charges, drones, fighters, rigs, T3 subsystems, components, reaction products and structures. Faction, event,
            deadspace, officer and storyline items are excluded. Rows use a direct-material cost model, so treat them as a ranked screen;
            open the calculator for component expansion, invention and fee details.
          </p>
        </div>
      </div>

      <Card>
        <form className="controls" onSubmit={(e) => e.preventDefault()}>
          <RegionSelect label="Market region" regions={regions} value={regionId} onChange={(v) => setRegionId(v ?? FORGE)} onlyActive={false} />
          <ProfileSelect profiles={profiles.data?.profiles} value={profileId} onChange={setProfileId} />
          <label className="field">Rank by
            <select value={sortBy} onChange={(e) => setSortBy(e.target.value)}>
              <option value="margin">Margin %</option>
              <option value="roi">ROI %</option>
              <option value="profit">Profit per job</option>
              <option value="isk_per_hour">ISK per hour</option>
              <option value="confidence">Confidence</option>
            </select>
          </label>
          <label className="field">Category
            <select value={categoryFilter} onChange={(e) => setCategoryFilter(e.target.value)}>
              <option value="all">All regular categories</option>
              {categories.map((c) => <option key={c} value={c}>{c}</option>)}
            </select>
          </label>
          <label className="field">Limit<input type="number" min="10" max="500" step="10" value={limit} onChange={(e) => setLimit(Math.max(10, Math.min(500, Number(e.target.value) || 50)))} /></label>
          <button type="button" className="ghost" disabled={recomputing} onClick={recompute}>{recomputing ? 'Recomputing…' : 'Recompute ranking'}</button>
          <a className="btn-link" href={csvUrl('/industry/margin', { region: regionId, profile: profileId, sort: sortBy, limit, category: categoryParam })}>Export CSV</a>
        </form>
        {msg && <div className="small muted" style={{ marginTop: 8 }}>{msg}</div>}
      </Card>

      <ErrorBox error={data.error} />
      {data.loading && !data.data ? <Loading label="Ranking buildable items…" /> : data.data && (
        <>
          <div className="grid grid-4">
            <div className="stat"><div className="stat-label">Ranked rows</div><div className="stat-value">{num(visibleRows.length)}</div><div className="stat-sub">{profileId} · region {regionId}{categoryFilter !== 'all' ? ` · ${categoryFilter}` : ''}</div></div>
            <div className="stat"><div className="stat-label">Best {sortBy.replace('_', ' ')}</div><div className="stat-value" style={{ fontSize: 20 }}>{best ? (sortBy === 'margin' ? pct(best.margin_pct) : sortBy === 'roi' ? pct(best.roi_pct) : sortBy === 'confidence' ? `${Math.round(best.confidence)}%` : isk(best[sortBy] ?? best.margin_pct)) : '—'}</div><div className="stat-sub">{best ? <TypeLink id={best.type_id} name={best.type_name} size={16} /> : 'nothing available'}</div></div>
            <div className="stat"><div className="stat-label">Best profit per job</div><div className="stat-value">{best ? isk(visibleRows.reduce((m, r) => Math.max(m, r.profit_per_job), 0)) : '—'}</div><div className="stat-sub">highest in this result set</div></div>
            <div className="stat"><div className="stat-label">Last computed</div><div className="stat-value" style={{ fontSize: 16 }}>{rows[0]?.computed_at ? ago(rows[0].computed_at) : '—'}</div><div className="stat-sub">direct costs from latest snapshot</div></div>
          </div>

          <Card title="Ranked buildables" subtitle="Click an item for its market page; use the calculator link to inspect its full cost tree with the same assumptions.">
            <SortTable
              rows={visibleRows}
              rowKey={(r) => `${r.type_id}-${r.blueprint_type_id}`}
              initialSort={sortBy === 'profit' ? 'profit_per_job' : sortBy === 'margin' ? 'margin_pct' : sortBy === 'roi' ? 'roi_pct' : sortBy}
              pageSize={100}
              filterKey={(r) => r.type_name}
              filterPlaceholder="Filter by item name…"
              empty="No rows — run the sde job first, or recompute the ranking."
              columns={[
                { key: 'type_name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.type_name || `#${r.type_id}`} size={20} /> },
                { key: 'category_name', label: 'Category', render: (r) => r.category_name || '—', value: (r) => r.category_name || '' },
                { key: 'activity', label: 'Activity', render: (r) => r.activity },
                { key: 'unit_cost', label: 'Build cost', num: true, render: (r) => <Price value={r.unit_cost} /> },
                { key: 'sell_p5', label: 'Sell p5', num: true, render: (r) => <Price value={r.sell_p5} /> },
                { key: 'net_sell', label: 'Net sell', num: true, render: (r) => <Price value={r.net_sell} /> },
                { key: 'margin_pct', label: 'Margin', num: true, render: (r) => <span style={{ color: r.margin_pct >= 0 ? 'var(--good)' : 'var(--bad)' }}>{pct(r.margin_pct)}</span> },
                { key: 'roi_pct', label: 'ROI', num: true, render: (r) => pct(r.roi_pct) },
                { key: 'profit_per_job', label: 'Profit/job', num: true, render: (r) => isk(r.profit_per_job) },
                { key: 'capital', label: 'Capital', num: true, render: (r) => isk(r.capital) },
                { key: 'isk_per_hour', label: 'ISK/h', num: true, render: (r) => isk(r.isk_per_hour) },
                { key: 'confidence', label: 'Confidence', num: true, render: (r) => <Confidence value={r.confidence} /> },
                { key: 'coverage', label: 'Inputs', num: true, value: (r) => r.total_inputs ? r.priced_inputs / r.total_inputs : 0, render: (r) => `${r.priced_inputs}/${r.total_inputs}` },
                { key: 'open', label: '', sortable: false, render: (r) => <Link to={`/industry/calculator/${r.type_id}`} onClick={(e) => e.stopPropagation()}>Cost it →</Link> },
              ]}
            />
          </Card>
        </>
      )}
    </>
  )
}
