// Shared building blocks for contract mode.
import { useMemo } from 'react'
import { Link } from 'react-router-dom'
import '../industry-extra.css'
import { short, useContractConfig } from '../contracts.js'
import { useRegions } from '../hooks.js'
import { CONTRACT_TYPES, hoursLeft, isk, ttl } from '../format.js'
import { Delta, Price, Seg, SortTable, TypeIcon } from './ui.jsx'

// ParamsBar edits the trading assumptions.
export function ParamsBar({ params, onChange }) {
  const set = (k) => (e) => {
    const v = Number(e.target.value)
    if (Number.isFinite(v) && v >= 0 && v <= 100) onChange({ ...params, [k]: v })
  }
  return (
    <div className="params-bar">
      <div className="field"><span>Sell items by</span>
        <Seg value={params.mode} onChange={(mode) => onChange({ ...params, mode })} options={[['list', 'Listing at Jita'], ['instant', 'Dumping to buy orders']]} />
      </div>
      <label className="field" title="Sales tax charged on every market sale">Sales tax %
        <input type="number" step="0.01" min="0" max="100" value={params.tax} onChange={set('tax')} />
      </label>
      {params.mode === 'list' && (
        <label className="field" title="Broker fee charged when listing a sell order">Broker fee %
          <input type="number" step="0.01" min="0" max="100" value={params.broker} onChange={set('broker')} />
        </label>
      )}
    </div>
  )
}

// ContractRegionSelect offers the regions the contract scanner covers.
export function ContractRegionSelect({ value, onChange, label = 'Region' }) {
  const cfg = useContractConfig()
  const regions = useRegions()
  const options = useMemo(() => {
    const scanned = cfg?.regions ?? regions.filter((r) => r.active_orders > 0).map((r) => r.region_id)
    const byID = Object.fromEntries(regions.map((r) => [r.region_id, r]))
    return scanned.map((id) => [id, byID[id]?.name ?? `Region ${id}`]).sort((a, b) => a[1].localeCompare(b[1]))
  }, [cfg, regions])
  return (
    <label className="field">{label}
      <select value={value ?? ''} onChange={(e) => onChange(e.target.value ? Number(e.target.value) : 0)}>
        <option value="">All scanned regions</option>
        {options.map(([id, name]) => <option key={id} value={id}>{name}</option>)}
      </select>
    </label>
  )
}

const GOOD_TAGS = new Set(['HIGH_PROFIT', 'HIGH_MARGIN', 'FAST_SELL', 'HIGH_REWARD', 'WATCHLIST_ITEM', 'FREE'])
const BAD_TAGS = new Set(['POSSIBLE_BAIT', 'LOW_LIQUIDITY', 'COURIER_LOW_REWARD', 'BPC', 'LOW_CONFIDENCE', 'VOLATILE', 'THIN_MARKET', 'NO_HISTORY'])
const TAG_HELP = {
  HIGH_PROFIT: 'Net profit of at least 100M ISK',
  HIGH_MARGIN: 'Margin of at least 15% on the cost',
  FAST_SELL: 'Everything sells at Jita within a day',
  LOW_LIQUIDITY: 'Selling everything at Jita takes over a month',
  VOLATILE: 'Main items swing more than 8% a day',
  THIN_MARKET: 'Jita asks far above recent trades were capped',
  NO_HISTORY: 'Less than half of the value has Jita trade history yet',
  NEEDS_HAULING: 'The contract is outside The Forge; items must be hauled to Jita',
  WANTS_ITEMS: 'The issuer also asks for items; their value is added to the cost',
  BPC: 'Blueprint copies have no market price; canonical value excludes them. Modelled BPC value, when available, is shown separately',
  POSSIBLE_BAIT: 'Scam keywords in the title or a margin too good to be true',
  SINGLETON_ITEM: 'Assembled / singleton items',
  LOW_CONFIDENCE: 'Some items have no Jita price',
  WATCHLIST_ITEM: 'Contains an item on your watchlist',
}

