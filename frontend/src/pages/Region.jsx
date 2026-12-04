import { Link, useParams } from 'react-router-dom'
import { CartesianGrid, Line, LineChart, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api, FORGE, PLEX_REGION } from '../api.js'
import { useApi, usePersistentState, useRegions } from '../hooks.js'
import { ago, isk, monthLabel, num } from '../format.js'
import { Card, ChartTooltip, Delta, Loading, SortTable, SpacePill, Stat, TypeLink } from '../components/ui.jsx'
import PeriodSelect from '../components/PeriodSelect.jsx'
import { m3, periodWord, share, units } from '../trade.js'

export default function Region() {
  const id = Number(useParams().id)
  const regions = useRegions()
  const r = regions.find((x) => x.region_id === id)
  const index = useApi(() => api.index({ months: 12 }), [])
  const movers = useApi(() => api.movers({ region: id, limit: 10 }), [id])
  const isRef = id === FORGE
  const isPlex = id === PLEX_REGION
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
          <Link to={`/market?region=${id}`}><button className="ghost">Browse market</button></Link>
          {!isRef && !isPlex && <Link to={`/trade?from=${FORGE}&to=${id}`}><button className="ghost">Trade routes from Jita</button></Link>}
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
