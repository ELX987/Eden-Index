import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { Bar, BarChart, CartesianGrid, Cell, Line, LineChart, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api, FORGE } from '../api.js'
import { useApi, useMonths, usePersistentState, useRegions, useTypeNames } from '../hooks.js'
import { useWatchlist, watchlist } from '../local.js'
import { ago, divergeColor, isk, monthLabel, num, pct, SERIES } from '../format.js'
import { bubbleTitle, defaultBubbles, defaultConfig, loadConfig, moveBubble, newId, newTab, saveConfig } from '../dashboardConfig.js'
import { Bubble, LayoutSettings, TabBar } from '../components/dashboard.jsx'
import { useBubbleState } from '../bubble.js'
import { Card, ChartTooltip, Delta, ErrorBox, Legend, Loading, MonthSelect, RegionSelect, Seg, SortTable, SpacePill, Stat, TypeLink } from '../components/ui.jsx'

// Trade hub regions shown on the hub board.
const HUBS = [
  [60003760, 10000002, 'Jita 4-4'],
  [60008494, 10000043, 'Amarr VIII'],
  [60011866, 10000032, 'Dodixie'],
  [60005686, 10000042, 'Hek'],
  [60004588, 10000030, 'Rens'],
]
const BOARD_TYPES = [34, 35, 36, 37, 38, 39, 40, 11399, 40520, 16273, 4051, 28668]

