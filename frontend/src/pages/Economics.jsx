import { useMemo, useState } from 'react'
import { Link, NavLink, useParams } from 'react-router-dom'
import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api } from '../api.js'
import { useApi, usePersistentState, useTypeNames } from '../hooks.js'
import { isk, monthLabel, num, pct, SERIES } from '../format.js'
import { Card, ChartTooltip, ErrorBox, Legend, Loading, Seg, SortTable, Stat, TypeLink } from '../components/ui.jsx'
import { m3 } from '../trade.js'

const ECON_SECTIONS = [
  ['', 'Overview'],
  ['mining', 'Mining'],
  ['destruction', 'Destruction'],
  ['sinks', 'Sinks & faucets'],
  ['indices', 'Price indices'],
  ['regions', 'Regional figures'],
]

const RANGES = [['12', '1 year'], ['36', '3 years'], ['120', 'All']]
const BANDS = ['High Sec', 'Low Sec', 'Null Sec (NPC)', 'Null Sec (Sov)', 'Null Sec', 'Wormhole', 'Wormhole (Shattered, Drifter and Thera)', 'Pochven', 'Zarzakh', 'Non-Universe (Void, Abyssal, CCP)']

const fromMonths = (months) => {
  const d = new Date()
  d.setUTCDate(1)
  d.setUTCMonth(d.getUTCMonth() - Number(months))
  return d.toISOString().slice(0, 10)
}
const ym = (day) => day.slice(0, 7)
const tick = (day) => monthLabel(ym(day))

// pivot turns long rows into chart points: [{ day, [key]: value }].
function pivot(rows, metric, keyOf = (r) => r.key) {
  const by = new Map()
  for (const r of rows ?? []) {
    if (metric && r.metric !== metric) continue
    const p = by.get(r.day) ?? { day: r.day }
    const k = keyOf(r)
    p[k] = (p[k] ?? 0) + r.value
    by.set(r.day, p)
  }
  return [...by.values()].sort((a, b) => a.day.localeCompare(b.day))
}
const keysOf = (rows, order = []) => {
  const s = new Set((rows ?? []).map((r) => r.key))
  return [...order.filter((k) => s.has(k)), ...[...s].filter((k) => !order.includes(k)).sort()]
}
const latestDay = (rows) => (rows ?? []).reduce((m, r) => (r.day > m ? r.day : m), '')
const sumWhere = (rows, pred) => (rows ?? []).reduce((s, r) => (pred(r) ? s + r.value : s), 0)

function useSeries(params, deps) {
  return useApi(() => api.economics.series(params).then((r) => r.rows), deps)
}

// MultiLine draws one or more series on a single shared axis with a legend
// (toggleable) whenever there is more than one series.
function MultiLine({ data, keys, labels = {}, format = isk, height = 260, xFormat = tick }) {
  const [hidden, setHidden] = useState({})
  if (!data?.length) return <div className="empty">No data yet.</div>
  return (
    <>
      {keys.length > 1 && (
        <Legend items={keys.map((k, i) => ({ key: k, label: labels[k] ?? k, color: SERIES[i % SERIES.length] }))} hidden={hidden}
          onToggle={(k) => setHidden((h) => ({ ...h, [k]: !h[k] }))} />
      )}
      <ResponsiveContainer width="100%" height={height}>
        <LineChart data={data} margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
          <CartesianGrid stroke="var(--border)" vertical={false} />
          <XAxis dataKey="day" tickFormatter={xFormat} stroke="var(--text-muted)" fontSize={11} minTickGap={24} />
          <YAxis tickFormatter={(v) => (format === isk ? isk(v, v && Math.abs(v) < 1e3 ? 2 : 1) : format(v))} stroke="var(--text-muted)" fontSize={11} width={58} domain={["auto", "auto"]} />
          <Tooltip content={<ChartTooltip labelFormat={xFormat} valueFormat={format} />} />
          {keys.map((k, i) => !hidden[k] && (
            <Line key={k} dataKey={k} name={labels[k] ?? k} stroke={SERIES[i % SERIES.length]} strokeWidth={2} dot={false} activeDot={{ r: 4 }} connectNulls />
          ))}
        </LineChart>
      </ResponsiveContainer>
    </>
  )
}

