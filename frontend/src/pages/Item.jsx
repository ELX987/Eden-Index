import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { Bar, BarChart, CartesianGrid, Cell, Line, LineChart, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api, csvUrl, FORGE, PLEX_REGION, PLEX_TYPE_ID } from '../api.js'
import { pushRecentItem, useApi, usePersistentState } from '../hooks.js'
import { isk, iskFull, monthLabel, num, pct, SERIES, SPACE_CLASSES, typeIcon } from '../format.js'
import { movingAverage, weekdayProfile } from '../stats.js'
import { Card, ChartTooltip, Delta, ErrorBox, Legend, Loading, Price, Seg, SortTable, SpacePill, Stat } from '../components/ui.jsx'
import { toast } from '../toast.js'
import { useWatchlist, watchlist } from '../local.js'
import IndustryBuildCard from '../components/IndustryBuildCard.jsx'
import { BattleTable } from './combat/shared.jsx'

export default function Item() {
  const id = Number(useParams().id)
  const info = useApi(() => api.type(id), [id])
  const cmp = useApi(() => api.compare(id), [id])
  const cmpReload = cmp.reload
  const queuedRef = useRef(null)

  // Fetch trade history on demand when an item is opened (for example from
  // the market browser). GET requests stay read-only; queue explicitly here.
  useEffect(() => {
    if (!id || queuedRef.current === id) return
    queuedRef.current = id
    const ctrl = new AbortController()
    let alive = true
    api.queueHistory(id, {}, ctrl.signal)
      .then(() => {
        if (!alive) return
        cmpReload()
      })
      .catch((e) => {
        if (!alive || e?.name === 'AbortError') return
        queuedRef.current = null
      })
    return () => {
      alive = false
      ctrl.abort()
      if (queuedRef.current === id) queuedRef.current = null
    }
  }, [id, cmpReload])

  const pending = cmp.data?.history_pending ?? 0
  // While history is being fetched in the background, poll for updates.
  useEffect(() => {
    if (!pending) return
    const t = setInterval(() => { if (!document.hidden) cmpReload() }, 4000)
    return () => clearInterval(t)
  }, [pending, cmpReload])

  const c = cmp.data?.comparison
  const isPlex = id === PLEX_TYPE_ID
  const refRegion = c?.reference_region ?? (isPlex ? PLEX_REGION : FORGE)
  const refName = isPlex ? 'Global PLEX market' : 'Jita'
  const t = info.data?.type ?? c?.type
  useEffect(() => {
    if (t?.name) {
      pushRecentItem(id, t.name)
      document.title = `${t.name} · Eden Index`
    }
    return () => { document.title = 'Eden Index' }
  }, [id, t?.name])
  const forge = c?.regions.find((r) => r.region_id === refRegion)
  // Only regions with meaningful stock count for cheapest/priciest (≥0.5% of the deepest book).
  const maxStock = Math.max(0, ...(c?.regions ?? []).map((r) => r.snapshot?.sell_volume ?? 0))
  const listed = (c?.regions ?? []).filter((r) => r.snapshot?.sell_p5 && r.snapshot.sell_volume > 0 && r.snapshot.sell_volume >= maxStock * 0.005)
  const traded = (c?.regions ?? []).reduce((a, r) => ({ isk: a.isk + (r.isk_volume_30d ?? 0), units: a.units + (r.volume_30d ?? 0), regions: a.regions + (r.volume_30d > 0 ? 1 : 0) }), { isk: 0, units: 0, regions: 0 })
  const cheapest = listed.reduce((a, r) => (!a || r.snapshot.sell_p5 < a.snapshot.sell_p5 ? r : a), null)
  const priciest = listed.reduce((a, r) => (!a || r.snapshot.sell_p5 > a.snapshot.sell_p5 ? r : a), null)

  if (info.error?.status === 404 || cmp.error?.status === 404) return <div className="empty">Unknown item #{id}.</div>

  return (
    <>
      <ErrorBox error={info.error || cmp.error} />
      <div className="card">
        <div className="crumbs" style={{ marginBottom: 8 }}>
          <Link to="/market">Market</Link>
          {info.data?.path?.map((g) => <span key={g.id}>› <Link to={`/market/${g.id}`}>{g.name}</Link></span>)}
        </div>
        <div className="row spread" style={{ alignItems: 'flex-start' }}>
          <div className="row" style={{ gap: 14, flexWrap: 'nowrap', alignItems: 'flex-start' }}>
            <img className="icon" src={typeIcon(id, 64)} width={64} height={64} alt="" />
            <div>
              <h1>{t?.name ?? `Item #${id}`}</h1>
              <div className="muted small" style={{ marginTop: 4 }}>
                Type ID {id}
                {t?.packaged_volume ? <> · {t.packaged_volume.toLocaleString()} m³ packaged</> : null}
                {t?.average_price ? <> · FC average {iskFull(t.average_price)}</> : null}
              </div>
            </div>
          </div>
          <div className="row">
            <TrackButton id={id} name={info.data?.type?.name} inBasket={info.data?.tracked} />
            <Link to={`/compare?types=${id}`} className="btn-link">Compare</Link>
            <Link to={`/alerts?type=${id}`} className="btn-link">🔔 Alert</Link>
            <a className="btn-link" href={csvUrl(`/types/${id}/compare`)}>Export CSV</a>
          </div>
        </div>
        {t?.description && <Description text={t.description} />}
      </div>

      {pending > 0 && <div className="notice"><span className="spinner" /> Fetching trade history from ESI for {pending} region{pending === 1 ? '' : 's'}… charts will update automatically.</div>}

      {cmp.loading && !c ? <Loading /> : c && (
        <>
          <div className="grid grid-4">
            <Stat label={isPlex ? 'Global PLEX sell (p5)' : 'Jita sell (p5)'} value={isk(forge?.snapshot?.sell_p5)} sub={forge?.snapshot ? `best buy ${isk(forge.snapshot.buy_max)}` : (isPlex ? 'not listed on the global PLEX market' : 'not listed in The Forge')} />
            <Stat label="Cheapest region (with real stock)" value={cheapest ? isk(cheapest.snapshot.sell_p5) : '—'} sub={cheapest ? <>{cheapest.region_name} · <Delta value={cheapest.vs_ref_pct} /></> : 'no sell orders'} />
            <Stat label="Most expensive region" value={priciest ? isk(priciest.snapshot.sell_p5) : '—'} sub={priciest ? <>{priciest.region_name} · <Delta value={priciest.vs_ref_pct} /></> : ''} />
            <Stat label="Traded, last 30 days (all regions)" value={traded.units ? `${num(traded.units)} units` : '—'} sub={traded.units ? `${isk(traded.isk)} ISK across ${traded.regions} region${traded.regions === 1 ? '' : 's'}` : pending ? 'history is being fetched' : 'no trade history yet'} />
            <Stat label={`${refName} ${monthLabel(c.prev_month)} → ${monthLabel(c.month)}`} value={<Delta value={forge?.mom_pct} />} sub={forge?.month_avg ? `avg ${isk(forge.month_avg)}` : 'no history yet'} />
          </div>
          <ForecastCard id={id} region={refRegion} refName={refName} />
          <IndustryBuildCard id={id} />
          <RecentBattleLosses id={id} />
          <HubTable c={c} />
          <RegionTable c={c} />
          <PriceByRegion c={c} />
          <HistoryCharts id={id} c={c} pending={pending} />
        </>
      )}
    </>
  )
}

