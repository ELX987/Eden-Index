import { useMemo, useState } from 'react'
import { useGroups } from '../hooks.js'

// GroupPicker is a searchable combobox over all market groups, showing the path.
export default function GroupPicker({ value, onChange }) {
  const groups = useGroups()
  const [q, setQ] = useState('')
  const [open, setOpen] = useState(false)
  const { byId, paths } = useMemo(() => {
    const byId = {}
    for (const g of groups ?? []) byId[g.id] = g
    const paths = {}
    for (const g of groups ?? []) {
      const parts = []
      for (let p = g; p; p = byId[p.parent_id]) parts.unshift(p.name)
      paths[g.id] = parts.join(' › ')
    }
    return { byId, paths }
  }, [groups])
  const results = useMemo(() => {
    const f = q.toLowerCase().trim()
    if (!groups) return []
    const list = f ? groups.filter((g) => paths[g.id].toLowerCase().includes(f)) : groups.filter((g) => !g.parent_id)
    return list.sort((a, b) => paths[a.id].localeCompare(paths[b.id])).slice(0, 60)
  }, [q, groups, paths])

  return (
    <div className="search" style={{ minWidth: 280 }}>
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5"><path d="M4 6h16M4 12h16M4 18h10" /></svg>
      <input
        value={open ? q : (byId[value] ? paths[value] : '')}
        placeholder="Choose a market group…"
        onFocus={() => { setOpen(true); setQ('') }}
        onBlur={() => setTimeout(() => setOpen(false), 150)}
        onChange={(e) => setQ(e.target.value)}
      />
      {open && results.length > 0 && (
        <div className="search-results">
          {results.map((g) => (
            <div key={g.id} className="search-item" onMouseDown={() => { onChange(g.id); setOpen(false) }}>
              <span className="small">{paths[g.id]}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