export default function Economics() {
  const section = useParams().section ?? ''
  const summary = useApi(() => api.economics.summary(), [])
  const [range, setRange] = usePersistentState('econ.range', '36')
  const empty = summary.data && !summary.data.datasets.length
  const Section = { '': Overview, mining: Mining, destruction: Destruction, sinks: Sinks, indices: Indices, regions: RegionalFigures }[section]

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Economics</h1>
          <p>The wider New Eden economy from the <a href="https://www.eveonline.com/news" target="_blank" rel="noreferrer">Monthly Economic Report</a> raw data published by Fenris Creations (FC, formerly CCP): ISK money supply, mining of ore, ice, moon materials and gas, production, destruction, ISK sinks and faucets and CCP’s price indices. Imported automatically each month.</p>
        </div>
          <div className="field"><span>Range</span><Seg value={range} onChange={setRange} options={RANGES} /></div>
      </div>
      <nav className="tabs" aria-label="Economics sections">
        {ECON_SECTIONS.map(([s, l]) => (
          <NavLink key={s} to={s ? `/economics/${s}` : '/economics'} end className={({ isActive }) => `tab ${isActive ? 'active' : ''}`}>{l}</NavLink>
        ))}
      </nav>
      <ErrorBox error={summary.error} />
      {empty ? (
        <div className="notice">No Monthly Economic Report has been imported yet. The <code>mer</code> job downloads it shortly after startup (see <Link to="/status">Data Sources</Link>).</div>
      ) : !Section ? <div className="empty">Unknown section.</div> : <Section range={range} summary={summary.data} />}
    </>
  )
}

// ---------------------------------------------------------------------------

function Overview({ range, summary }) {
  const from = fromMonths(range)
  const supply = useSeries({ dataset: 'money_supply', from, bucket: 'month', agg: 'last', metrics: 'total_isk,character_isk,corporation_isk' }, [from])
  const velocity = useSeries({ dataset: 'money_supply', from, bucket: 'month', agg: 'avg', metrics: 'isk_velocity' }, [from])
  const mpd = useSeries({ dataset: 'mpd', from, bucket: 'month', agg: 'sum' }, [from])
  const sup = useMemo(() => pivot(supply.data, null, (r) => r.metric), [supply.data])
  const prev = sup.at(-2)?.total_isk
  const flows = useMemo(() => pivot(mpd.data, null, (r) => r.metric), [mpd.data])
  const last = flows.at(-1)

  return (
    <>
      <div className="grid grid-4">
        <Stat label="Total ISK money supply" value={isk(summary?.total_isk)} sub={`MER, ${summary?.money_supply_day}`} />
        <Stat label="Held by characters" value={isk(summary?.character_isk)} sub={summary?.total_isk ? `${((summary.character_isk / summary.total_isk) * 100).toFixed(1)}% of supply` : ''} />
        <Stat label="Held by corporations" value={isk(summary?.corporation_isk)} sub={summary?.total_isk ? `${((summary.corporation_isk / summary.total_isk) * 100).toFixed(1)}% of supply` : ''} />
        <Stat label="Supply change (MoM)" value={prev && sup.at(-1) ? pct((sup.at(-1).total_isk / prev - 1) * 100, 2) : '—'} sub={`ISK velocity ${summary?.isk_velocity?.toFixed(3) ?? '—'}`} />
      </div>
      <div className="grid grid-4" style={{ marginTop: 12 }}>
        <Stat label="Mined value (latest month)" value={isk(last?.mined_value)} sub={last ? monthLabel(ym(last.day)) : ''} />
        <Stat label="Produced value" value={isk(last?.produced_value)} sub="industry output" />
        <Stat label="Destroyed value" value={isk(last?.destroyed_value)} sub="ships & modules lost" />
        <Stat label="Destroyed / produced" value={last?.produced_value ? `${((last.destroyed_value / last.produced_value) * 100).toFixed(1)}%` : '—'} sub="share of output destroyed" />
      </div>
      <div className="grid grid-2">
        <Card title="ISK money supply" subtitle="Month-end total ISK held by characters and corporations.">
          {supply.loading && !supply.data ? <Loading /> : <MultiLine data={sup} keys={['total_isk', 'character_isk', 'corporation_isk']} labels={{ total_isk: 'Total', character_isk: 'Characters', corporation_isk: 'Corporations' }} />}
        </Card>
        <Card title="ISK velocity" subtitle="Monthly average of daily ISK velocity (how often ISK changes hands).">
          {velocity.loading && !velocity.data ? <Loading /> : <MultiLine data={pivot(velocity.data, 'isk_velocity', () => 'velocity')} keys={['velocity']} format={(v) => v.toFixed(3)} />}
        </Card>
      </div>
      <Card title="Mining, production & destruction" subtitle="Monthly ISK value across all of New Eden.">
        {mpd.loading && !mpd.data ? <Loading /> : <MultiLine data={flows} keys={['mined_value', 'produced_value', 'destroyed_value']} labels={{ mined_value: 'Mined', produced_value: 'Produced', destroyed_value: 'Destroyed' }} />}
      </Card>
    </>
  )
}