function ForecastCard({ id, region = FORGE, refName = 'The Forge' }) {
  const fc = useApi(() => api.prediction(id, region), [id, region])
  const p = fc.data
  const title = <Link to={`/prediction/${id}/${region}`}>Price forecast</Link>

  if (!p && fc.loading) {
    return <Card title={title}><Loading label="Fitting the forecast…" /></Card>
  }
  if (!p) {
    return (
      <Card title={title}>
        {fc.error?.status === 404
          ? <div className="small muted">No forecast yet for this item in {refName}.</div>
          : <ErrorBox error={fc.error} />}
      </Card>
    )
  }

  return (
    <Card
      title={title}
      subtitle={`Thirty-day Holt-trend estimate for ${refName}, with the live cross-region spread. Open the forecast for the full chart and intervals.`}
    >
      <div className="grid grid-4">
        <Stat label="Predicted avg · 30d" value={isk(p.predicted_avg)} sub={<Delta value={p.vs_current_pct} goodUp />} />
        <Stat label="Predicted sell p5" value={isk(p.predicted_sell_p5)} />
        <Stat label="80% range" value={`${isk(p.low_80)} – ${isk(p.high_80)}`} />
        <Stat label="Confidence" value={`${Math.round(p.confidence)}%`} />
        <Stat label="Predicted volume / day" value={num(p.predicted_volume)} sub="units/day, not capped" />
        <Stat label="Best buy" value={isk(p.best_buy_price)} sub={p.best_buy_region_name || (p.best_buy_region_id ? `Region #${p.best_buy_region_id}` : 'no live regional data')} />
        <Stat label="Best sell" value={isk(p.best_sell_price)} sub={p.best_sell_region_name || (p.best_sell_region_id ? `Region #${p.best_sell_region_id}` : 'no live regional data')} />
        <Stat label="Cross-region gap" value={<Delta value={p.cross_region_gap_pct} goodUp />} sub={<><Delta value={p.predicted_gap_pct} goodUp /> predicted</>} />
      </div>
    </Card>
  )
}

