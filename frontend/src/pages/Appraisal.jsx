import { useEffect, useRef, useState } from 'react'
import { Line, LineChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api } from '../api.js'
import { useHubs, usePersistentState, useRegions } from '../hooks.js'
import { isk, iskFull, num, pct, SERIES } from '../format.js'
import { Card, ChartTooltip, Delta, Empty, ErrorBox, Loading, Price, RegionSelect, Seg, SortTable, Stat, TypeLink } from '../components/ui.jsx'
import { copyText } from '../clipboard.js'
import { appraisalTooLarge, formatBytes, MAX_APPRAISAL_BYTES, textBytes } from '../appraisal.js'

const EXAMPLE = `Tritanium\t100,000
Pyerite\t40,000
[Rifter, Example fit]
200mm AutoCannon II, EMP S
Damage Control II
3x Large Skill Injector`

const JITA = 60003760

function oreMultibuyLine(row) {
  const qty = Math.max(1, Math.ceil(Number(row.ore_units) || 0))
  return `${row.ore_name}\t${qty}`
}

function compressionMultibuy(rows) {
  const totals = new Map()
  for (const row of rows) {
    const units = Number(row.ore_units)
    if (!row.ore_name || !Number.isFinite(units) || units <= 0) continue
    totals.set(row.ore_name, (totals.get(row.ore_name) ?? 0) + units)
  }
  return [...totals.entries()]
    .map(([name, units]) => `${name}\t${Math.ceil(units)}`)
    .join('\n')
}

