import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { Bar, BarChart, CartesianGrid, Line, LineChart, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api } from '../api.js'
import { useApi, usePersistentState, useRegions, useTypeNames } from '../hooks.js'
import { isk, iskFull, monthLabel, pct, SERIES } from '../format.js'
import { Card, ChartTooltip, Delta, Empty, ErrorBox, Legend, Loading, RegionSelect, Seg, SpacePill, TypeIcon } from '../components/ui.jsx'
import TypeSearch from '../components/TypeSearch.jsx'

const DEFAULT_REGIONS = [10000002, 10000043, 10000032, 10000042, 10000030, 10000070, 10001000]
const DEFAULT_TYPES = [34, 35, 36, 37]

function parseIds(params, key, defaults) {
  if (!params.has(key)) return defaults
  return params.get(key).split(',').map(Number).filter(Boolean)
}

export default function Compare() {
  const [params, setParams] = useSearchParams()
  const types = useMemo(() => parseIds(params, 'types', DEFAULT_TYPES), [params])
  const regionIds = useMemo(() => parseIds(params, 'regions', DEFAULT_REGIONS), [params])
  const regions = useRegions()
  const names = useTypeNames(types)
  const [basis, setBasis] = usePersistentState('compare.basis', 'sell_p5')
  const [hidden, setHidden] = useState({})

  const update = (k, list) => {
    const p = new URLSearchParams(params)
    p.set(k, list.join(','))
    setParams(p, { replace: true })
  }
  const prices = useApi(
    (signal) => (types.length && regionIds.length ? api.prices({ types, regions: regionIds }, signal) : Promise.resolve([])),
    [types.join(','), regionIds.join(',')],
  )
  const regionName = (id) => regions.find((r) => r.region_id === id)?.name ?? `Region ${id}`
  const regionCls = (id) => regions.find((r) => r.region_id === id)?.space_class

  const matrix = useMemo(() => {
    const m = {}
    for (const s of prices.data ?? []) (m[s.type_id] ??= {})[s.region_id] = s
    return m
  }, [prices.data])

  const base = regionIds[0]
  const series = regionIds.slice(1).map((rid, i) => ({ key: String(rid), label: regionName(rid), color: SERIES[i % 8] }))
  const relRows = types.map((t) => {
    const row = { name: names[t] ?? `#${t}` }
    const b = matrix[t]?.[base]?.[basis]
    for (const rid of regionIds.slice(1)) {
      const v = matrix[t]?.[rid]?.[basis]
      row[rid] = b && v ? (v / b - 1) * 100 : null
    }
    return row
  })

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Regional comparison</h1>
          <p>Compare up to 10 items across up to 9 regions side by side, e.g. is it cheaper in sov null than in Jita? Live order-book prices and monthly volume-weighted history are shown; the first region is the baseline for percentages.</p>
        </div>
      </div>
      <Card title="Selection">
        <div className="grid grid-2">
          <div>
            <div className="small muted" style={{ marginBottom: 6 }}>Items ({types.length}/10)</div>
            <div className="row" style={{ marginBottom: 8 }}>
              {types.map((t) => (
                <button key={t} type="button" className="pill pill-btn row" style={{ gap: 6, padding: '2px 8px' }}
                  onClick={() => update('types', types.filter((x) => x !== t))}
                  title="Remove" aria-label={`Remove ${names[t] ?? t}`}>
                  <TypeIcon id={t} size={16} /> {names[t] ?? t} ✕
                </button>
              ))}
            </div>
            {types.length < 10 && <TypeSearch placeholder="Add an item…" onSelect={(t) => !types.includes(t.type_id) && update('types', [...types, t.type_id])} />}
          </div>
          <div>
            <div className="small muted" style={{ marginBottom: 6 }}>Regions ({regionIds.length}/9). First is the baseline</div>
            <div className="row" style={{ marginBottom: 8 }}>
              {regionIds.map((r, i) => (
                <button key={r} type="button" className="pill pill-btn" disabled={regionIds.length <= 1}
                  onClick={() => regionIds.length > 1 && update('regions', regionIds.filter((x) => x !== r))}
                  title="Remove" aria-label={`Remove ${regionName(r)}`}>
                  {i === 0 ? '◆ ' : ''}{regionName(r)} ✕
                </button>
              ))}
            </div>
            <div className="row">
              {regionIds.length < 9 && <RegionSelect regions={regions} value={null} includeEmpty emptyLabel="+ add region…" onChange={(v) => v && !regionIds.includes(v) && update('regions', [...regionIds, v])} />}
              {regionIds.length > 0 && <RegionSelect regions={regions} value={base} onChange={(v) => v && update('regions', [v, ...regionIds.filter((x) => x !== v)])} />}
              <span className="small muted">baseline</span>
            </div>
          </div>
        </div>
      </Card>

      <Card
        title="Price matrix"
        subtitle="Live order-book price per region. Cheapest region per item in bold; percentages vs the baseline."
        actions={<Seg value={basis} onChange={setBasis} options={[['sell_p5', 'Sell (p5)'], ['sell_min', 'Sell min'], ['buy_max', 'Buy max']]} />}
      >
        <ErrorBox error={prices.error} />
        {(!types.length || !regionIds.length) ? <Empty>Select at least one item and one region.</Empty> : prices.loading && !prices.data ? <Loading /> : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Item</th>
                  {regionIds.map((r) => <th key={r} className="num">{regionName(r)}<div><SpacePill cls={regionCls(r)} /></div></th>)}
                </tr>
              </thead>
              <tbody>
                {types.map((t) => {
                  const vals = regionIds.map((r) => matrix[t]?.[r]?.[basis]).filter(Boolean)
                  const best = basis === 'buy_max' ? Math.max(...vals) : Math.min(...vals)
                  const b = matrix[t]?.[base]?.[basis]
                  return (
                    <tr key={t}>
                      <td className="name"><Link to={`/item/${t}`} className="row" style={{ gap: 8, flexWrap: 'nowrap', color: 'var(--text-primary)' }}><TypeIcon id={t} size={20} />{names[t] ?? t}</Link></td>
                      {regionIds.map((r, i) => {
                        const v = matrix[t]?.[r]?.[basis]
                        return (
                          <td key={r} className="num" style={v === best ? { color: 'var(--text-primary)', fontWeight: 600 } : undefined} title={v ? iskFull(v) : 'no orders'}>
                            {isk(v)}
                            {i > 0 && v && b ? <div className="small"><Delta value={(v / b - 1) * 100} /></div> : null}
                          </td>
                        )
                      })}
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {series.length > 0 && (
        <Card title={`Relative price vs ${regionName(base)}`} subtitle="Each bar is one region's price for the item relative to the baseline (0% = same price).">
          <Legend items={series} hidden={hidden} onToggle={(k) => setHidden({ ...hidden, [k]: !hidden[k] })} />
          <ResponsiveContainer width="100%" height={300}>
            <BarChart data={relRows} margin={{ top: 10, right: 16, left: 0, bottom: 0 }} barGap={2}>
              <CartesianGrid stroke="var(--border)" vertical={false} />
              <XAxis dataKey="name" stroke="var(--text-muted)" fontSize={11} interval={0} />
              <YAxis tickFormatter={(v) => v + '%'} stroke="var(--text-muted)" fontSize={11} width={50} />
              <ReferenceLine y={0} stroke="var(--border-strong)" />
              <Tooltip cursor={{ fill: 'rgba(255,255,255,0.04)' }} content={<ChartTooltip valueFormat={(v) => pct(v)} />} />
              {series.map((s) => !hidden[s.key] && <Bar key={s.key} dataKey={s.key} name={s.label} fill={s.color} radius={[4, 4, 4, 4]} isAnimationActive={false} />)}
            </BarChart>
          </ResponsiveContainer>
        </Card>
      )}

      {types.length > 0 && regionIds.length > 0 && (
        <MonthlyCompare types={types} names={names} regionIds={regionIds} regionName={regionName} />
      )}
    </>
  )
}

// MonthlyCompare charts the monthly average of one chosen item across the regions.
function MonthlyCompare({ types, names, regionIds, regionName }) {
  const [typeId, setTypeId] = useState(types[0])
  const t = types.includes(typeId) ? typeId : types[0]
  const regionKey = regionIds.join(',')
  const [queue, setQueue] = useState({ pending: false, count: 0, error: null })
  const [polling, setPolling] = useState(false)
  const [pollRounds, setPollRounds] = useState(0)
  const queuedRef = useRef(null)
  const mountedRef = useRef(true)
  useEffect(() => {
    mountedRef.current = true
    return () => { mountedRef.current = false }
  }, [])
  const monthly = useApi(
    (signal) => (t && regionIds.length ? api.monthly(t, { regions: regionIds }, signal) : Promise.resolve([])),
    [t, regionKey],
    { pollMs: polling ? 15000 : 0 },
  )
  const monthlyRows = useMemo(() => (Array.isArray(monthly.data) ? monthly.data : (monthly.data?.rows ?? [])), [monthly.data])
  const serverPending = typeof monthly.data?.history_pending === 'number' ? monthly.data.history_pending : null
  const allRegionsHaveRows = regionIds.every((rid) => monthlyRows.some((m) => m.region_id === rid))
  const series = regionIds.map((rid, i) => ({ key: String(rid), label: regionName(rid), color: SERIES[i % 8] }))
  const rows = useMemo(() => {
    const by = {}
    for (const m of monthlyRows) (by[m.month] ??= { month: m.month })[m.region_id] = m.avg_price
    return Object.values(by).sort((a, b) => a.month.localeCompare(b.month))
  }, [monthlyRows])

  useEffect(() => {
    if (!t || !regionIds.length || monthly.loading || monthly.error || !monthly.data) return
    if (serverPending) {
      setPollRounds(0)
      setPolling(true)
    }
  }, [t, regionKey, monthly.loading, monthly.error, monthly.data, serverPending, regionIds.length])

  // Poll until every selected region has rows, with a bounded number of rounds
  // for regions that genuinely have no trade history.
  useEffect(() => {
    if (!polling) return
    if (allRegionsHaveRows || pollRounds >= 24) {
      setPolling(false)
      return
    }
    const t = setTimeout(() => setPollRounds((n) => n + 1), 15000)
    return () => clearTimeout(t)
  }, [polling, allRegionsHaveRows, pollRounds])

  // Queue missing trade history explicitly once per item/region selection.
  useEffect(() => {
    if (!t || !regionIds.length || allRegionsHaveRows) return
    if (monthly.loading || monthly.error || !monthly.data) return
    const key = `${t}:${regionKey}`
    if (queuedRef.current === key) return
    queuedRef.current = key
    setQueue({ pending: true, count: 0, error: null })
    api.queueHistory(t, { regions: regionIds }).then((r) => {
      if (!mountedRef.current) return
      const n = r?.history_pending ?? 0
      setQueue({ pending: false, count: n, error: null })
      if (n > 0) {
        setPollRounds(0)
        setPolling(true)
      }
    }).catch((e) => {
      if (!mountedRef.current) return
      queuedRef.current = null
      setQueue({ pending: false, count: 0, error: e })
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [t, regionKey, monthly.loading, monthly.error, monthly.data, allRegionsHaveRows])

  if (!t) return null
  return (
    <Card
      title="Monthly average over time"
      subtitle="Volume-weighted monthly average trade price per region."
      actions={
        <select value={t} onChange={(e) => setTypeId(Number(e.target.value))} aria-label="Item for monthly comparison">
          {types.map((x) => <option key={x} value={x}>{names[x] ?? x}</option>)}
        </select>
      }
    >
      <Legend items={series} />
      <ErrorBox error={monthly.error} />
      <ErrorBox error={queue.error} />
      {queue.pending && <div className="notice" role="status">Checking the history queue for {names[t] ?? `#${t}`}…</div>}
      {(queue.count > 0 || serverPending > 0) && !allRegionsHaveRows && (
        <div className="notice" role="status">
          Fetching missing trade history for {names[t] ?? `#${t}`} in {regionIds.length} region{regionIds.length === 1 ? '' : 's'}
          {queue.count > 0 ? ` (${queue.count} queued)` : ''}. The chart updates automatically when rows arrive.
        </div>
      )}
      {monthly.loading && !monthly.data ? <Loading label="Loading monthly history…" /> : rows.length ? (
        <ResponsiveContainer width="100%" height={300}>
          <LineChart data={rows} margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
            <CartesianGrid stroke="var(--border)" vertical={false} />
            <XAxis dataKey="month" tickFormatter={monthLabel} stroke="var(--text-muted)" fontSize={11} />
            <YAxis domain={['auto', 'auto']} tickFormatter={(v) => isk(v, 1)} stroke="var(--text-muted)" fontSize={11} width={60} />
            <Tooltip content={<ChartTooltip labelFormat={monthLabel} valueFormat={iskFull} />} />
            {series.map((s) => <Line key={s.key} dataKey={s.key} name={s.label} stroke={s.color} strokeWidth={2} dot={{ r: 3 }} connectNulls isAnimationActive={false} />)}
          </LineChart>
        </ResponsiveContainer>
      ) : (!monthly.error && !queue.error && (queue.pending || queue.count > 0 || serverPending > 0)) ? null : (
        <Empty>No monthly history is stored yet for this item in the selected regions.</Empty>
      )}
    </Card>
  )
}
