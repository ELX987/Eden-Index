// Dashboard chrome: the tab bar, the frame around each bubble (collapse, hide,
// move, resize) and the layout settings panel with config import/export.
import { useRef, useState } from 'react'
import { Card } from './ui.jsx'
import { BubbleState, BubbleTools } from '../bubble.js'
import { bubbleTitle, exportConfig, importConfig } from '../dashboardConfig.js'
import { toast } from '../toast.js'

const SIZE_LABELS = [[1, '¼'], [2, '½'], [4, 'Full']]

export function TabBar({ config, onSelect, onAdd, onRename, editing, onToggleEdit, settingsOpen, onToggleSettings }) {
  const [renaming, setRenaming] = useState(null)
  const finish = (e) => {
    const name = e.target.value.trim()
    if (name) onRename(renaming, name)
    setRenaming(null)
  }
  return (
    <div className="dash-tabs" role="tablist" aria-label="Dashboard views">
      <div className="dash-tab-list">
        {config.tabs.map((t) => renaming === t.id ? (
          <input key={t.id} className="dash-tab-input" autoFocus defaultValue={t.name} maxLength={40} aria-label="Tab name"
            onBlur={finish} onKeyDown={(e) => { if (e.key === 'Enter') e.target.blur(); if (e.key === 'Escape') setRenaming(null) }} />
        ) : (
          <button key={t.id} type="button" role="tab" aria-selected={t.id === config.activeTab}
            className={`dash-tab ${t.id === config.activeTab ? 'on' : ''}`}
            onClick={() => onSelect(t.id)} onDoubleClick={() => setRenaming(t.id)} title="Double-click to rename">
            {t.name}
          </button>
        ))}
        <button type="button" className="dash-tab add" onClick={onAdd} title="Add a dashboard tab" aria-label="Add tab">+</button>
      </div>
      <div className="row" style={{ gap: 6 }}>
        <button type="button" className={editing ? 'primary' : 'ghost'} onClick={onToggleEdit} aria-pressed={editing}>
          {editing ? 'Done' : 'Edit layout'}
        </button>
        <button type="button" className={settingsOpen ? 'primary' : 'ghost'} onClick={onToggleSettings} aria-pressed={settingsOpen}>Settings</button>
      </div>
    </div>
  )
}