export function Tags({ tags, max }) {
  if (!tags?.length) return <span className="muted">—</span>
  const shown = max ? tags.slice(0, max) : tags
  return (
    <span>
      {shown.map((t) => (
        <span key={t} className={`tag ${GOOD_TAGS.has(t) ? 'good' : BAD_TAGS.has(t) ? 'bad' : ''}`} title={TAG_HELP[t] ?? t}>{t.replaceAll('_', ' ').toLowerCase()}</span>
      ))}
      {max && tags.length > max && <span className="small muted">+{tags.length - max}</span>}
    </span>
  )
}

// Meter is a small 0-100 bar; invert colours bad-high (risk).
export function Meter({ value, invert = false, title }) {
  if (value === null || value === undefined) return <span className="muted">—</span>
  const v = Math.max(0, Math.min(100, value))
  const good = invert ? v < 30 : v >= 60
  const bad = invert ? v >= 50 : v < 30
  const color = good ? 'var(--good)' : bad ? 'var(--bad)' : 'var(--series-4)'
  return (
    <span title={title} style={{ whiteSpace: 'nowrap' }}>
      <span className="meter"><i style={{ width: `${v}%`, background: color }} /></span>
      {Math.round(v)}
    </span>
  )
}

// ContractName links to a contract with its main item's icon.
export function ContractName({ o }) {
  const main = o.type === 'courier' ? `${short(o.start_name)} → ${short(o.end_name)}` : o.top_type_name || 'Unknown items'
  const extra = o.type !== 'courier' && o.distinct_types > 1 ? ` +${o.distinct_types - 1} more` : ''
  return (
    <Link to={`/contracts/${o.contract_id}`} className="row" style={{ gap: 8, flexWrap: 'nowrap', color: 'var(--text-primary)' }}>
      {o.top_type_id ? <TypeIcon id={o.top_type_id} size={24} /> : <span className="icon" style={{ width: 24, height: 24 }} />}
      <span style={{ display: 'flex', flexDirection: 'column', lineHeight: 1.25, minWidth: 0 }}>
        <span>{main}{extra && <span className="muted">{extra}</span>}</span>
        {o.title && <span className="small muted" style={{ maxWidth: 260, overflow: 'hidden', textOverflow: 'ellipsis' }}>“{o.title}”</span>}
      </span>
    </Link>
  )
}