// ---------------------------------------------------------------------------

const RESOURCES = [['asteroid', 'Asteroid ore'], ['ice', 'Ice'], ['moon', 'Moon ore'], ['gas', 'Gas']]

function Mining({ range }) {
  const from = fromMonths(range)
  const [res, setRes] = usePersistentState('econ.mining.resource', 'asteroid')
  const band = useSeries({ dataset: 'mining_band', from, bucket: 'month', agg: 'sum' }, [from])
  const region = useSeries({ dataset: 'mining_region' }, [])
  const moon = useSeries({ dataset: 'moon_class', from, bucket: 'month', agg: 'sum' }, [from])
  const moonRegion = useSeries({ dataset: 'moon_region' }, [])
  const mpd = useSeries({ dataset: 'mpd', from, bucket: 'month', agg: 'sum', metrics: 'mined_value' }, [from])

  const metric = `${res}_volume_mined`
  const bandData = useMemo(() => pivot(band.data, metric), [band.data, metric])
  const bandKeys = keysOf(band.data, BANDS)
  const lastMonth = latestDay(band.data)
  const latest = (band.data ?? []).filter((r) => r.day === lastMonth)
  const regionDay = latestDay(region.data)
  const regionRows = useMemo(() => {
    const m = {}
    for (const r of region.data ?? []) {
      if (r.day !== regionDay) continue
      m[r.key] ??= { region: r.key }
      m[r.key][r.metric] = r.value
    }
    return Object.values(m)
  }, [region.data, regionDay])
  const moonData = useMemo(() => pivot(moon.data, null), [moon.data])
  const moonKeys = keysOf(moon.data, ['r4', 'r8', 'r16', 'r32', 'r64'])
  const moonRegionDay = latestDay(moonRegion.data)
  const moonRegionRows = useMemo(() => {
    const m = {}
    for (const r of moonRegion.data ?? []) {
      if (r.day !== moonRegionDay) continue
      m[r.key] ??= { region: r.key, total: 0 }
      m[r.key][r.metric] = r.value
      m[r.key].total += r.value
    }
    return Object.values(m)
  }, [moonRegion.data, moonRegionDay])

  return (
    <>
      <div className="grid grid-4">
        {RESOURCES.map(([k, l]) => {
          const mined = sumWhere(latest, (r) => r.metric === `${k}_volume_mined`)
          const wasted = sumWhere(latest, (r) => r.metric === `${k}_volume_wasted`)
          return <Stat key={k} label={`${l} mined`} value={m3(mined)} sub={`${lastMonth ? monthLabel(ym(lastMonth)) : ''}${mined ? ` · ${((wasted / (mined + wasted)) * 100).toFixed(1)}% wasted` : ''}`} />
        })}
      </div>
      <Card title="Volume mined by security band" subtitle="Monthly m³ mined. Pick a resource; each line is a security band."
        actions={<Seg value={res} onChange={setRes} options={RESOURCES} />}>
        {band.loading && !band.data ? <Loading /> : <MultiLine data={bandData} keys={bandKeys} format={m3} />}
      </Card>
      <div className="grid grid-2">
        <Card title="Mined value" subtitle="Monthly ISK value of everything mined, by security band.">
          {mpd.loading && !mpd.data ? <Loading /> : <MultiLine data={pivot(mpd.data, 'mined_value')} keys={keysOf(mpd.data, BANDS)} />}
        </Card>
        <Card title="Moon materials by rarity" subtitle="Monthly units extracted (Metenox and refinery) per moon class.">
          {moon.loading && !moon.data ? <Loading /> : <MultiLine data={moonData} keys={moonKeys} format={(v) => num(Math.round(v))} />}
        </Card>
      </div>
      <Card title={`Mining by region · ${regionDay ? monthLabel(ym(regionDay)) : ''}`} subtitle="m³ mined per region in the latest imported month.">
        <SortTable rows={regionRows} rowKey={(r) => r.region} initialSort="asteroid_volume_mined" filterKey="region" pageSize={25} columns={[
          { key: 'region', label: 'Region', className: 'name' },
          ...RESOURCES.map(([k, l]) => ({ key: `${k}_volume_mined`, label: l, num: true, render: (r) => m3(r[`${k}_volume_mined`]) })),
          { key: 'waste', label: 'Ore wasted', num: true, value: (r) => r.asteroid_volume_wasted, render: (r) => (r.asteroid_volume_mined ? `${((r.asteroid_volume_wasted / (r.asteroid_volume_mined + r.asteroid_volume_wasted)) * 100).toFixed(1)}%` : '—') },
        ]} />
      </Card>
      <Card title={`Moon materials by region · ${moonRegionDay ? monthLabel(ym(moonRegionDay)) : ''}`}>
        <SortTable rows={moonRegionRows} rowKey={(r) => r.region} initialSort="total" filterKey="region" pageSize={15} columns={[
          { key: 'region', label: 'Region', className: 'name' },
          { key: 'metenox_mining', label: 'Metenox drills', num: true, render: (r) => num(Math.round(r.metenox_mining ?? 0)) },
          { key: 'refinery_mining', label: 'Refinery extraction', num: true, render: (r) => num(Math.round(r.refinery_mining ?? 0)) },
          { key: 'total', label: 'Total units', num: true, render: (r) => num(Math.round(r.total)) },
        ]} />
      </Card>
    </>
  )
}