export default function Dashboard() {
  const regions = useRegions()
  // The basket is the site-wide one, or this browser's own watchlist.
  const [basketSource, setBasketSource] = usePersistentState('basket.source', 'server')
  const mine = useWatchlist()
  const mineIds = mine.map((w) => w.type_id).slice(0, watchlist.max)
  const overCap = mine.length > watchlist.max
  const useMine = basketSource === 'mine' && mineIds.length > 0
  const mineKey = useMine ? mineIds.join(',') : ''
  const index = useApi(() => api.index({ months: 12, types: useMine ? mineIds : undefined }), [mineKey])
  const basketPicker = (
    <Seg value={useMine ? 'mine' : 'server'} onChange={(v) => setBasketSource(v)}
      options={[['server', 'Site basket'], ['mine', `My watchlist${mine.length ? ` (${mine.length})` : ''}`]]} />
  )
  const status = useApi(() => api.status(), [])

  const [config, setConfig] = useState(loadConfig)
  useEffect(() => saveConfig(config), [config])
  const [editing, setEditing] = useState(false)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [dragging, setDragging] = useState(null)
  const tab = config.tabs.find((t) => t.id === config.activeTab) ?? config.tabs[0]

  // Updates go through the latest state so quick successive changes all stick.
  const updateTab = (fn) => setConfig((c) => ({ ...c, tabs: c.tabs.map((t) => (t.id === tab.id ? { ...t, ...fn(t) } : t)) }))
  const patchTab = (patch) => updateTab(() => patch)
  const patchBubble = (id, patch) => updateTab((t) => ({ bubbles: t.bubbles.map((b) => (b.id === id ? { ...b, ...patch } : b)) }))
  const setBubbleState = (id) => (key, v) => updateTab((t) => ({ state: { ...t.state, [id]: { ...t.state[id], [key]: v } } }))
  const move = (id, delta, dragged) => updateTab((t) => ({
    bubbles: dragged ? moveBubble(t.bubbles, dragged, { target: id }) : moveBubble(t.bubbles, id, { delta: nextVisibleDelta(t.bubbles, id, delta) }),
  }))
  const addTab = (from) => {
    const t = from ? { ...structuredClone(from), id: newId(), name: `${from.name} copy`.slice(0, 40) } : newTab(`Tab ${config.tabs.length + 1}`)
    setConfig((c) => ({ ...c, tabs: [...c.tabs, t], activeTab: t.id }))
  }

  const st = status.data
  const inflation = index.data?.reference_inflation?.filter((p) => p.index) ?? []
  const lastInfl = inflation.at(-1)?.index
  const prevInfl = inflation.at(-2)?.index
  const marketRegions = regions.filter((r) => r.active_orders > 0).length
  const firstRun = st && !st.last_success?.snapshots

  const content = {
    'stat-regions': () => <Stat label="Regions with live markets" value={marketRegions || '—'} sub={`${regions.length} regions known`} />,
    'stat-orders': () => <Stat label="Live orders indexed" value={num(regions.reduce((s, r) => s + r.active_orders, 0))} sub={st?.last_success?.snapshots ? `order books ${ago(st.last_success.snapshots.finished_at)}` : 'awaiting first snapshot'} />,
    'stat-inflation': () => <Stat label="Jita basket inflation (MoM)" value={lastInfl && prevInfl ? pct((lastInfl / prevInfl - 1) * 100, 2) : '—'} sub={`${useMine ? 'my watchlist' : 'site basket'} of ${index.data?.basket_size ?? 0} items`} />,
    'stat-history': () => <Stat label="History rows" value={num(st?.counts?.market_history)} sub={`${num(st?.counts?.market_snapshots)} order-book rows`} />,
    'eden-index': () => <EdenIndexCard data={index.data} loading={index.loading} error={index.error} />,
    'index-trend': () => <IndexTrend data={index.data} />,
    basket: () => <BasketCard inflation={inflation} picker={basketPicker} mine={useMine} empty={basketSource === 'mine' && !mineIds.length} error={index.error} loading={index.loading} />,
    movers: () => <MoversCard regions={regions} />,
    'hub-board': () => <HubBoardCard />,
  }
  const visible = tab.bubbles.filter((b) => !b.hidden)
  const hidden = tab.bubbles.filter((b) => b.hidden)

  return (
    <>
      <TabBar config={config} onSelect={(id) => setConfig((c) => ({ ...c, activeTab: id }))} onAdd={() => addTab(null)}
        onRename={(id, name) => setConfig((c) => ({ ...c, tabs: c.tabs.map((t) => (t.id === id ? { ...t, name } : t)) }))}
        editing={editing} onToggleEdit={() => setEditing(!editing)} settingsOpen={settingsOpen} onToggleSettings={() => setSettingsOpen(!settingsOpen)} />

      <div className="page-head">
        <div>
          <h1>New Eden market overview</h1>
          <p>Regional price differences and month-over-month movement across every region with a market, including nullsec, Pochven and Zarzakh. All prices come from public ESI order books and trade history.</p>
        </div>
      </div>

      {basketSource === 'mine' && overCap && (
        <div className="notice" role="status">
          Your watchlist has {mine.length} items; only the first {watchlist.max} are used as the dashboard basket (API limit per request).
        </div>
      )}

      {firstRun && (
        <div className="notice">
          <span className="spinner" /> Eden Index is collecting its first data from ESI (static data, then all regional order books, then history). This takes a few minutes. See <Link to="/status">Data Sources</Link> for progress.
        </div>
      )}

      {settingsOpen && (
        <LayoutSettings config={config} tab={tab} onTab={patchTab} onDuplicate={() => addTab(tab)}
          onDelete={() => setConfig((c) => {
            const tabs = c.tabs.filter((t) => t.id !== tab.id)
            return { ...c, tabs, activeTab: tabs[0].id }
          })}
          onResetTab={() => patchTab({ bubbles: defaultBubbles(), state: {} })}
          onImport={setConfig} onResetAll={() => setConfig(defaultConfig())} onClose={() => setSettingsOpen(false)} />
      )}

      {editing && (
        <div className="notice dash-edit-note">
          Drag bubbles to reorder them, or use ← → and the width buttons.
          {hidden.length > 0 && <> Hidden: {hidden.map((b) => (
            <button key={b.id} type="button" className="chip" onClick={() => patchBubble(b.id, { hidden: false })} title="Show again">+ {bubbleTitle(b.id)}</button>
          ))}</>}
        </div>
      )}

      {visible.length ? (
        <div className="dash-grid">
          {visible.map((b) => (
            <Bubble key={`${tab.id}:${b.id}`} layout={b} editing={editing} dragging={dragging} onDragging={setDragging}
              state={tab.state[b.id]} onState={setBubbleState(b.id)}
              onChange={(patch) => patchBubble(b.id, patch)}
              onMove={(delta, dragged) => move(b.id, delta, dragged)}>
              {content[b.id]()}
            </Bubble>
          ))}
        </div>
      ) : (
        <div className="empty">Every bubble on this tab is hidden. <button type="button" className="ghost" onClick={() => setSettingsOpen(true)}>Open settings</button></div>
      )}
    </>
  )
}

