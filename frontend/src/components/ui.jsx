import { useContext, useEffect, useMemo, useState } from 'react'
import { BubbleTools } from '../bubble.js'
import { Link } from 'react-router-dom'
import { isk, iskFull, pct, typeIcon, SPACE_CLASSES, monthLabel } from '../format.js'
import { copyText } from '../clipboard.js'

// Delta shows a signed percentage with an arrow. Colours follow the buyer's
// perspective used across the app: cheaper (down) is green, pricier is red.
// goodUp flips the colours for values where higher is better (profit, margin).
export function Delta({ value, digits = 1, neutral = false, goodUp = false }) {
  if (value === null || value === undefined || Number.isNaN(value)) return <span className="delta flat">—</span>
  const dir = Math.abs(value) < 0.05 ? 'flat' : value > 0 ? 'up' : 'down'
  const arrow = dir === 'up' ? '▲' : dir === 'down' ? '▼' : '•'
  return (
    <span className={`delta ${neutral ? 'flat' : dir}${goodUp ? ' goodup' : ''}`} title={pct(value, 2)}>
      {arrow} {pct(value, digits)}
    </span>
  )
}

export function TypeIcon({ id, size = 24 }) {
  return <img className="icon" src={typeIcon(id, size)} width={size} height={size} alt="" loading="lazy" />
}

export function TypeLink({ id, name, size = 24 }) {
  return (
    <Link to={`/item/${id}`} className="row" style={{ gap: 8, flexWrap: 'nowrap', color: 'var(--text-primary)' }}>
      <TypeIcon id={id} size={size} />
      <span>{name}</span>
    </Link>
  )
}

export function SpacePill({ cls }) {
  return <span className={`pill ${(cls ?? '').replace(/\s/g, '')}`}>{cls}</span>
}

export function StatusPill({ status }) {
  return <span className={`pill ${status}`}>{status}</span>
}

export function Loading({ label = 'Loading…' }) {
  return <div className="empty"><span className="spinner" /> &nbsp;{label}</div>
}

export function ErrorBox({ error }) {
  if (!error) return null
  return <div className="notice error" role="alert">Something went wrong: {error.message}{error.stale ? ' Showing previously loaded data.' : ''}</div>
}

export function Empty({ children }) {
  return <div className="empty">{children}</div>
}

export function QueryState({ loading, error, data, onRetry, empty, label = 'Loading…', children }) {
  if (error) {
    return (
      <div className="grid" style={{ gap: 8 }}>
        <ErrorBox error={error} />
        {onRetry && <div><button type="button" className="ghost" onClick={onRetry}>Retry</button></div>}
      </div>
    )
  }
  if (loading && !data) return <Loading label={label} />
  if (empty && (!data || (Array.isArray(data) && !data.length))) return <Empty>{empty}</Empty>
  return children
}

export function Stat({ label, value, sub }) {
  const tools = useContext(BubbleTools)
  return (
    <div className="stat">
      <div className="stat-label">{tools ? <div className="row spread" style={{ flexWrap: 'nowrap' }}><span>{label}</span>{tools}</div> : label}</div>
      <div className="stat-value">{value}</div>
      {sub && <div className="stat-sub">{sub}</div>}
    </div>
  )
}

export function Card({ title, subtitle, actions, children, style }) {
  const tools = useContext(BubbleTools)
  return (
    <section className="card" style={style}>
      {(title || actions || tools) && (
        <div className="card-head">
          <div>
            {title && <h2>{title}</h2>}
            {subtitle && <p>{subtitle}</p>}
          </div>
          {(actions || tools) && <div className="controls">{actions}{tools}</div>}
        </div>
      )}
      {children}
    </section>
  )
}

