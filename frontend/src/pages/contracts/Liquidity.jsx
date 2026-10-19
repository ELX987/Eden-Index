import { useMemo } from 'react'
import { Bar, BarChart, CartesianGrid, Cell, ResponsiveContainer, Scatter, ScatterChart, Tooltip, XAxis, YAxis, ZAxis } from 'recharts'
import { api } from '../../api.js'
import { useApi, usePersistentState } from '../../hooks.js'
import { isk, num, SERIES, ttl } from '../../format.js'
import { Card, ChartTooltip, Delta, ErrorBox, Loading, Price, Seg, SortTable, Stat, TypeLink } from '../../components/ui.jsx'
import { ContractRegionSelect } from '../../components/contracts.jsx'

const BAND_LABEL = { instant: '≤ 1 day', fast: '1–7 days', normal: '1–4 weeks', slow: '1–12 months', illiquid: 'never trades', unknown: 'no history yet' }
const BAND_COLOR = { instant: 'var(--good)', fast: 'var(--series-1)', normal: 'var(--series-3)', slow: 'var(--series-4)', illiquid: 'var(--bad)', unknown: 'var(--text-muted)' }

export default function ContractLiquidity() {
  const [region, setRegion] = usePersistentState('contracts.liquidity.region', 0)
  const [by, setBy] = usePersistentState('contracts.liquidity.by', 'value')
  const res = useApi(() => api.contracts.liquidity({ region: region || undefined, limit: 3000 }), [region])
  const d = res.data
  const rows = useMemo(() => d?.rows ?? [], [d])
  const scatter = useMemo(() => rows.filter((r) => r.daily_isk > 0 && r.volatility != null).slice(0, 400), [rows])
  const known = d?.bands?.filter((b) => b.label !== 'unknown') ?? []
  const fastValue = known.filter((b) => b.label === 'instant' || b.label === 'fast').reduce((s, b) => s + b.value, 0)
  const totalKnown = known.reduce((s, b) => s + b.value, 0)

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Time to liquidate</h1>
          <p>How quickly the items on public contracts can be turned back into ISK at Jita. Velocity is the average units traded per day in The Forge over the last {d?.window_days ?? 30} days. Selling assumes you list at the best price: the first unit goes to the next buyer, the rest at {Math.round((d?.share ?? 0.2) * 100)}% of daily volume so you don&apos;t crash the price. Volatility is the standard deviation of daily price changes; the 1σ move scales it by √(days to sell).</p>
        </div>
        <ContractRegionSelect value={region} onChange={setRegion} />
      </div>
      <ErrorBox error={res.error} />
      {res.loading && !d ? <Loading /> : d && (
        <>
          <div className="grid grid-4">
            <Stat label="Item types on contracts" value={num(rows.length)} sub={`${num(rows.reduce((s, r) => s + r.units, 0))} units`} />
            <Stat label="Jita value on contracts" value={isk(rows.reduce((s, r) => s + r.value_sell, 0))} sub={`${(d.coverage * 100).toFixed(0)}% has Jita trade history`} />
            <Stat label="Sells within a week" value={totalKnown ? `${((fastValue / totalKnown) * 100).toFixed(0)}%` : '—'} sub="of value with history, typical contract quantity" />
            <Stat label="Never trades at Jita" value={isk(d.bands.find((b) => b.label === 'illiquid')?.value)} sub={`${num(d.bands.find((b) => b.label === 'illiquid')?.count)} item types`} />
          </div>
          <div className="grid grid-2">
            <Card title="Liquidity bands" subtitle="Item types by the time to sell a typical contract's quantity at Jita." actions={<Seg value={by} onChange={setBy} options={[['value', 'ISK value'], ['count', 'Item types']]} />}>
              <ResponsiveContainer width="100%" height={260}>
                <BarChart data={d.bands} margin={{ top: 8, right: 8, left: 0, bottom: 0 }}>
                  <CartesianGrid stroke="var(--border)" vertical={false} />
                  <XAxis dataKey="label" tickFormatter={(b) => BAND_LABEL[b] ?? b} stroke="var(--text-muted)" fontSize={11} interval={0} />
                  <YAxis stroke="var(--text-muted)" fontSize={11} width={52} tickFormatter={(v) => (by === 'value' ? isk(v, 0) : num(v))} />
                  <Tooltip cursor={{ fill: 'rgba(255,255,255,0.04)' }} content={<ChartTooltip labelFormat={(b) => BAND_LABEL[b] ?? b} valueFormat={by === 'value' ? (v) => `${isk(v)} ISK` : num} />} />
                  <Bar dataKey={by} name={by === 'value' ? 'Jita value' : 'Item types'} radius={[4, 4, 0, 0]} isAnimationActive={false}>
                    {d.bands.map((b) => <Cell key={b.label} fill={BAND_COLOR[b.label]} />)}
                  </Bar>
                </BarChart>
              </ResponsiveContainer>
            </Card>
            <Card title="Velocity vs volatility" subtitle="Each bubble is an item on contracts: ISK traded per day at Jita (x, log) against daily volatility (y). Bubble size is the value on contracts. Bottom-right is liquid and stable.">
              {scatter.length ? (
                <ResponsiveContainer width="100%" height={260}>
                  <ScatterChart margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
                    <CartesianGrid stroke="var(--border)" />
                    <XAxis type="number" dataKey="daily_isk" name="ISK/day" scale="log" domain={['auto', 'auto']} tickFormatter={(v) => isk(v, 0)} stroke="var(--text-muted)" fontSize={11} />
                    <YAxis type="number" dataKey="volatility" name="Volatility" tickFormatter={(v) => `${v.toFixed(0)}%`} stroke="var(--text-muted)" fontSize={11} width={44} />
                    <ZAxis type="number" dataKey="value_sell" range={[16, 260]} />
                    <Tooltip cursor={{ strokeDasharray: '3 3' }} content={({ active, payload }) => active && payload?.length ? (
                      <div className="tt">
                        <div className="tt-title">{payload[0].payload.name}</div>
                        <div className="tt-row"><span>Jita ISK/day</span><b>{isk(payload[0].payload.daily_isk)}</b></div>
                        <div className="tt-row"><span>Volatility</span><b>{payload[0].payload.volatility.toFixed(1)}%</b></div>
                        <div className="tt-row"><span>On contracts</span><b>{isk(payload[0].payload.value_sell)}</b></div>
                        <div className="tt-row"><span>Time to sell</span><b>{ttl(payload[0].payload.ttl_typical)}</b></div>
                      </div>
                    ) : null} />
                    <Scatter data={scatter} isAnimationActive={false}>
                      {scatter.map((r) => <Cell key={r.type_id} fill={BAND_COLOR[r.band] ?? SERIES[0]} fillOpacity={0.7} />)}
                    </Scatter>
                  </ScatterChart>
                </ResponsiveContainer>
              ) : <div className="empty">Waiting for Jita trade history of contract items (fetched in the background after each scan).</div>}
            </Card>
          </div>
          <Card title="Items by value on contracts" subtitle="Typical = the median quantity per contract; all = every unit currently on contracts. Days of supply = units on contracts ÷ Jita daily volume.">
            <SortTable rows={rows} rowKey={(r) => r.type_id} initialSort="value_sell" pageSize={100} filterKey="name"
              columns={[
                { key: 'name', label: 'Item', render: (r) => <TypeLink id={r.type_id} name={r.name} size={20} />, className: 'name' },
                { key: 'band', label: 'Liquidity', render: (r) => <span className="tag" style={{ color: BAND_COLOR[r.band], borderColor: BAND_COLOR[r.band] }}>{BAND_LABEL[r.band]}</span>, value: (r) => r.ttl_typical },
                { key: 'contracts', label: 'Contracts', num: true },
                { key: 'units', label: 'Units', num: true, render: (r) => num(r.units) },
                { key: 'value_sell', label: 'Jita value', num: true, render: (r) => isk(r.value_sell) },
                { key: 'jita_sell', label: 'Jita sell', num: true, render: (r) => <><Price value={r.jita_sell} />{r.price_note && <sup className="muted" title={r.price_note}> °</sup>}</> },
                { key: 'daily_volume', label: 'Vol/day', num: true, render: (r) => num(r.daily_volume) },
                { key: 'daily_isk', label: 'ISK/day', num: true, render: (r) => isk(r.daily_isk) },
                { key: 'trade_days', label: 'Days traded', num: true, title: 'Days with trades in the window', render: (r) => (r.daily_volume != null ? r.trade_days : '—') },
                { key: 'volatility', label: 'Volatility', num: true, render: (r) => (r.volatility != null ? `${r.volatility.toFixed(1)}%` : '—') },
                { key: 'trend', label: '30d trend', num: true, render: (r) => <Delta value={r.trend} neutral /> },
                { key: 'ttl_typical', label: 'Sell typical', num: true, render: (r) => ttl(r.ttl_typical) },
                { key: 'ttl_all', label: 'Sell all', num: true, render: (r) => ttl(r.ttl_all) },
                { key: 'price_risk', label: '1σ move', num: true, render: (r) => (r.price_risk != null ? `±${r.price_risk.toFixed(1)}%` : '—') },
                { key: 'days_of_supply', label: 'Days of supply', num: true, render: (r) => (r.days_of_supply != null ? num(r.days_of_supply) : '—') },
              ]} />
          </Card>
        </>
      )}
    </>
  )
}
