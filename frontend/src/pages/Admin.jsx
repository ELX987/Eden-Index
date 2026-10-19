import { useEffect, useRef, useState } from 'react'
import { api } from '../api.js'
import { useAdmin, useApi } from '../hooks.js'
import { ago, isk, num } from '../format.js'
import { Card, ErrorBox, Loading, SortTable, Stat, StatusPill, TypeLink } from '../components/ui.jsx'
import { JOB_HELP } from '../jobs.js'
import { toast } from '../toast.js'
import TypeSearch from '../components/TypeSearch.jsx'
import CsvImport from '../components/CsvImport.jsx'
import { downloadText } from '../download.js'

const bytes = (n) => {
  if (n == null) return '—'
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++ }
  return `${n.toFixed(i ? 1 : 0)} ${u[i]}`
}

export default function Admin() {
  const auth = useAdmin()
  if (!auth.checked) return <Loading />
  return auth.admin ? <Panel auth={auth} /> : <Login auth={auth} />
}

function Login({ auth }) {
  const [user, setUser] = useState('admin')
  const [pw, setPw] = useState('')
  const [err, setErr] = useState(null)
  const [busy, setBusy] = useState(false)
  const submit = async (e) => {
    e.preventDefault()
    setBusy(true); setErr(null)
    try {
      auth.set(await api.admin.login(user, pw))
      setPw('')
      toast('Signed in')
    } catch (e2) { setErr(e2) } finally { setBusy(false) }
  }
  return (
    <>
      <div className="page-head"><div><h1>Admin sign-in</h1><p>Operators only. The admin panel controls ingestion jobs, the site-wide basket and shows server logs and resource usage.</p></div></div>
      <Card style={{ maxWidth: 420 }}>
        <form className="grid" style={{ gap: 12 }} onSubmit={submit}>
          <label className="field">Username<input autoComplete="username" value={user} onChange={(e) => setUser(e.target.value)} maxLength={100} /></label>
          <label className="field">Password<input type="password" autoComplete="current-password" value={pw} onChange={(e) => setPw(e.target.value)} maxLength={200} autoFocus /></label>
          <button className="primary" disabled={busy || !pw}>{busy ? 'Signing in…' : 'Sign in'}</button>
          <ErrorBox error={err} />
          <p className="small muted" style={{ margin: 0 }}>Set <code>EDEN_ADMIN_USER</code> / <code>EDEN_ADMIN_PASSWORD</code> on the server. If no password is set, a random one is generated at startup and printed to the server log.</p>
        </form>
      </Card>
    </>
  )
}