// nextVisibleDelta turns a one-step move into the distance to the next visible
// bubble, so a move never looks like a no-op by swapping with a hidden one.
function nextVisibleDelta(bubbles, id, step) {
  const i = bubbles.findIndex((b) => b.id === id)
  for (let j = i + step; j >= 0 && j < bubbles.length; j += step) {
    if (!bubbles[j].hidden) return j - i
  }
  return 0
}

function BasketCard({ inflation, picker, mine, empty, error, loading }) {
  return (
    <Card title="Jita basket price level" actions={picker}
      subtitle={`Volume-weighted monthly average of ${mine ? 'your watchlist (stored in this browser)' : 'the site basket'} in The Forge, indexed to the first month (=100).`}>
      <ErrorBox error={error} />
      {empty ? <div className="empty">Your watchlist is empty. <Link to="/watchlist">Add items or import a CSV</Link>.</div> : inflation.length ? (
        <ResponsiveContainer width="100%" height={260}>
          <LineChart data={inflation} margin={{ top: 8, right: 16, left: 0, bottom: 0 }}>
            <CartesianGrid stroke="var(--border)" strokeDasharray="0" vertical={false} />
            <XAxis dataKey="month" tickFormatter={monthLabel} stroke="var(--text-muted)" fontSize={11} />
            <YAxis domain={['auto', 'auto']} stroke="var(--text-muted)" fontSize={11} width={44} />
            <ReferenceLine y={100} stroke="var(--border-strong)" />
            <Tooltip content={<ChartTooltip labelFormat={monthLabel} valueFormat={(v) => v.toFixed(1)} />} />
            <Line dataKey="index" name="Basket index" stroke="var(--series-1)" strokeWidth={2} dot={{ r: 3 }} activeDot={{ r: 5 }} />
          </LineChart>
        </ResponsiveContainer>
      ) : error ? null : loading ? <Loading label="Waiting for trade history" /> : <div className="empty">No basket history yet.</div>}
    </Card>
  )
}

const isNum = (v) => typeof v === 'number' && Number.isFinite(v)
const isStr = (v) => typeof v === 'string'
const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v)

function MoversCard({ regions }) {
  const months = useMonths()
  const [moverRegion, setMoverRegion] = useBubbleState('region', FORGE, isNum)
  const [moverMonth, setMoverMonth] = useBubbleState('month', '', isStr)
  const movers = useApi(() => api.movers({ region: moverRegion, month: moverMonth, limit: 8 }), [moverRegion, moverMonth])
  return (
    <Card
      title="Top movers"
      subtitle="Biggest month-over-month changes in volume-weighted average price (items with history in this region)."
      actions={<>
        <RegionSelect regions={regions} value={moverRegion} onChange={(v) => setMoverRegion(v ?? FORGE)} />
        <MonthSelect months={months} value={moverMonth || months[0]} onChange={setMoverMonth} />
      </>}
    >
      <ErrorBox error={movers.error} />
      <div className="grid grid-3">
        <MoverList title="Gainers" rows={movers.data?.gainers} />
        <MoverList title="Decliners" rows={movers.data?.losers} />
        <MoverList title="Most traded (ISK · units)" rows={movers.data?.most_traded} showIsk />
      </div>
    </Card>
  )
}

function HubBoardCard() {
  const board = useApi(() => api.prices({ types: BOARD_TYPES, regions: HUBS.map((h) => h[0]) }), [])
  return (
    <Card title="Hub board" subtitle="Robust sell price (volume-weighted best 5% of sell orders) inside the five empire hub stations. % is vs Jita 4-4.">
      <HubBoard rows={board.data} />
    </Card>
  )
}