// ---------------------------------------------------------------------------

const KILL_METRICS = [['isk_lost', 'ISK lost'], ['kills', 'Kills'], ['isk_destroyed', 'ISK destroyed']]

function Destruction({ range }) {
  const from = fromMonths(range)
  const [metric, setMetric] = usePersistentState('econ.kills.metric', 'isk_lost')
  const [grain, setGrain] = usePersistentState('econ.kills.grain', 'month')
  const daily = useSeries({ dataset: 'kills_daily', from, bucket: grain, agg: 'sum', metrics: metric }, [from, grain, metric])
  const regions = useSeries({ dataset: 'kills_region' }, [])
  const ships = useSeries({ dataset: 'kills_ship' }, [])
  const fights = useSeries({ dataset: 'battles', from }, [from])
  const mpd = useSeries({ dataset: 'mpd', from, bucket: 'month', agg: 'sum', metrics: 'destroyed_value' }, [from])
  const regionDay = latestDay(regions.data)
  const shipDay = latestDay(ships.data)
  const regionRows = useMemo(() => rowsFor(regions.data, regionDay), [regions.data, regionDay])
  const shipRows = useMemo(() => rowsFor(ships.data, shipDay).map((r) => ({ ...r, type_id: Number(r.key) })), [ships.data, shipDay])
  const names = useTypeNames(shipRows.slice(0, 200).map((r) => r.type_id))
  const battleRows = useMemo(() => battleList(fights.data), [fights.data])
  const fmt = metric === 'kills' ? (v) => num(Math.round(v)) : isk
  const totals = regionRows.reduce((t, r) => ({ kills: t.kills + (r.kills ?? 0), lost: t.lost + (r.isk_lost ?? 0), destroyed: t.destroyed + (r.isk_destroyed ?? 0) }), { kills: 0, lost: 0, destroyed: 0 })

  return (
    <>
      <div className="grid grid-4">
        <Stat label="Kills" value={num(totals.kills)} sub={regionDay ? monthLabel(ym(regionDay)) : ''} />
        <Stat label="ISK lost" value={isk(totals.lost)} sub="value of ships and fittings lost" />
        <Stat label="ISK destroyed" value={isk(totals.destroyed)} sub="removed from the game (not dropped)" />
        <Stat label="Average loss" value={totals.kills ? isk(totals.lost / totals.kills) : '—'} sub="ISK lost per kill" />
      </div>
      <Card title="Destruction by security band" subtitle="From the MER kill dump, aggregated by Eden Index. Older months appear as more reports are imported."
        actions={<><Seg value={metric} onChange={setMetric} options={KILL_METRICS} /><Seg value={grain} onChange={setGrain} options={[['day', 'Daily'], ['month', 'Monthly']]} /></>}>
        {daily.loading && !daily.data ? <Loading /> : <MultiLine data={pivot(daily.data, metric)} keys={keysOf(daily.data, BANDS)} format={fmt} xFormat={grain === 'day' ? (d) => d.slice(5) : tick} />}
      </Card>
      <Card title="Destroyed value history" subtitle="Monthly ISK value destroyed by security band (MER).">
        {mpd.loading && !mpd.data ? <Loading /> : <MultiLine data={pivot(mpd.data, 'destroyed_value')} keys={keysOf(mpd.data, BANDS)} />}
      </Card>
      <div className="grid grid-2">
        <Card title={`Kills by region · ${regionDay ? monthLabel(ym(regionDay)) : ''}`}>
          <SortTable rows={regionRows} rowKey={(r) => r.key} initialSort="isk_lost" filterKey="key" pageSize={15} columns={[
            { key: 'key', label: 'Region', className: 'name' },
            { key: 'kills', label: 'Kills', num: true, render: (r) => num(r.kills) },
            { key: 'isk_lost', label: 'ISK lost', num: true, render: (r) => isk(r.isk_lost) },
            { key: 'isk_destroyed', label: 'Destroyed', num: true, render: (r) => isk(r.isk_destroyed) },
          ]} />
        </Card>
        <Card title={`Most destroyed hulls · ${shipDay ? monthLabel(ym(shipDay)) : ''}`} subtitle="Top 200 victim ship types by ISK lost.">
          <SortTable rows={shipRows} rowKey={(r) => r.key} initialSort="isk_lost" pageSize={15} columns={[
            { key: 'type_id', label: 'Ship', className: 'name', render: (r) => <TypeLink id={r.type_id} name={names[r.type_id] ?? `#${r.type_id}`} size={20} /> },
            { key: 'kills', label: 'Losses', num: true, render: (r) => num(r.kills) },
            { key: 'isk_lost', label: 'ISK lost', num: true, render: (r) => isk(r.isk_lost) },
          ]} />
        </Card>
      </div>
      <Card title="Biggest battles" subtitle="Clock hours in a single solar system with 25 or more kills, ranked by ISK lost. Computed by Eden Index from the MER kill dump (the 50 largest per month).">
        {fights.loading && !fights.data ? <Loading /> : (
          <SortTable rows={battleRows} rowKey={(r) => r.id} initialSort="isk_lost" pageSize={15} filterKey="system" empty="No battles in the imported reports for this range." columns={[
            { key: 'when', label: 'When (UTC)', value: (r) => r.id, render: (r) => `${r.day} ${r.hour}` },
            { key: 'system', label: 'System', className: 'name' },
            { key: 'region', label: 'Region' },
            { key: 'band', label: 'Space', render: (r) => <span className="muted">{r.band}</span> },
            { key: 'kills', label: 'Kills', num: true, render: (r) => num(r.kills) },
            { key: 'isk_lost', label: 'ISK lost', num: true, render: (r) => isk(r.isk_lost) },
            { key: 'isk_destroyed', label: 'ISK destroyed', num: true, render: (r) => isk(r.isk_destroyed) },
          ]} />
        )}
      </Card>
    </>
  )
}