function Panel({ auth }) {
  const st = useApi(() => api.admin.status(), [], { pollMs: 5000 })
  const [msg, setMsg] = useState(null)
  const d = st.data
  const logout = async () => {
    try { await api.admin.logout() } finally { auth.set({ admin: false }) }
  }
  const run = async (name) => {
    setMsg(null)
    try { await api.runJob(name); toast(`Triggered ${name}`); st.reload() } catch (e) { setMsg(e.message) }
  }
  if (st.error?.status === 401) { auth.refresh(); return <Loading /> }
  if (st.loading && !d) return <Loading />
  const res = d?.resources ?? {}

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Admin panel</h1>
          <p>Signed in as <b>{auth.user}</b>. Ingestion control, site basket, server alerts, resource usage and logs.</p>
        </div>
        <button className="ghost" onClick={logout}>Sign out</button>
      </div>
      <ErrorBox error={st.error} />
      {d && (
        <>
          <div className="grid grid-4">
            <Stat label="Uptime" value={d.uptime} sub={`since ${new Date(d.started_at).toLocaleString()}`} />
            <Stat label="Memory (heap)" value={bytes(res.heap_alloc)} sub={`${bytes(res.sys)} from OS · ${res.gc_cycles} GCs`} />
            <Stat label="Goroutines / CPUs" value={`${num(res.goroutines)} / ${res.cpus}`} sub={`${res.go_version} · ${res.cache_entries} cache entries`} />
            <Stat label="Database" value={bytes(res.db_bytes)} sub={`${d.database} · static data ${ago(d.static_loaded_at)}`} />
            <Stat label="ESI requests (this process)" value={num(d.esi.requests)} sub={`${d.esi.errors} errors · ${d.esi.retries} retries`} />
            <Stat label="ESI error budget" value={`${d.esi.error_limit_remain}/100`} sub={d.esi.paused_until ? `paused until ${new Date(d.esi.paused_until).toLocaleTimeString()}` : d.esi.rate_limit_group ? `${d.esi.rate_limit_group}: ${d.esi.rate_limit_remaining} left` : 'healthy'} />
            <Stat label="On-demand history queue" value={d.history_queue ? d.history_queue.pending : '—'} sub={d.history_queue ? `${d.history_queue.done} fetched · ${d.history_queue.failed} failed` : 'ingestion disabled'} />
            <Stat label="Rate-limited clients" value={num(res.rate_limited_clients ?? 0)} sub={`${d.config.rate_limit}/s, burst ${d.config.rate_burst} per IP${d.config.trust_proxy ? ' · behind proxy' : ''}`} />
          </div>

          <Card title="Jobs" subtitle={msg ?? 'Run a job now to refresh its data immediately.'}>
            <div className="table-wrap">
              <table>
                <thead>
                  <tr><th>Job</th><th>State</th><th>Last success</th><th>Last run</th><th className="num">Items</th><th className="num">Errors</th><th>Next run</th><th>Every</th><th /></tr>
                </thead>
                <tbody>
                  {(d.jobs ?? []).map((j) => {
                    const last = d.last_runs?.[j.name]
                    const ok = d.last_success?.[j.name]
                    return (
                      <tr key={j.name}>
                        <td className="name"><b>{j.name}</b><div className="small muted" style={{ whiteSpace: 'normal', maxWidth: 320 }}>{JOB_HELP[j.name]}</div></td>
                        <td>{j.running ? <><span className="spinner" /> <span className="small">{j.progress}</span></> : last ? <StatusPill status={last.status} /> : <span className="muted">never run</span>}</td>
                        <td>{ago(ok?.finished_at)}</td>
                        <td className="small" style={{ whiteSpace: 'normal', maxWidth: 260 }}>{last ? <>{ago(last.started_at)} · {last.message}</> : '—'}</td>
                        <td className="num">{num(j.running ? j.items : last?.items)}</td>
                        <td className="num">{j.running ? j.errors : last?.errors ?? '—'}</td>
                        <td>{j.next_run && !j.running ? ago(j.next_run) : '—'}</td>
                        <td className="muted">{j.interval}</td>
                        <td><button className="ghost" disabled={j.running} onClick={() => run(j.name)}>Run now</button></td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
            {!d.ingestion && <div className="notice" style={{ marginTop: 12 }}>Background ingestion is disabled (EDEN_NO_INGEST), so jobs cannot be run.</div>}
          </Card>

          <Basket />
          <ServerAlerts webhook={d.config.webhook_set} />

          <div className="grid grid-2">
            <Card title="Database rows">
              <table>
                <tbody>
                  {Object.entries(d.counts ?? {}).map(([k, v]) => (
                    <tr key={k}><td>{k.replaceAll('_', ' ')}</td><td className="num">{v.toLocaleString()}</td></tr>
                  ))}
                </tbody>
              </table>
            </Card>
            <Card title="Configuration" subtitle="Effective server settings (secrets are never shown).">
              <table>
                <tbody>
                  {Object.entries(d.config ?? {}).map(([k, v]) => (
                    <tr key={k}><td>{k.replaceAll('_', ' ')}</td><td className="num">{typeof v === 'boolean' ? (v ? 'yes' : 'no') : String(v || '—')}</td></tr>
                  ))}
                </tbody>
              </table>
            </Card>
          </div>

          <Card title="Recent runs">
            <SortTable rows={d.recent_runs ?? []} rowKey={(r) => r.id} initialSort="id" pageSize={10} columns={[
              { key: 'id', label: '#', num: true },
              { key: 'job', label: 'Job' },
              { key: 'status', label: 'Status', render: (r) => <StatusPill status={r.status} /> },
              { key: 'started_at', label: 'Started', render: (r) => ago(r.started_at) },
              { key: 'items', label: 'Items', num: true, render: (r) => num(r.items) },
              { key: 'errors', label: 'Errors', num: true },
              { key: 'message', label: 'Message', render: (r) => <span className="small muted" style={{ whiteSpace: 'normal' }}>{r.message}</span> },
            ]} />
          </Card>

          <Card title="Recent ingestion errors & warnings" subtitle="Latest 100 (capped at 50 stored per run).">
            <SortTable rows={d.recent_errors ?? []} rowKey={(e) => e.id} initialSort="id" pageSize={15} empty="No ingestion errors recorded. 🎉" columns={[
              { key: 'id', label: '#', num: true },
              { key: 'at', label: 'When', render: (e) => ago(e.at) },
              { key: 'job', label: 'Job' },
              { key: 'context', label: 'Context' },
              { key: 'message', label: 'Message', render: (e) => <span className="small" style={{ whiteSpace: 'normal' }}>{e.message}</span> },
            ]} />
          </Card>

          <Logs />
        </>
      )}
    </>
  )
}

function Basket() {
  const list = useApi(() => api.tracked(), [])
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState(null)
  const [warn, setWarn] = useState(null)
  const act = async (fn, okMsg) => {
    setErr(null)
    try { await fn(); list.reload(); if (okMsg) toast(okMsg) } catch (e) { setErr(e) }
  }
  const importCSV = async (text, replace) => {
    if (replace && !window.confirm('Replace the whole site basket with this list?')) return
    setBusy(true)
    try {
      const r = await api.admin.importBasket(text, replace)
      toast(`Basket: ${r.added} items imported${r.unknown.length ? `, ${r.unknown.length} not recognised` : ''}`)
      setWarn(r.unknown.length ? `Not recognised: ${r.unknown.slice(0, 15).join(', ')}` : null)
      list.reload()
    } finally { setBusy(false) }
  }
  const csv = () => 'type_id,name\n' + (list.data ?? []).map((t) => `${t.type_id},"${String(t.name).replaceAll('"', '""')}"`).join('\n') + '\n'
  return (
    <Card title={`Site basket · ${list.data?.length ?? 0} items`} subtitle="Items behind the public Eden Index and Jita basket. They get full history refreshed in every region every history cycle (more items = more ESI calls).">
      <div className="grid" style={{ gap: 10 }}>
        <TypeSearch placeholder="Add an item to the site basket…" onSelect={(t) => act(() => api.track(t.type_id), `Added ${t.name}`)} />
        <div className="row" style={{ justifyContent: 'space-between', alignItems: 'flex-start' }}>
          <div className="row" style={{ alignItems: 'flex-start' }}>
            <CsvImport label="Import CSV (append)" busy={busy} onImport={(t) => importCSV(t, false)} />
            <CsvImport label="Import CSV (replace)" busy={busy} onImport={(t) => importCSV(t, true)} />
          </div>
          <button className="ghost" disabled={!list.data?.length} onClick={() => downloadText('eden-site-basket.csv', csv())}>Export CSV</button>
        </div>
        <ErrorBox error={err} />
        {warn && <div className="notice">{warn}</div>}
        <SortTable rows={list.data ?? []} rowKey={(r) => r.type_id} initialSort="name" initialDir="asc" filterKey="name" pageSize={15} columns={[
          { key: 'name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.name || `#${r.type_id}`} size={20} /> },
          { key: 'source', label: 'Added by', render: (r) => <span className="pill">{r.source}</span> },
          { key: 'regions_with_history', label: 'Regions with history', num: true },
          { key: 'last_pull', label: 'Last history pull', render: (r) => <span className="muted">{ago(r.last_pull)}</span> },
          { key: 'x', label: '', sortable: false, render: (r) => <button className="ghost small" onClick={() => act(() => api.untrack(r.type_id), `Removed ${r.name}`)}>Remove</button> },
        ]} />
      </div>
    </Card>
  )
}

function ServerAlerts({ webhook }) {
  const list = useApi(() => api.alerts(), [])
  const [err, setErr] = useState(null)
  const remove = async (id) => {
    if (!window.confirm('Delete this server alert?')) return
    try { await api.deleteAlert(id); list.reload() } catch (e) { setErr(e) }
  }
  if (!list.data?.length) return null
  return (
    <Card title={`Server webhook alerts · ${list.data.length}`} subtitle={`Legacy alerts stored on the server and posted to ${webhook ? 'the configured webhook' : 'EDEN_ALERT_WEBHOOK (not set)'}. Visitors' alerts now live in their own browsers.`}>
      <ErrorBox error={err} />
      <SortTable rows={list.data} rowKey={(a) => a.id} initialSort="id" columns={[
        { key: 'type_name', label: 'Item', className: 'name', render: (a) => <TypeLink id={a.type_id} name={a.type_name} size={20} /> },
        { key: 'cond', label: 'Condition', sortable: false, render: (a) => `${a.metric} ${a.op} ${isk(a.threshold)} @ ${a.location_id}` },
        { key: 'last_value', label: 'Current', num: true, render: (a) => isk(a.last_value) },
        { key: 'triggered', label: 'Triggered', render: (a) => (a.triggered ? 'yes' : 'no') },
        { key: 'x', label: '', sortable: false, render: (a) => <button className="ghost small" onClick={() => remove(a.id)}>Delete</button> },
      ]} />
    </Card>
  )
}

function Logs() {
  const [q, setQ] = useState('')
  const [live, setLive] = useState(true)
  const logs = useApi(() => api.admin.logs({ limit: 800, q }), [q], { pollMs: live ? 5000 : 0 })
  const ref = useRef(null)
  const lines = logs.data?.lines ?? []
  useEffect(() => { if (live && ref.current) ref.current.scrollTop = ref.current.scrollHeight }, [lines.length, live])
  return (
    <Card title="Server log" subtitle="Last 2,000 lines kept in memory (cleared on restart)."
      actions={<div className="row">
        <input placeholder="Filter…" value={q} onChange={(e) => setQ(e.target.value)} style={{ width: 180 }} aria-label="Filter log lines" />
        <label className="row small"><input type="checkbox" checked={live} onChange={(e) => setLive(e.target.checked)} /> Live</label>
        <button className="ghost small" onClick={() => downloadText('eden-server.log', lines.join('\n') + '\n', 'text/plain')}>Download</button>
      </div>}>
      <pre ref={ref} className="log-view">{lines.length ? lines.join('\n') : 'No log lines.'}</pre>
    </Card>
  )
}