function EdenIndexCard({ data, loading, error }) {
  const [view, setView] = useBubbleState('view', 'chart', (v) => ['chart', 'table'].includes(v))
  const [cls, setCls] = useBubbleState('class', 'all', (v) => ['all', 'Empire', 'NPC Null', 'Sov Null'].includes(v))
  const rows = useMemo(() => {
    const list = (data?.regions ?? []).filter((r) => r.current && r.current_items >= Math.max(3, (data.basket_size ?? 0) * 0.25))
    return cls === 'all' ? list : list.filter((r) => r.space_class === cls)
  }, [data, cls])
  return (
    <Card
      title="The Eden Index · regional cost of goods"
      subtitle="Geometric mean of each region's price relative to Jita for the watchlist basket. 100 = Jita parity; 120 = 20% more expensive. Bars: blue is cheaper than Jita, red is pricier."
      actions={<>
        <Seg value={cls} onChange={setCls} options={[['all', 'All'], ['Empire', 'Empire'], ['NPC Null', 'NPC null'], ['Sov Null', 'Sov null']]} />
        <Seg value={view} onChange={setView} options={[['chart', 'Chart'], ['table', 'Table']]} />
      </>}
    >
      <ErrorBox error={error} />
      {loading && !data ? <Loading /> : view === 'chart' ? (
        rows.length ? (
          <ResponsiveContainer width="100%" height={Math.max(220, rows.length * 22 + 40)}>
            <BarChart data={rows.map((r) => ({ ...r, delta: r.current - 100 }))} layout="vertical" margin={{ top: 14, right: 40, left: 10, bottom: 4 }} barCategoryGap={2}>
              <CartesianGrid stroke="var(--border)" horizontal={false} />
              <XAxis type="number" domain={[(lo) => Math.min(-20, Math.floor(lo / 10) * 10), (hi) => Math.max(20, Math.ceil(hi / 10) * 10)]} tickFormatter={(v) => v + 100} stroke="var(--text-muted)" fontSize={11} />
              <YAxis type="category" dataKey="region_name" width={130} stroke="var(--text-muted)" fontSize={11} interval={0} />
              <ReferenceLine x={0} stroke="var(--accent)" strokeDasharray="4 3" label={{ value: 'Jita = 100', fill: 'var(--accent)', fontSize: 11, position: 'top' }} />
              <Tooltip cursor={{ fill: 'rgba(255,255,255,0.04)' }} content={({ active, payload }) => active && payload?.length ? (
                <div className="tt">
                  <div className="tt-title">{payload[0].payload.region_name}</div>
                  <div className="tt-row"><span>Index</span><b>{payload[0].payload.current.toFixed(1)}</b></div>
                  <div className="tt-row"><span>Items priced</span><b>{payload[0].payload.current_items}</b></div>
                  <div className="tt-row"><span>Space</span><b>{payload[0].payload.space_class}</b></div>
                </div>
              ) : null} />
              <Bar dataKey="delta" radius={4} isAnimationActive={false}>
                {rows.map((r) => <Cell key={r.region_id} fill={divergeColor(r.current - 100)} />)}
              </Bar>
            </BarChart>
          </ResponsiveContainer>
        ) : <div className="empty">No index yet. It needs order-book snapshots of the watchlist items.</div>
      ) : (
        <SortTable
          rows={rows}
          rowKey={(r) => r.region_id}
          initialSort="current"
          initialDir="asc"
          rowClass={(r) => (r.region_id === FORGE ? 'ref' : '')}
          columns={[
            { key: 'region_name', label: 'Region', render: (r) => <Link to={`/regions/${r.region_id}`}>{r.region_name}</Link> },
            { key: 'space_class', label: 'Space', render: (r) => <SpacePill cls={r.space_class} /> },
            { key: 'current', label: 'Index (live)', num: true, render: (r) => r.current?.toFixed(1) },
            { key: 'vs', label: 'vs Jita', num: true, value: (r) => r.current - 100, render: (r) => <Delta value={r.current - 100} /> },
            { key: 'last_month', label: 'Index (last month)', num: true, value: (r) => r.series?.at(-2)?.index, render: (r) => r.series?.at(-2)?.index?.toFixed(1) ?? '—' },
            { key: 'current_items', label: 'Items priced', num: true },
          ]}
        />
      )}
    </Card>
  )
}

