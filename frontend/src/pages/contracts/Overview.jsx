import { useMemo, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { Bar, BarChart, CartesianGrid, Cell, Line, LineChart, ReferenceLine, ResponsiveContainer, Scatter, ScatterChart, Tooltip, XAxis, YAxis, ZAxis } from 'recharts'
import { api } from '../../api.js'
import { useApi, usePersistentState } from '../../hooks.js'
import { ago, divergeColor, isk, num, SERIES, ttl } from '../../format.js'
import { Card, ChartTooltip, Delta, ErrorBox, Legend, Loading, Seg, SortTable, Stat } from '../../components/ui.jsx'
import { ContractRegionSelect, OpportunityTable, ParamsBar } from '../../components/contracts.jsx'
import { apiParams, useContractConfig, useContractParams } from '../../contracts.js'
import { overviewCategoryRows, overviewIsEmpty } from '../../contractsLogic.js'

export default function ContractOverview() {
  const [params, setParams] = useContractParams()
  const [region, setRegion] = usePersistentState('contracts.overview.region', 0)
  const cfg = useContractConfig()
  const ov = useApi((signal) => api.contracts.overview({ ...apiParams(params), region: region || undefined }, signal), [params.mode, params.tax, params.broker, region], { pollMs: 120000 })
  const index = useApi(() => api.contracts.index({ days: 90 }), [])
  const d = ov.data
  const t = d?.totals
  const empty = overviewIsEmpty(d)

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Contract radar</h1>
          <p>Every public contract in the scanned regions, valued item by item against the Jita 4-4 order book, scored for profit and risk, and timed against Jita trade velocity. Public ESI data only, no login.</p>
        </div>
        <div className="controls">
          <ContractRegionSelect value={region} onChange={setRegion} />
          <ParamsBar params={params} onChange={setParams} />
        </div>
      </div>

      <ErrorBox error={ov.error} />
      {empty && (
        <div className="notice">
          <span className="spinner" /> No contracts indexed yet. The contract scanner {cfg?.enabled === false ? 'is disabled (EDEN_NO_CONTRACTS or EDEN_NO_INGEST)' : `runs every ${cfg?.interval ?? '30m'}`}; the first scan lists every public contract, then loads their items in batches. See <Link to="/contracts/status">Data Sources</Link>.
        </div>
      )}
      {d?.items_pending > 0 && !empty && (
        <div className="notice">Items of {num(d.items_pending)} contracts are still queued; each scan loads up to a few thousand. Values below cover the {num(t.valued)} contracts loaded so far.</div>
      )}

      <div className="grid grid-6">
        <Stat label="Active contracts" value={t ? num(t.active) : '—'} sub={t ? `${num(t.item_exchange)} item · ${num(t.auctions)} auction · ${num(t.couriers)} courier · scanned ${d?.last_scan ? ago(d.last_scan) : 'never'}` : ''} />
        <Stat label="Contract price index" value={t?.price_index ? t.price_index.toFixed(1) : '—'} sub={t?.price_index ? <>asks vs Jita value · <Delta value={t.price_index - 100} /></> : 'needs 5+ fully priced contracts'} />
        <Stat label="Liquidity index" value={t?.liquid_index ? `${t.liquid_index.toFixed(0)}%` : '—'} sub="of contract value sellable at Jita within 7 days" />
        <Stat label="Median time to liquidate" value={ttl(t?.median_ttl)} sub={`at ${Math.round((cfg?.liquidation_share ?? 0.2) * 100)}% of Jita daily volume`} />
        <Stat label="Profitable contracts" value={t ? num(t.profitable) : '—'} sub={t ? `${isk(t.profit_total)} ISK potential net profit` : ''} />
        <Stat label="Listed on contracts" value={t ? isk(t.listed_isk) : '—'} sub={t ? `Jita value of valued items ${isk(t.value_sell)} · courier rewards ${isk(t.courier_rewards)}` : ''} />
      </div>

      {ov.loading && !d ? <Loading /> : d && !empty && (
        <>
          <RegionIndexCard regions={d.regions ?? []} />
          <div className="grid grid-2">
            <IndexHistory data={index.data} field="price_index" title="Contract price index over time" subtitle="Daily asking-price index per region (100 = Jita value). Recorded after every scan." reference={100} />
            <IndexHistory data={index.data} field="liquid_index" title="Liquidity index over time" subtitle="Share of contract value that could be sold at Jita within 7 days, %." unit="%" />
          </div>
          <div className="grid grid-2">
            <DistributionCard storageKey="contracts.overview.by.margin" title="Margin distribution" subtitle={`Contracts by net margin after fees (${params.mode === 'list' ? 'listing at Jita' : 'dumping into buy orders'}).`} rows={d.margin_distribution ?? []} color={(b) => (b.label.startsWith('<') || b.label.startsWith('-') ? 'var(--bad)' : 'var(--series-1)')} />
            <DistributionCard storageKey="contracts.overview.by.ttl" title="Time to liquidate" subtitle="Contracts by days to sell all their items at Jita (valued contracts with trade history)." rows={d.ttl_distribution ?? []} color={() => 'var(--series-1)'} />
          </div>
          <div className="grid grid-2">
            <RiskReward points={d.risk_reward ?? []} />
            <CategoryCard rows={d.categories ?? []} />
          </div>
          <Card title="Top opportunities" subtitle="Best-scored profitable item contracts: risk under 50, most value backed by Jita trade history, and sellable within six months." actions={<Link to="/contracts/opportunities">All opportunities →</Link>}>
            <OpportunityTable rows={d.top ?? []} compact pageSize={12} />
          </Card>
        </>
      )}
    </>
  )
}