// battleList turns battle rows (key "HH:00 | system | region | band") into
// one record per fight.
function battleList(rows) {
  const m = {}
  for (const r of rows ?? []) {
    const id = `${r.day} ${r.key}`
    if (!m[id]) {
      const [hour, system, region, band] = r.key.split(' | ')
      m[id] = { id, day: r.day, hour, system, region, band }
    }
    m[id][r.metric] = r.value
  }
  return Object.values(m)
}

function rowsFor(rows, day) {
  const m = {}
  for (const r of rows ?? []) {
    if (r.day !== day) continue
    m[r.key] ??= { key: r.key }
    m[r.key][r.metric] = r.value
  }
  return Object.values(m)
}

// ---------------------------------------------------------------------------

function Sinks({ range }) {
  const from = fromMonths(range)
  const sf = useSeries({ dataset: 'sinks_faucets', from, bucket: 'month', agg: 'sum' }, [from])
  const comm = useSeries({ dataset: 'commodity_faucets', from, bucket: 'month', agg: 'sum' }, [from])
  const months = useMemo(() => [...new Set((sf.data ?? []).map((r) => r.day))].sort().reverse(), [sf.data])
  const [pick, setPick] = useState('')
  const month = pick || months[0] || ''
  const totals = useMemo(() => pivot(sf.data, null, (r) => (r.metric === 'entry_faucet_value' ? 'faucets' : 'sinks'))
    .map((p) => ({ ...p, sinks: -(p.sinks ?? 0), net: (p.faucets ?? 0) + (p.sinks ?? 0) })), [sf.data])
  const entries = useMemo(() => rowsFor(sf.data, month).map((r) => ({ ...r, faucet: r.entry_faucet_value ?? 0, sink: -(r.entry_sink_value ?? 0) })), [sf.data, month])
  const commRows = useMemo(() => rowsFor(comm.data, month), [comm.data, month])
  const cur = totals.find((t) => t.day === month)

  return (
    <>
      <div className="grid grid-4">
        <Stat label="ISK faucets" value={isk(cur?.faucets)} sub={month ? monthLabel(ym(month)) : ''} />
        <Stat label="ISK sinks" value={isk(cur?.sinks)} sub="removed from circulation" />
        <Stat label="Faucets − sinks" value={isk(cur?.net)} sub="net of recorded faucets and sinks" />
        <label className="field">Month
          <select value={month} onChange={(e) => setPick(e.target.value)} aria-label="Month">
            {months.map((m) => <option key={m} value={m}>{monthLabel(ym(m))}</option>)}
          </select>
        </label>
      </div>
      <Card title="Faucets vs sinks" subtitle="Monthly ISK entering (faucets) and leaving (sinks) the economy, and the net.">
        {sf.loading && !sf.data ? <Loading /> : <MultiLine data={totals} keys={['faucets', 'sinks', 'net']} labels={{ faucets: 'Faucets', sinks: 'Sinks', net: 'Net' }} />}
      </Card>
      <div className="grid grid-2">
        <Card title="Faucets" subtitle="Where new ISK came from.">
          <SortTable rows={entries.filter((e) => e.faucet > 0)} rowKey={(r) => r.key} initialSort="faucet" pageSize={15} filterKey="key" columns={[
            { key: 'key', label: 'Source', className: 'name' },
            { key: 'faucet', label: 'ISK in', num: true, render: (r) => isk(r.faucet) },
          ]} />
        </Card>
        <Card title="Sinks" subtitle="Where ISK left the game.">
          <SortTable rows={entries.filter((e) => e.sink > 0)} rowKey={(r) => r.key} initialSort="sink" pageSize={15} filterKey="key" columns={[
            { key: 'key', label: 'Sink', className: 'name' },
            { key: 'sink', label: 'ISK out', num: true, render: (r) => isk(r.sink) },
          ]} />
        </Card>
      </div>
      <Card title="Commodity faucets" subtitle="Value of items paid out by NPCs (loot, rewards) by item group. Negative values are net sinks.">
        <SortTable rows={commRows} rowKey={(r) => r.key} initialSort="value" pageSize={15} filterKey="key" columns={[
          { key: 'key', label: 'Item group', className: 'name' },
          { key: 'value', label: 'ISK value', num: true, render: (r) => isk(r.value) },
        ]} />
      </Card>
    </>
  )
}