export default function Appraisal() {
  const regions = useRegions()
  const hubs = useHubs()
  const [text, setText] = usePersistentState('appraisal.text', '')
  const [location, setLocation] = usePersistentState('appraisal.location', JITA)
  const [percent, setPercent] = usePersistentState('appraisal.percent', 100)
  const [yieldPct, setYieldPct] = usePersistentState('appraisal.yield', 50)
  const [historyDays, setHistoryDays] = usePersistentState('appraisal.historyDays', 90)
  const [res, setRes] = useState(null)
  const [lastRun, setLastRun] = useState(null)
  const [history, setHistory] = useState({ loading: false, data: null, error: null })
  const [showBuild, setShowBuild] = useState(false)
  const [basket, setBasket] = useState({ loading: false, data: null, error: null })
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState(null)
  const [basis, setBasis] = usePersistentState('appraisal.basis', 'buy')
  const runSeq = useRef(0)
  const runAbort = useRef(null)
  const bytes = textBytes(text)
  const tooLarge = appraisalTooLarge(text)

  useEffect(() => () => {
    runSeq.current += 1
    runAbort.current?.abort()
  }, [])

  const run = async (loc = location) => {
    if (!text.trim()) return
    if (appraisalTooLarge(text)) {
      setErr(new Error(`Items text is too large (${formatBytes(textBytes(text))}). The limit is ${formatBytes(MAX_APPRAISAL_BYTES)} (256 KB).`))
      return
    }
    runSeq.current += 1
    const seq = runSeq.current
    runAbort.current?.abort()
    const ctrl = new AbortController()
    runAbort.current = ctrl
    setBusy(true); setErr(null)
    const opt = { price_percent: Number(percent) || 100, refine_yield: Number(yieldPct) || 50 }
    try {
      const r = await api.appraisal(text, loc, opt, ctrl.signal)
      if (seq !== runSeq.current) return
      setRes(r)
      setShowBuild(false)
      setBasket({ loading: false, data: null, error: null })
      setHistory({ loading: true, data: null, error: null })
      setLastRun({ text, location: loc, percent: r.price_percent ?? opt.price_percent })
    } catch (e) {
      if (seq !== runSeq.current || e?.name === 'AbortError') return
      setErr(e)
    } finally {
      if (seq === runSeq.current) {
        setBusy(false)
        if (runAbort.current === ctrl) runAbort.current = null
      }
    }
  }

  const changeDays = (days) => {
    setHistoryDays(days)
    if (lastRun) setHistory((h) => ({ ...h, loading: true, error: null }))
  }

  useEffect(() => {
    if (!lastRun) return undefined
    const ctrl = new AbortController()
    let cancelled = false
    api.appraisalHistory(lastRun.text, lastRun.location, { days: historyDays, price_percent: lastRun.percent }, ctrl.signal)
      .then((data) => { if (!cancelled) setHistory({ loading: false, data, error: null }) })
      .catch((e) => {
        if (!cancelled && e?.name !== 'AbortError') setHistory({ loading: false, data: null, error: e })
      })
    return () => { cancelled = true; ctrl.abort() }
  }, [lastRun, historyDays])

  useEffect(() => {
    if (!showBuild || !res?.items?.length) return undefined
    let cancelled = false
    api.industry.basket({
      items: res.items.map((it) => ({ type_id: it.type_id, quantity: it.qty })),
      profile: 'npc-max', location_id: res.location_id, mode: 'direct',
    }).then((data) => { if (!cancelled) setBasket({ loading: false, data, error: null }) })
      .catch((e) => { if (!cancelled) setBasket({ loading: false, data: null, error: e }) })
    return () => { cancelled = true }
  }, [showBuild, res])

  const clear = () => {
    runSeq.current += 1
    runAbort.current?.abort()
    runAbort.current = null
    setText(''); setRes(null); setLastRun(null); setHistory({ loading: false, data: null, error: null }); setErr(null); setBusy(false)
  }
  const locName = (id) => hubs.find((h) => h.station_id === id)?.short ?? regions.find((r) => r.region_id === id)?.name ?? `#${id}`
  const copy = (v) => copyText(Math.round(v), `Copied ${iskFull(Math.round(v))}`)

  const hubMax = Math.max(1, ...(res?.hubs ?? []).map((h) => h[basis]))
  const bestHub = res?.hubs?.reduce((a, h) => (!a || h[basis] > a[basis] ? h : a), null)
  const points = history.data?.points ?? []
  const latestPoint = points.length ? points[points.length - 1] : null

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Appraisal</h1>
          <p>Paste items from an inventory or contract window, an EFT fitting, a multibuy list, or plain lines like <code>1000 Tritanium</code>. Everything is valued from live order books at the place you pick, with totals at all five trade hubs so you can see where to sell.</p>
        </div>
      </div>

      <div className="appraisal-grid">
        <Card title="Items" actions={<button type="button" className="ghost small" onClick={() => setText(EXAMPLE)}>Example</button>}>
          <textarea
            rows={14}
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); run() } }}
            placeholder={'Tritanium\t1000\nPyerite x500\n[Rifter, My fit]\n…'}
            aria-label="Items to appraise"
            aria-invalid={tooLarge}
            aria-describedby="appraisal-size"
            spellCheck={false}
          />
          <div className="row spread small" id="appraisal-size" style={{ marginTop: 6 }}>
            <span className="muted">{formatBytes(bytes)} / {formatBytes(MAX_APPRAISAL_BYTES)} limit</span>
            {tooLarge && <span role="alert" style={{ color: 'var(--bad)' }}>Too large by {formatBytes(bytes - MAX_APPRAISAL_BYTES)}; shorten the list before appraising.</span>}
          </div>
          <div className="row" style={{ marginTop: 10 }}>
            <RegionSelect regions={regions} hubs={hubs} value={location} onChange={(v) => { if (v) { setLocation(v); if (res) run(v) } }} />
            <label className="field">Price %
              <input type="number" min="1" max="1000" step="1" value={percent} onChange={(e) => setPercent(Number(e.target.value))} aria-label="Price percentage" />
            </label>
            <label className="field">Refine yield %
              <input type="number" min="1" max="100" step="1" value={yieldPct} onChange={(e) => setYieldPct(Number(e.target.value))} aria-label="Refine yield percentage" />
            </label>
            <button type="button" className="primary" disabled={busy || !text.trim() || tooLarge} onClick={() => run()}>{busy ? 'Appraising…' : 'Appraise'}</button>
            {text && <button type="button" className="ghost" onClick={clear}>Clear</button>}
            <span className="small muted">Ctrl+Enter</span>
          </div>
        </Card>

        <div className="grid" style={{ gap: 16 }}>
          <ErrorBox error={err} />
          {busy && !res && <Loading label="Pricing items…" />}
          {!res && !busy && <Card><div className="empty">Paste a list and press Appraise.</div></Card>}
          {res && (
            <>
              <div className="grid grid-4">
                <Stat label={`Sell value · ${locName(res.location_id)}`} value={<button type="button" className="price price-btn" onClick={() => copy(res.totals.sell)} title="Click to copy" aria-label="Copy sell value">{isk(res.totals.sell)}</button>} sub={`qty × robust sell price (p5) at ${res.price_percent}%`} />
                <Stat label="Instant-sell value" value={<button type="button" className="price price-btn" onClick={() => copy(res.totals.buy)} title="Click to copy" aria-label="Copy instant-sell value">{isk(res.totals.buy)}</button>} sub="qty × best buy order" />
                <Stat label="Forecast sell" value={res.totals.predicted_sell > 0 ? <button type="button" className="price price-btn" onClick={() => copy(res.totals.predicted_sell)} title="Click to copy" aria-label="Copy forecast sell value">{isk(res.totals.predicted_sell)}</button> : '—'} sub="30-day stored forecast" />
                <Stat label="Forecast vs now" value={res.totals.predicted_sell > 0 ? <Delta value={res.totals.forecast_gain_pct} goodUp /> : '—'} sub="predicted sell total vs current" />
                <Stat label="Volume" value={`${num(res.volume_m3)} m³`} sub="packaged, where known" />
                <Stat label="Items" value={res.items.length} sub={res.unknown.length ? `${res.unknown.length} not recognised` : res.totals.missing ? `${res.totals.missing} without sell orders here` : 'all priced'} />
              </div>
              {res.unknown.length > 0 && (
                <div className="notice">Not recognised as market items: {res.unknown.slice(0, 12).join(', ')}{res.unknown.length > 12 ? ` and ${res.unknown.length - 12} more` : ''}.</div>
              )}
              <Card title="Where to sell" subtitle="The same items valued at each trade hub station." actions={<Seg value={basis} onChange={setBasis} options={[['buy', 'Instant sell'], ['sell', 'Listed (p5)']]} />}>
                <div className="hub-bars">
                  {res.hubs.map((h) => (
                    <div key={h.location_id} className={`hub-bar ${h === bestHub ? 'best' : ''}`}>
                      <span>{locName(h.location_id)}</span>
                      <div className="track"><div className="fill" style={{ width: `${(h[basis] / hubMax) * 100}%` }} /></div>
                      <b title={iskFull(h[basis])}>{isk(h[basis])}</b>
                    </div>
                  ))}
                </div>
              </Card>
            </>
          )}
        </div>
      </div>

      {res && (
        <Card
          title="Build vs buy"
          subtitle="What this basket would cost to produce under the default max-skills NPC assumption profile, compared with its market value at the selected location. Open the Industry calculator for custom ME/TE, structure and fees."
          actions={<Seg value={showBuild ? 'build' : 'market'} onChange={(v) => { const next = v === 'build'; setShowBuild(next); if (next) setBasket({ loading: true, data: null, error: null }) }} options={[['market', 'Market'], ['build', 'Build cost']]} />}
        >
          {!showBuild && <div className="small muted">Switch to Build cost to cost every buildable item in this basket from SDE recipes and the current order book.</div>}
          {showBuild && basket.loading && !basket.data && <Loading label="Costing build inputs…" />}
          {showBuild && basket.error && <ErrorBox error={basket.error} />}
          {showBuild && basket.data && (
            <>
              <div className="grid grid-4">
                <div className="stat"><div className="stat-label">Buildable lines</div><div className="stat-value">{basket.data.buildable_items} / {basket.data.lines.length}</div><div className="stat-sub">{basket.data.total_items.toLocaleString()} units in basket</div></div>
                <div className="stat"><div className="stat-label">Total build cost</div><div className="stat-value">{isk(basket.data.total_build_cost)}</div><div className="stat-sub">direct inputs · {basket.data.mode}</div></div>
                <div className="stat"><div className="stat-label">Buildable net sell value</div><div className="stat-value">{isk(basket.data.buildable_market_value)}</div><div className="stat-sub">after sales tax and broker fee</div></div>
                <div className="stat"><div className="stat-label">Build vs buy spread</div><div className="stat-value" style={{ color: basket.data.savings >= 0 ? 'var(--good)' : 'var(--bad)' }}>{isk(basket.data.savings)}</div><div className="stat-sub">{pct(basket.data.savings_pct)} vs net market value</div></div>
              </div>
              {basket.data.warnings?.length > 0 && <div className="notice" style={{ marginTop: 8 }}>{basket.data.warnings.join(' ')}</div>}
              <SortTable
                rows={basket.data.lines.filter((l) => l.buildable)}
                rowKey={(r) => r.type_id}
                initialSort="savings"
                pageSize={25}
                filterKey="type_name"
                filterPlaceholder="Filter buildable items…"
                empty="No buildable items in this basket."
                columns={[
                  { key: 'type_name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.type_name} size={20} /> },
                  { key: 'quantity', label: 'Qty', num: true, render: (r) => r.quantity.toLocaleString() },
                  { key: 'unit_cost', label: 'Unit build cost', num: true, render: (r) => isk(r.unit_cost, 2) },
                  { key: 'build_cost', label: 'Build total', num: true, render: (r) => isk(r.build_cost) },
                  { key: 'net_sell', label: 'Net sell total', num: true, render: (r) => isk(r.net_sell) },
                  { key: 'margin_pct', label: 'Margin', num: true, render: (r) => <span style={{ color: r.margin_pct >= 0 ? 'var(--good)' : 'var(--bad)' }}>{pct(r.margin_pct)}</span> },
                  { key: 'savings', label: 'Savings', num: true, render: (r) => <span style={{ color: r.savings >= 0 ? 'var(--good)' : 'var(--bad)' }}>{isk(r.savings)}</span> },
                  { key: 'confidence', label: 'Confidence', num: true, render: (r) => `${Math.round(r.confidence)}%` },
                ]}
              />
              {basket.data.lines.some((l) => !l.buildable) && <div className="small muted" style={{ marginTop: 8 }}>Not buildable: {basket.data.lines.filter((l) => !l.buildable).map((l) => l.type_name).slice(0, 12).join(', ')}</div>}
            </>
          )}
        </Card>
      )}

      {res && (
        <Card
          title="Value over time"
          subtitle={latestPoint ? `Latest (${latestPoint.day}): ${iskFull(latestPoint.sell)} sell value` : 'Daily historical value of the same basket.'}
          actions={<Seg value={historyDays} onChange={changeDays} options={[[30, '30d'], [90, '90d'], [365, '365d']]} />}
        >
          {history.loading && <Loading label="Loading history…" />}
          {!history.loading && history.error && <ErrorBox error={history.error} />}
          {!history.loading && !history.error && points.length === 0 && <Empty>No trade history is stored for these items at this location yet.</Empty>}
          {!history.loading && points.length > 0 && (
            <ResponsiveContainer width="100%" height={280}>
              <LineChart data={points} margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
                <CartesianGrid stroke="var(--border)" vertical={false} />
                <XAxis dataKey="day" stroke="var(--text-muted)" fontSize={11} minTickGap={24} />
                <YAxis domain={['auto', 'auto']} tickFormatter={(v) => isk(v, 1)} stroke="var(--text-muted)" fontSize={11} width={64} />
                <Tooltip content={<ChartTooltip valueFormat={iskFull} />} />
                <Line dataKey="sell" name="Sell" stroke={SERIES[0]} strokeWidth={2} dot={false} isAnimationActive={false} />
                <Line dataKey="buy" name="Buy" stroke={SERIES[1]} strokeWidth={2} dot={false} isAnimationActive={false} />
              </LineChart>
            </ResponsiveContainer>
          )}
        </Card>
      )}

      {res?.items.length > 0 && (
        <Card title="Breakdown">
          <SortTable
            rows={res.items.map((it) => ({
              ...it,
              sell_total: it.sell_p5 != null ? it.sell_p5 * it.qty : null,
              buy_total: it.buy_max != null ? it.buy_max * it.qty : null,
              forecast_total: it.predicted_sell_p5 != null ? it.predicted_sell_p5 * it.qty : null,
            }))}
            rowKey={(r) => r.type_id}
            initialSort="sell_total"
            filterKey="name"
            pageSize={100}
            columns={[
              { key: 'name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.name} size={20} /> },
              { key: 'qty', label: 'Qty', num: true, render: (r) => r.qty.toLocaleString() },
              { key: 'sell_p5', label: 'Sell (p5)', num: true, render: (r) => <Price value={r.sell_p5} /> },
              { key: 'sell_total', label: 'Sell total', num: true, render: (r) => isk(r.sell_total) },
              { key: 'buy_max', label: 'Best buy', num: true, render: (r) => <Price value={r.buy_max} /> },
              { key: 'buy_total', label: 'Buy total', num: true, render: (r) => isk(r.buy_total) },
              { key: 'predicted_sell_p5', label: 'Forecast sell', num: true, render: (r) => (r.predicted_sell_p5 != null ? <><Price value={r.predicted_sell_p5} /> <span className="muted">{isk(r.forecast_total)}</span></> : '—') },
              { key: 'predicted_vs_current_pct', label: 'Forecast vs now', num: true, render: (r) => <Delta value={r.predicted_vs_current_pct} goodUp /> },
              { key: 'best_buy_price', label: 'Best hub to dump', num: true, title: 'Highest buy order across the five hubs', render: (r) => (r.best_buy_hub ? <>{locName(r.best_buy_hub)} <span className="muted">{isk(r.best_buy_price)}</span></> : '—') },
              { key: 'm3', label: 'm³', num: true, value: (r) => (r.packaged_volume != null ? r.packaged_volume * r.qty : null), render: (r) => (r.packaged_volume != null ? num(r.packaged_volume * r.qty) : '—') },
            ]}
          />
        </Card>
      )}

      {res?.refining?.length > 0 && (
        <Card title="Refining" subtitle={`Outputs use the ${res.refine_yield}% refine yield and live sell prices at ${locName(res.location_id)}.`}>
          <SortTable
            rows={res.refining}
            rowKey={(r) => r.type_id}
            initialSort="profit"
            pageSize={100}
            columns={[
              { key: 'name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.name} size={20} /> },
              { key: 'qty', label: 'Qty', num: true, render: (r) => r.qty.toLocaleString() },
              { key: 'yield_pct', label: 'Yield', num: true, render: (r) => `${r.yield_pct}%` },
              { key: 'input_value', label: 'Input value', num: true, render: (r) => isk(r.input_value) },
              { key: 'output_value', label: 'Output value', num: true, render: (r) => isk(r.output_value) },
              { key: 'profit', label: 'Profit', num: true, render: (r) => <span title={iskFull(r.profit)}>{isk(r.profit)} <span className="muted">({pct(r.profit_pct)})</span></span> },
              { key: 'outputs', label: 'Outputs', sortable: false, render: (r) => (
                <details>
                  <summary>{r.outputs.length} output{r.outputs.length === 1 ? '' : 's'}</summary>
                  <div className="small">
                    {r.outputs.map((o) => (
                      <div key={`${r.type_id}-${o.type_id}-${o.name}`} className="row spread" style={{ gap: 12 }}>
                        <span>{o.name}</span>
                        <span className="muted">{num(o.qty)} × {o.unit_price != null ? isk(o.unit_price) : '—'} = {isk(o.value)}</span>
                      </div>
                    ))}
                  </div>
                </details>
              ) },
            ]}
          />
        </Card>
      )}

      {res?.compression?.length > 0 && (
        <Card
          title="Compression"
          subtitle={`Cheapest compressed source at ${locName(res.location_id)}. Compression is 1:1 by quantity; ore/moon ore saves 99% volume, ice and gas save 90%.`}
          actions={<button type="button" className="ghost small" onClick={() => copyText(compressionMultibuy(res.compression), 'Copied ore multibuy')}>Copy all multibuy</button>}
        >
          <SortTable
            rows={res.compression}
            rowKey={(r) => `${r.target_type_id}-${r.ore_type_id}`}
            initialSort="cost"
            pageSize={100}
            columns={[
              { key: 'target_name', label: 'Target', className: 'name', render: (r) => <TypeLink id={r.target_type_id} name={r.target_name} size={20} /> },
              { key: 'kind', label: 'Kind', render: (r) => r.kind ?? 'ore' },
              { key: 'target_qty', label: 'Qty', num: true, render: (r) => num(r.target_qty) },
              { key: 'ore_name', label: 'Source', render: (r) => (r.ore_type_id ? <TypeLink id={r.ore_type_id} name={r.ore_name} size={20} /> : r.ore_name) },
              { key: 'ore_units', label: 'Source units', num: true, render: (r) => num(r.ore_units) },
              { key: 'compressed_units', label: 'Compressed units', num: true, render: (r) => num(r.compressed_units) },
              { key: 'compressed_volume', label: 'Compressed m³', num: true, render: (r) => (r.compressed_volume != null ? num(r.compressed_volume) : '—') },
              { key: 'cost', label: 'Cost', num: true, render: (r) => isk(r.cost) },
              { key: 'copy', label: 'Multibuy', sortable: false, render: (r) => (
                <button type="button" className="ghost small" title={`Copy ${r.ore_name} × ${Math.ceil(Number(r.ore_units) || 0)} for EVE multibuy`} onClick={() => copyText(oreMultibuyLine(r), `Copied ${r.ore_name} multibuy`)}>Copy</button>
              ) },
            ]}
          />
        </Card>
      )}
    </>
  )
}