function RecentBattleLosses({ id }) {
  const res = useApi((signal) => api.combat.battles({ type_id: id, limit: 5, sort: 'destroyed' }, signal), [id])
  const rows = Array.isArray(res.data?.battles) ? res.data.battles : []
  if (res.error && !res.data) return null
  if (res.loading && !res.data) {
    return <Card title="Recent battle losses"><Loading label="Loading battle losses…" /></Card>
  }
  return (
    <Card
      title="Recent battle losses"
      subtitle="Imported battles where killmails lost this item, highest destroyed value first."
      actions={<Link to={`/combat/battles?type_id=${id}`}>View battles →</Link>}
    >
      {rows.length ? <BattleTable rows={rows} compact pageSize={5} empty="No battle losses recorded." /> : (
        <div className="combat-soft-empty">
          <span className="muted">No imported battle losses for this item yet.</span>
          <Link className="btn-link" to="/combat/import">Import a battle</Link>
        </div>
      )}
    </Card>
  )
}

function Description({ text }) {
  const [open, setOpen] = useState(false)
  const clean = text.replace(/<[^>]+>/g, '').trim()
  if (!clean) return null
  const long = clean.length >= 260
  return (
    <p className="small muted" style={{ margin: '12px 0 0', maxWidth: 900, whiteSpace: 'pre-line', cursor: long ? 'pointer' : undefined }}
      {...(long ? {
        role: 'button',
        tabIndex: 0,
        'aria-expanded': open,
        onClick: () => setOpen(!open),
        onKeyDown: (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setOpen(!open) } },
      } : {})}>
      {open || !long ? clean : clean.slice(0, 260) + '… (more)'}
    </p>
  )
}

function TrackButton({ id, name, inBasket }) {
  const list = useWatchlist()
  const watching = list.some((w) => w.type_id === id)
  const toggle = () => {
    if (watching) watchlist.remove(id); else watchlist.add([{ type_id: id, name }])
    toast(watching ? 'Removed from your watchlist' : 'Added to your watchlist (saved in this browser)')
  }
  return (
    <>
      <button type="button" className={watching ? 'ghost' : 'primary'} onClick={toggle} title="Your watchlist is stored in this browser only">
        {watching ? '★ On my watchlist' : '☆ Add to watchlist'}
      </button>
      {inBasket && <span className="pill" title="Part of the site-wide Eden Index basket">in site basket</span>}
    </>
  )
}

