import { useMemo, useState } from 'react'
import { useGroups } from '../hooks.js'

// GroupPicker is a hierarchical combobox over the market group tree. The closed
// input shows the current group's full path; opening it reveals a search box
// (the same input) and a tree whose rows expand, collapse and select groups.
export default function GroupPicker({ value, onChange }) {
  const groups = useGroups()
  const [q, setQ] = useState('')
  const [open, setOpen] = useState(false)
  const [expanded, setExpanded] = useState(() => new Set())

  const { byId, paths, roots, kidsByParent } = useMemo(() => {
    const byId = {}
    for (const g of groups ?? []) byId[g.id] = g
    const paths = {}
    for (const g of groups ?? []) {
      const parts = []
      for (let p = g; p; p = byId[p.parent_id]) parts.unshift(p.name)
      paths[g.id] = parts.join(' › ')
    }
    const kidsByParent = {}
    const roots = []
    for (const g of groups ?? []) {
      if (g.parent_id) (kidsByParent[g.parent_id] ??= []).push(g)
      else roots.push(g)
    }
    for (const list of Object.values(kidsByParent)) list.sort((a, b) => a.name.localeCompare(b.name))
    roots.sort((a, b) => a.name.localeCompare(b.name))
    return { byId, paths, roots, kidsByParent }
  }, [groups])

  const results = useMemo(() => {
    const f = q.trim().toLowerCase()
    if (!groups || !f) return []
    return groups
      .filter((g) => paths[g.id].toLowerCase().includes(f))
      .sort((a, b) => paths[a.id].localeCompare(paths[b.id]))
      .slice(0, 120)
  }, [q, groups, paths])

  const select = (id) => {
    onChange(id)
    setOpen(false)
    setQ('')
  }

  const toggle = (id) => {
    setExpanded((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const openTree = () => {
    setOpen(true)
    setQ('')
    setExpanded((prev) => {
      const next = new Set(prev)
      for (let p = byId[value]?.parent_id; p; p = byId[p]?.parent_id) next.add(p)
      return next
    })
  }

  return (
    <div className="search" style={{ minWidth: 280 }}>
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5"><path d="M4 6h16M4 12h16M4 18h10" /></svg>
      <input
        value={open ? q : (byId[value] ? paths[value] : '')}
        placeholder={open ? 'Search market groups…' : 'Choose a market group…'}
        onFocus={openTree}
        onBlur={() => setTimeout(() => setOpen(false), 150)}
        onChange={(e) => setQ(e.target.value)}
        aria-label="Market group"
        autoComplete="off"
      />
      {open && (
        <div className="search-results group-tree">
          {q.trim() ? (
            results.length ? results.map((g) => (
              <div key={g.id} className={`group-row${g.id === value ? ' sel' : ''}`} onMouseDown={() => select(g.id)}>
                <span className="group-chevron empty" />
                <span className="group-path">{paths[g.id]}</span>
              </div>
            )) : <div className="empty small">No matching groups.</div>
          ) : (
            <div className="group-tree-scroll">
              {roots.length ? roots.map((g) => (
                <GroupNode key={g.id} group={g} kidsByParent={kidsByParent} value={value} expanded={expanded} onToggle={toggle} onSelect={select} />
              )) : <div className="empty small">Loading groups…</div>}
            </div>
          )}
        </div>
      )}
    </div>
  )
}

function GroupNode({ group, kidsByParent, value, expanded, onToggle, onSelect }) {
  const kids = kidsByParent[group.id] ?? []
  const isOpen = expanded.has(group.id)
  const hasKids = kids.length > 0
  return (
    <>
      <div
        className={`group-row${group.id === value ? ' sel' : ''}`}
        onMouseDown={() => onSelect(group.id)}
      >
        {hasKids ? (
          <span
            className="group-chevron"
            role="button"
            tabIndex={-1}
            aria-label={isOpen ? `Collapse ${group.name}` : `Expand ${group.name}`}
            onMouseDown={(e) => { e.preventDefault(); e.stopPropagation(); onToggle(group.id) }}
          >
            {isOpen ? '▾' : '▸'}
          </span>
        ) : <span className="group-chevron empty" />}
        <span className="group-name">{group.name}</span>
        {hasKids && <span className="group-count">{kids.length}</span>}
      </div>
      {hasKids && isOpen && (
        <div className="group-children">
          {kids.map((g) => (
            <GroupNode key={g.id} group={g} kidsByParent={kidsByParent} value={value} expanded={expanded} onToggle={onToggle} onSelect={onSelect} />
          ))}
        </div>
      )}
    </>
  )
}