// ---------------------------------------------------------------------------

function Indices({ range }) {
  const from = fromMonths(range)
  const rows = useSeries({ dataset: 'indices', from, metrics: 'price_change,price_change_weighted,total_value' }, [from])
  const shipModule = useMemo(() => shipModuleIndex(rows.data), [rows.data])
  const lastSM = shipModule.at(-1)
  const yearAgo = shipModule.at(-13)
  // Each primary index moves by the sum of its weighted sub-index changes;
  // chaining those gives an index level, rebased to 100 at the range start.
  const { data, keys, latest } = useMemo(() => {
    const byMonth = {}
    const subs = {}
    for (const r of rows.data ?? []) {
      const [primary, sub] = r.key.split(' | ')
      if (r.metric === 'price_change_weighted') {
        byMonth[r.day] ??= {}
        byMonth[r.day][primary] = (byMonth[r.day][primary] ?? 0) + r.value
      } else if (r.metric === 'price_change') {
        const prev = subs[r.key]
        if (!prev || r.day > prev.day) subs[r.key] = { key: r.key, primary, sub, change: r.value, day: r.day }
      }
    }
    const level = {}
    const pts = Object.keys(byMonth).sort().map((day) => {
      const p = { day }
      for (const [k, v] of Object.entries(byMonth[day])) {
        level[k] = (level[k] ?? 100) * (1 + v)
        p[k] = level[k]
      }
      return p
    })
    const last = latestDay(rows.data)
    return { data: pts, keys: Object.keys(level).sort(), latest: Object.values(subs).filter((s) => s.day === last) }
  }, [rows.data])

  return (
    <>
      <Card title="FC economy price indices" subtitle="Consumer, mineral and producer price indices, chained from MER monthly weighted sub-index changes (100 = start of range).">
        {rows.loading && !rows.data ? <Loading /> : <MultiLine data={data} keys={keys} format={(v) => v.toFixed(1)} />}
      </Card>
      <div className="grid grid-4">
        <Stat label="Ship index" value={lastSM?.ships?.toFixed(1) ?? '—'} sub={lastSM && yearAgo ? <>{pct((lastSM.ships / yearAgo.ships - 1) * 100, 1)} year on year</> : 'needs 13 months of data'} />
        <Stat label="Module index" value={lastSM?.modules?.toFixed(1) ?? '—'} sub={lastSM && yearAgo ? <>{pct((lastSM.modules / yearAgo.modules - 1) * 100, 1)} year on year</> : 'needs 13 months of data'} />
        <Stat label="Ships MoM" value={shipModule.length > 1 ? pct((lastSM.ships / shipModule.at(-2).ships - 1) * 100, 2) : '—'} sub={lastSM ? monthLabel(ym(lastSM.day)) : ''} />
        <Stat label="Modules MoM" value={shipModule.length > 1 ? pct((lastSM.modules / shipModule.at(-2).modules - 1) * 100, 2) : '—'} sub="value-weighted" />
      </div>
      <Card title="Ship & module price index" subtitle="Eden Index calculation from the MER consumer sub-indices: Tech I, Tech II, Tech III and faction ships, and Tech I, Tech II and officer modules, weighted by traded value and chained monthly (100 = start of range).">
        {rows.loading && !rows.data ? <Loading /> : <MultiLine data={shipModule} keys={['ships', 'modules']} labels={{ ships: 'Ships', modules: 'Modules' }} format={(v) => v.toFixed(1)} />}
      </Card>
      <Card title="Sub-index changes · latest month" subtitle="Month-over-month price change of each basket in FC’s indices.">
        <SortTable rows={latest} rowKey={(r) => r.key} initialSort="change" pageSize={30} filterKey="sub" columns={[
          { key: 'primary', label: 'Index' },
          { key: 'sub', label: 'Basket', className: 'name' },
          { key: 'change', label: 'MoM change', num: true, value: (r) => r.change - 1, render: (r) => pct((r.change - 1) * 100, 2) },
        ]} />
      </Card>
    </>
  )
}

