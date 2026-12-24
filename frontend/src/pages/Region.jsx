import { Link, useParams } from 'react-router-dom'
import { CartesianGrid, Line, LineChart, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api, FORGE, PLEX_REGION } from '../api.js'
import { useApi, usePersistentState, useRegions } from '../hooks.js'
import { ago, isk, monthLabel, num } from '../format.js'
import { Card, ChartTooltip, Delta, ErrorBox, Loading, SortTable, SpacePill, Stat, TypeLink } from '../components/ui.jsx'
import PeriodSelect from '../components/PeriodSelect.jsx'
import { RegionCombatPanel } from './combat/shared.jsx'
import { m3, periodWord, share, units } from '../trade.js'

export default function Region() {
  const id = Number(useParams().id)
  const regions = useRegions()
  const r = regions.find((x) => x.region_id === id)
  const index = useApi(() => api.index({ months: 12 }), [])
  const movers = useApi(() => api.movers({ region: id, limit: 10 }), [id])
  const isRef = id === FORGE
  const isPlex = id === PLEX_REGION
  const industry = useApi(() => api.industry.region({ region: id, profile: 'npc-max' }), [id])
  const imports = useApi(() => (isRef || isPlex ? Promise.resolve(null) : api.arbitrage({ from: FORGE, to: id, mode: 'list', min_margin: 15, limit: 25 })), [id])
  const exports = useApi(() => (isRef || isPlex ? Promise.resolve(null) : api.arbitrage({ from: id, to: FORGE, mode: 'instant', min_margin: 5, limit: 25 })), [id])
  const [period, setPeriod] = usePersistentState('regions.period', 'month')
  const trade = useApi(() => api.regionTrade(period), [period])
  const tr = trade.data?.regions?.find((x) => x.region_id === id)
  const supply = trade.data?.money_supply?.total_isk
  const merTrade = r ? trade.data?.mer?.by_region?.[r.name] : null
  const ri = index.data?.regions?.find((x) => x.region_id === id)
  const series = (ri?.series ?? []).filter((p) => p.index)

  if (!r && regions.length) return <div className="empty">Unknown region #{id}. <Link to="/regions">All regions</Link></div>
  return (
    <>
      <div className="page-head">
        <div>
          <div className="crumbs"><Link to="/regions">Regions</Link></div>
          <h1 className="row">{r?.name ?? `Region ${id}`} {r && <SpacePill cls={r.space_class} />}</h1>
        </div>
        <div className="row">
          <Link className="btn-link" to={`/market?region=${id}`}>Browse market</Link>
          <Link className="btn-link" to={`/industry/opportunities?region=${id}`}>Industry opportunities</Link>
          {!isRef && !isPlex && <Link className="btn-link" to={`/trade?from=${FORGE}&to=${id}`}>Trade routes from Jita</Link>}
        </div>
      </div>
      <div className="grid grid-4">
        <Stat label="Live orders" value={num(r?.active_orders)} sub={`order book ${ago(r?.last_snapshot_at)}`} />
        <Stat label="Items listed" value={num(r?.active_types)} />
        <Stat label="Eden Index (live)" value={ri?.current ? ri.current.toFixed(1) : '—'} sub={ri?.current ? <><Delta value={ri.current - 100} /> vs Jita, {ri.current_items} items</> : 'basket not priced here'} />
        <Stat label="Index last month" value={series.at(-2)?.index?.toFixed(1) ?? '—'} sub={series.at(-2) ? monthLabel(series.at(-2).month) : ''} />
      </div>
      <Card title={`Trade volume · ${periodWord(period)}`} subtitle={trade.data ? `${trade.data.from} → ${trade.data.to}, from ESI daily history of ${num(tr?.types ?? 0)} items` : ''}
        actions={<PeriodSelect value={period} onChange={setPeriod} />}>
        <div className="grid grid-4">
          <Stat label="ISK traded" value={isk(tr?.isk)} sub={tr && trade.data.total.isk ? `${share(tr.isk, trade.data.total.isk)} of all regions` : ''} />
          <Stat label="Volume traded" value={m3(tr?.m3)} sub="packaged m³" />
          <Stat label="Items traded" value={units(tr?.units)} sub="units changing hands" />
          <Stat label="Share of ISK supply" value={share(tr?.isk, supply)} sub={merTrade ? `MER trade value ${isk(merTrade)}` : 'MER money supply'} />
        </div>
      </Card>
      <RegionCombatPanel regionId={id} compact />
      <Card
        title="Industry in this region"
        subtitle="Local system cost indices for manufacturing, reactions and invention, plus the region's top direct-cost build margins."
        actions={<Link className="btn-link" to={`/industry/opportunities?region=${id}`}>All opportunities →</Link>}
      >
        <ErrorBox error={industry.error} />
        {industry.loading && !industry.data ? <Loading label="Loading local industry data…" /> : industry.data && (
          <>
            {industry.data.activities?.length > 0 ? (
              <div className="table-wrap">
                <table>
                  <thead><tr><th>Activity</th><th className="num">Systems</th><th className="num">Avg SCI</th><th className="num">Lowest</th><th className="num">Highest</th></tr></thead>
                  <tbody>
                    {industry.data.activities.map((a) => (
                      <tr key={a.activity}>
                        <td>{a.activity}</td>
                        <td className="num">{num(a.systems)}</td>
                        <td className="num">{(a.avg_cost_index * 100).toFixed(2)}%</td>
                        <td className="num">{(a.min_cost_index * 100).toFixed(2)}%</td>
                        <td className="num">{(a.max_cost_index * 100).toFixed(2)}%</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : <div className="small muted">No system cost indices are stored for this region yet.</div>}
            {industry.data.systems?.length > 0 && (
              <div className="table-wrap" style={{ marginTop: 12 }}>
                <table>
                  <thead><tr><th>Lowest-cost systems</th><th className="num">Security</th><th className="num">Manufacturing</th><th className="num">Reaction</th><th className="num">Invention</th></tr></thead>
                  <tbody>
                    {industry.data.systems.map((sy) => (
                      <tr key={sy.system_id}>
                        <td>{sy.system_name}</td>
                        <td className="num">{sy.security.toFixed(2)}</td>
                        <td className="num">{sy.manufacturing != null ? `${(sy.manufacturing * 100).toFixed(2)}%` : '—'}</td>
                        <td className="num">{sy.reaction != null ? `${(sy.reaction * 100).toFixed(2)}%` : '—'}</td>
                        <td className="num">{sy.invention != null ? `${(sy.invention * 100).toFixed(2)}%` : '—'}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {industry.data.top_opportunities?.length > 0 && (
              <>
                <h3 style={{ margin: '16px 0 6px', fontSize: 13 }}>Top build margins in {r?.name ?? `region ${id}`}</h3>
                <SortTable
                  rows={industry.data.top_opportunities}
                  rowKey={(o) => `${o.type_id}-${o.blueprint_type_id}`}
                  initialSort="margin_pct"
                  pageSize={8}
                  columns={[
                    { key: 'type_name', label: 'Item', className: 'name', render: (o) => <TypeLink id={o.type_id} name={o.type_name || `#${o.type_id}`} size={20} /> },
                    { key: 'unit_cost', label: 'Build cost', num: true, render: (o) => isk(o.unit_cost) },
                    { key: 'sell_p5', label: 'Sell p5', num: true, render: (o) => isk(o.sell_p5) },
                    { key: 'margin_pct', label: 'Margin', num: true, render: (o) => <span style={{ color: o.margin_pct >= 0 ? 'var(--good)' : 'var(--bad)' }}>{(o.margin_pct ?? 0).toFixed(1)}%</span> },
                    { key: 'profit_per_job', label: 'Profit/job', num: true, render: (o) => isk(o.profit_per_job) },
                  ]}
                />
              </>
            )}
            {industry.data.notes?.length > 0 && <div className="notice" style={{ marginTop: 10 }}>{industry.data.notes.join(' ')}</div>}
          </>
        )}
      </Card>
      {series.length > 1 && !isRef && !isPlex && (
        <Card title="Eden Index history" subtitle="Monthly basket price level relative to Jita (100).">
          <ResponsiveContainer width="100%" height={220}>
            <LineChart data={series} margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
              <CartesianGrid stroke="var(--border)" vertical={false} />
              <XAxis dataKey="month" tickFormatter={monthLabel} stroke="var(--text-muted)" fontSize={11} />
              <YAxis domain={['auto', 'auto']} stroke="var(--text-muted)" fontSize={11} width={44} />
              <ReferenceLine y={100} stroke="var(--accent)" strokeDasharray="4 3" />
              <Tooltip content={<ChartTooltip labelFormat={monthLabel} valueFormat={(v) => v.toFixed(1)} />} />
              <Line dataKey="index" name={r?.name} stroke="var(--series-1)" strokeWidth={2} dot={{ r: 3 }} />
            </LineChart>
          </ResponsiveContainer>
        </Card>
      )}
      <div className="grid grid-2">
        <Card title="Monthly gainers" subtitle={movers.data ? `${monthLabel(movers.data.prev_month)} → ${monthLabel(movers.data.month)}` : ''}>
          <MoverTable rows={movers.data?.gainers} loading={movers.loading} />
        </Card>
        <Card title="Monthly decliners">
          <MoverTable rows={movers.data?.losers} loading={movers.loading} />
        </Card>
      </div>
      {!isRef && !isPlex && (
        <div className="grid grid-2">
          <Card title="Import opportunities" subtitle="Buy in Jita, list here. Margin after tax and broker fee.">
            <OppTable data={imports} />
          </Card>
          <Card title="Export opportunities" subtitle="Buy here, sell instantly to Jita buy orders.">
            <OppTable data={exports} />
          </Card>
        </div>
      )}
    </>
  )
}

function MoverTable({ rows, loading }) {
  if (loading && !rows) return <Loading />
  if (!rows?.length) return <div className="muted small">Not enough trade history for this region yet. Open items or add them to the watchlist to collect it.</div>
  return (
    <SortTable rows={rows} rowKey={(m) => m.type_id} initialSort="mom_pct" columns={[
      { key: 'name', label: 'Item', className: 'name', render: (m) => <TypeLink id={m.type_id} name={m.name} size={20} /> },
      { key: 'month_avg', label: 'Avg', num: true, render: (m) => isk(m.month_avg) },
      { key: 'mom_pct', label: 'MoM', num: true, render: (m) => <Delta value={m.mom_pct} /> },
      { key: 'month_isk', label: 'Traded (ISK)', num: true, render: (m) => isk(m.month_isk) },
      { key: 'month_volume', label: 'Units', num: true, render: (m) => num(m.month_volume) },
    ]} />
  )
}

function OppTable({ data }) {
  if (data.loading && !data.data) return <Loading />
  const rows = data.data?.rows ?? []
  return (
    <SortTable rows={rows} rowKey={(r) => r.type_id} initialSort="profit_total" pageSize={10} empty="Nothing profitable right now." columns={[
      { key: 'name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.name} size={20} /> },
      { key: 'buy_at', label: 'Buy', num: true, render: (r) => isk(r.buy_at) },
      { key: 'sell_at', label: 'Sell', num: true, render: (r) => isk(r.sell_at) },
      { key: 'margin_pct', label: 'Margin', num: true, render: (r) => r.margin_pct.toFixed(0) + '%' },
      { key: 'profit_total', label: 'Est. profit', num: true, render: (r) => isk(r.profit_total) },
    ]} />
  )
}
