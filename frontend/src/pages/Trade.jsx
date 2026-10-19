import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { api, csvUrl, FORGE } from '../api.js'
import { useApi, useHubs, usePersistentState, useRegions } from '../hooks.js'
import { isk, num } from '../format.js'
import { Card, ErrorBox, Loading, Price, RegionSelect, Seg, SortTable, TypeLink } from '../components/ui.jsx'

export default function Trade() {
  const regions = useRegions()
  const hubs = useHubs()
  const [params, setParams] = useSearchParams()
  const from = Number(params.get('from') ?? FORGE)
  const to = Number(params.get('to') ?? 10000043)
  const mode = params.get('mode') === 'list' ? 'list' : 'instant'
  const [form, setForm] = usePersistentState('trade.filters', { tax: 3.37, broker: 1.5, min_margin: 10, max_margin: 500, min_profit: 0, max_price: 0 })
  const [applied, setApplied] = useState(form)
  const set = (k, v) => {
    const p = new URLSearchParams(params)
    p.set(k, v)
    setParams(p, { replace: true })
  }
  const query = { from, to, mode, ...applied, limit: 200 }
  const res = useApi(() => (from && to && from !== to ? api.arbitrage(query) : Promise.resolve(null)), [from, to, mode, JSON.stringify(applied)])
  const name = (id) => hubs.find((h) => h.station_id === id)?.short ?? regions.find((r) => r.region_id === id)?.name ?? id

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Trade routes</h1>
          <p>Find items to haul between two regions. Buys at the cheap end of the source sell book (p5) and either sells instantly into the destination&apos;s buy orders, or lists against its sell orders. Fees: sales tax (and broker fee when listing). Pick a trade hub station (e.g. Jita 4-4 → Amarr VIII) for station-to-station hauling instead of region-wide books.</p>
        </div>
      </div>
      <Card>
        <form className="controls" onSubmit={(e) => { e.preventDefault(); setApplied(form) }}>
          <RegionSelect label="Buy in" regions={regions} hubs={hubs} value={from} onChange={(v) => v && set('from', v)} />
          <button type="button" className="ghost" style={{ alignSelf: 'flex-end' }} onClick={() => { const p = new URLSearchParams(params); p.set('from', to); p.set('to', from); setParams(p, { replace: true }) }} title="Swap">⇄</button>
          <RegionSelect label="Sell in" regions={regions} hubs={hubs} value={to} onChange={(v) => v && set('to', v)} />
          <label className="field">Mode<Seg value={mode} onChange={(v) => set('mode', v)} options={[['instant', 'Sell to buy orders'], ['list', 'List sell orders']]} /></label>
          <label className="field">Sales tax %<input type="number" step="0.01" value={form.tax} onChange={(e) => setForm({ ...form, tax: e.target.value })} /></label>
          {mode === 'list' && <label className="field">Broker %<input type="number" step="0.01" value={form.broker} onChange={(e) => setForm({ ...form, broker: e.target.value })} /></label>}
          <label className="field">Min margin %<input type="number" value={form.min_margin} onChange={(e) => setForm({ ...form, min_margin: e.target.value })} /></label>
          <label className="field" title="Margins above this are almost always bait orders">Max margin %<input type="number" value={form.max_margin} onChange={(e) => setForm({ ...form, max_margin: e.target.value })} /></label>
          <label className="field">Min profit/unit<input type="number" value={form.min_profit} onChange={(e) => setForm({ ...form, min_profit: e.target.value })} /></label>
          <label className="field">Max buy price<input type="number" value={form.max_price} onChange={(e) => setForm({ ...form, max_price: e.target.value })} placeholder="0 = any" /></label>
          <button type="submit" className="primary" style={{ alignSelf: 'flex-end' }} disabled={JSON.stringify(form) === JSON.stringify(applied)}>Apply</button>
        </form>
      </Card>
      <ErrorBox error={res.error} />
      {from === to && <div className="notice">Pick two different regions.</div>}
      {res.loading && !res.data ? <Loading label="Scanning order books…" /> : res.data && (
        <Card
          title={`${name(from)} → ${name(to)}${res.data.jumps?.secure != null ? ` · ${res.data.jumps.secure} jumps (safest)${res.data.jumps.shortest !== res.data.jumps.secure ? `, ${res.data.jumps.shortest} shortest` : ''}` : ''}`}
          subtitle={`${res.data.rows.length} opportunities. "Units" assumes about 5% of each order book can be filled; when listing it is also capped by existing destination stock and about a week of known demand. Always check in game, since order books move and region-wide orders may sit far apart.`}
          actions={<a href={csvUrl('/arbitrage', query)}><button className="ghost">Export CSV</button></a>}
        >
          <SortTable
            rows={res.data.rows}
            rowKey={(r) => r.type_id}
            initialSort="profit_total"
            pageSize={50}
            filterKey="name"
            empty="No profitable items with these filters."
            columns={[
              { key: 'name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.name} size={20} /> },
              { key: 'buy_at', label: 'Buy at', num: true, render: (r) => <Price value={r.buy_at} /> },
              { key: 'sell_at', label: 'Sell at', num: true, render: (r) => <Price value={r.sell_at} /> },
              { key: 'profit_per_unit', label: 'Profit/unit', num: true, render: (r) => isk(r.profit_per_unit) },
              { key: 'margin_pct', label: 'Margin', num: true, render: (r) => r.margin_pct.toFixed(1) + '%' },
              { key: 'units', label: 'Units', num: true, render: (r) => num(r.units) },
              { key: 'profit_total', label: 'Est. profit', num: true, render: (r) => isk(r.profit_total) },
              ...(res.data.jumps?.secure ? [{ key: 'per_jump', label: 'Profit/jump', num: true, value: (r) => r.profit_total / res.data.jumps.secure, render: (r) => isk(r.profit_total / res.data.jumps.secure) }] : []),
              { key: 'packaged_volume', label: 'm³/unit', num: true, render: (r) => (r.packaged_volume ? r.packaged_volume.toLocaleString() : '—') },
              { key: 'isk_per_m3', label: 'ISK/m³', num: true, render: (r) => isk(r.isk_per_m3) },
              { key: 'target_depth', label: mode === 'list' ? 'Dest. stock' : 'Dest. buy depth', num: true, render: (r) => num(r.target_depth) },
              { key: 'dest_daily_volume', label: 'Dest. units/day', num: true, title: '30-day average traded at the destination; only known after its history has been fetched', render: (r) => (r.dest_daily_volume ? num(r.dest_daily_volume) : '—') },
            ]}
          />
        </Card>
      )}
    </>
  )
}
