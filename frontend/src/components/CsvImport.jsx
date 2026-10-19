import { useRef, useState } from 'react'

const MAX_BYTES = 256 * 1024

// CsvImport reads a CSV/plain list from a file or pasted text and hands the
// text to onImport (which may be async). Accepted: one item per line, as a
// type id or exact item name, or a CSV with type_id and/or name columns.
export default function CsvImport({ onImport, busy, label = 'Import CSV' }) {
  const fileRef = useRef(null)
  const [open, setOpen] = useState(false)
  const [text, setText] = useState('')
  const [err, setErr] = useState(null)

  const readFile = (file) => {
    setErr(null)
    if (!file) return
    if (file.size > MAX_BYTES) { setErr('File is larger than 256 KB'); return }
    const r = new FileReader()
    r.onload = () => { setText(String(r.result)); setOpen(true) }
    r.onerror = () => setErr('Could not read the file')
    r.readAsText(file)
  }
  const go = async () => {
    setErr(null)
    try { await onImport(text); setText(''); setOpen(false) } catch (e) { setErr(e.message) }
  }

  return (
    <div className="csv-import">
      <div className="row">
        <button type="button" className="ghost" onClick={() => fileRef.current?.click()} disabled={busy}>{label}…</button>
        <button type="button" className="ghost small" onClick={() => setOpen(!open)}>{open ? 'Hide' : 'Paste list'}</button>
        <input ref={fileRef} type="file" accept=".csv,.txt,text/csv,text/plain" hidden onChange={(e) => { readFile(e.target.files?.[0]); e.target.value = '' }} />
      </div>
      {open && (
        <div style={{ marginTop: 8 }}>
          <textarea rows={6} value={text} onChange={(e) => setText(e.target.value)} spellCheck={false}
            placeholder={'type_id,name\n34,Tritanium\n35,Pyerite\n\n…or one item name / type id per line'} aria-label="Items to import" />
          <div className="row" style={{ marginTop: 6 }}>
            <button type="button" className="primary" disabled={busy || !text.trim()} onClick={go}>{busy ? 'Importing…' : 'Import'}</button>
            <span className="small muted">Up to 500 rows. Columns: <code>type_id</code> and/or <code>name</code>, or one item per line.</span>
          </div>
        </div>
      )}
      {err && <div className="small" style={{ color: 'var(--bad)', marginTop: 6 }}>{err}</div>}
    </div>
  )
}
