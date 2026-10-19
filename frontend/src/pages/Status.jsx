import { Link } from 'react-router-dom'
import { api } from '../api.js'
import { useAdmin, useApi } from '../hooks.js'
import { ago, num } from '../format.js'
import { Card, ErrorBox, Loading, Stat, StatusPill } from '../components/ui.jsx'
import { JOB_HELP } from '../jobs.js'


export default function Status() {
  const st = useApi(() => api.status(), [], { pollMs: 15000 })
  const { admin } = useAdmin()
  const d = st.data

  if (st.loading && !d) return <Loading />
  return (
    <>
      <div className="page-head">
        <div>
          <h1>Data sources</h1>
          <p>Where Eden Index gets its data and how fresh it is. Everything comes from the public EVE Swagger Interface (ESI) and Monthly Economic Report of Fenris Creations (FC, formerly CCP). No login or character data is used.</p>
        </div>
        {admin && <Link className="ghost" to="/admin">Admin panel →</Link>}
      </div>
      <ErrorBox error={st.error} />
      {d && (
        <>
          <div className="grid grid-4">
            <Stat label="Tranquility" value={d.tranquility ? `${num(d.tranquility.players)} online` : 'unreachable'} sub={d.tranquility ? `server ${d.tranquility.server_version}${d.tranquility.vip ? ' · VIP mode' : ''}` : 'ESI status unavailable'} />
            <Stat label="Order books" value={ago(d.last_success?.snapshots?.finished_at)} sub={`${num(d.counts?.market_snapshots)} order-book rows`} />
            <Stat label="Trade history" value={num(d.counts?.market_history)} sub={`daily rows · ${num(d.counts?.tracked_types)} basket items`} />
            <Stat label="Static data" value={ago(d.static_loaded_at)} sub={`${num(d.counts?.types)} items · ${num(d.counts?.regions)} regions`} />
          </div>

          {!d.ingestion && <div className="notice">Background ingestion is disabled on this server. Data shown is whatever is already in the database.</div>}

          <Card title="Jobs" subtitle="Scheduled ingestion jobs and when they last completed.">
            <div className="table-wrap">
              <table>
                <thead>
                  <tr><th>Job</th><th>State</th><th>Last success</th><th>Next run</th><th>Every</th></tr>
                </thead>
                <tbody>
                  {(d.jobs ?? Object.keys(JOB_HELP).map((name) => ({ name }))).map((j) => {
                    const last = d.last_runs?.[j.name]
                    const ok = d.last_success?.[j.name]
                    return (
                      <tr key={j.name}>
                        <td className="name"><b>{j.name}</b><div className="small muted" style={{ whiteSpace: 'normal', maxWidth: 420 }}>{JOB_HELP[j.name]}</div></td>
                        <td>{j.running ? <><span className="spinner" /> running</> : last ? <StatusPill status={last.status} /> : <span className="muted">never run</span>}</td>
                        <td>{ago(ok?.finished_at)}</td>
                        <td>{j.next_run && !j.running ? ago(j.next_run) : '—'}</td>
                        <td className="muted">{j.interval ?? ''}</td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          </Card>
        </>
      )}
    </>
  )
}