function RegionIndexCard({ regions }) {
  const [view, setView] = usePersistentState('contracts.overview.view', 'chart')
  const rows = useMemo(() => (regions ?? []).filter((r) => r.price_index).sort((a, b) => a.price_index - b.price_index), [regions])
  return (
    <Card title="Contract price index by region" subtitle="Weighted geometric mean of asking price ÷ Jita value for fully priced item exchanges (√value weights; asks beyond 4× or under ¼ of value are ignored as trolls/bait). 100 = Jita parity; 85 = contracts 15% cheaper than the market."
      actions={<Seg value={view} onChange={setView} options={[['chart', 'Chart'], ['table', 'Table']]} />}>
      {view === 'chart' ? (rows.length ? (
        <ResponsiveContainer width="100%" height={Math.max(160, rows.length * 26 + 40)}>
          <BarChart data={rows.map((r) => ({ ...r, delta: r.price_index - 100 }))} layout="vertical" margin={{ top: 14, right: 40, left: 10, bottom: 4 }} barCategoryGap={3} maxBarSize={22}>
            <CartesianGrid stroke="var(--border)" horizontal={false} />
            <XAxis type="number" domain={[(lo) => Math.min(-20, Math.floor(lo / 10) * 10), (hi) => Math.max(20, Math.ceil(hi / 10) * 10)]} tickFormatter={(v) => v + 100} stroke="var(--text-muted)" fontSize={11} />
            <YAxis type="category" dataKey="region_name" width={130} stroke="var(--text-muted)" fontSize={11} interval={0} />
            <ReferenceLine x={0} stroke="var(--accent)" strokeDasharray="4 3" label={{ value: 'Jita value = 100', fill: 'var(--accent)', fontSize: 11, position: 'top' }} />
            <Tooltip cursor={{ fill: 'rgba(255,255,255,0.04)' }} content={({ active, payload }) => active && payload?.length ? (
              <div className="tt">
                <div className="tt-title">{payload[0].payload.region_name}</div>
                <div className="tt-row"><span>Price index</span><b>{payload[0].payload.price_index.toFixed(1)}</b></div>
                <div className="tt-row"><span>Contracts indexed</span><b>{payload[0].payload.indexed}</b></div>
                <div className="tt-row"><span>Liquidity index</span><b>{payload[0].payload.liquid_index?.toFixed(0) ?? '—'}%</b></div>
              </div>
            ) : null} />
            <Bar dataKey="delta" radius={4} isAnimationActive={false}>
              {rows.map((r) => <Cell key={r.region_id} fill={divergeColor(r.price_index - 100)} />)}
            </Bar>
          </BarChart>
        </ResponsiveContainer>
      ) : <div className="empty">Not enough fully priced contracts per region yet.</div>) : (
        <SortTable rows={regions ?? []} rowKey={(r) => r.region_id} initialSort="active"
          columns={[
            { key: 'region_name', label: 'Region' },
            { key: 'active', label: 'Active', num: true, render: (r) => num(r.active) },
            { key: 'item_exchange', label: 'Item', num: true },
            { key: 'auctions', label: 'Auction', num: true },
            { key: 'couriers', label: 'Courier', num: true },
            { key: 'price_index', label: 'Price index', num: true, render: (r) => r.price_index?.toFixed(1) ?? '—' },
            { key: 'liquid_index', label: 'Liquidity', num: true, render: (r) => (r.liquid_index ? `${r.liquid_index.toFixed(0)}%` : '—') },
            { key: 'median_ttl', label: 'Median TTL', num: true, render: (r) => ttl(r.median_ttl) },
            { key: 'profitable', label: 'Profitable', num: true },
            { key: 'profit_total', label: 'Potential profit', num: true, render: (r) => isk(r.profit_total) },
            { key: 'listed_isk', label: 'Listed ISK', num: true, render: (r) => isk(r.listed_isk) },
          ]} />
      )}
    </Card>
  )
}

