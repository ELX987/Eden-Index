import { useState } from 'react'
import { api } from '../api.js'
import { useHubs, usePersistentState, useRegions } from '../hooks.js'
import { isk, iskFull, num } from '../format.js'
import { Card, ErrorBox, Loading, Price, RegionSelect, Seg, SortTable, Stat, TypeLink } from '../components/ui.jsx'
import { toast } from '../toast.js'

const EXAMPLE = `Tritanium\t100,000
Pyerite\t40,000
[Rifter, Example fit]
200mm AutoCannon II, EMP S
Damage Control II
3x Large Skill Injector`

const JITA = 60003760

export default function Appraisal() {
  const regions = useRegions()
  const hubs = useHubs()
  const [text, setText] = usePersistentState('appraisal.text', '')
  const [location, setLocation] = usePersistentState('appraisal.location', JITA)
  const [res, setRes] = useState(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState(null)
  const [basis, setBasis] = usePersistentState('appraisal.basis', 'buy')

  const run = async (loc = location) => {
    if (!text.trim()) return
    setBusy(true); setErr(null)
    try { setRes(await api.appraisal(text, loc)) } catch (e) { setErr(e) } finally { setBusy(false) }
  }
  const locName = (id) => hubs.find((h) => h.station_id === id)?.short ?? regions.find((r) => r.region_id === id)?.name ?? `#${id}`
  const copy = (v) => navigator.clipboard?.writeText(String(Math.round(v))).then(() => toast(`Copied ${iskFull(Math.round(v))}`))

  const hubMax = Math.max(1, ...(res?.hubs ?? []).map((h) => h[basis]))
  const bestHub = res?.hubs?.reduce((a, h) => (!a || h[basis] > a[basis] ? h : a), null)

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Appraisal</h1>
          <p>Paste items from an inventory or contract window, an EFT fitting, a multibuy list, or plain lines like <code>1000 Tritanium</code>. Everything is valued from live order books at the place you pick, with totals at all five trade hubs so you can see where to sell.</p>
        </div>
      </div>

      <div className="appraisal-grid">
        <Card title="Items" actions={<button className="ghost small" onClick={() => setText(EXAMPLE)}>Example</button>}>
          <textarea
            rows={14}
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); run() } }}
            placeholder={'Tritanium\t1000\nPyerite x500\n[Rifter, My fit]\n…'}
            aria-label="Items to appraise"
            spellCheck={false}
          />
          <div className="row" style={{ marginTop: 10 }}>
            <RegionSelect regions={regions} hubs={hubs} value={location} onChange={(v) => { if (v) { setLocation(v); if (res) run(v) } }} />
            <button className="primary" disabled={busy || !text.trim()} onClick={() => run()}>{busy ? 'Appraising…' : 'Appraise'}</button>
            {text && <button className="ghost" onClick={() => { setText(''); setRes(null) }}>Clear</button>}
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
                <Stat label={`Sell value · ${locName(res.location_id)}`} value={<span className="price" onClick={() => copy(res.totals.sell)} title="Click to copy">{isk(res.totals.sell)}</span>} sub="qty × robust sell price (p5)" />
                <Stat label="Instant-sell value" value={<span className="price" onClick={() => copy(res.totals.buy)} title="Click to copy">{isk(res.totals.buy)}</span>} sub="qty × best buy order" />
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

      {res?.items.length > 0 && (
        <Card title="Breakdown">
          <SortTable
            rows={res.items.map((it) => ({ ...it, sell_total: it.sell_p5 != null ? it.sell_p5 * it.qty : null, buy_total: it.buy_max != null ? it.buy_max * it.qty : null }))}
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
              { key: 'best_buy_price', label: 'Best hub to dump', num: true, title: 'Highest buy order across the five hubs', render: (r) => (r.best_buy_hub ? <>{locName(r.best_buy_hub)} <span className="muted">{isk(r.best_buy_price)}</span></> : '—') },
              { key: 'm3', label: 'm³', num: true, value: (r) => (r.packaged_volume != null ? r.packaged_volume * r.qty : null), render: (r) => (r.packaged_volume != null ? num(r.packaged_volume * r.qty) : '—') },
            ]}
          />
        </Card>
      )}
    </>
  )
}
