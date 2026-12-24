// oxlint-disable react/only-export-components -- shared presentation helpers for industry pages
import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import '../../industry-extra.css'
import { isk, pct } from '../../format.js'
import { Card, ErrorBox, Loading, Seg, TypeLink } from '../../components/ui.jsx'
import {
  collectExpandableKeys,
  costTreeKey,
  costTreeSummary,
  flattenCostTree,
  formatM3,
} from './industryLogic.js'

export function Confidence({ value }) {
  const v = Math.max(0, Math.min(100, value ?? 0))
  const level = v >= 75 ? 'high' : v >= 45 ? 'medium' : 'low'
  return (
    <span className="row" style={{ gap: 6, justifyContent: 'flex-start' }} title={`Confidence ${Math.round(v)}%`}>
      <span className={`pill ${level}`}>{level}</span>
      <span className={`meter ${level}`} aria-label={`Confidence ${Math.round(v)}%`}>
        <i style={{ width: `${v}%` }} />
      </span>
      <span className="small muted">{Math.round(v)}%</span>
    </span>
  )
}

export const MODE_LABELS = [
  ['direct', 'Direct · buy all inputs'],
  ['full_chain', 'Full chain · build components too'],
  ['optimal', 'Optimal · cheaper of build or buy'],
]

export function ModeSelect({ value, onChange }) {
  return (
    <label className="field">Cost mode
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        {MODE_LABELS.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
      </select>
    </label>
  )
}

export function ProfileSelect({ profiles, value, onChange }) {
  return (
    <label className="field">Assumption profile
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        {(profiles ?? []).map((p) => <option key={p.id} value={p.id}>{p.name || p.id}</option>)}
      </select>
    </label>
  )
}

export function PriceBasisSelect({ value, onChange }) {
  return (
    <label className="field">Input valuation
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="sell_p5">Sell p5 (robust ask)</option>
        <option value="sell_min">Sell minimum (best ask)</option>
        <option value="buy_max">Buy maximum (best bid)</option>
        <option value="average">CCP average price</option>
      </select>
    </label>
  )
}

export function formatDuration(seconds) {
  if (!seconds) return '—'
  if (seconds < 60) return `${Math.round(seconds)}s`
  if (seconds < 3600) return `${(seconds / 60).toFixed(1)}m`
  if (seconds < 86400) return `${(seconds / 3600).toFixed(1)}h`
  return `${(seconds / 86400).toFixed(1)}d`
}

export function BreakdownTable({ res }) {
  if (!res) return null
  const b = res.breakdown
  const rows = [
    ['Materials per job', isk(b.materials_per_job), `${isk(b.materials_unit)} / unit`],
    ['Job installation fee', isk(b.job_fee), `${isk(b.job_fee_unit)} / unit`],
    ['  · System cost index (SCI)', isk(b.sci_cost), `EIV ${isk(b.eiv)}`],
    ['  · SCC surcharge', isk(b.scc_surcharge), ''],
    ['  · Facility tax', isk(b.facility_tax), `${res.profile.facility_tax_pct}%`],
    ['  · Alpha tax', isk(b.alpha_tax), b.alpha_tax ? `${res.profile.alpha_tax_pct}%` : ''],
    ['  · Exordium surcharge', isk(b.exordium), b.exordium ? `${res.profile.exordium_surcharge_pct}%` : ''],
    ['Invention (expected)', isk(b.invention), b.invention ? `${isk(b.invention_unit)} / unit` : 'not applicable'],
    ['Total unit cost', isk(res.unit_cost), `${res.quantity.toLocaleString()} unit${res.quantity === 1 ? '' : 's'} · ${res.runs} run${res.runs === 1 ? '' : 's'}`],
  ]
  return (
    <div className="table-wrap">
      <table>
        <thead><tr><th>Component</th><th className="num">ISK</th><th>Detail</th></tr></thead>
        <tbody>
          {rows.map(([label, amount, detail], i) => (
            <tr key={label} className={i === rows.length - 1 ? 'ref' : ''}>
              <td>{label}</td><td className="num">{amount}</td><td className="small muted">{detail}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

export function BottleneckTable({ rows }) {
  if (!rows?.length) return <div className="small muted">No cost drivers to show.</div>
  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr><th>Item</th><th className="num">Unit cost</th><th className="num">Total</th><th className="num">Share</th><th>Decision</th><th>Note</th><th>Confidence</th></tr>
        </thead>
        <tbody>
          {rows.map((b) => (
            <tr key={`${b.type_id}-${b.decision}`}>
              <td className="name"><TypeLink id={b.type_id} name={b.type_name} size={20} /></td>
              <td className="num">{isk(b.unit_cost)}</td>
              <td className="num">{isk(b.total_cost)}</td>
              <td className="num">{b.share_pct?.toFixed(1)}%</td>
              <td><span className={`pill ${b.decision === 'build' ? 'build' : ''}`}>{b.decision}</span></td>
              <td className="small muted">{b.reason}</td>
              <td className="num">{Math.round(b.confidence)}%</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function chainAlternativeText(node) {
  const parts = []
  if (node.alternative_decision) {
    const label = node.alternative_decision === 'build' ? 'build alternative' : 'buy alternative'
    parts.push(node.alternative_cost != null ? `${label}: ${isk(node.alternative_cost, 2)}` : label)
  } else if (node.alternative_cost != null) {
    parts.push(`alternative: ${isk(node.alternative_cost, 2)}`)
  }
  const sav = Number(node.savings)
  if (Number.isFinite(sav) && sav !== 0) {
    parts.push(sav > 0 ? `save ${isk(sav)}` : `extra ${isk(-sav)}`)
  }
  return parts.length ? parts.join(' · ') : '—'
}

function chainCostDetail(node) {
  const parts = []
  if (node.materials_unit != null) parts.push(`mat ${isk(node.materials_unit, 2)}`)
  if (node.job_fee_unit != null) parts.push(`job ${isk(node.job_fee_unit, 2)}`)
  if (node.invention_unit != null && node.invention_unit > 0) parts.push(`inv ${isk(node.invention_unit, 2)}`)
  if (node.volume_m3 != null) parts.push(`vol ${formatM3(node.volume_m3)}`)
  if (node.priced_children != null && node.total_children != null) parts.push(`${node.priced_children}/${node.total_children} priced`)
  return parts.length ? parts.join(' · ') : '—'
}

const CHAIN_ROOT_KEY = costTreeKey('', 0)

export function ChainExplorer({ tree }) {
  const [expanded, setExpanded] = useState(() => new Set(tree ? [CHAIN_ROOT_KEY] : []))
  const [query, setQuery] = useState('')
  const [buildOnly, setBuildOnly] = useState(false)
  const rows = useMemo(
    () => flattenCostTree(tree, { expanded, query, buildOnly }),
    [tree, expanded, query, buildOnly],
  )
  const summary = useMemo(() => costTreeSummary(tree), [tree])
  const searching = query.trim().length > 0
  const toggle = (key) => {
    setExpanded((prev) => {
      const next = new Set(prev)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }
  const expandAll = () => setExpanded(new Set(collectExpandableKeys(tree, { buildOnly })))
  const collapseAll = () => setExpanded(new Set())
  if (!tree) return <div className="small muted">No production tree returned for this recipe.</div>

  return (
    <>
      <div className="ind-chain-toolbar">
        <label className="field ind-chain-filter">Filter
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Name, decision, source…"
            aria-label="Filter production tree"
          />
        </label>
        <label className="ind-chain-check">
          <input type="checkbox" checked={buildOnly} onChange={(e) => setBuildOnly(e.target.checked)} />
          Build path only
        </label>
        <button type="button" className="ghost small" onClick={expandAll}>Expand all</button>
        <button type="button" className="ghost small" onClick={collapseAll}>Collapse all</button>
        {searching && <span className="small muted">{rows.length} visible</span>}
      </div>
      <div className="ind-chain-summary" role="status">
        <span>Nodes <b>{summary.nodes}</b></span>
        <span>Build <b>{summary.buildNodes}</b></span>
        <span>Buy <b>{summary.buyNodes}</b></span>
        {summary.buildSavings > 0 && <span>Modelled savings <b>{isk(summary.buildSavings)}</b></span>}
        {summary.unpriced > 0 && <span>Unpriced <b>{summary.unpriced}</b></span>}
      </div>
      <div className="ind-chain-wrap">
        <div className="ind-chain-head" aria-hidden="true">
          <span>Item</span>
          <span>Decision</span>
          <span className="num">Qty</span>
          <span className="num">Unit cost</span>
          <span className="num">Total</span>
          <span className="num">Share</span>
          <span>Alternative</span>
          <span>Price</span>
          <span>Confidence</span>
          <span>Cost detail</span>
        </div>
        <ul className="ind-chain-tree" role="tree" aria-label="Production cost tree">
          {rows.map((r) => {
            const node = r.node
            const isBuild = node.decision === 'build'
            const source = node.price_source || node.source
            return (
              <li
                key={r.key}
                role="treeitem"
                aria-level={r.depth + 1}
                aria-expanded={r.hasChildren ? r.expanded : undefined}
                aria-selected={false}
                className={`ind-chain-item${isBuild ? ' is-build' : ''}${r.match ? ' is-match' : ''}`}
              >
                <div className="ind-chain-row">
                  <div className="ind-chain-name" style={{ paddingLeft: r.depth * 16 }}>
                    {r.hasChildren ? (
                      <button
                        type="button"
                        className="ind-chain-toggle"
                        aria-expanded={r.expanded}
                        aria-label={`${r.expanded ? 'Collapse' : 'Expand'} ${node.type_name ?? 'node'}`}
                        disabled={searching}
                        title={searching ? 'Clear the filter to collapse branches' : undefined}
                        onClick={() => toggle(r.key)}
                      >
                        <span aria-hidden="true">{r.expanded ? '▾' : '▸'}</span>
                      </button>
                    ) : <span className="ind-chain-toggle-spacer" aria-hidden="true" />}
                    <TypeLink id={node.type_id} name={node.type_name || `#${node.type_id}`} size={18} />
                    {searching && r.match && <span className="pill ind-match-pill">match</span>}
                  </div>
                  <div><span className={`pill ${isBuild ? 'build' : ''}`} title={isBuild && node.activity ? `activity: ${node.activity}` : undefined}>{isBuild ? 'build' : (node.decision || 'buy')}</span></div>
                  <div className="num">{node.quantity?.toLocaleString(undefined, { maximumFractionDigits: 2 }) ?? '—'}</div>
                  <div className="num">{isk(node.unit_cost, 2)}</div>
                  <div className="num">{isk(node.total_cost)}</div>
                  <div className="num">{node.share_pct != null ? `${node.share_pct.toFixed(1)}%` : '—'}</div>
                  <div className="small muted ind-chain-alt">{chainAlternativeText(node)}</div>
                  <div className="ind-chain-source">
                    {node.priced === false ? <span className="pill failed">unpriced</span> : node.thin ? <span className="pill partial">thin</span> : node.priced === true ? <span className="pill ok">priced</span> : null}
                    {source && <span className="small muted">{source}</span>}
                    {node.priced === undefined && !source && <span className="muted">—</span>}
                  </div>
                  <div>{node.confidence != null ? <Confidence value={node.confidence} /> : <span className="muted">—</span>}</div>
                  <div className="small muted ind-chain-meta">{chainCostDetail(node)}</div>
                </div>
              </li>
            )
          })}
        </ul>
        {rows.length === 0 && <div className="ind-chain-empty">No tree nodes match “{query}”.</div>}
      </div>
    </>
  )
}

export function CostKpis({ res }) {
  if (!res) return null
  const m = res.market
  return (
    <div className="grid grid-4">
      <div className="stat"><div className="stat-label">Unit cost</div><div className="stat-value">{isk(res.unit_cost, 2)}</div><div className="stat-sub">{res.runs} run{res.runs === 1 ? '' : 's'} · produces {res.produced_quantity.toLocaleString()}</div></div>
      <div className="stat"><div className="stat-label">Total cost · {res.quantity.toLocaleString()} unit{res.quantity === 1 ? '' : 's'}</div><div className="stat-value">{isk(res.total_cost)}</div><div className="stat-sub">{res.mode} · {res.profile.id}</div></div>
      <div className="stat"><div className="stat-label">Net sell (p5 after fees)</div><div className="stat-value">{isk(m.net_sell, 2)}</div><div className="stat-sub">sell p5 {isk(m.sell_p5)} · buy max {isk(m.buy_max)}</div></div>
      <div className="stat"><div className="stat-label">Margin</div><div className="stat-value" style={{ color: m.margin_pct >= 0 ? 'var(--good)' : 'var(--bad)' }}>{pct(m.margin_pct)}</div><div className="stat-sub">ROI {pct(m.roi_pct)} · {isk(m.profit_unit)} / unit</div></div>
      <div className="stat"><div className="stat-label">Profit per job</div><div className="stat-value">{isk(m.profit_per_job)}</div><div className="stat-sub">ISK / hour {isk(m.isk_per_hour)}</div></div>
      <div className="stat"><div className="stat-label">Confidence</div><div className="stat-value">{Math.round(res.confidence)}%</div><div className="stat-sub">{res.coverage.priced_inputs}/{res.coverage.total_inputs} inputs priced</div></div>
      <div className="stat"><div className="stat-label">Job time</div><div className="stat-value">{formatDuration(res.breakdown.job_time_seconds)}</div><div className="stat-sub">{res.activity} · TE {res.profile.te}%</div></div>
      <div className="stat"><div className="stat-label">SDE build</div><div className="stat-value" style={{ fontSize: 15 }}>{res.sde_version || 'unknown'}</div><div className="stat-sub">snapshot {res.as_of}</div></div>
    </div>
  )
}

export function WarningList({ warnings, error }) {
  if (error) return <ErrorBox error={error} />
  if (!warnings?.length) return null
  return <div className="notice" role="status"><b>Assumptions &amp; warnings</b><ul style={{ margin: '6px 0 0 18px', padding: 0 }}>{warnings.map((w) => <li key={w}>{w}</li>)}</ul></div>
}

export function IndustryGate({ sde, children }) {
  if (sde && !sde.imported) {
    return (
      <div className="notice">
        <b>Static data not imported yet.</b> Run the <code>sde</code> ingestion job (Admin panel → Jobs, or <code>go run ./cmd -run sde</code> in <code>backend/</code>) to load blueprints, recipes and invention data from the EVE static data export. Until then the industry pages have no recipe graph to calculate.
      </div>
    )
  }
  return children
}

export function RecipeCard({ recipe }) {
  if (!recipe) return null
  return (
    <Card title={`${recipe.blueprint_name} · ${recipe.activity}`} subtitle={`${recipe.output_name || 'no product'} · ${recipe.time_seconds}s base · max ${recipe.max_runs || '—'} runs per job`}>
      <div className="table-wrap">
        <table>
          <thead><tr><th>Input</th><th className="num">Base quantity</th><th>Class</th></tr></thead>
          <tbody>
            {(recipe.inputs ?? []).map((inp) => (
              <tr key={`${inp.material_type_id}-${inp.consumption_class}`}>
                <td className="name"><TypeLink id={inp.material_type_id} name={inp.material_name} size={20} /></td>
                <td className="num">{inp.base_quantity.toLocaleString()}</td>
                <td>{inp.consumption_class}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {recipe.skills?.length > 0 && (
        <div className="small muted" style={{ marginTop: 8 }}>
          Skills: {recipe.skills.map((sk) => `${sk.skill_name} ${['0', 'I', 'II', 'III', 'IV', 'V'][sk.level] ?? sk.level}`).join(' · ')}
        </div>
      )}
    </Card>
  )
}

export function LoadingBlock({ label = 'Calculating…' }) {
  return <Loading label={label} />
}

export { Link, Seg }