// Bubble frames one dashboard bubble. Its controls are injected into the
// wrapped Card/Stat header through the BubbleTools context.
// dragging is the id of the bubble being dragged (owned by the dashboard).
export function Bubble({ layout, editing, state, onState, onChange, onMove, dragging, onDragging, children }) {
  const { id, size, collapsed } = layout
  const [over, setOver] = useState(false)
  const title = bubbleTitle(id)
  const tools = (
    <div className="bubble-tools">
      {editing && <>
        <span className="bubble-grip" title="Drag to move" aria-hidden>⠿</span>
        <button type="button" className="icon-btn" onClick={() => onMove(-1)} title="Move earlier" aria-label={`Move ${title} earlier`}>←</button>
        <button type="button" className="icon-btn" onClick={() => onMove(1)} title="Move later" aria-label={`Move ${title} later`}>→</button>
        <div className="seg sm" role="group" aria-label="Width">
          {SIZE_LABELS.map(([s, l]) => (
            <button key={s} type="button" className={s === size ? 'on' : ''} aria-pressed={s === size} onClick={() => onChange({ size: s })} title={`${l} width`}>{l}</button>
          ))}
        </div>
      </>}
      <button type="button" className="icon-btn" onClick={() => onChange({ collapsed: !collapsed })}
        title={collapsed ? 'Expand' : 'Collapse'} aria-label={`${collapsed ? 'Expand' : 'Collapse'} ${title}`} aria-expanded={!collapsed}>
        {collapsed ? '▸' : '▾'}
      </button>
      <button type="button" className="icon-btn" onClick={() => { onChange({ hidden: true }); toast(`Hid “${title}”. Restore it from Settings.`) }}
        title="Hide" aria-label={`Hide ${title}`}>×</button>
    </div>
  )
  const dnd = editing ? {
    draggable: true,
    onDragStart: (e) => { onDragging(id); e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', id) },
    onDragEnd: () => { onDragging(null); setOver(false) },
    onDragOver: (e) => { if (dragging && dragging !== id) { e.preventDefault(); setOver(true) } },
    onDragLeave: () => setOver(false),
    onDrop: (e) => { e.preventDefault(); setOver(false); if (dragging && dragging !== id) onMove(null, dragging) },
  } : {}
  return (
    <div className={`bubble span-${size}${editing ? ' editing' : ''}${over ? ' drop' : ''}`} {...dnd}>
      <BubbleTools.Provider value={tools}>
        <BubbleState.Provider value={{ state, set: onState }}>
          {collapsed ? (
            <section className="card bubble-collapsed">
              <div className="row spread" style={{ flexWrap: 'nowrap' }}>
                <button type="button" className="bubble-collapsed-title link-plain" onClick={() => onChange({ collapsed: false })} aria-expanded={false}>{title}</button>
                {tools}
              </div>
            </section>
          ) : children}
        </BubbleState.Provider>
      </BubbleTools.Provider>
    </div>
  )
}

// LayoutSettings edits the active tab's bubbles and manages tabs and config files.
export function LayoutSettings({ config, tab, onTab, onDuplicate, onDelete, onResetTab, onImport, onResetAll, onClose }) {
  const file = useRef(null)
  const [err, setErr] = useState(null)
  const patchBubble = (id, patch) => onTab({ bubbles: tab.bubbles.map((b) => (b.id === id ? { ...b, ...patch } : b)) })
  const move = (i, d) => {
    const j = i + d
    if (j < 0 || j >= tab.bubbles.length) return
    const b = tab.bubbles.slice()
    ;[b[i], b[j]] = [b[j], b[i]]
    onTab({ bubbles: b })
  }
  const download = () => {
    const blob = new Blob([exportConfig(config)], { type: 'application/json' })
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = `eden-index-dashboard-${new Date().toISOString().slice(0, 10)}.json`
    a.click()
    setTimeout(() => URL.revokeObjectURL(a.href), 1000)
  }
  const upload = async (e) => {
    const f = e.target.files?.[0]
    e.target.value = ''
    if (!f) return
    try {
      if (f.size > 1_000_000) throw new Error('The file is too large to be a dashboard config.')
      const c = importConfig(await f.text())
      onImport(c)
      setErr(null)
      toast(`Imported ${c.tabs.length} dashboard tab${c.tabs.length === 1 ? '' : 's'}`)
    } catch (x) {
      setErr(x.message)
    }
  }
  return (
    <Card title="Dashboard settings" subtitle="Layouts, tabs and the selections inside each bubble are saved in this browser. Export them to a file to back them up or move them to another browser."
      actions={<button type="button" className="ghost" onClick={onClose}>Close</button>}>
      <div className="dash-settings">
        <div>
          <label className="field">Tab name
            <input value={tab.name} maxLength={40} onChange={(e) => onTab({ name: e.target.value })} onBlur={(e) => { if (!e.target.value.trim()) onTab({ name: 'Untitled' }) }} />
          </label>
          <div className="table-wrap" style={{ marginTop: 12 }}><table className="dash-bubble-table">
            <thead><tr><th>Bubble</th><th>Shown</th><th>Collapsed</th><th>Width</th><th>Order</th></tr></thead>
            <tbody>
              {tab.bubbles.map((b, i) => (
                <tr key={b.id} className={b.hidden ? 'muted' : ''}>
                  <td className="name">{bubbleTitle(b.id)}</td>
                  <td><input type="checkbox" checked={!b.hidden} onChange={(e) => patchBubble(b.id, { hidden: !e.target.checked })} aria-label={`Show ${bubbleTitle(b.id)}`} /></td>
                  <td><input type="checkbox" checked={b.collapsed} onChange={(e) => patchBubble(b.id, { collapsed: e.target.checked })} aria-label={`Collapse ${bubbleTitle(b.id)}`} /></td>
                  <td>
                    <select value={b.size} onChange={(e) => patchBubble(b.id, { size: Number(e.target.value) })} aria-label={`Width of ${bubbleTitle(b.id)}`}>
                      {SIZE_LABELS.map(([s, l]) => <option key={s} value={s}>{l}</option>)}
                    </select>
                  </td>
                  <td><div className="row" style={{ gap: 4, flexWrap: 'nowrap' }}>
                    <button type="button" className="icon-btn" disabled={i === 0} onClick={() => move(i, -1)} aria-label={`Move ${bubbleTitle(b.id)} up`}>↑</button>
                    <button type="button" className="icon-btn" disabled={i === tab.bubbles.length - 1} onClick={() => move(i, 1)} aria-label={`Move ${bubbleTitle(b.id)} down`}>↓</button>
                  </div></td>
                </tr>
              ))}
            </tbody>
          </table></div>
        </div>
        <div className="grid" style={{ gap: 14, alignContent: 'start' }}>
          <div>
            <h3>This tab</h3>
            <div className="row" style={{ marginTop: 8 }}>
              <button type="button" onClick={onDuplicate}>Duplicate tab</button>
              <button type="button" onClick={onResetTab}>Reset layout</button>
              <button type="button" disabled={config.tabs.length < 2} onClick={() => { if (confirm(`Delete the “${tab.name}” tab?`)) onDelete() }}>Delete tab</button>
            </div>
          </div>
          <div>
            <h3>Config file</h3>
            <p className="muted small" style={{ margin: '4px 0 8px' }}>All {config.tabs.length} tab{config.tabs.length === 1 ? '' : 's'}, their layouts and selections. Importing replaces the current setup.</p>
            <div className="row">
              <button type="button" className="primary" onClick={download}>Export config</button>
              <button type="button" onClick={() => file.current?.click()}>Import config…</button>
              <input ref={file} type="file" accept="application/json,.json" hidden onChange={upload} />
              <button type="button" className="ghost" onClick={() => { if (confirm('Reset every dashboard tab to the default layout?')) onResetAll() }}>Reset everything</button>
            </div>
            {err && <div className="notice error" style={{ marginTop: 8 }}>{err}</div>}
          </div>
        </div>
      </div>
    </Card>
  )
}