const SHIP_BASKET = /^(Tech I|Tech II|Tech III|Faction) ships$/i
const MODULE_BASKET = /^(Tech I|Tech II|Officer) modules$/i

// shipModuleIndex chains the value-weighted monthly price change of the ship
// and module baskets into two index levels.
function shipModuleIndex(rows) {
  const by = {}
  for (const r of rows ?? []) {
    if (r.metric === 'price_change_weighted') continue
    const sub = r.key.split(' | ')[1] ?? ''
    const group = SHIP_BASKET.test(sub) ? 'ships' : MODULE_BASKET.test(sub) ? 'modules' : null
    if (!group) continue
    const k = `${r.day}|${group}|${sub}`
    by[k] ??= { day: r.day, group }
    by[k][r.metric] = r.value
  }
  const months = {}
  for (const b of Object.values(by)) {
    if (!b.total_value || !b.price_change) continue
    months[b.day] ??= { ships: [0, 0], modules: [0, 0] }
    months[b.day][b.group][0] += b.total_value * (b.price_change - 1)
    months[b.day][b.group][1] += b.total_value
  }
  const level = { ships: 100, modules: 100 }
  return Object.keys(months).sort().map((day) => {
    for (const g of ['ships', 'modules']) {
      const [chg, w] = months[day][g]
      if (w > 0) level[g] *= 1 + chg / w
    }
    return { day, ships: level.ships, modules: level.modules }
  })
}

