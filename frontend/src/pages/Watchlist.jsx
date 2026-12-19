import { useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../api.js'
import { useApi, usePersistentState } from '../hooks.js'
import { useWatchlist, watchlist } from '../local.js'
import { ago, pct } from '../format.js'
import { Card, ErrorBox, Loading, Price, SortTable, Stat, TypeLink } from '../components/ui.jsx'
import { toast } from '../toast.js'
import TypeSearch from '../components/TypeSearch.jsx'
import CsvImport from '../components/CsvImport.jsx'
import { downloadText } from '../download.js'

const JITA = 60003760

export default function Watchlist() {
  const mine = useWatchlist()
  const allIds = mine.map((w) => w.type_id)
  const ids = allIds.slice(0, watchlist.max)
  const overCap = allIds.length > ids.length
  const key = ids.join(',')
  const [basketSource, setBasketSource] = usePersistentState('basket.source', 'server')
  const prices = useApi((signal) => (ids.length ? api.prices({ types: ids, regions: [JITA] }, signal) : Promise.resolve([])), [key])
  const myIndex = useApi((signal) => (ids.length ? api.index({ months: 3, types: ids }, signal) : Promise.resolve(null)), [key])
  const server = useApi(() => api.tracked(), [])
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState(null)
  const [warn, setWarn] = useState(null)

  const byType = Object.fromEntries((prices.data ?? []).map((p) => [p.type_id, p]))
  const rows = mine.map((w) => ({ ...w, sell_p5: byType[w.type_id]?.sell_p5 ?? null, buy_max: byType[w.type_id]?.buy_max ?? null }))
  const infl = myIndex.data?.reference_inflation?.filter((p) => p.index) ?? []
  const mom = infl.length >= 2 ? (infl.at(-1).index / infl.at(-2).index - 1) * 100 : null
  const cheapest = (myIndex.data?.regions ?? []).filter((r) => r.current && r.current_items >= Math.max(2, ids.length * 0.25)).sort((a, b) => a.current - b.current)[0]

  const importCSV = async (text) => {
    setBusy(true); setErr(null)
    try {
      const res = await api.resolveTypes(text)
      const added = watchlist.add(res.types)
      toast(`Added ${added} item${added === 1 ? '' : 's'}${res.unknown.length ? `; ${res.unknown.length} not recognised` : ''}`)
      setWarn(res.unknown.length ? `Not recognised: ${res.unknown.slice(0, 15).join(', ')}${res.unknown.length > 15 ? '…' : ''}` : null)
    } catch (e) { setErr(e) } finally { setBusy(false) }
  }

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Watchlist</h1>
          <p>Your watchlist is stored only in this browser. Only the watched item type IDs are sent to the Eden Index server in public price and index lookups; no account, name or personal data is uploaded. Import a CSV to evaluate your own basket against the Jita basket and the Eden Index. Use it as the dashboard basket instead of the site-wide one.</p>
        </div>
      </div>

      <div className="grid grid-4">
        <Stat label="Items watched" value={mine.length} sub={`max ${watchlist.max} · this browser only`} />
        <Stat label="My Jita basket (MoM)" value={mom != null ? pct(mom, 2) : '—'} sub={ids.length ? 'volume-weighted monthly average, The Forge' : 'add items to evaluate'} />
        <Stat label="Cheapest region for my basket" value={cheapest ? cheapest.region_name : '—'} sub={cheapest ? `Eden Index ${cheapest.current.toFixed(1)} (Jita = 100)` : 'needs live prices in several regions'} />
        <Stat label="Dashboard basket" value={basketSource === 'mine' ? 'My watchlist' : 'Site basket'}
          sub={<button type="button" className="ghost small" onClick={() => setBasketSource(basketSource === 'mine' ? 'server' : 'mine')} disabled={!ids.length && basketSource !== 'mine'}>
            {basketSource === 'mine' ? 'Use site basket' : 'Use my watchlist'}</button>} />
      </div>

      <Card title="Add items" actions={<Link to="/" className="small">Dashboard →</Link>}>
        <div className="grid" style={{ gap: 12 }}>
          <TypeSearch placeholder="Search for an item to watch…" onSelect={(t) => { watchlist.add([t]); toast(`Watching ${t.name}`) }} />
          <div className="row" style={{ justifyContent: 'space-between', alignItems: 'flex-start' }}>
            <CsvImport onImport={importCSV} busy={busy} />
            <div className="row">
              <button type="button" className="ghost" disabled={!mine.length} onClick={() => downloadText('eden-watchlist.csv', watchlist.toCSV())}>Export CSV</button>
              <button type="button" className="ghost" disabled={!mine.length} onClick={() => { if (window.confirm('Remove every item from your watchlist?')) watchlist.clear() }}>Clear</button>
            </div>
          </div>
        </div>
      </Card>
      <ErrorBox error={err ?? prices.error ?? myIndex.error} />
      {warn && <div className="notice">{warn}</div>}
      {overCap && (
        <div className="notice" role="status">
          Only the first {watchlist.max} of {allIds.length} watched items are priced and evaluated, because the price and index APIs accept at most {watchlist.max} type IDs per request. Remove items to stay within the limit.
        </div>
      )}

      <Card title={`${mine.length} watched items`} subtitle="Live prices at Jita 4-4.">
        {prices.loading && !prices.data ? <Loading /> : (
          <SortTable
            rows={rows}
            rowKey={(r) => r.type_id}
            initialSort="name"
            initialDir="asc"
            filterKey="name"
            empty="Nothing watched yet. Search above or import a CSV."
            columns={[
              { key: 'name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.name || `#${r.type_id}`} size={20} /> },
              { key: 'sell_p5', label: 'Jita sell (p5)', num: true, render: (r) => <Price value={r.sell_p5} /> },
              { key: 'buy_max', label: 'Jita best buy', num: true, render: (r) => <Price value={r.buy_max} /> },
              { key: 'added_at', label: 'Added', render: (r) => <span className="muted">{ago(r.added_at)}</span> },
              { key: 'x', label: '', sortable: false, render: (r) => <button className="ghost small" onClick={() => { watchlist.remove(r.type_id); toast(`Removed ${r.name || r.type_id}`) }}>Remove</button> },
            ]}
          />
        )}
      </Card>

      <Card title={`Site basket · ${server.data?.length ?? 0} items`} subtitle="The site-wide basket behind the Eden Index. Its items get full trade history refreshed in every region on every history cycle. Only the site admin can change it.">
        <ErrorBox error={server.error} />
        {server.loading && !server.data ? <Loading /> : (
          <SortTable
            rows={server.data ?? []}
            rowKey={(r) => r.type_id}
            initialSort="name"
            initialDir="asc"
            filterKey="name"
            pageSize={15}
            columns={[
              { key: 'name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.name || `#${r.type_id}`} size={20} /> },
              { key: 'regions_with_history', label: 'Regions with history', num: true },
              { key: 'last_pull', label: 'Last history pull', render: (r) => <span className="muted">{ago(r.last_pull)}</span> },
              { key: 'x', label: '', sortable: false, render: (r) => (watchlist.has(r.type_id) ? <span className="muted small">watching</span> : <button className="ghost small" onClick={() => { watchlist.add([r]); toast(`Watching ${r.name}`) }}>Watch</button>) },
            ]}
          />
        )}
      </Card>
    </>
  )
}