// RegionSelect lists regions grouped by space class.
export function RegionSelect({ regions, hubs, value, onChange, includeEmpty = false, emptyLabel = 'All regions', onlyActive = true, label }) {
  const grouped = useMemo(() => {
    const by = {}
    for (const r of regions) {
      if (onlyActive && !r.active_orders && r.region_id !== value) continue
      ;(by[r.space_class] ??= []).push(r)
    }
    return SPACE_CLASSES.filter((c) => by[c]).map((c) => [c, by[c].sort((a, b) => a.name.localeCompare(b.name))])
  }, [regions, onlyActive, value])
  const sel = (
    <select value={value ?? ''} onChange={(e) => onChange(e.target.value ? Number(e.target.value) : null)}>
      {includeEmpty && <option value="">{emptyLabel}</option>}
      {!regions.length && value && <option value={value}>Region {value}</option>}
      {hubs?.length > 0 && (
        <optgroup label="Trade hub stations">
          {hubs.map((h) => <option key={h.station_id} value={h.station_id}>{h.short} (station)</option>)}
        </optgroup>
      )}
      {grouped.map(([cls, list]) => (
        <optgroup key={cls} label={cls}>
          {list.map((r) => <option key={r.region_id} value={r.region_id}>{r.name}</option>)}
        </optgroup>
      ))}
    </select>
  )
  return label ? <label className="field">{label}{sel}</label> : sel
}

export function MonthSelect({ months, value, onChange, label }) {
  const sel = (
    <select value={value ?? ''} onChange={(e) => onChange(e.target.value)}>
      {months.map((m) => <option key={m} value={m}>{monthLabel(m)}</option>)}
    </select>
  )
  return label ? <label className="field">{label}{sel}</label> : sel
}

export function Seg({ options, value, onChange }) {
  return (
    <div className="seg" role="group">
      {options.map(([v, label]) => (
        <button key={v} type="button" aria-pressed={v === value} className={v === value ? 'on' : ''} onClick={() => onChange(v)}>{label}</button>
      ))}
    </div>
  )
}

export function Toaster() {
  const [items, setItems] = useState([])
  useEffect(() => {
    const on = (e) => {
      const t = e.detail
      setItems((list) => [...list.slice(-3), t])
      setTimeout(() => setItems((list) => list.filter((x) => x.id !== t.id)), 2600)
    }
    window.addEventListener('eden-toast', on)
    return () => window.removeEventListener('eden-toast', on)
  }, [])
  return (
    <div className="toaster" role="status" aria-live="polite">
      {items.map((t) => <div key={t.id} className={`toast ${t.kind}`}>{t.msg}</div>)}
    </div>
  )
}

// Price renders an ISK value; clicking copies the exact number for pasting
// into the EVE client's order window.
export function Price({ value, digits }) {
  if (value === null || value === undefined || Number.isNaN(value)) return <span className="muted">—</span>
  const exact = value >= 100 ? Math.round(value * 100) / 100 : value
  return (
    <button type="button" className="price price-btn" title={`${iskFull(value)} · click to copy`}
      aria-label={`${iskFull(value)}. Copy exact value`}
      onClick={(e) => { e.preventDefault(); e.stopPropagation(); copyText(exact, `Copied ${iskFull(exact)}`) }}>
      {isk(value, digits)}
    </button>
  )
}

