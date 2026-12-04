import { useMemo } from 'react'
import { Link } from 'react-router-dom'
import { api, FORGE, PLEX_REGION } from '../api.js'
import { useApi, usePersistentState, useRegions } from '../hooks.js'
import { ago, isk, num, SPACE_CLASSES } from '../format.js'
import { Card, Delta, Seg, SortTable, SpacePill, Stat } from '../components/ui.jsx'
import PeriodSelect from '../components/PeriodSelect.jsx'
import { m3, periodWord, share, units } from '../trade.js'

export default function Regions() {
  const regions = useRegions()
  const index = useApi(() => api.index({ months: 3 }), [])
  const [period, setPeriod] = usePersistentState('regions.period', 'month')
  const trade = useApi(() => api.regionTrade(period), [period])
  const [cls, setCls] = usePersistentState('regions.class', 'all')
  const [withMarket, setWithMarket] = usePersistentState('regions.withMarket', true)
  const idx = useMemo(() => Object.fromEntries((index.data?.regions ?? []).map((r) => [r.region_id, r])), [index.data])
  const t = trade.data
  const tr = useMemo(() => Object.fromEntries((t?.regions ?? []).map((r) => [r.region_id, r])), [t])
  const supply = t?.money_supply?.total_isk
  const merBy = t?.mer?.by_region ?? {}
  const nonPlex = t?.total?.non_plex_isk
  const plex = t?.total?.plex_isk
  const rows = regions
    .filter((r) => (cls === 'all' || r.space_class === cls) && (!withMarket || r.active_orders > 0))
    .map((r) => ({
      ...r,
      index: idx[r.region_id]?.current ?? null,
      isk: tr[r.region_id]?.isk ?? null,
      non_plex_isk: tr[r.region_id]?.non_plex_isk ?? null,
      m3: tr[r.region_id]?.m3 ?? null,
      units: tr[r.region_id]?.units ?? null,
      traded_types: tr[r.region_id]?.types ?? null,
      mer_trade: merBy[r.name] ?? null,
    }))
  const counts = Object.fromEntries(SPACE_CLASSES.map((c) => [c, regions.filter((r) => r.space_class === c && r.active_orders > 0).length]))
  const periodLabel = periodWord(period)
  const merMonths = t?.mer?.months ?? []

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Regions</h1>
          <p>Every region of New Eden with a public market: empire space, NPC and sovereign nullsec, Pochven, Zarzakh (Yasna Zakh), wormhole space where public structures trade, and CCP’s Global PLEX Market.</p>
        </div>
        <PeriodSelect value={period} onChange={setPeriod} />
      </div>

      <div className="grid grid-4">
        <Stat label={`ISK traded · all regions (${periodLabel})`} value={isk(t?.total?.isk)} sub={t ? `${t.from} → ${t.to} · ESI market history` : 'loading…'} />
        <Stat label={`Non-PLEX trade total (${periodLabel})`} value={isk(nonPlex)} sub={plex ? `excludes ${isk(plex)} PLEX trade from the global market` : 'no PLEX trade recorded in this period'} />
        <Stat label={`Volume traded · all regions (${periodLabel})`} value={m3(t?.total?.m3)} sub="units × packaged volume" />
        <Stat label={`Items traded · all regions (${periodLabel})`} value={units(t?.total?.units)} sub={t ? `${num(t.total.types)} distinct items with history` : ''} />
        <Stat label="Share of total ISK supply traded" value={share(t?.total?.isk, supply)}
          sub={supply ? <>of {isk(supply)} money supply (MER, {t.money_supply.day})</> : 'awaiting the Monthly Economic Report import'} />
      </div>
      {t?.mer?.trade_value > 0 && (
        <div className="grid grid-4" style={{ marginTop: 12 }}>
          <Stat label="Official MER trade value" value={isk(t.mer.trade_value)} sub={`FC figure, ${merMonths.length === 1 ? merMonths[0].slice(0, 7) : `${merMonths.at(-1)?.slice(0, 7)} → ${merMonths[0]?.slice(0, 7)}`}${t.mer.complete ? '' : ' (partial)'}`} />
          <Stat label="MER trade value / ISK supply" value={share(t.mer.trade_value, supply)} sub="all market trade FC recorded" />
          <Stat label="Eden Index coverage" value={share(t.total.isk, t.mer.trade_value)} sub={period === 'week' ? 'vs the latest MER month (weekly not published)' : 'of the official trade value for the same span'} />
          <Stat label="Regions with trades" value={num(t.regions.length)} sub={`${num(regions.filter((r) => r.active_orders > 0).length)} with live orders`} />
        </div>
      )}
      <div className="small muted" style={{ margin: '8px 2px 0' }}>
        Totals sum ESI daily history (average price × units) for every item Eden Index holds history for: the site basket, the most-ordered items in each region and anything visitors open. Price-spike outlier days are excluded. PLEX trades in CCP’s global market region ({PLEX_REGION}); the Non-PLEX total removes it so regional trade is comparable. The Monthly Economic Report (MER) figures from Fenris Creations cover all trade and are monthly only.
      </div>

      <div className="grid grid-4" style={{ marginTop: 16 }}>
        {SPACE_CLASSES.filter((c) => counts[c]).map((c) => (
          <Stat key={c} label={c} value={counts[c]} sub={`${num(regions.filter((r) => r.space_class === c).reduce((s, r) => s + r.active_orders, 0))} live orders`} />
        ))}
      </div>
      <Card
        actions={<>
          <Seg value={cls} onChange={setCls} options={[['all', 'All'], ...SPACE_CLASSES.map((c) => [c, c])]} />
          <label className="row small"><input type="checkbox" checked={withMarket} onChange={(e) => setWithMarket(e.target.checked)} /> Only regions with orders</label>
        </>}
      >
        <SortTable
          rows={rows}
          rowKey={(r) => r.region_id}
          initialSort="isk"
          rowClass={(r) => (r.region_id === FORGE ? 'ref' : '')}
          columns={[
            { key: 'name', label: 'Region', className: 'name', render: (r) => <Link to={`/regions/${r.region_id}`}>{r.name}</Link> },
            { key: 'space_class', label: 'Space', render: (r) => <SpacePill cls={r.space_class} /> },
            { key: 'isk', label: `ISK traded (${periodLabel})`, num: true, render: (r) => isk(r.isk) },
            { key: 'non_plex_isk', label: 'Non-PLEX ISK', num: true, render: (r) => isk(r.non_plex_isk), title: 'Trade excluding PLEX, which lives in the global PLEX market region' },
            { key: 'm3', label: 'm³ traded', num: true, render: (r) => m3(r.m3) },
            { key: 'units', label: 'Items traded', num: true, render: (r) => units(r.units) },
            { key: 'supply', label: '% ISK supply', num: true, value: (r) => r.isk, render: (r) => share(r.isk, supply), title: 'ISK traded as a share of the total ISK money supply (MER)' },
            { key: 'mer_trade', label: 'MER trade value', num: true, render: (r) => isk(r.mer_trade), title: 'FC Monthly Economic Report trade value for the same months' },
            { key: 'active_orders', label: 'Live orders', num: true, render: (r) => num(r.active_orders) },
            { key: 'index', label: 'Eden Index', num: true, render: (r) => (r.index ? r.index.toFixed(1) : '—'), title: 'Basket price level vs Jita (100)' },
            { key: 'vs', label: 'vs Jita', num: true, value: (r) => (r.index ? r.index - 100 : null), render: (r) => (r.index ? <Delta value={r.index - 100} /> : '—') },
            { key: 'last_snapshot_at', label: 'Order book', render: (r) => <span className="muted">{ago(r.last_snapshot_at)}</span> },
          ]}
        />
      </Card>
    </>
  )
}
