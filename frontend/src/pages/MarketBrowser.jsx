import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { CartesianGrid, Line, LineChart, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api, csvUrl, FORGE } from '../api.js'
import { useApi, useGroupsState, useMonths, useRegions } from '../hooks.js'
import { isk, monthLabel, num, SERIES } from '../format.js'
import { Card, ChartTooltip, Delta, ErrorBox, Legend, Loading, MonthSelect, RegionSelect, SortTable, Stat, TypeLink } from '../components/ui.jsx'

export default function MarketBrowser() {
  const { groupId } = useParams()
  const gid = Number(groupId ?? 0)
  const [params, setParams] = useSearchParams()
  const region = Number(params.get('region') ?? FORGE)
  const months = useMonths()
  const month = params.get('month') ?? ''
  const regions = useRegions()
  const { data: groups, error: groupsError, loading: groupsLoading, reload: reloadGroups } = useGroupsState()
  const nav = useNavigate()

  const setParam = (k, v) => {
    const p = new URLSearchParams(params)
    if (v) p.set(k, v); else p.delete(k)
    setParams(p, { replace: true })
  }
  const go = (id) => nav(`/market${id ? `/${id}` : ''}?${params.toString()}`)

  const ov = useApi(() => api.group(gid, { region, month, limit: 500 }), [gid, region, month])
  const regionName = regions.find((r) => r.region_id === region)?.name ?? 'region'

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Market browser</h1>
          <p>Drill down from category to subcategory to individual items. Prices are compared to Jita (The Forge) and to the previous month for the selected region.</p>
        </div>
        <div className="controls">
          <RegionSelect label="Region" regions={regions} value={region} onChange={(v) => setParam('region', v)} />
          <MonthSelect label="Month" months={months} value={month || months[0]} onChange={(v) => setParam('month', v)} />
        </div>
      </div>
      <div className="browser">
        <section className="card tree-card">
          <GroupTree groups={groups} loading={groupsLoading} error={groupsError} onRetry={reloadGroups} selected={gid} onSelect={go} />
        </section>
        <div className="grid" style={{ gap: 16 }}>
          <ErrorBox error={ov.error} />
          {ov.loading && !ov.data ? <Loading /> : ov.data && (
            <GroupView ov={ov.data} regionName={regionName} onGroup={go} gid={ov.data.group?.id ?? 0} region={region} month={month} reload={ov.reload} loading={ov.loading} />
          )}
        </div>
      </div>
    </>
  )
}

