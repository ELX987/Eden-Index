import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { Bar, BarChart, CartesianGrid, Cell, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api, csvUrl } from '../../api.js'
import { useApi, usePersistentState, useRegions } from '../../hooks.js'
import { divergeColor, isk, iskCents, num, ttl } from '../../format.js'
import { Card, Delta, ErrorBox, Loading, Price, SortTable, TypeLink } from '../../components/ui.jsx'
import { ContractRegionSelect } from '../../components/contracts.jsx'

export default function ContractItems() {
  const [region, setRegion] = usePersistentState('contracts.items.region', 0)
  const [q, setQ] = useState('')
  const [query, setQuery] = useState('')
  const items = useApi(() => api.contracts.items({ region: region || undefined, q: query || undefined, limit: 5000 }), [region, query])
  const rows = useMemo(() => items.data ?? [], [items.data])
  const chart = useMemo(() => rows.filter((r) => r.discount_pct != null && r.contracts >= 3).slice(0, 20), [rows])
  const regions = useRegions()
  const regionName = (id) => regions.find((r) => r.region_id === id)?.name ?? ''

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Items on contracts vs the market</h1>
          <p>Item exchanges grouped by item. <b>Market Price</b> is the cheapest live sell order in the region, <b>Contract Price</b> the cheapest per-unit ask on single-item contracts, and <b>ICW Price</b> (Inferred Contract Weighted) the cheapest unit price implied by multi-item contracts once each contract price is split across its items by their market value. Negative “vs Jita” means contracts are cheaper than the market.</p>
        </div>
        <a href={csvUrl('/contracts/items', { region: region || undefined, q: query || undefined, limit: 5000 })} download><button type="button">Export CSV</button></a>
      </div>
      <Card>
        <form className="controls" style={{ alignItems: 'flex-end' }} onSubmit={(e) => { e.preventDefault(); setQuery(q.trim()) }}>
          <ContractRegionSelect value={region} onChange={setRegion} />
          <label className="field">Item name
            <input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder="e.g. Rorqual, Skill Injector" style={{ width: 220 }} />
          </label>
          <button type="submit" className="primary">Search</button>
        </form>
      </Card>
      <ErrorBox error={items.error} />
      {chart.length > 0 && (
        <Card title="Contract discount by item" subtitle="Median contract unit price vs Jita sell for the most-listed items (3+ contracts). Blue: cheaper on contracts.">
          <ResponsiveContainer width="100%" height={Math.max(200, chart.length * 24 + 30)}>
            <BarChart data={chart} layout="vertical" margin={{ top: 4, right: 40, left: 10, bottom: 4 }} barCategoryGap={3}>
              <CartesianGrid stroke="var(--border)" horizontal={false} />
              <XAxis type="number" tickFormatter={(v) => `${v > 0 ? '+' : ''}${v.toFixed(0)}%`} stroke="var(--text-muted)" fontSize={11} domain={[(lo) => Math.min(-10, Math.floor(lo / 10) * 10), (hi) => Math.max(10, Math.ceil(hi / 10) * 10)]} />
              <YAxis type="category" dataKey="name" width={190} stroke="var(--text-muted)" fontSize={11} interval={0} />
              <ReferenceLine x={0} stroke="var(--accent)" strokeDasharray="4 3" />
              <Tooltip cursor={{ fill: 'rgba(255,255,255,0.04)' }} content={({ active, payload }) => active && payload?.length ? (
                <div className="tt">
                  <div className="tt-title">{payload[0].payload.name}</div>
                  <div className="tt-row"><span>Median contract</span><b>{isk(payload[0].payload.median_unit)}</b></div>
                  <div className="tt-row"><span>Jita sell</span><b>{isk(payload[0].payload.jita_sell)}</b></div>
                  <div className="tt-row"><span>vs Jita</span><b>{payload[0].payload.discount_pct.toFixed(1)}%</b></div>
                  <div className="tt-row"><span>Contracts</span><b>{payload[0].payload.contracts}</b></div>
                </div>
              ) : null} />
              <Bar dataKey="discount_pct" radius={4} isAnimationActive={false}>
                {chart.map((r) => <Cell key={r.type_id} fill={divergeColor(r.discount_pct)} />)}
              </Bar>
            </BarChart>
          </ResponsiveContainer>
        </Card>
      )}
      <Card title={`${num(rows.length)} items`} subtitle="Items without a Jita price (abyssal modules, rare BPCs, …) are listed last. ° marks thin markets, valued at recent trade prices or the best bid instead of the ask. Researched blueprints are excluded.">
        {items.loading && !items.data ? <Loading /> : (
          <SortTable rows={rows} rowKey={(r) => r.type_id} initialSort="contracts" pageSize={100} filterKey="name"
            columns={[
              { key: 'name', label: 'Item', render: (r) => <TypeLink id={r.type_id} name={r.name} size={20} />, className: 'name' },
              { key: 'category', label: 'Category', render: (r) => <span className="muted">{r.category || '—'}</span> },
              { key: 'market_price', label: 'Market Price', num: true, title: region ? 'Cheapest live sell order in this region' : 'Cheapest live sell order in any region', render: (r) => <span title={regionName(r.market_region_id)}><Price value={r.market_price} /></span> },
              { key: 'min_unit', label: 'Contract Price', num: true, title: 'Cheapest price per unit on single-item contracts', render: (r) => (r.min_unit != null ? <Link to={`/contracts/${r.best_contract_id}`} title="Open the cheapest contract">{isk(r.min_unit)}</Link> : <span className="muted">—</span>) },
              { key: 'icw_price', label: 'ICW Price', num: true, title: 'Inferred Contract Weighted price: the cheapest unit price implied by multi-item contracts, splitting each contract price across its items by their market value. Rounded up to the cent.', render: (r) => (r.icw_price != null ? <Link to={`/contracts/${r.icw_contract_id}`} title={`Cheapest of ${r.icw_contracts} multi-item contract${r.icw_contracts === 1 ? '' : 's'} · median ${iskCents(r.icw_median)} ISK. Open the contract`}>{iskCents(r.icw_price)}</Link> : <span className="muted">—</span>) },
              { key: 'icw_discount_pct', label: 'ICW vs Jita', num: true, render: (r) => <Delta value={r.icw_discount_pct} /> },
              { key: 'contracts', label: 'Contracts', num: true, title: 'Single-item contracts' },
              { key: 'icw_contracts', label: 'Bundles', num: true, title: 'Multi-item contracts the ICW price is inferred from', render: (r) => (r.icw_contracts ? num(r.icw_contracts) : '—') },
              { key: 'units', label: 'Units', num: true, render: (r) => num(r.units) },
              { key: 'median_unit', label: 'Median / unit', num: true, render: (r) => <Price value={r.median_unit} /> },
              { key: 'jita_sell', label: 'Jita sell', num: true, render: (r) => <><Price value={r.jita_sell} />{r.price_note && <sup className="muted" title={r.price_note}> °</sup>}</> },
              { key: 'jita_buy', label: 'Jita buy', num: true, render: (r) => <Price value={r.jita_buy} /> },
              { key: 'discount_pct', label: 'Median vs Jita', num: true, render: (r) => <Delta value={r.discount_pct} /> },
              { key: 'best_discount_pct', label: 'Best vs Jita', num: true, render: (r) => <Delta value={r.best_discount_pct} /> },
              { key: 'sales_30d', label: 'Contract sales 30d', num: true, title: 'Single-item contracts that disappeared before expiring (presumed accepted)', render: (r) => (r.sales_30d ? num(r.sales_30d) : '—') },
              { key: 'daily_volume', label: 'Jita vol/day', num: true, render: (r) => num(r.daily_volume) },
              { key: 'volatility', label: 'Volatility', num: true, render: (r) => (r.volatility != null ? `${r.volatility.toFixed(1)}%` : '—') },
              { key: 'ttl_median', label: 'Time to sell', num: true, title: 'Days to sell the median contract quantity at Jita', render: (r) => ttl(r.ttl_median) },
            ]} />
        )}
      </Card>
    </>
  )
}
