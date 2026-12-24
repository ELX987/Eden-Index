import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { CartesianGrid, Line, LineChart, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api } from '../api.js'
import { useApi, useRegions, useTypeNames } from '../hooks.js'
import { isk, num, pct } from '../format.js'
import TypeSearch from '../components/TypeSearch.jsx'
import { Card, ChartTooltip, Delta, Empty, ErrorBox, Loading, RegionSelect, Seg, SortTable } from '../components/ui.jsx'
import { confidenceBand } from '../features.js'

function ConfidenceMeter({ value }) {
  const band = confidenceBand(value)
  return (
    <div className="row" style={{ gap: 6 }}>
      <span className="pill">{band.label}</span>
      <span className={`meter ${band.level}`} aria-label={`Confidence ${Math.round(value)}%`}>
        <i style={{ width: `${Math.max(0, Math.min(100, value))}%` }} />
      </span>
      <span className="conf small muted">{Math.round(value)}%</span>
    </div>
  )
}

function PredictionDetail({ p, name }) {
  const band = confidenceBand(p.confidence)
  return (
    <Card
      title={<Link to={`/item/${p.type_id}`}>{name ?? `#${p.type_id}`}</Link>}
      subtitle={`${p.method ?? 'damped-holt'} forecast · as of ${p.as_of?.slice(0, 10) ?? '—'} · 30-day horizon · history ${p.history_days} days`}
    >
      <div className="detail-grid">
        <div>
          <div className="stat-label">Current sell p5</div>
          <div className="stat-value"><span className="conf">{isk(p.current_sell_p5)}</span></div>
        </div>
        <div>
          <div className="stat-label">Predicted average · 30d</div>
          <div className="stat-value"><span className="conf">{isk(p.predicted_avg)}</span> <Delta value={p.vs_current_pct} goodUp /></div>
        </div>
        <div>
          <div className="stat-label">Predicted sell p5</div>
          <div className="stat-value"><span className="conf">{isk(p.predicted_sell_p5)}</span></div>
        </div>
        <div>
          <div className="stat-label">Predicted buy max</div>
          <div className="stat-value"><span className="conf">{isk(p.predicted_buy_max)}</span></div>
        </div>
        <div>
          <div className="stat-label">80% range</div>
          <div className="stat-value"><span className="conf">{isk(p.low_80)} – {isk(p.high_80)}</span></div>
        </div>
        <div>
          <div className="stat-label">95% range</div>
          <div className="stat-value"><span className="conf">{isk(p.low_95)} – {isk(p.high_95)}</span></div>
        </div>
        <div>
          <div className="stat-label">Confidence</div>
          <div className="row" style={{ gap: 8 }}><ConfidenceMeter value={p.confidence} /></div>
        </div>
        <div>
          <div className="stat-label">Predicted volume / day</div>
          <div className="stat-value"><span className="conf">{num(p.predicted_volume)}</span></div>
        </div>
        <div>
          <div className="stat-label">History days</div>
          <div className="stat-value"><span className="conf">{num(p.history_days)}</span></div>
        </div>
        <div>
          <div className="stat-label">Confidence level</div>
          <div className={`signal ${band.level === 'high' ? 'good' : 'flat'}`}>{band.label}</div>
        </div>
      </div>
      <div className="small muted" style={{ marginTop: 12 }}>
        The forecast is a separate 30-day estimate fitted to the last 90 days of ESI trade history. Ranges are model intervals, not a promise.
      </div>
      {(p.best_buy_region_id > 0 || (p.regional_gaps?.length ?? 0) > 0) && (
        <div style={{ marginTop: 18 }}>
          <div className="row spread" style={{ alignItems: 'baseline' }}>
            <h3 style={{ margin: 0 }}>Cross-region gap</h3>
            <span className="small muted">current live regional spread · forecast vs the cheapest region</span>
          </div>
          <div className="detail-grid" style={{ marginTop: 8 }}>
            <div>
              <div className="stat-label">Best buy · cheapest</div>
              <div className="stat-value"><span className="conf">{isk(p.best_buy_price)}</span></div>
              <div className="small muted">{p.best_buy_region_name || `Region #${p.best_buy_region_id}`}</div>
            </div>
            <div>
              <div className="stat-label">Best sell · priciest</div>
              <div className="stat-value"><span className="conf">{isk(p.best_sell_price)}</span></div>
              <div className="small muted">{p.best_sell_region_name || `Region #${p.best_sell_region_id}`}</div>
            </div>
            <div>
              <div className="stat-label">Current gap</div>
              <div className="stat-value"><Delta value={p.cross_region_gap_pct} goodUp /></div>
            </div>
            <div>
              <div className="stat-label">Predicted gap</div>
              <div className="stat-value"><Delta value={p.predicted_gap_pct} goodUp /></div>
            </div>
          </div>
          {p.regional_gaps?.length > 0 && (
            <div className="table-wrap" style={{ marginTop: 10 }}>
              <table>
                <thead>
                  <tr><th>Region</th><th className="num">Sell p5</th><th className="num">vs current</th></tr>
                </thead>
                <tbody>
                  {p.regional_gaps.map((g) => (
                    <tr key={g.region_id}>
                      <td className="name">{g.region_name || `Region #${g.region_id}`}</td>
                      <td className="num">{isk(g.sell_p5)}</td>
                      <td className="num"><Delta value={g.vs_current_pct} /></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <div className="small muted" style={{ marginTop: 8 }}>
            Current gap is the live spread between the cheapest and most expensive regional sell prices{p.cross_region_gap_pct != null ? ` (${pct(p.cross_region_gap_pct, 1)})` : ''}. The predicted gap compares this region&apos;s 30-day forecast sell price with the cheapest current region.
          </div>
        </div>
      )}
    </Card>
  )
}

function PriceChart({ rows, predictedAvg }) {
  const data = rows.filter((r) => r.average > 0)
  return (
    <ResponsiveContainer width="100%" height={260}>
      <LineChart data={data} margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
        <CartesianGrid stroke="var(--border)" vertical={false} />
        <XAxis dataKey="day" tickFormatter={(d) => (d ? d.slice(5) : '')} stroke="var(--text-muted)" fontSize={11} minTickGap={32} />
        <YAxis domain={['auto', 'auto']} stroke="var(--text-muted)" fontSize={11} width={56} />
        <ReferenceLine y={predictedAvg} stroke="var(--accent)" strokeDasharray="4 3" label={{ value: 'predicted avg', fill: 'var(--accent)', fontSize: 11, position: 'top' }} />
        <Tooltip content={<ChartTooltip />} />
        <Line dataKey="average" name="Average price" stroke="var(--series-1)" strokeWidth={2} dot={false} activeDot={{ r: 3 }} />
      </LineChart>
    </ResponsiveContainer>
  )
}

function Forecast({ regions, regionId, setRegionId }) {
  const [typeId, setTypeId] = useState(null)
  const region = regionId || 10000002
  const history = useApi(() => (typeId ? api.history(typeId, { regions: region, days: 90 }) : Promise.resolve(null)), [typeId, region])
  const forecast = useApi(() => (typeId ? api.prediction(typeId, region) : Promise.resolve(null)), [typeId, region])
  const names = useTypeNames(typeId ? [typeId] : [])
  const p = forecast.data
  const rows = history.data?.rows ?? []

  return (
    <>
      <Card>
        <form className="controls" onSubmit={(e) => e.preventDefault()}>
          <TypeSearch onSelect={(t) => setTypeId(t.type_id)} placeholder="Pick an item to forecast…" />
          <RegionSelect label="Region" regions={regions} value={region} onChange={(v) => setRegionId(v ?? 10000002)} />
        </form>
      </Card>

      {typeId && forecast.loading && !p && <Loading label="Fitting the forecast…" />}
      {typeId && forecast.error && <ErrorBox error={forecast.error} />}
      {typeId && p && (
        <Card
          title={<Link to={`/item/${typeId}`}>{names[typeId] ?? p.type_name ?? `Item ${typeId}`}</Link>}
          subtitle="Current sell price, 30-day average forecast, intervals and the historical price series it was fitted to."
        >
          <PredictionDetail p={p} name={names[typeId] ?? p.type_name} />
          <Card title="Price history" subtitle="Last 90 days from ESI trade history. The dashed line is the 30-day forecast average, which is not part of the history.">
            {rows.length ? <PriceChart rows={rows} predictedAvg={p.predicted_avg} /> : <Empty>No trade history for this item in this region yet.</Empty>}
          </Card>
          <div className="small muted" style={{ marginTop: 12 }}>
            History window: {rows.length ? `${rows[0].day} → ${rows[rows.length - 1].day}` : '—'} · {rows.length} days. The forecast is a separate 30-day estimate from the same series.
          </div>
        </Card>
      )}
      {!typeId && <div className="empty">Pick an item above to see its 30-day forecast.</div>}
    </>
  )
}

export default function Prediction() {
  const { typeId, regionId } = useParams()
  const region = regionId || 10000002
  const regions = useRegions()
  const names = useTypeNames(typeId ? [Number(typeId)] : [])
  const detail = useApi(() => (typeId ? api.prediction(typeId, region) : Promise.resolve(null)), [typeId, region])
  const [tab, setTab] = useState('forecast')
  const [selectedRegion, setSelectedRegion] = useState(10000002)
  const [minConfidence, setMinConfidence] = useState(0)
  const top = useApi(
    () => (typeId ? Promise.resolve(null) : api.predictions({ regionId: selectedRegion || undefined, minConfidence, limit: 100 })),
    [typeId, selectedRegion, minConfidence],
  )

  if (typeId) {
    return (
      <>
        <div className="page-head">
          <div className="crumbs"><Link to="/prediction">Price forecast</Link> <span>/</span> <Link to={`/item/${typeId}`}>{names[Number(typeId)] ?? `Item ${typeId}`}</Link></div>
          <div className="row"><Link className="btn-link" to="/prediction">← All forecasts</Link></div>
        </div>
        <ErrorBox error={detail.error} />
        {detail.loading && !detail.data ? <Loading label="Fitting the forecast…" /> : (
          detail.data
            ? <PredictionDetail p={detail.data} name={names[Number(typeId)]} />
            : <Empty>No forecast is available for this item and region yet.</Empty>
        )}
      </>
    )
  }

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Price forecast</h1>
          <p>Thirty-day Holt-trend estimates for every item with enough trade history, with 80% and 95% model intervals. No confidence cutoff is applied when the forecasts are calculated; the confidence score is shown so you can judge each one. Pick an item to fit a forecast, or review the predictions stored for a region.</p>
        </div>
      </div>

      <Card>
        <Seg value={tab} onChange={setTab} options={[['forecast', 'Forecast'], ['top', 'Top predictions']]} />
      </Card>

      {tab === 'forecast'
        ? <Forecast regions={regions} regionId={selectedRegion} setRegionId={setSelectedRegion} />
        : (
          <>
            <Card>
              <form className="controls" onSubmit={(e) => e.preventDefault()}>
                <RegionSelect label="Region" regions={regions} value={selectedRegion || ''} includeEmpty emptyLabel="All regions" onChange={(v) => setSelectedRegion(v)} />
                <label className="field">Min confidence<input type="number" min="0" max="100" step="1" value={minConfidence} onChange={(e) => setMinConfidence(Number(e.target.value))} /></label>
              </form>
            </Card>
            <ErrorBox error={top.error} />
            {top.loading && !top.data ? <Loading label="Loading predictions…" /> : (
              <Card
                title="Top predictions"
                subtitle="Stored 30-day forecasts, highest confidence first. Use the Forecast tab for a single item with its history and intervals."
              >
                <SortTable
                  rows={top.data?.predictions ?? []}
                  rowKey={(p) => `${p.type_id}-${p.region_id}`}
                  initialSort="confidence"
                  pageSize={50}
                  filterKey={(p) => p.type_name || `#${p.type_id}`}
                  empty="No predictions yet. Open the Forecast tab to create one."
                  columns={[
                    { key: 'item', label: 'Item', className: 'name', render: (p) => <Link to={`/prediction/${p.type_id}/${p.region_id}`}>{p.type_name || `#${p.type_id}`}</Link> },
                    { key: 'region', label: 'Region', render: (p) => regions.find((r) => r.region_id === p.region_id)?.name ?? p.region_id },
                    { key: 'predicted_avg', label: 'Predicted avg', num: true, render: (p) => <Link to={`/prediction/${p.type_id}/${p.region_id}`}>{isk(p.predicted_avg)}</Link> },
                    { key: 'range80', label: '80% range', num: true, render: (p) => <span className="conf">{isk(p.low_80)} – {isk(p.high_80)}</span> },
                    { key: 'range95', label: '95% range', num: true, render: (p) => <span className="conf">{isk(p.low_95)} – {isk(p.high_95)}</span> },
                    { key: 'confidence', label: 'Confidence', num: true, render: (p) => <ConfidenceMeter value={p.confidence} /> },
                    { key: 'cross_region_gap_pct', label: 'Region gap', num: true, render: (p) => (p.cross_region_gap_pct ? <Delta value={p.cross_region_gap_pct} goodUp /> : '—') },
                    { key: 'predicted_volume', label: 'Volume / day', num: true, render: (p) => num(p.predicted_volume) },
                  ]}
                />
              </Card>
            )}
          </>
        )}
    </>
  )
}