// opportunityColumns are the columns of item/auction opportunity tables.
function opportunityColumns({ compact = false, serverSortMap = null, hasBpc = false, hasWithBpc = false } = {}) {
  const cols = [
    { key: 'name', label: 'Contract', value: (o) => o.top_type_name ?? '', render: (o) => <ContractName o={o} />, className: 'name' },
    { key: 'region_name', label: 'Region' },
    { key: 'type', label: 'Type', render: (o) => CONTRACT_TYPES[o.type] ?? o.type },
    { key: 'cost', label: 'Cost', num: true, render: (o) => <Price value={o.cost} /> },
    { key: 'value', label: 'Jita value', num: true, render: (o) => <Price value={o.value} /> },
    ...(hasBpc ? [{
      key: 'bpc_modelled_value',
      label: 'BPC modelled',
      num: true,
      title: 'Modelled value of blueprint copies in this contract; canonical Jita value excludes BPCs',
      render: (o) => (o.bpc_modelled_value != null ? (
        <span className="ind-bpc-value" title="Modelled BPC value, not a market quote">
          <span>{isk(o.bpc_modelled_value)}<span className="ind-bpc-badge">modelled</span></span>
        </span>
      ) : '—'),
    }] : []),
    { key: 'net_profit', label: 'Net profit', num: true, render: (o) => <span style={{ color: o.net_profit > 0 ? 'var(--good)' : o.net_profit < 0 ? 'var(--bad)' : undefined }}>{isk(o.net_profit)}</span> },
    { key: 'margin_pct', label: 'Margin', num: true, render: (o) => <Delta value={o.margin_pct} goodUp /> },
    ...(hasWithBpc && !compact ? [
      {
        key: 'value_sell_with_bpc',
        label: 'Value incl. BPC',
        num: true,
        title: 'Jita value including modelled BPC value; modelled, not market-priced',
        render: (o) => (o.value_sell_with_bpc != null ? <Price value={o.value_sell_with_bpc} /> : '—'),
      },
      {
        key: 'net_profit_with_bpc',
        label: 'Profit incl. BPC',
        num: true,
        title: 'Net profit including modelled BPC value',
        render: (o) => (o.net_profit_with_bpc != null ? (
          <span style={{ color: o.net_profit_with_bpc > 0 ? 'var(--good)' : o.net_profit_with_bpc < 0 ? 'var(--bad)' : undefined }}>{isk(o.net_profit_with_bpc)}</span>
        ) : '—'),
      },
      {
        key: 'margin_pct_with_bpc',
        label: 'Margin incl. BPC',
        num: true,
        title: 'Margin including modelled BPC value',
        render: (o) => (o.margin_pct_with_bpc != null ? <Delta value={o.margin_pct_with_bpc} goodUp /> : '—'),
      },
    ] : []),
    { key: 'ttl_days', label: 'Time to sell', num: true, title: 'Days to sell everything at Jita (slowest material item)', render: (o) => ttl(o.ttl_days) },
    { key: 'profit_1sigma', label: 'Profit @1σ', num: true, title: 'Net profit after a one-sigma adverse price move while liquidating', render: (o) => isk(o.profit_1sigma) },
    { key: 'risk', label: 'Risk', num: true, render: (o) => <Meter value={o.risk} invert title={o.warnings?.join('\n')} /> },
    { key: 'score', label: 'Score', num: true, render: (o) => <b style={{ color: 'var(--text-primary)', fontWeight: 600 }}>{Number(o.score).toFixed(0)}</b> },
    { key: 'hours_left', label: 'Expires', num: true, render: (o) => hoursLeft(o.hours_left) },
    { key: 'tags', label: 'Tags', sortable: false, render: (o) => <Tags tags={o.tags} max={compact ? 2 : 4} /> },
  ]
  const hiddenInCompact = ['type', 'profit_1sigma', 'hours_left']
  if (compact) {
    const filtered = cols.filter((c) => !hiddenInCompact.includes(c.key) && !['value_sell_with_bpc', 'net_profit_with_bpc', 'margin_pct_with_bpc'].includes(c.key))
    return serverSortMap ? filtered.map((c) => ({ ...c, sortable: Boolean(serverSortMap[c.key]) })) : filtered
  }
  return serverSortMap ? cols.map((c) => ({ ...c, sortable: Boolean(serverSortMap[c.key]) })) : cols
}

export function OpportunityTable({ rows, compact, pageSize = 50, initialSort = 'score', sortKey, sortDir, onSortChange, serverSortMap }) {
  const list = rows ?? []
  const hasBpc = list.some((o) => o?.bpc_modelled_value != null)
  const hasWithBpc = list.some((o) => o?.value_sell_with_bpc != null || o?.net_profit_with_bpc != null || o?.margin_pct_with_bpc != null)
  const columns = useMemo(
    () => opportunityColumns({ compact, serverSortMap, hasBpc, hasWithBpc }),
    [compact, serverSortMap, hasBpc, hasWithBpc],
  )
  return (
    <SortTable rows={list} rowKey={(o) => o.contract_id} initialSort={initialSort} pageSize={pageSize}
      sortKey={sortKey} sortDir={sortDir} onSortChange={onSortChange} disableLocalSort={Boolean(serverSortMap)}
      columns={columns} filterKey={(o) => `${o.top_type_name} ${o.title} ${o.region_name}`}
      filterPlaceholder="Filter by item, title or region…" empty="No contracts match these filters." />
  )
}