function IndexHistory({ data, field, title, subtitle, reference, unit = '' }) {
  const [hidden, setHidden] = useState({})
  const series = useMemo(() => (data?.series ?? []).filter((s) => s.points.some((p) => p[field] != null))
    .map((s, i) => ({ key: String(s.region_id), label: s.region_name, color: SERIES[i % SERIES.length], s })), [data, field])
  const rows = useMemo(() => {
    const by = {}
    for (const { key, s } of series) for (const p of s.points) (by[p.day] ??= { day: p.day })[key] = p[field]
    return Object.values(by).sort((a, b) => a.day.localeCompare(b.day))
  }, [series, field])
  return (
    <Card title={title} subtitle={subtitle}>
      {rows.length > 1 ? (
        <>
          <Legend items={series} hidden={hidden} onToggle={(k) => setHidden({ ...hidden, [k]: !hidden[k] })} />
          <ResponsiveContainer width="100%" height={240}>
            <LineChart data={rows} margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
              <CartesianGrid stroke="var(--border)" vertical={false} />
              <XAxis dataKey="day" tickFormatter={(d) => d.slice(5)} stroke="var(--text-muted)" fontSize={11} />
              <YAxis domain={['auto', 'auto']} stroke="var(--text-muted)" fontSize={11} width={44} />
              {reference && <ReferenceLine y={reference} stroke="var(--accent)" strokeDasharray="4 3" />}
              <Tooltip content={<ChartTooltip valueFormat={(v) => v.toFixed(1) + unit} />} />
              {series.map((s) => !hidden[s.key] && (
                <Line key={s.key} dataKey={s.key} name={s.label} stroke={s.color} strokeWidth={s.key === '0' ? 3 : 2} dot={rows.length < 20} connectNulls />
              ))}
            </LineChart>
          </ResponsiveContainer>
        </>
      ) : <div className="empty">The index is recorded once per scan day; a trend appears after the second day.</div>}
    </Card>
  )
}

function DistributionCard({ title, subtitle, rows, color, storageKey }) {
  const [by, setBy] = usePersistentState(storageKey, 'count')
  const data = Array.isArray(rows) ? rows : []
  return (
    <Card title={title} subtitle={subtitle} actions={<Seg value={by} onChange={setBy} options={[['count', 'Contracts'], ['value', 'ISK value']]} />}>
      {data.length ? (
        <ResponsiveContainer width="100%" height={240}>
          <BarChart data={data} margin={{ top: 8, right: 8, left: 0, bottom: 0 }}>
            <CartesianGrid stroke="var(--border)" vertical={false} />
            <XAxis dataKey="label" stroke="var(--text-muted)" fontSize={11} interval={0} />
            <YAxis stroke="var(--text-muted)" fontSize={11} width={52} tickFormatter={(v) => (by === 'value' ? isk(v, 0) : num(v))} />
            <Tooltip cursor={{ fill: 'rgba(255,255,255,0.04)' }} content={<ChartTooltip valueFormat={by === 'value' ? (v) => `${isk(v)} ISK` : num} />} />
            <Bar dataKey={by} name={by === 'value' ? 'Jita value' : 'Contracts'} radius={[4, 4, 0, 0]} isAnimationActive={false}>
              {data.map((b, i) => <Cell key={b.label} fill={color(b, i)} />)}
            </Bar>
          </BarChart>
        </ResponsiveContainer>
      ) : <div className="empty">No contracts to distribute yet.</div>}
    </Card>
  )
}