// SortTable is a sortable, optionally paged and filterable table.
// columns: [{ key, label, num, render(row), value(row), sortable }]
// filterKey: row field (or function) matched by the filter box; omit to hide it.
// Pass sortKey/sortDir (and optionally onSortChange, disableLocalSort) for a
// controlled server-sorted table.
export function SortTable({ columns, rows, initialSort, initialDir = 'desc', rowKey, rowClass, pageSize = 0, empty = 'No data', filterKey, filterPlaceholder = 'Filter…', sortKey, sortDir, onSortChange, disableLocalSort = false }) {
  const controlled = sortKey !== undefined
  const [innerSort, setInnerSort] = useState(initialSort)
  const [innerDir, setInnerDir] = useState(initialDir)
  const [shown, setShown] = useState(pageSize)
  const [filter, setFilter] = useState('')
  const [lastInit, setLastInit] = useState({ sort: initialSort, dir: initialDir })
  if (!controlled && (lastInit.sort !== initialSort || lastInit.dir !== initialDir)) {
    setLastInit({ sort: initialSort, dir: initialDir })
    setInnerSort(initialSort)
    setInnerDir(initialDir)
  }
  const sort = controlled ? sortKey : innerSort
  const dir = sortDir ?? innerDir
  const filtered = useMemo(() => {
    const f = filter.trim().toLowerCase()
    if (!filterKey || !f) return rows
    const get = typeof filterKey === 'function' ? filterKey : (r) => r[filterKey]
    return rows.filter((r) => String(get(r) ?? '').toLowerCase().includes(f))
  }, [rows, filter, filterKey])
  const sorted = useMemo(() => {
    if (disableLocalSort) return filtered
    const col = columns.find((c) => c.key === sort)
    if (!col) return filtered
    const val = col.value ?? ((r) => r[col.key])
    const out = [...filtered]
    out.sort((a, b) => {
      const va = val(a), vb = val(b)
      const na = va === null || va === undefined || Number.isNaN(va)
      const nb = vb === null || vb === undefined || Number.isNaN(vb)
      if (na && nb) return 0
      if (na) return 1 // nulls last regardless of direction
      if (nb) return -1
      const c = typeof va === 'string' ? va.localeCompare(vb) : va - vb
      return dir === 'asc' ? c : -c
    })
    return out
  }, [filtered, columns, sort, dir, disableLocalSort])

  const click = (c) => {
    if (c.sortable === false) return
    const nextDir = sort === c.key ? (dir === 'asc' ? 'desc' : 'asc') : (c.num ? 'desc' : 'asc')
    if (controlled || onSortChange) {
      onSortChange?.(c.key, nextDir, c)
      return
    }
    setInnerSort(c.key)
    setInnerDir(nextDir)
  }
  const visible = shown ? sorted.slice(0, shown) : sorted
  return (
    <div className="table-wrap">
      {filterKey && rows.length > 8 && (
        <div className="row table-filter">
          <input type="search" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={filterPlaceholder} aria-label="Filter rows" />
          {filter && <span className="small muted">{filtered.length} of {rows.length}</span>}
        </div>
      )}
      <table>
        <thead>
          <tr>
            {columns.map((c) => {
              const sortable = c.sortable !== false
              return (
                <th key={c.key} className={`${c.num ? 'num' : ''} ${sortable ? 'sortable' : ''}`}
                  title={c.title}
                  aria-sort={sortable && sort === c.key ? (dir === 'asc' ? 'ascending' : 'descending') : undefined}>
                  {sortable ? (
                    <button type="button" className="th-sort" onClick={() => click(c)} title={c.title}>
                      {c.label}{sort === c.key ? (dir === 'asc' ? ' ↑' : ' ↓') : ''}
                    </button>
                  ) : <span>{c.label}</span>}
                </th>
              )
            })}
          </tr>
        </thead>
        <tbody>
          {visible.map((r, i) => (
            <tr key={rowKey ? rowKey(r) : i} className={rowClass ? rowClass(r) : ''}>
              {columns.map((c) => (
                <td key={c.key} className={`${c.num ? 'num' : ''} ${c.className ?? ''}`}>{c.render ? c.render(r) : r[c.key]}</td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
      {!rows.length && <Empty>{empty}</Empty>}
      {rows.length > 0 && !filtered.length && <Empty>Nothing matches “{filter}”.</Empty>}
      {shown > 0 && sorted.length > shown && (
        <div className="row" style={{ justifyContent: 'center', padding: 10 }}>
          <button type="button" className="ghost" onClick={() => setShown(shown + pageSize)}>Show more ({sorted.length - shown} remaining)</button>
        </div>
      )}
    </div>
  )
}

// ChartTooltip renders a recharts tooltip with ISK values.
export function ChartTooltip({ active, payload, label, labelFormat, valueFormat = isk }) {
  if (!active || !payload?.length) return null
  return (
    <div className="tt">
      <div className="tt-title">{labelFormat ? labelFormat(label) : label}</div>
      {payload.filter((p) => p.value !== null && p.value !== undefined).map((p) => (
        <div className="tt-row" key={p.dataKey}>
          <span className="row" style={{ gap: 6 }}><span className="swatch" style={{ background: p.color }} />{p.name}</span>
          <b>{valueFormat(p.value)}</b>
        </div>
      ))}
    </div>
  )
}

export function Legend({ items, hidden = {}, onToggle }) {
  return (
    <div className="legend">
      {items.map((it) => {
        const cls = `legend-item ${hidden[it.key] ? 'off' : ''}`
        const content = <><span className="swatch" style={{ background: it.color }} />{it.label}</>
        if (onToggle) {
          return (
            <button key={it.key} type="button" className={cls} onClick={() => onToggle(it.key)} aria-pressed={!hidden[it.key]}>
              {content}
            </button>
          )
        }
        return <span key={it.key} className={cls}>{content}</span>
      })}
    </div>
  )
}
