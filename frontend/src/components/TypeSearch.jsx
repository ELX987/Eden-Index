import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api } from '../api.js'
import { useRecentItems } from '../hooks.js'
import { TypeIcon } from './ui.jsx'

// TypeSearch is an item autocomplete. Without onSelect it navigates to the item
// page. With an empty query it offers recently viewed items.
export default function TypeSearch({ onSelect, placeholder = 'Search items… (press / to focus)', autoFocus, hotkey }) {
  const [q, setQ] = useState('')
  const [found, setFound] = useState({ q: '', list: [] })
  const [open, setOpen] = useState(false)
  const [hl, setHl] = useState(0)
  const nav = useNavigate()
  const inputRef = useRef(null)
  const recent = useRecentItems()

  const query = q.trim()
  useEffect(() => {
    if (query.length < 2) return
    let alive = true // ignore responses for queries the user has typed past
    const t = setTimeout(() => {
      api.search(query, 15)
        .then((r) => alive && setFound({ q: query, list: r }))
        .catch(() => alive && setFound({ q: query, list: [] }))
    }, 160)
    return () => { alive = false; clearTimeout(t) }
  }, [query])

  const showRecent = query.length < 2
  const results = showRecent ? recent : found.q === query ? found.list : []
  const searching = !showRecent && found.q !== query

  useEffect(() => {
    if (!hotkey) return
    const onKey = (e) => {
      if (e.key === '/' && !['INPUT', 'SELECT', 'TEXTAREA'].includes(document.activeElement?.tagName)) {
        e.preventDefault()
        inputRef.current?.focus()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [hotkey])

  const choose = (t) => {
    setOpen(false)
    setQ('')
    inputRef.current?.blur()
    if (onSelect) onSelect(t)
    else nav(`/item/${t.type_id}`)
  }

  const onKeyDown = (e) => {
    if (e.key === 'Escape') { setOpen(false); inputRef.current?.blur(); return }
    if (!results.length) return
    if (e.key === 'ArrowDown') { e.preventDefault(); setOpen(true); setHl((h) => Math.min(h + 1, results.length - 1)) }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setHl((h) => Math.max(h - 1, 0)) }
    else if (e.key === 'Enter') { e.preventDefault(); choose(results[Math.min(hl, results.length - 1)]) }
  }

  return (
    <div className="search">
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" aria-hidden="true"><circle cx="11" cy="11" r="7" /><path d="M20 20l-3.5-3.5" /></svg>
      <input
        ref={inputRef}
        value={q}
        autoFocus={autoFocus}
        placeholder={placeholder}
        onChange={(e) => { setQ(e.target.value); setOpen(true); setHl(0) }}
        onFocus={() => setOpen(true)}
        onBlur={() => setTimeout(() => setOpen(false), 150)}
        onKeyDown={onKeyDown}
        aria-label="Search items"
        aria-expanded={open && results.length > 0}
        role="combobox"
        aria-autocomplete="list"
      />
      {searching && <span className="spinner search-spin" />}
      {open && results.length > 0 && (
        <div className="search-results" role="listbox">
          {showRecent && <div className="search-head">Recently viewed</div>}
          {results.map((t, i) => (
            <div key={t.type_id} role="option" aria-selected={i === hl} className={`search-item ${i === hl ? 'hl' : ''}`} onMouseDown={() => choose(t)} onMouseEnter={() => setHl(i)}>
              <TypeIcon id={t.type_id} size={24} />
              <span>{t.name}</span>
            </div>
          ))}
        </div>
      )}
      {open && !searching && !showRecent && results.length === 0 && (
        <div className="search-results"><div className="search-head">No items match “{query}”</div></div>
      )}
    </div>
  )
}