function RiskReward({ points }) {
  const nav = useNavigate()
  const data = (Array.isArray(points) ? points : []).map((p) => ({ ...p, y: Math.max(p.net_profit, 1) }))
  return (
    <Card title="Risk vs reward" subtitle="Profitable item contracts: risk score (x) against net profit (y, log scale). Bubble size is the opportunity score. Click a bubble to open it.">
      {data.length ? (
        <ResponsiveContainer width="100%" height={280}>
          <ScatterChart margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
            <CartesianGrid stroke="var(--border)" />
            <XAxis type="number" dataKey="risk" name="Risk" domain={[0, 100]} stroke="var(--text-muted)" fontSize={11} />
            <YAxis type="number" dataKey="y" name="Net profit" scale="log" domain={['auto', 'auto']} tickFormatter={(v) => isk(v, 0)} stroke="var(--text-muted)" fontSize={11} width={52} />
            <ZAxis type="number" dataKey="score" range={[20, 220]} />
            <ReferenceLine x={50} stroke="var(--border-strong)" strokeDasharray="4 3" />
            <Tooltip cursor={{ strokeDasharray: '3 3' }} content={({ active, payload }) => active && payload?.length ? (
              <div className="tt">
                <div className="tt-title">{payload[0].payload.name}</div>
                <div className="tt-row"><span>Net profit</span><b>{isk(payload[0].payload.net_profit)}</b></div>
                <div className="tt-row"><span>Margin</span><b>{payload[0].payload.margin_pct?.toFixed(1) ?? '—'}%</b></div>
                <div className="tt-row"><span>Risk</span><b>{payload[0].payload.risk.toFixed(0)}</b></div>
                <div className="tt-row"><span>Time to sell</span><b>{ttl(payload[0].payload.ttl_days)}</b></div>
                <div className="tt-row"><span>Score</span><b>{payload[0].payload.score.toFixed(0)}</b></div>
              </div>
            ) : null} />
            <Scatter data={data} fill="var(--series-1)" fillOpacity={0.65} stroke="var(--series-1)" isAnimationActive={false}
              onClick={(p) => p?.contract_id && nav(`/contracts/${p.contract_id}`)} style={{ cursor: 'pointer' }}>
              {data.map((p) => <Cell key={p.contract_id} fill={p.risk >= 50 ? 'var(--bad)' : p.type === 'auction' ? 'var(--series-2)' : 'var(--series-1)'} />)}
            </Scatter>
          </ScatterChart>
        </ResponsiveContainer>
      ) : <div className="empty">No profitable contracts at the current settings.</div>}
    </Card>
  )
}

function CategoryCard({ rows }) {
  const data = overviewCategoryRows(rows, 12)
  return (
    <Card title="Price index by category" subtitle="Contract price index by the main item's market category (100 = Jita value; lower = contracts are cheaper than the market).">
      {data.length ? (
        <ResponsiveContainer width="100%" height={280}>
          <BarChart data={data.map((r) => ({ ...r, delta: r.price_index - 100 }))} layout="vertical" margin={{ top: 4, right: 30, left: 10, bottom: 4 }} barCategoryGap={3} maxBarSize={22}>
            <CartesianGrid stroke="var(--border)" horizontal={false} />
            <XAxis type="number" tickFormatter={(v) => v + 100} stroke="var(--text-muted)" fontSize={11} />
            <YAxis type="category" dataKey="category" width={140} stroke="var(--text-muted)" fontSize={11} interval={0} />
            <ReferenceLine x={0} stroke="var(--accent)" strokeDasharray="4 3" />
            <Tooltip cursor={{ fill: 'rgba(255,255,255,0.04)' }} content={({ active, payload }) => active && payload?.length ? (
              <div className="tt">
                <div className="tt-title">{payload[0].payload.category}</div>
                <div className="tt-row"><span>Price index</span><b>{payload[0].payload.price_index.toFixed(1)}</b></div>
                <div className="tt-row"><span>Contracts</span><b>{num(payload[0].payload.contracts)}</b></div>
                <div className="tt-row"><span>Jita value</span><b>{isk(payload[0].payload.value_sell)}</b></div>
                <div className="tt-row"><span>Median time to sell</span><b>{ttl(payload[0].payload.median_ttl)}</b></div>
              </div>
            ) : null} />
            <Bar dataKey="delta" radius={4} isAnimationActive={false}>
              {data.map((r) => <Cell key={r.category} fill={divergeColor(r.price_index - 100)} />)}
            </Bar>
          </BarChart>
        </ResponsiveContainer>
      ) : <div className="empty">Not enough fully priced contracts per category yet.</div>}
    </Card>
  )
}