function HubTable({ c }) {
  if (!c.hubs?.some((h) => h.snapshot)) return null
  return (
    <Card title="Trade hubs (station level)" subtitle="Order books inside the hub stations themselves, which is where most trading happens. Spread = gap between sell (p5) and best buy. Click a price to copy it.">
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Hub</th><th className="num">Sell (p5)</th><th className="num">Sell min</th><th className="num">Buy max</th>
              <th className="num">Spread</th><th className="num">Sell stock</th><th className="num">Buy depth</th><th className="num">vs Jita 4-4</th>
            </tr>
          </thead>
          <tbody>
            {c.hubs.map((h) => (
              <tr key={h.station_id} className={h.station_id === 60003760 ? 'ref' : ''}>
                <td className="name" title={h.name}>{h.short}</td>
                <td className="num"><Price value={h.snapshot?.sell_p5} /></td>
                <td className="num"><Price value={h.snapshot?.sell_min} /></td>
                <td className="num"><Price value={h.snapshot?.buy_max} /></td>
                <td className="num">{h.spread_pct != null ? h.spread_pct.toFixed(1) + '%' : '—'}</td>
                <td className="num">{num(h.snapshot?.sell_volume)}</td>
                <td className="num">{num(h.snapshot?.buy_volume)}</td>
                <td className="num">{h.station_id === 60003760 ? '—' : <Delta value={h.vs_ref_pct} />}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  )
}

function RegionTable({ c }) {
  const [cls, setCls] = usePersistentState('item.regionClass', 'all')
  const [onlyListed, setOnlyListed] = usePersistentState('item.onlyListed', true)
  const rows = c.regions.filter((r) => (cls === 'all' || r.space_class === cls) && (!onlyListed || r.snapshot))
  const present = SPACE_CLASSES.filter((s) => c.regions.some((r) => r.space_class === s))
  const refRegion = c.reference_region ?? FORGE
  const refName = refRegion === PLEX_REGION ? 'PLEX market' : 'Jita'
  return (
    <Card
      title="Regional comparison"
      subtitle={`Live order books for every region, compared against ${refName}, plus monthly and 30-day averages from trade history.`}
      actions={<>
        <Seg value={cls} onChange={setCls} options={[['all', 'All'], ...present.map((p) => [p, p])]} />
        <label className="row small"><input type="checkbox" checked={onlyListed} onChange={(e) => setOnlyListed(e.target.checked)} /> Only regions with orders</label>
      </>}
    >
      <SortTable
        rows={rows}
        rowKey={(r) => r.region_id}
        initialSort="isk_volume_30d"
        rowClass={(r) => (r.region_id === refRegion ? 'ref' : '')}
        pageSize={40}
        filterKey="region_name"
        filterPlaceholder="Filter regions…"
        columns={[
          { key: 'region_name', label: 'Region', className: 'name', render: (r) => <Link to={`/regions/${r.region_id}`}>{r.region_name}</Link> },
          { key: 'space_class', label: 'Space', render: (r) => <SpacePill cls={r.space_class} /> },
          { key: 'sell_p5', label: 'Sell (p5)', num: true, value: (r) => r.snapshot?.sell_p5, render: (r) => <Price value={r.snapshot?.sell_p5} /> },
          { key: 'sell_min', label: 'Sell min', num: true, value: (r) => r.snapshot?.sell_min, render: (r) => <Price value={r.snapshot?.sell_min} /> },
          { key: 'buy_max', label: 'Buy max', num: true, value: (r) => r.snapshot?.buy_max, render: (r) => <Price value={r.snapshot?.buy_max} /> },
          { key: 'sell_volume', label: 'Sell stock', num: true, value: (r) => r.snapshot?.sell_volume, render: (r) => num(r.snapshot?.sell_volume) },
          { key: 'vs_ref_pct', label: `vs ${refName}`, num: true, render: (r) => <Delta value={r.vs_ref_pct} /> },
          { key: 'month_avg', label: `Avg ${monthLabel(c.month)}`, num: true, render: (r) => isk(r.month_avg) },
          { key: 'mom_pct', label: 'MoM', num: true, render: (r) => <Delta value={r.mom_pct} /> },
          { key: 'avg_30d', label: '30d avg', num: true, render: (r) => isk(r.avg_30d) },
          { key: 'volume_30d', label: '30d traded (units)', num: true, render: (r) => num(r.volume_30d) },
          { key: 'isk_volume_30d', label: '30d traded (ISK)', num: true, render: (r) => isk(r.isk_volume_30d) },
          { key: 'trend_30d', label: '30d trend', num: true, title: 'Last 7 trading days vs first 7 of the last 30', render: (r) => <Delta value={r.trend_30d} /> },
          { key: 'volatility_30d', label: 'Volatility', num: true, title: 'Std-dev of daily price changes over 30 days', render: (r) => (r.volatility_30d != null ? r.volatility_30d.toFixed(1) + '%' : '—') },
        ]}
      />
    </Card>
  )
}

function PriceByRegion({ c }) {
  const refRegion = c.reference_region ?? FORGE
  const data = c.regions
    .filter((r) => r.snapshot?.sell_p5 && r.snapshot.sell_volume > 0)
    .sort((a, b) => a.snapshot.sell_p5 - b.snapshot.sell_p5)
    .slice(0, 30)
    .map((r) => ({ name: r.region_name, price: r.snapshot.sell_p5, id: r.region_id, vs: r.vs_ref_pct, stock: r.snapshot.sell_volume }))
  if (data.length < 2) return null
  return (
    <Card title="Sell price by region" subtitle={`Cheapest 30 regions by robust sell price. ${refRegion === PLEX_REGION ? 'Global PLEX market' : 'Jita'} highlighted.`}>
      <ResponsiveContainer width="100%" height={280}>
        <BarChart data={data} margin={{ top: 8, right: 8, left: 0, bottom: 60 }}>
          <CartesianGrid stroke="var(--border)" vertical={false} />
          <XAxis dataKey="name" angle={-45} textAnchor="end" interval={0} stroke="var(--text-muted)" fontSize={10} height={70} />
          <YAxis tickFormatter={(v) => isk(v, 1)} stroke="var(--text-muted)" fontSize={11} width={56} />
          <Tooltip cursor={{ fill: 'rgba(255,255,255,0.04)' }} content={({ active, payload }) => active && payload?.length ? (
            <div className="tt">
              <div className="tt-title">{payload[0].payload.name}</div>
              <div className="tt-row"><span>Sell (p5)</span><b>{iskFull(payload[0].value)}</b></div>
              <div className="tt-row"><span>vs {refRegion === PLEX_REGION ? 'PLEX' : 'Jita'}</span><b><Delta value={payload[0].payload.vs} /></b></div>
              <div className="tt-row"><span>Stock</span><b>{num(payload[0].payload.stock)}</b></div>
            </div>
          ) : null} />
          <Bar dataKey="price" radius={[4, 4, 0, 0]} isAnimationActive={false}>
            {data.map((d) => <Cell key={d.id} fill={d.id === refRegion ? 'var(--accent)' : 'var(--series-1)'} />)}
          </Bar>
        </BarChart>
      </ResponsiveContainer>
    </Card>
  )
}

const RANGES = [['90', '90d'], ['180', '6m'], ['365', '1y'], ['3650', 'All']]

function HistoryCharts({ id, c, pending }) {
  // Default regions: Jita plus the most liquid others, plus special space when present.
  const withHistory = c.regions.filter((r) => r.history_days > 0)
  const defaults = useMemo(() => {
    const ids = [c.reference_region ?? FORGE]
    for (const r of withHistory) if (ids.length < 5 && !ids.includes(r.region_id)) ids.push(r.region_id)
    for (const r of withHistory) if ((r.space_class === 'Pochven' || r.space_class === 'Zarzakh') && ids.length < 7 && !ids.includes(r.region_id)) ids.push(r.region_id)
    return ids
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id, withHistory.length])
  const [selected, setSelected] = useState(null)
  const sel = selected ?? defaults
  const [range, setRange] = usePersistentState('item.range', '180')
  const [gran, setGran] = usePersistentState('item.granularity', 'day')
  const [hidden, setHidden] = useState({})
  const [showMA, setShowMA] = usePersistentState('item.showMA', false)
  const hist = useApi(() => api.history(id, { regions: sel, days: range }), [id, sel.join(','), range, pending])

  const names = Object.fromEntries(c.regions.map((r) => [r.region_id, r.region_name]))
  const series = sel.map((rid, i) => ({ key: String(rid), label: names[rid] ?? rid, color: SERIES[i % 8] }))

  const { priceRows, volRows, monthRows } = useMemo(() => {
    const rows = hist.data?.rows ?? []
    const byDay = {}, byMonth = {}
    for (const h of rows) {
      const d = (byDay[h.day] ??= { day: h.day })
      d[h.region_id] = h.average
      d['v' + h.region_id] = h.volume
      const mk = h.day.slice(0, 7)
      const m = (byMonth[mk] ??= { day: mk, _isk: {}, _vol: {} })
      m._isk[h.region_id] = (m._isk[h.region_id] ?? 0) + h.average * h.volume
      m._vol[h.region_id] = (m._vol[h.region_id] ?? 0) + h.volume
    }
    const months = Object.values(byMonth).sort((a, b) => a.day.localeCompare(b.day)).map((m) => {
      const out = { day: m.day }
      for (const rid in m._vol) {
        out[rid] = m._vol[rid] ? m._isk[rid] / m._vol[rid] : null
        out['v' + rid] = m._vol[rid]
      }
      return out
    })
    const days = movingAverage(Object.values(byDay).sort((a, b) => a.day.localeCompare(b.day)), sel.map(String), 7)
    return { priceRows: gran === 'day' ? days : months, volRows: gran === 'day' ? days : months, monthRows: months }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hist.data, gran, sel.join(',')])

  const toggleRegion = (rid) => {
    if (sel.includes(rid)) setSelected(sel.filter((x) => x !== rid))
    else if (sel.length < 8) setSelected([...sel, rid])
  }
  const fmtX = gran === 'day' ? (d) => d.slice(5) : monthLabel
  const ma = showMA && gran === 'day'

  return (
    <>
      <Card
        title="Price history"
        subtitle="Daily volume-weighted average trade price from ESI market history (up to ~13 months, extended as Eden Index keeps collecting). Click legend entries to hide a series."
        actions={<>
          {gran === 'day' && <label className="row small" title="Trailing 7-day mean, dashed"><input type="checkbox" checked={showMA} onChange={(e) => setShowMA(e.target.checked)} /> 7d avg</label>}
          <Seg value={gran} onChange={setGran} options={[['day', 'Daily'], ['month', 'Monthly']]} />
          <Seg value={range} onChange={setRange} options={RANGES} />
        </>}
      >
        <div className="row small" style={{ marginBottom: 10 }}>
          <span className="muted">Regions (max 8):</span>
          <select value="" onChange={(e) => e.target.value && toggleRegion(Number(e.target.value))}>
            <option value="">+ add region…</option>
            {c.regions.filter((r) => !sel.includes(r.region_id) && (r.history_days > 0 || r.snapshot)).sort((a, b) => a.region_name.localeCompare(b.region_name)).map((r) => (
              <option key={r.region_id} value={r.region_id}>{r.region_name}</option>
            ))}
          </select>
          {sel.map((rid) => (
            <button key={rid} type="button" className="pill pill-btn" onClick={() => toggleRegion(rid)} title="Remove" aria-label={`Remove ${names[rid]}`}>{names[rid]} ✕</button>
          ))}
        </div>
        <Legend items={series} hidden={hidden} onToggle={(k) => setHidden({ ...hidden, [k]: !hidden[k] })} />
        <ErrorBox error={hist.error} />
        {hist.loading && !hist.data ? <Loading /> : priceRows.length ? (
          <ResponsiveContainer width="100%" height={320}>
            <LineChart data={priceRows} margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
              <CartesianGrid stroke="var(--border)" vertical={false} />
              <XAxis dataKey="day" tickFormatter={fmtX} stroke="var(--text-muted)" fontSize={11} minTickGap={30} />
              <YAxis domain={['auto', 'auto']} tickFormatter={(v) => isk(v, 1)} stroke="var(--text-muted)" fontSize={11} width={60} />
              <Tooltip content={<ChartTooltip labelFormat={gran === 'day' ? undefined : monthLabel} valueFormat={(v) => iskFull(v)} />} />
              {series.map((s) => !hidden[s.key] && (
                <Line key={s.key} dataKey={s.key} name={s.label} stroke={s.color} strokeWidth={ma ? 1 : 2} strokeOpacity={ma ? 0.45 : 1} dot={gran === 'month' ? { r: 3 } : false} activeDot={{ r: 4 }} connectNulls isAnimationActive={false} />
              ))}
              {ma && series.map((s) => !hidden[s.key] && (
                <Line key={s.key + '_ma'} dataKey={s.key + '_ma'} name={`${s.label} 7d avg`} stroke={s.color} strokeWidth={2} strokeDasharray="5 3" dot={false} connectNulls isAnimationActive={false} />
              ))}
            </LineChart>
          </ResponsiveContainer>
        ) : <div className="empty">{pending ? 'History is being fetched…' : 'No trade history for the selected regions.'}</div>}
        {volRows.length > 0 && (
          <>
            <h3 style={{ margin: '14px 0 4px' }}>Units traded</h3>
            <ResponsiveContainer width="100%" height={160}>
              <LineChart data={volRows} margin={{ top: 6, right: 16, left: 0, bottom: 0 }}>
                <CartesianGrid stroke="var(--border)" vertical={false} />
                <XAxis dataKey="day" tickFormatter={fmtX} stroke="var(--text-muted)" fontSize={11} minTickGap={30} />
                <YAxis tickFormatter={(v) => num(v)} stroke="var(--text-muted)" fontSize={11} width={60} />
                <Tooltip content={<ChartTooltip labelFormat={gran === 'day' ? undefined : monthLabel} valueFormat={num} />} />
                {series.map((s) => !hidden[s.key] && (
                  <Line key={s.key} dataKey={'v' + s.key} name={s.label} stroke={s.color} strokeWidth={1.5} dot={false} connectNulls isAnimationActive={false} />
                ))}
              </LineChart>
            </ResponsiveContainer>
          </>
        )}
      </Card>

      <SnapshotChart id={id} regions={sel} series={series} />

      <WeekdayCard rows={hist.data?.rows ?? []} series={series} range={range} />

      {monthRows.length > 0 && (
        <Card title="Monthly averages" subtitle="Volume-weighted average price per month and month-over-month change for the selected regions.">
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Month</th>
                  {series.map((s) => <th key={s.key} className="num"><span className="swatch" style={{ background: s.color }} /> {s.label}</th>)}
                </tr>
              </thead>
              <tbody>
                {[...monthRows].reverse().map((m, i, arr) => {
                  const prev = arr[i + 1]
                  return (
                    <tr key={m.day}>
                      <td>{monthLabel(m.day)}</td>
                      {series.map((s) => (
                        <td key={s.key} className="num">
                          {isk(m[s.key])}{' '}
                          {prev?.[s.key] && m[s.key] ? <span className="small"><Delta value={(m[s.key] / prev[s.key] - 1) * 100} /></span> : null}
                        </td>
                      ))}
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </Card>
      )}
    </>
  )
}

// SnapshotChart shows Eden Index's own daily order-book captures (robust sell
// price), which build up over time for every item, not just ones with history.
function SnapshotChart({ id, regions, series }) {
  const snaps = useApi(() => api.snapshots(id, { regions, days: 120 }), [id, regions.join(',')])
  const rows = useMemo(() => {
    const by = {}
    for (const s of snaps.data ?? []) if (s.sell_p5) (by[s.day] ??= { day: s.day })[s.region_id] = s.sell_p5
    return Object.values(by).sort((a, b) => a.day.localeCompare(b.day))
  }, [snaps.data])
  if (rows.length < 2) return null
  return (
    <Card title="Order book over time" subtitle="Daily robust sell price (p5) captured by Eden Index's own snapshots of the live order books.">
      <ResponsiveContainer width="100%" height={240}>
        <LineChart data={rows} margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
          <CartesianGrid stroke="var(--border)" vertical={false} />
          <XAxis dataKey="day" tickFormatter={(d) => d.slice(5)} stroke="var(--text-muted)" fontSize={11} minTickGap={30} />
          <YAxis domain={['auto', 'auto']} tickFormatter={(v) => isk(v, 1)} stroke="var(--text-muted)" fontSize={11} width={60} />
          <Tooltip content={<ChartTooltip valueFormat={iskFull} />} />
          {series.map((s) => <Line key={s.key} dataKey={s.key} name={s.label} stroke={s.color} strokeWidth={2} dot={rows.length < 20 ? { r: 3 } : false} connectNulls isAnimationActive={false} />)}
        </LineChart>
      </ResponsiveContainer>
    </Card>
  )
}

// WeekdayCard shows day-of-week seasonality: how each weekday's price and
// volume compare with the rest of its week, averaged over the selected range.
function WeekdayCard({ rows, series, range }) {
  const [region, setRegion] = useState(null)
  const rid = series.some((s) => s.key === region) ? region : series[0]?.key
  const profile = useMemo(() => weekdayProfile(rows.filter((r) => String(r.region_id) === rid)), [rows, rid])
  if (!rid) return null
  const color = series.find((s) => s.key === rid)?.color ?? SERIES[0]
  return (
    <Card
      title="Day-of-week pattern"
      subtitle="Average price and volume on each weekday relative to the rest of the same week, over the selected history range. Useful for timing buys and sells; effects under about 1% are usually noise."
      actions={series.length > 1 && (
        <select value={rid} onChange={(e) => setRegion(e.target.value)} aria-label="Region">
          {series.map((s) => <option key={s.key} value={s.key}>{s.label}</option>)}
        </select>
      )}
    >
      {!profile ? (
        <div className="empty">Needs at least four weeks of daily trades in this region{Number(range) < 60 ? '; try a longer range' : ''}.</div>
      ) : (
        <div className="grid grid-2">
          {[['price_pct', 'Price vs weekly mean', 1], ['volume_pct', 'Units traded vs weekly mean', 0]].map(([key, label, digits]) => (
            <div key={key}>
              <h3 style={{ marginBottom: 6 }}>{label}</h3>
              <ResponsiveContainer width="100%" height={180}>
                <BarChart data={profile} margin={{ top: 6, right: 8, left: 0, bottom: 0 }}>
                  <CartesianGrid stroke="var(--border)" vertical={false} />
                  <XAxis dataKey="day" stroke="var(--text-muted)" fontSize={11} />
                  <YAxis tickFormatter={(v) => v.toFixed(digits) + '%'} stroke="var(--text-muted)" fontSize={11} width={48} />
                  <ReferenceLine y={0} stroke="var(--border-strong)" />
                  <Tooltip cursor={{ fill: 'rgba(255,255,255,0.04)' }} content={<ChartTooltip valueFormat={(v) => pct(v, 2)} />} />
                  <Bar dataKey={key} name={label} radius={[3, 3, 3, 3]} isAnimationActive={false}>
                    {profile.map((p) => <Cell key={p.day} fill={key === 'price_pct' ? (p[key] < 0 ? 'var(--good)' : 'var(--bad)') : color} />)}
                  </Bar>
                </BarChart>
              </ResponsiveContainer>
            </div>
          ))}
        </div>
      )}
    </Card>
  )
}
