import { useCallback, useEffect, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useHubs, usePersistentState, useRegions, useTypeNames } from '../hooks.js'
import { ALERT_METRICS, alerts as store, useLocalAlerts } from '../local.js'
import { checkLocalAlerts } from '../alertCheck.js'
import { ago, isk, iskFull } from '../format.js'
import { parseCompact } from '../stats.js'
import { Card, ErrorBox, RegionSelect, Seg, SortTable, TypeIcon, TypeLink } from '../components/ui.jsx'
import { toast } from '../toast.js'
import TypeSearch from '../components/TypeSearch.jsx'

export default function Alerts() {
  const [params] = useSearchParams()
  const regions = useRegions()
  const hubs = useHubs()
  const list = useLocalAlerts()
  const [typeId, setTypeId] = useState(Number(params.get('type')) || null)
  const names = useTypeNames(typeId ? [typeId] : [])
  const [form, setForm] = usePersistentState('alerts.form', { location_id: 60003760, metric: 'sell_p5', op: 'below', threshold: '', note: '' })
  const [err, setErr] = useState(null)
  const [checking, setChecking] = useState(false)
  const [perm, setPerm] = useState(() => (typeof Notification === 'undefined' ? 'unsupported' : Notification.permission))

  const threshold = parseCompact(form.threshold)
  const validThreshold = threshold > 0
  const locName = (id) => hubs.find((h) => h.station_id === id)?.short ?? regions.find((r) => r.region_id === id)?.name ?? id

  const check = useCallback(async (quiet) => {
    setChecking(true); setErr(null)
    try { await checkLocalAlerts({ quiet }) } catch (e) { setErr(e) } finally { setChecking(false) }
  }, [])
  useEffect(() => { checkLocalAlerts({ quiet: true }).catch(setErr) }, [])

  const create = () => {
    setErr(null)
    if (!typeId) { setErr(new Error('Pick an item first')); return }
    try {
      store.add({ type_id: typeId, type_name: names[typeId] ?? `#${typeId}`, location_id: form.location_id, metric: form.metric, op: form.op, threshold, note: form.note })
      setForm({ ...form, threshold: '', note: '' })
      toast('Alert saved in this browser')
      check(true)
    } catch (e) { setErr(e) }
  }
  const remove = (id) => {
    if (!window.confirm('Delete this alert?')) return
    store.remove(id)
    toast('Alert deleted')
  }

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Price alerts</h1>
          <p>Alerts are stored only in this browser. Only the alerted item type IDs are sent to the Eden Index server in public price requests; no account, name or note is uploaded. They are checked against the latest public order books while Eden Index is open in a tab (order books refresh hourly). One tab at a time checks and notifies. An alert fires when its condition becomes true and re-arms once it goes false again.</p>
        </div>
      </div>
      <Card title="New alert" actions={perm === 'default' && <button type="button" className="ghost small" onClick={() => Notification.requestPermission().then(setPerm)}>Enable desktop notifications</button>}>
        <div className="controls">
          <div style={{ minWidth: 280, flex: 1 }}>
            {typeId ? (
              <div className="row">
                <TypeIcon id={typeId} size={24} />
                <b style={{ color: 'var(--text-primary)' }}>{names[typeId] ?? `#${typeId}`}</b>
                <button type="button" className="ghost small" onClick={() => setTypeId(null)}>change</button>
              </div>
            ) : <TypeSearch placeholder="Item…" onSelect={(t) => setTypeId(t.type_id)} />}
          </div>
          <RegionSelect label="Where" regions={regions} hubs={hubs} value={form.location_id} onChange={(v) => v && setForm({ ...form, location_id: v })} />
            <div className="field"><span>Price</span><Seg value={form.metric} onChange={(v) => setForm({ ...form, metric: v })} options={ALERT_METRICS} /></div>
            <div className="field"><span>When</span><Seg value={form.op} onChange={(v) => setForm({ ...form, op: v })} options={[['below', 'drops to/below'], ['above', 'rises to/above']]} /></div>
          <label className="field" title="Accepts 1.5b, 700m, 25k or plain numbers">Threshold (ISK)<input inputMode="decimal" value={form.threshold} placeholder="e.g. 700m" onChange={(e) => setForm({ ...form, threshold: e.target.value })} style={{ width: 140 }} aria-invalid={form.threshold !== '' && !validThreshold} /><span className="small" style={{ color: form.threshold && !validThreshold ? 'var(--bad)' : undefined }}>{form.threshold ? (validThreshold ? iskFull(threshold) : 'not a number') : ' '}</span></label>
          <label className="field">Note<input value={form.note} maxLength={200} onChange={(e) => setForm({ ...form, note: e.target.value })} placeholder="optional" /></label>
          <button type="button" className="primary" style={{ alignSelf: 'flex-end' }} disabled={!validThreshold} onClick={create}>Create alert</button>
        </div>
      </Card>
      <ErrorBox error={err} />
      <Card title={`${list.length} alerts`} actions={<button type="button" className="ghost small" disabled={checking || !list.length} onClick={() => check(false)}>{checking ? 'Checking…' : 'Check now'}</button>}>
        <SortTable
          rows={list}
          rowKey={(a) => a.id}
          initialSort="triggered"
          empty="No alerts yet."
          columns={[
            { key: 'type_name', label: 'Item', className: 'name', render: (a) => <TypeLink id={a.type_id} name={a.type_name} size={20} /> },
            { key: 'location_id', label: 'Where', value: (a) => String(locName(a.location_id)), render: (a) => locName(a.location_id) },
            { key: 'cond', label: 'Condition', sortable: false, render: (a) => `${ALERT_METRICS.find((m) => m[0] === a.metric)?.[1]} ${a.op === 'below' ? '≤' : '≥'} ${isk(a.threshold)}` },
            { key: 'last_value', label: 'Current', num: true, render: (a) => isk(a.last_value) },
            { key: 'triggered', label: 'Status', value: (a) => (a.triggered ? 1 : 0), render: (a) => a.triggered ? <span className="pill ok">🔔 triggered {ago(a.triggered_at)}</span> : <span className="pill">watching</span> },
            { key: 'note', label: 'Note', render: (a) => <span className="muted small">{a.note}</span> },
            { key: 'checked_at', label: 'Checked', render: (a) => <span className="muted">{ago(a.checked_at)}</span> },
            { key: 'x', label: '', sortable: false, render: (a) => <button type="button" className="ghost small" onClick={() => remove(a.id)}>Delete</button> },
          ]}
        />
      </Card>
    </>
  )
}