// ---------------------------------------------------------------------------

const FIGURES = [['trade_value', 'Trade value'], ['produced_value', 'Produced'], ['mined_value', 'Mined'], ['destroyed_value', 'Destroyed'], ['npc_bounties', 'NPC bounties'], ['loyalty_points', 'LP paid']]

function RegionalFigures() {
  const figs = useSeries({ dataset: 'region_figures' }, [])
  const months = useMemo(() => [...new Set((figs.data ?? []).map((r) => r.day))].sort().reverse(), [figs.data])
  const [pick, setPick] = useState('')
  const month = pick || months[0] || ''
  const rows = useMemo(() => rowsFor(figs.data, month), [figs.data, month])
  const total = (k) => rows.reduce((s, r) => s + (r[k] ?? 0), 0)

  return (
    <>
      <div className="grid grid-4">
        <Stat label="Trade value (all regions)" value={isk(total('trade_value'))} sub={month ? monthLabel(ym(month)) : ''} />
        <Stat label="Produced" value={isk(total('produced_value'))} />
        <Stat label="Mined" value={isk(total('mined_value'))} />
        <label className="field">Month
          <select value={month} onChange={(e) => setPick(e.target.value)} aria-label="Month">
            {months.map((m) => <option key={m} value={m}>{monthLabel(ym(m))}</option>)}
          </select>
        </label>
      </div>
      <Card title="Key economic figures by region" subtitle="FC’s per-region totals for the month. Wormhole space is reported as two pseudo-regions.">
        {figs.loading && !figs.data ? <Loading /> : (
          <SortTable rows={rows} rowKey={(r) => r.key} initialSort="trade_value" filterKey="key" pageSize={30} columns={[
            { key: 'key', label: 'Region', className: 'name' },
            ...FIGURES.map(([k, l]) => ({ key: k, label: l, num: true, render: (r) => (k === 'loyalty_points' ? num(r[k]) : isk(r[k])) })),
          ]} />
        )}
      </Card>
    </>
  )
}