const TREND_DEFAULT = [10000043, 10000032, 10000042, 10000030, 10000070, 10001000]

function IndexTrend({ data }) {
  const [hidden, setHidden] = useBubbleState('hidden', {}, isObj)
  const series = useMemo(() => {
    if (!data?.regions) return []
    const by = Object.fromEntries(data.regions.map((r) => [r.region_id, r]))
    return TREND_DEFAULT.filter((id) => by[id]?.series?.some((p) => p.index)).map((id, i) => ({ key: String(id), label: by[id].region_name, color: SERIES[i], region: by[id] }))
  }, [data])
  const rows = useMemo(() => (data?.months ?? []).map((m, i) => {
    const row = { month: m }
    for (const s of series) row[s.key] = s.region.series[i]?.index ?? null
    return row
  }), [data, series])
  return (
    <Card title="Index over time" subtitle="Monthly Eden Index from trade history for major hubs and special space. 100 = Jita.">
      {series.length ? (
        <>
          <Legend items={series} hidden={hidden} onToggle={(k) => setHidden({ ...hidden, [k]: !hidden[k] })} />
          <ResponsiveContainer width="100%" height={240}>
            <LineChart data={rows} margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
              <CartesianGrid stroke="var(--border)" vertical={false} />
              <XAxis dataKey="month" tickFormatter={monthLabel} stroke="var(--text-muted)" fontSize={11} />
              <YAxis domain={['auto', 'auto']} stroke="var(--text-muted)" fontSize={11} width={44} />
              <ReferenceLine y={100} stroke="var(--accent)" strokeDasharray="4 3" />
              <Tooltip content={<ChartTooltip labelFormat={monthLabel} valueFormat={(v) => v.toFixed(1)} />} />
              {series.map((s) => !hidden[s.key] && (
                <Line key={s.key} dataKey={s.key} name={s.label} stroke={s.color} strokeWidth={2} dot={false} connectNulls activeDot={{ r: 4 }} />
              ))}
            </LineChart>
          </ResponsiveContainer>
        </>
      ) : <Loading label="Waiting for trade history" />}
    </Card>
  )
}

function MoverList({ title, rows, showIsk }) {
  return (
    <div style={{ minWidth: 0 }}>
      <h3 style={{ marginBottom: 8 }}>{title}</h3>
      {!rows?.length ? <div className="muted small">Not enough history yet.</div> : (
        <div className="table-wrap"><table>
          <tbody>
            {rows.map((m) => (
              <tr key={m.type_id}>
                <td className="name"><TypeLink id={m.type_id} name={m.name} size={20} /></td>
                <td className="num">{showIsk ? isk(m.month_isk) : isk(m.month_avg)}</td>
                {showIsk && <td className="num muted" title="Units traded this month">{num(m.month_volume)}</td>}
                <td className="num"><Delta value={m.mom_pct} /></td>
              </tr>
            ))}
          </tbody>
        </table></div>
      )}
    </div>
  )
}

function HubBoard({ rows }) {
  const table = useMemo(() => {
    if (!rows) return []
    const by = {}
    for (const s of rows) (by[s.type_id] ??= {})[s.region_id] = s
    return BOARD_TYPES.filter((t) => by[t]).map((t) => ({ type_id: t, prices: by[t] }))
  }, [rows])
  const typeNames = useTypeNames(BOARD_TYPES)
  if (!rows) return <Loading />
  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr>
            <th>Item</th>
            {HUBS.map(([id, , label]) => <th key={id} className="num">{label}</th>)}
          </tr>
        </thead>
        <tbody>
          {table.map((r) => {
            const ref = r.prices[HUBS[0][0]]?.sell_p5
            return (
              <tr key={r.type_id}>
                <td className="name"><TypeLink id={r.type_id} name={typeNames[r.type_id] ?? `#${r.type_id}`} size={20} /></td>
                {HUBS.map(([id]) => {
                  const p = r.prices[id]?.sell_p5
                  return (
                    <td key={id} className="num">
                      {isk(p)} {id !== HUBS[0][0] && p && ref ? <span className="small"><Delta value={(p / ref - 1) * 100} /></span> : null}
                    </td>
                  )
                })}
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

