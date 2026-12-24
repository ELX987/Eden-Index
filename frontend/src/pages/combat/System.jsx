import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { api } from '../../api.js'
import { useApi } from '../../hooks.js'
import { Card, ErrorBox, Loading, SortTable, Stat, TypeLink } from '../../components/ui.jsx'
import { shipClassLabel } from './combatLogic.js'
import {
  BattleTable,
  CombatSubNav,
  KillmailTable,
  Warnings,
  fmtCount,
  fmtIsk,
  fmtTime,
} from './shared.jsx'

const SYSTEM_WINDOWS = [[7, '7d'], [30, '30d'], [90, '90d'], [180, '180d']]

export default function CombatSystem() {
  const { id } = useParams()
  const [windowDays, setWindowDays] = useState(90)
  const res = useApi((signal) => api.combat.system(id, { window: windowDays }, signal), [id, windowDays])
  const d = res.data
  const s = d?.summary ?? {}
  const battles = Array.isArray(d?.battles) ? d.battles : []
  const killmails = Array.isArray(d?.recent_killmails) ? d.recent_killmails : []
  const hulls = Array.isArray(d?.top_hulls) ? d.top_hulls : []
  const warnings = Array.isArray(d?.warnings) ? d.warnings : []
  const regionId = d?.region_id
  const systemId = d?.system_id ?? id
  const hasData = Boolean(
    (s.battles ?? 0) > 0 || (s.kills ?? 0) > 0 || battles.length || killmails.length || hulls.length,
  )

  return (
    <>
      <div className="crumbs">
        <Link to="/combat">Combat</Link> / <Link to="/combat/battles">Battles</Link> / System {systemId}
      </div>
      <div className="page-head">
        <div>
          <h1>
            {d?.system_name || `System #${systemId}`}
            {d?.security_band && <> <span className="pill">{d.security_band}</span></>}
          </h1>
          <p>
            {d?.security != null ? `Security ${Number(d.security).toFixed(2)}` : 'Security unknown'}
            {d?.constellation ? ` · ${d.constellation}` : ''}
            {' · '}
            {regionId
              ? <Link to={`/regions/${regionId}`}>{d?.region_name || `Region #${regionId}`}</Link>
              : (d?.region_name || 'Region unknown')}
            {' · '}last {d?.window_days ?? windowDays} days
          </p>
        </div>
        <div className="controls">
          <label className="field combat-inline-field">Window
            <select value={windowDays} onChange={(e) => setWindowDays(Number(e.target.value))} aria-label="Combat window">
              {SYSTEM_WINDOWS.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
            </select>
          </label>
          <Link className="btn-link" to={`/vulnerability/${systemId}`}>Vulnerability →</Link>
          <Link className="btn-link" to={`/combat/battles?system=${systemId}`}>System battles →</Link>
        </div>
      </div>
      <CombatSubNav />

      <ErrorBox error={res.error} />

      {res.loading && !d ? <Loading label="Loading system combat…" /> : !d ? (
        <div className="empty">No combat data for system #{id}. <Link to="/combat/battles">All battles</Link></div>
      ) : (
        <>
          <div className="grid grid-4">
            <Stat label="Battles" value={fmtCount(s.battles)} sub={`last ${d.window_days ?? windowDays} days`} />
            <Stat label="Kills" value={fmtCount(s.kills)} sub="killmails in system" />
            <Stat label="Destroyed ISK" value={fmtIsk(s.destroyed_isk)} sub={`dropped ${fmtIsk(s.dropped_isk)}`} />
            <Stat label="Dropped ISK" value={fmtIsk(s.dropped_isk)} />
            <Stat label="Unique pilots" value={fmtCount(s.unique_pilots)} sub="victims and attackers" />
            <Stat label="Capital losses" value={fmtCount(s.capital_losses)} sub="capital hulls lost" />
            <Stat label="Structure losses" value={fmtCount(s.structure_losses)} sub="structures lost" />
            <Stat label="Security" value={d.security != null ? Number(d.security).toFixed(2) : '—'} sub={d.security_band || d.constellation || 'band'} />
          </div>

          <Warnings warnings={warnings} />

          {!hasData && (
            <div className="combat-soft-empty">
              <span className="muted">No imported battles or recent killmails for this system in the last {d.window_days ?? windowDays} days.</span>
              <Link className="btn-link" to="/combat/import">Import a battle</Link>
            </div>
          )}

          <Card
            title={`Battles (${battles.length})`}
            subtitle="Battle clusters that include this system."
            actions={<Link to={`/combat/battles?system=${systemId}`}>Search all battles →</Link>}
          >
            <BattleTable rows={battles} compact pageSize={15} empty="No imported battles include this system yet." />
          </Card>

          <div className="grid grid-2">
            <Card title={`Recent killmails (${killmails.length})`} subtitle="Latest killmails recorded in this system. Rows expand when details are available.">
              <KillmailTable rows={killmails} limit={10} offset={0} showPagination={false} empty="No recent killmails recorded for this system." />
            </Card>
            <Card title={`Top hulls lost (${hulls.length})`} subtitle="Victim hulls lost in this system, highest losses first.">
              <SortTable
                rows={hulls}
                rowKey={(r) => r.type_id}
                initialSort="losses"
                pageSize={15}
                empty="No hull losses recorded."
                columns={[
                  { key: 'name', label: 'Hull', className: 'name', render: (r) => r.type_id ? <TypeLink id={r.type_id} name={r.name || `Type #${r.type_id}`} size={20} /> : (r.name || '—') },
                  { key: 'ship_class', label: 'Class', render: (r) => shipClassLabel(r.ship_class) },
                  { key: 'losses', label: 'Losses', num: true, render: (r) => fmtCount(r.losses) },
                  { key: 'isk_destroyed', label: 'Destroyed', num: true, render: (r) => fmtIsk(r.isk_destroyed) },
                ]}
              />
            </Card>
          </div>
          {res.updatedAt ? <div className="small muted">System combat data refreshed {fmtTime(new Date(res.updatedAt).toISOString())}.</div> : null}
        </>
      )}
    </>
  )
}
