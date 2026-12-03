import { useMemo, useState } from 'react'
import { api } from '../api.js'
import { useApi, useHubs, useRegions } from '../hooks.js'
import { isk, num } from '../format.js'
import TypeSearch from '../components/TypeSearch.jsx'
import { Card, Delta, ErrorBox, Loading, Price, RegionSelect, SortTable, Stat, TypeLink } from '../components/ui.jsx'
import { confidenceBand, marketSignal } from '../features.js'

function median(values) {
  if (!values.length) return 0
  const s = [...values].sort((a, b) => a - b)
  const mid = Math.floor(s.length / 2)
  return s.length % 2 ? s[mid] : (s[mid - 1] + s[mid]) / 2
}

function Confidence({ value }) {
  const band = confidenceBand(value)
  return (
    <span className="row" style={{ gap: 6, justifyContent: 'flex-start' }}>
      <span className="pill">{band.label}</span>
      <span className={`meter ${band.level}`} aria-label={`Confidence ${Math.round(value)}%`}>
        <i style={{ width: `${Math.max(0, Math.min(100, value))}%` }} />
      </span>
      <span className="conf small muted">{Math.round(value)}%</span>
    </span>
  )
}

export default function CrossMarket() {
  const regions = useRegions()
  const hubs = useHubs()
  const [regionId, setRegionId] = useState(10000002)
  const [hubId, setHubId] = useState(60003760)
  const [minGap, setMinGap] = useState(2)
  const [limit, setLimit] = useState(25)
  const [typeId, setTypeId] = useState(null)

  const data = useApi(
    () => (regionId ? api.crossMarketGaps({ regionId, hubId, minGap, limit, sinceDays: 2 }) : Promise.resolve(null)),
    [regionId, hubId, minGap, limit],
  )
  const detail = useApi(
    () => (typeId && regionId ? api.crossMarketGap({ typeId, regionId, hubId }) : Promise.resolve(null)),
    [typeId, regionId, hubId],
  )

  const types = data.data?.types ?? {}
  const rows = useMemo(() => data.data?.gaps ?? [], [data.data])
  const name = (id) => types[id]?.name ?? `#${id}`

  const stats = useMemo(() => {
    if (!rows.length) return { bestGap: null, bestConfidence: null, median: null }
    const bestGap = rows.reduce((best, r) => (!best || r.gap_pct > best.gap_pct ? r : best), null)
    const bestConfidence = rows.reduce((best, r) => (!best || r.confidence > best.confidence ? r : best), null)
    return {
      bestGap,
      bestConfidence,
      median: median(rows.map((r) => r.confidence)),
    }
  }, [rows])

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Cross-market gaps</h1>
          <p>
            Compare the sell book in a region against a trade hub station. A positive gap means the item is cheaper in the region, so buy the hub and sell the region; the gap is shown before fees and must beat about 3.4% sales tax plus 1.5% broker fee to be worth hauling.
          </p>
        </div>
      </div>

      <Card>
        <form className="controls" onSubmit={(e) => e.preventDefault()}>
          <RegionSelect label="Sell region" regions={regions} value={regionId} onChange={(v) => setRegionId(v ?? regions[0]?.region_id ?? null)} />
          <label className="field">Hub
            <select value={hubId} onChange={(e) => setHubId(Number(e.target.value))}>
              {hubs.map((h) => <option key={h.station_id} value={h.station_id}>{h.short}</option>)}
            </select>
          </label>
          <label className="field">Min gap %<input type="number" min="0" step="0.1" value={minGap} onChange={(e) => setMinGap(e.target.valueAsNumber)} /></label>
          <label className="field">Limit<input type="number" min="1" max="100" step="1" value={limit} onChange={(e) => setLimit(e.target.valueAsNumber)} /></label>
          <TypeSearch onSelect={(t) => setTypeId(t.type_id)} placeholder="Check one item…" />
        </form>
      </Card>

      <ErrorBox error={data.error} />
      {data.loading && !data.data ? <Loading label="Scanning gaps…" /> : (
        <>
          <div className="grid grid-4">
            <Stat label="Gaps found" value={num(rows.length)} sub={`last 2 days · ${data.data ? regions.find((r) => r.region_id === data.data.region_id)?.name ?? data.data.region_id : '—'} vs ${hubs.find((h) => h.station_id === hubId)?.short ?? hubId}`} />
            <Stat label="Best gap" value={stats.bestGap ? <Delta value={stats.bestGap.gap_pct} goodUp /> : '—'} sub={stats.bestGap ? name(stats.bestGap.type_id) : 'nothing above the threshold'} />
            <Stat label="Best confidence" value={stats.bestConfidence ? <Confidence value={stats.bestConfidence.confidence} /> : '—'} sub="of the gaps returned" />
            <Stat label="Median confidence" value={stats.median !== null ? `${stats.median.toFixed(0)}%` : '—'} sub="median of returned rows" />
          </div>

          {data.data && (
            <Card
              title={`Strongest gaps · ${regions.find((r) => r.region_id === data.data.region_id)?.name ?? data.data.region_id} vs ${hubs.find((h) => h.station_id === hubId)?.short ?? hubId}`}
              subtitle={`${data.data.count} gaps at or above ${data.data.min_gap_pct}% from the last 2 days. Order books move daily; these are snapshot-based and include fees, but not haul cost.`}
            >
              <SortTable
                rows={rows}
                rowKey={(r) => r.type_id}
                initialSort="confidence"
                pageSize={50}
                filterKey={(r) => name(r.type_id)}
                empty="No gaps with these filters."
                columns={[
                  { key: 'type_id', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={name(r.type_id)} size={20} /> },
                  { key: 'region_price', label: 'Region price', num: true, render: (r) => <Price value={r.region_price} /> },
                  { key: 'hub_price', label: 'Hub price', num: true, render: (r) => <Price value={r.hub_price} /> },
                  { key: 'gap_pct', label: 'Gap', num: true, render: (r) => <Delta value={r.gap_pct} goodUp /> },
                  { key: 'confidence', label: 'Confidence', num: true, render: (r) => <Confidence value={r.confidence} /> },
                  { key: 'profit_unit', label: 'Profit/unit', num: true, render: (r) => isk(r.profit_unit) },
                  { key: 'region_volume', label: 'Region volume', num: true, render: (r) => num(r.region_volume) },
                  { key: 'hub_volume', label: 'Hub volume', num: true, render: (r) => num(r.hub_volume) },
                ]}
              />
            </Card>
          )}

          {typeId && detail.data && (
            <Card
              title={<TypeLink id={typeId} name={name(typeId)} size={36} />}
              subtitle={`${detail.data.region.name} vs ${detail.data.hub.short} · snapshot ${detail.data.gap.snapshot_day} · fees included, haul cost not`}
            >
              <div className="detail-grid">
                <div>
                  <div className="stat-label">Region price</div>
                  <div className="stat-value"><Price value={detail.data.gap.region_price} digits={2} /></div>
                </div>
                <div>
                  <div className="stat-label">Hub price</div>
                  <div className="stat-value"><Price value={detail.data.gap.hub_price} digits={2} /></div>
                </div>
                <div>
                  <div className="stat-label">Gap</div>
                  <div className="stat-value"><Delta value={detail.data.gap.gap_pct} goodUp /></div>
                </div>
                <div>
                  <div className="stat-label">Profit/unit</div>
                  <div className={`signal ${marketSignal(detail.data.gap.gap_pct, detail.data.gap.profit_unit).cls}`}>{isk(detail.data.gap.profit_unit)}</div>
                </div>
                <div>
                  <div className="stat-label">Confidence</div>
                  <div className="row" style={{ gap: 8 }}><Confidence value={detail.data.gap.confidence} /></div>
                </div>
                <div>
                  <div className="stat-label">Signal</div>
                  <div className={`signal ${marketSignal(detail.data.gap.gap_pct, detail.data.gap.profit_unit).cls}`}>
                    {marketSignal(detail.data.gap.gap_pct, detail.data.gap.profit_unit).label}
                  </div>
                </div>
                <div>
                  <div className="stat-label">Region volume</div>
                  <div className="stat-value">{num(detail.data.gap.region_volume)}</div>
                </div>
                <div>
                  <div className="stat-label">Hub volume</div>
                  <div className="stat-value">{num(detail.data.gap.hub_volume)}</div>
                </div>
              </div>
              <div className="small muted" style={{ marginTop: 12 }}>
                Region orders {detail.data.gap.region_orders} · hub orders {detail.data.gap.hub_orders}. Units are the buy+sell depth summed from the live snapshots, not fillable volume.
              </div>
            </Card>
          )}
          {typeId && detail.loading && !detail.data && <Loading label="Reading live gap…" />}
          {typeId && detail.error && <ErrorBox error={detail.error} />}
        </>
      )}
      <div className="small muted" style={{ margin: '-8px 2px 0' }}>
        Snapshot-based comparison of the two order books; it includes sales tax and broker fee but not the cost of hauling, time, or contract income. Check live prices before buying.
      </div>
    </>
  )
}