function GroupView({ ov, regionName, onGroup, gid, region, month, reload, loading }) {
  const isRef = region === FORGE
  const items = ov.items ?? []
  const missingStats = items.filter((i) => (i.sell_p5 || i.buy_max) && (i.mom_pct == null || i.mom_source === 'orders' || i.month_volume == null)).length
  const queuedRef = useRef('')
  // History and stats for items in this group are fetched on demand. Explicitly
  // queue the missing history after the read-only overview loads.
  useEffect(() => {
    if (!gid || !items.length) return
    const key = `${gid}:${region}:${month}`
    if (queuedRef.current === key) return
    queuedRef.current = key
    const ctrl = new AbortController()
    let alive = true
    api.queueGroupHistory(gid, { region, month, limit: 500 }, ctrl.signal)
      .then(() => { if (alive) reload() })
      .catch((e) => {
        if (!alive || e?.name === 'AbortError') return
        queuedRef.current = ''
      })
    return () => {
      alive = false
      ctrl.abort()
      if (queuedRef.current === key) queuedRef.current = ''
    }
  }, [gid, region, month, items.length, reload])
  // Keep refreshing while the background history queue fills in the table.
  useEffect(() => {
    if (!gid || missingStats === 0) return
    const t = setInterval(() => { if (!document.hidden) reload() }, 25000)
    return () => clearInterval(t)
  }, [gid, missingStats, reload])

  return (
    <>
      <Card>
        <div className="crumbs" style={{ marginBottom: 6 }}>
          <button type="button" className="link-btn" onClick={() => onGroup(0)}>Market</button>
          {ov.path?.map((g) => (
            <span key={g.id}>› <button type="button" className="link-btn" onClick={() => onGroup(g.id)}>{g.name}</button></span>
          ))}
        </div>
        <div className="row spread">
          <div>
            <h1>{ov.group?.name ?? 'All categories'}</h1>
            {ov.group?.description && <p className="muted" style={{ margin: '4px 0 0', maxWidth: 800 }}>{ov.group.description}</p>}
          </div>
          {gid > 0 && (
            <div className="row">
              {loading && <span className="spinner" />}
              <Link className="btn-link" to={`/heatmap?group=${gid}`}>Heatmap</Link>
              <a className="btn-link" href={csvUrl(`/groups/${gid}`, { region, month, limit: 5000 })}>Export CSV</a>
            </div>
          )}
        </div>
        <div className="grid grid-4" style={{ marginTop: 14 }}>
          <Stat label="Items" value={num(ov.total_items)} sub={`in ${regionName}`} />
          <Stat label={isRef ? 'Reference region' : 'Median vs Jita'} value={isRef ? 'Jita' : <Delta value={ov.median_vs_ref_pct} />} sub="robust sell price, live order books" />
          <Stat label={`Median change ${monthLabel(ov.prev_month)} → ${monthLabel(ov.month)}`} value={<Delta value={ov.median_mom_pct} />} sub="volume-weighted monthly average" />
          <Stat label="Subcategories" value={ov.subgroups?.length ?? 0} />
        </div>
      </Card>

      {gid > 0 && <GroupTrendCard gid={gid} region={region} regionName={regionName} />}

      {ov.subgroups?.length > 0 && (
        <Card title={gid ? 'Subcategories' : 'Categories'} subtitle="Median price vs Jita and median month-over-month change of the items inside.">
          <div className="subgroups">
            {ov.subgroups.map((g) => (
              <button type="button" key={g.id} className="subgroup" onClick={() => onGroup(g.id)}>
                <span className="t">{g.name}</span>
                <span className="small muted">{g.listed}/{g.types} listed</span>
                <span className="row small" style={{ gap: 12, marginTop: 4 }}>
                  {!isRef && <span title="median vs Jita">Jita <Delta value={g.median_vs_ref_pct} /></span>}
                  <span title="median month-over-month">MoM <Delta value={g.median_mom_pct} /></span>
                </span>
              </button>
            ))}
          </div>
        </Card>
      )}

      {gid > 0 && (
        <Card
          title="Items"
          subtitle={`${items.length < ov.total_items ? `Top ${items.length} of ${ov.total_items} by liquidity. ` : ''}Month columns fill in as trade history is fetched on demand; ° marks MoM taken from order-book averages instead${missingStats ? ` (${missingStats} pending)` : ''}.`}
        >
          <SortTable
            rows={items}
            rowKey={(r) => r.type_id}
            initialSort="month_isk"
            pageSize={100}
            filterKey="name"
            filterPlaceholder="Filter items…"
            columns={[
              { key: 'name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.name} size={20} /> },
              { key: 'sell_p5', label: 'Sell (p5)', num: true, render: (r) => isk(r.sell_p5), title: 'Volume-weighted average of the cheapest 5% of sell volume' },
              { key: 'buy_max', label: 'Best buy', num: true, render: (r) => isk(r.buy_max) },
              { key: 'sell_volume', label: 'Sell stock', num: true, render: (r) => num(r.sell_volume) },
              ...(isRef ? [] : [
                { key: 'ref_sell_p5', label: 'Jita sell', num: true, render: (r) => isk(r.ref_sell_p5) },
                { key: 'vs_ref_pct', label: 'vs Jita', num: true, render: (r) => <Delta value={r.vs_ref_pct} /> },
              ]),
              { key: 'month_avg', label: `Avg ${monthLabel(ov.month)}`, num: true, render: (r) => isk(r.month_avg) },
              { key: 'prev_month_avg', label: `Avg ${monthLabel(ov.prev_month)}`, num: true, render: (r) => isk(r.prev_month_avg) },
              { key: 'mom_pct', label: 'MoM', num: true, title: 'Month-over-month change. ° = from monthly order-book averages (no trade history yet)', render: (r) => <><Delta value={r.mom_pct} />{r.mom_source === 'orders' && <span className="muted" title="From Eden Index's monthly order-book averages; trade history not fetched yet">°</span>}</> },
              { key: 'month_isk', label: 'Traded (ISK)', num: true, render: (r) => isk(r.month_isk) },
              { key: 'month_volume', label: 'Traded (units)', num: true, title: `Units traded in ${monthLabel(ov.month)}`, render: (r) => (r.month_volume ? num(r.month_volume) : '—') },
            ]}
          />
        </Card>
      )}
    </>
  )
}

// GroupTrendCard charts the category's monthly price level and its gap to Jita.
function GroupTrendCard({ gid, region, regionName }) {
  const trend = useApi(() => api.groupTrend(gid, { region, months: 12 }), [gid, region])
  const pts = (trend.data?.points ?? []).filter((p) => p.region_level || p.ref_level || p.vs_ref)
  const isRef = region === FORGE
  if (trend.loading && !trend.data) return <Card title="Category trend"><Loading /></Card>
  if (pts.length < 2) return null
  const levelSeries = [{ key: 'region_level', label: regionName, color: SERIES[0] }, ...(isRef ? [] : [{ key: 'ref_level', label: 'The Forge', color: SERIES[1] }])]
  return (
    <div className="grid grid-2">
      <Card title="Category price level" subtitle="Geometric-mean price of the category's items, indexed to the first month with data (=100). Uses trade history, else monthly order-book averages.">
        <Legend items={levelSeries} />
        <ResponsiveContainer width="100%" height={220}>
          <LineChart data={pts} margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
            <CartesianGrid stroke="var(--border)" vertical={false} />
            <XAxis dataKey="month" tickFormatter={monthLabel} stroke="var(--text-muted)" fontSize={11} />
            <YAxis domain={['auto', 'auto']} stroke="var(--text-muted)" fontSize={11} width={44} />
            <ReferenceLine y={100} stroke="var(--border-strong)" />
            <Tooltip content={<ChartTooltip labelFormat={monthLabel} valueFormat={(v) => v.toFixed(1)} />} />
            {levelSeries.map((s) => <Line key={s.key} dataKey={s.key} name={s.label} stroke={s.color} strokeWidth={2} dot={{ r: 3 }} connectNulls isAnimationActive={false} />)}
          </LineChart>
        </ResponsiveContainer>
      </Card>
      {!isRef && (
        <Card title={`${regionName} vs Jita over time`} subtitle="Category price in this region relative to The Forge (100 = parity), month by month.">
          <ResponsiveContainer width="100%" height={244}>
            <LineChart data={pts} margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
              <CartesianGrid stroke="var(--border)" vertical={false} />
              <XAxis dataKey="month" tickFormatter={monthLabel} stroke="var(--text-muted)" fontSize={11} />
              <YAxis domain={['auto', 'auto']} stroke="var(--text-muted)" fontSize={11} width={44} />
              <ReferenceLine y={100} stroke="var(--accent)" strokeDasharray="4 3" />
              <Tooltip content={({ active, payload, label }) => active && payload?.length ? (
                <div className="tt">
                  <div className="tt-title">{monthLabel(label)}</div>
                  <div className="tt-row"><span>vs Jita</span><b>{payload[0].value?.toFixed(1)}</b></div>
                  <div className="tt-row"><span>Items compared</span><b>{payload[0].payload.items}</b></div>
                </div>
              ) : null} />
              <Line dataKey="vs_ref" name="vs Jita" stroke={SERIES[0]} strokeWidth={2} dot={{ r: 3 }} connectNulls isAnimationActive={false} />
            </LineChart>
          </ResponsiveContainer>
        </Card>
      )}
    </div>
  )
}

// GroupTree renders the market group hierarchy with lazy expansion.
function GroupTree({ groups, loading, error, onRetry, selected, onSelect }) {
  const [expanded, setExpanded] = useState({})
  const [filter, setFilter] = useState('')
  const { children, byId } = useMemo(() => {
    const children = {}, byId = {}
    for (const g of groups ?? []) {
      byId[g.id] = g
      ;(children[g.parent_id ?? 0] ??= []).push(g)
    }
    for (const k in children) children[k].sort((a, b) => a.name.localeCompare(b.name))
    return { children, byId }
  }, [groups])

  // The path to the selected group is open unless the user collapsed it.
  const onPath = useMemo(() => {
    const open = {}
    for (let g = byId[selected]; g; g = byId[g.parent_id]) open[g.id] = true
    return open
  }, [selected, byId])

  const matches = useMemo(() => {
    if (filter.trim().length < 2) return null
    const f = filter.toLowerCase()
    const keep = {}
    for (const g of groups ?? []) {
      if (g.name.toLowerCase().includes(f)) {
        for (let p = g; p; p = byId[p.parent_id]) keep[p.id] = true
      }
    }
    return keep
  }, [filter, groups, byId])

  if (error) return <ErrorBox error={error} />
  if (loading && !groups) return <Loading label="Loading categories…" />
  if (!groups) return <Loading />
  if (!groups.length) return <div className="grid" style={{ gap: 8 }}><div className="muted small">Market groups are not loaded yet.</div><div><button type="button" className="ghost small" onClick={onRetry}>Retry</button></div></div>

  const render = (parent, depth) => (children[parent] ?? []).filter((g) => !matches || matches[g.id]).map((g) => {
    const kids = children[g.id]
    const open = matches ? true : (expanded[g.id] ?? onPath[g.id])
    return (
      <div key={g.id}>
        <div className={`tree-node ${selected === g.id ? 'sel' : ''}`}>
          {kids ? (
            <button type="button" className="caret" aria-label={open ? `Collapse ${g.name}` : `Expand ${g.name}`} aria-expanded={open}
              onClick={() => setExpanded({ ...expanded, [g.id]: !open })}>
              {open ? '▾' : '▸'}
            </button>
          ) : <span className="caret" aria-hidden="true" />}
          <button type="button" className="tree-label" onClick={() => { onSelect(g.id); if (kids) setExpanded({ ...expanded, [g.id]: true }) }}>
            {g.name}
          </button>
        </div>
        {kids && open && <div className="tree-children">{render(g.id, depth + 1)}</div>}
      </div>
    )
  })

  return (
    <div className="tree">
      <input placeholder="Filter categories…" aria-label="Filter categories" value={filter} onChange={(e) => setFilter(e.target.value)} style={{ width: '100%', marginBottom: 8 }} />
      <div className={`tree-node ${selected === 0 ? 'sel' : ''}`}>
        <span className="caret" aria-hidden="true" />
        <button type="button" className="tree-label" onClick={() => onSelect(0)}>All categories</button>
      </div>
      {render(0, 0)}
    </div>
  )
}
