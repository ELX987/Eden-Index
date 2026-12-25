import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../../api.js'
import { useApi } from '../../hooks.js'
import { Card, ErrorBox, SortTable } from '../../components/ui.jsx'
import {
  IMPORT_SOURCES,
  analyzeImportText,
  buildImportPayload,
  hasImportInputs,
  validateImportFileSize,
} from './combatLogic.js'
import {
  CombatSubNav,
  JobStatusPill,
  Warnings,
  fmtCount,
  fmtTime,
  jobIsTerminal,
  sourceLabel,
} from './shared.jsx'

const SOURCE_LABELS = {
  auto: 'Auto-detect',
  esi: 'ESI',
  zkill: 'zKillboard',
  manual: 'Manual',
  related: 'Related battles',
  'zkill-related': 'Related (zKillboard)',
  'zkill-archive': 'zKillboard archive',
}

const SCOPE_OPTIONS = [
  ['system', 'System'],
  ['constellation', 'Constellation'],
  ['region', 'Region'],
]

const EXAMPLES = [
  {
    label: 'zKillboard related battle URL',
    value: 'https://zkillboard.com/related/30000142/202605011200/',
    hint: 'Related report URL (system id + YYYYMMDDHHMM timestamp); the backend resolves its killmails.',
  },
  {
    label: 'ESI killmail URL',
    value: 'https://esi.evetech.net/latest/killmails/123456789/abcdef0123456789abcdef0123456789/',
    hint: 'Extracts the killmail id and hash directly.',
  },
  {
    label: 'Killmail IDs',
    value: '123456789\n987654321',
    hint: 'One killmail id per line or comma separated.',
  },
  {
    label: 'Killmail CSV',
    value: 'killmail_id,hash\n123456789,abcdef0123456789abcdef0123456789',
    hint: 'Paste here or upload a .csv file up to 512 KiB.',
  },
]

function progressPct(progress) {
  const p = Number(progress)
  if (!Number.isFinite(p)) return null
  const pct = p <= 1 ? p * 100 : p
  return Math.max(0, Math.min(100, Math.round(pct)))
}

function makeIdempotencyKey() {
  try {
    if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  } catch { /* fallback below */ }
  return `combat-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`
}

function ImportProgress({ job }) {
  const pct = progressPct(job?.progress)
  return (
    <div className="combat-job-panel">
      <div className="row spread">
        <div className="row">
          <JobStatusPill status={job?.status} />
          <span className="small muted">Job {job?.job_id ?? '—'}</span>
        </div>
        <span className="small muted">{pct != null ? `${pct}%` : job?.status || 'queued'}</span>
      </div>
      <div className="combat-progress" role="progressbar" aria-label="Import progress" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct ?? 0}>
        <i style={{ width: `${pct ?? 0}%` }} />
      </div>
      <dl className="kv combat-job-kv">
        <dt>Source</dt><dd>{sourceLabel(job?.source)}</dd>
        <dt>Reference</dt><dd>{job?.reference || '—'}</dd>
        <dt>Requested</dt><dd>{fmtTime(job?.requested_at)}</dd>
        {job?.started_at && <><dt>Started</dt><dd>{fmtTime(job.started_at)}</dd></>}
        {job?.finished_at && <><dt>Finished</dt><dd>{fmtTime(job.finished_at)}</dd></>}
        {job?.killmail_count != null && <><dt>Killmails</dt><dd>{fmtCount(job.killmail_count)}</dd></>}
      </dl>
      {job?.error && <div className="notice error" role="alert">Import failed: {job.error}</div>}
      <Warnings warnings={job?.warnings} />
      {job?.result_battle_id && (
        <div className="row">
          <Link className="btn-link primary" to={`/combat/battles/${job.result_battle_id}`}>Open battle #{job.result_battle_id} →</Link>
        </div>
      )}
    </div>
  )
}

export default function CombatImport() {
  const [source, setSource] = useState('auto')
  const [text, setText] = useState('')
  const [title, setTitle] = useState('')
  const [sourceUrl, setSourceUrl] = useState('')
  const [group, setGroup] = useState(true)
  const [scope, setScope] = useState('system')
  const [fileText, setFileText] = useState('')
  const [fileInfo, setFileInfo] = useState(null)
  const [fileError, setFileError] = useState('')
  const [formError, setFormError] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [job, setJob] = useState(null)
  const [jobError, setJobError] = useState(null)
  const [refreshKey, setRefreshKey] = useState(0)
  const fileInputRef = useRef(null)
  const recent = useApi((signal) => api.combat.overview({ window: 30 }, signal), [refreshKey], { pollMs: 30000 })

  useEffect(() => {
    const jobId = job?.job_id
    if (!jobId || jobIsTerminal(job?.status)) return
    let alive = true
    const ctrl = new AbortController()
    const timer = setInterval(() => {
      api.combat.importStatus(jobId, ctrl.signal)
        .then((next) => {
          if (!alive) return
          setJob(next)
          if (jobIsTerminal(next?.status)) {
            clearInterval(timer)
            setRefreshKey((k) => k + 1)
          }
        })
        .catch((err) => {
          if (!alive || err?.name === 'AbortError') return
          setJobError(err)
          clearInterval(timer)
        })
    }, 1000)
    return () => {
      alive = false
      clearInterval(timer)
      ctrl.abort()
    }
  }, [job?.job_id, job?.status])

  async function onFileChange(e) {
    setFileError('')
    const file = e.target.files?.[0]
    if (!file) {
      setFileText('')
      setFileInfo(null)
      return
    }
    const sizeError = validateImportFileSize(file.size)
    if (sizeError) {
      setFileError(sizeError)
      setFileText('')
      setFileInfo(null)
      e.target.value = ''
      return
    }
    try {
      const content = await file.text()
      setFileText(content)
      setFileInfo({ name: file.name, size: file.size })
    } catch {
      setFileError('Could not read that file.')
      setFileText('')
      setFileInfo(null)
      e.target.value = ''
    }
  }

  function clearFile() {
    setFileText('')
    setFileInfo(null)
    setFileError('')
    if (fileInputRef.current) fileInputRef.current.value = ''
  }

  async function onSubmit(e) {
    e.preventDefault()
    setFormError('')
    setJobError(null)
    const analyses = []
    if (fileText) analyses.push(analyzeImportText(fileText, fileInfo?.name ?? ''))
    if (text) analyses.push(analyzeImportText(text, ''))
    const invalid = analyses.find((a) => a.error)
    if (invalid) {
      setFormError(invalid.error)
      return
    }
    const payload = buildImportPayload({
      source,
      text,
      fileText,
      fileName: fileInfo?.name ?? '',
      title,
      sourceUrl,
      group,
      scope,
      idempotencyKey: makeIdempotencyKey(),
    })
    if (!hasImportInputs(payload)) {
      setFormError('Add at least one battle URL, reference, killmail ID, JSON payload or CSV file before submitting.')
      return
    }
    setSubmitting(true)
    try {
      const created = await api.combat.importBattle(payload)
      setJob(created)
      setRefreshKey((k) => k + 1)
    } catch (err) {
      setFormError(err?.message || 'Could not start the import.')
    } finally {
      setSubmitting(false)
    }
  }

  const recentImports = recent.data?.recent_imports ?? []
  const combinedImports = job
    ? [job, ...recentImports.filter((j) => j?.job_id !== job.job_id)]
    : recentImports

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Import battle</h1>
          <p>
            Submit a zKillboard related report URL, ESI killmail links, killmail IDs, killmail JSON payloads or a killmail CSV.
            Imports are deduplicated, valued and grouped into battle clusters by the backend.
          </p>
        </div>
        <div className="controls">
          <Link className="btn-link" to="/combat">Combat overview</Link>
          <Link className="btn-link" to="/combat/battles">Browse battles</Link>
        </div>
      </div>
      <CombatSubNav />

      <div className="notice">
        <b>How imports work:</b> choose a source (or leave auto-detect on), paste one reference per line in the text area or upload a
        JSON/CSV file up to 512 KiB, then submit. The job is queued and polled every second until it completes or fails. Grouping can
        be disabled for single killmails; scope controls how the backend groups related killmails into a battle.
      </div>

      <div className="grid grid-2 combat-import-grid">
        <Card title="New import" subtitle="All fields are optional except at least one reference, killmail id, payload or CSV row.">
          <form className="combat-import-form" onSubmit={onSubmit}>
            <div className="grid grid-2">
              <label className="field">Source
                <select value={source} onChange={(e) => setSource(e.target.value)}>
                  {IMPORT_SOURCES.map((s) => <option key={s} value={s}>{SOURCE_LABELS[s] ?? s}</option>)}
                </select>
              </label>
              <label className="field">Scope
                <select value={scope} onChange={(e) => setScope(e.target.value)}>
                  {SCOPE_OPTIONS.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
                </select>
              </label>
              <label className="field">Title (optional)
                <input type="text" value={title} onChange={(e) => setTitle(e.target.value)} placeholder="Fight at the gate" />
              </label>
              <label className="field">Source URL (optional)
                <input type="url" value={sourceUrl} onChange={(e) => setSourceUrl(e.target.value)} placeholder="https://zkillboard.com/related/30000142/202605011200/" />
              </label>
              <label className="field">JSON or CSV file (max 512 KiB)
                <input ref={fileInputRef} type="file" accept=".json,.csv,application/json,text/csv,text/plain" onChange={onFileChange} />
              </label>
              <div className="combat-file-status">
                {fileInfo && (
                  <span className="row small">
                    <span className="pill ok">{fileInfo.name}</span>
                    <span className="muted">{(fileInfo.size / 1024).toFixed(1)} KiB</span>
                    <button type="button" className="ghost" onClick={clearFile}>Remove</button>
                  </span>
                )}
                {!fileInfo && <span className="small muted">File content is read in this browser; nothing is uploaded except through the import request.</span>}
              </div>
            </div>
            {fileError && <div className="notice error" role="alert">{fileError}</div>}

            <label className="field">Battle URLs, references or killmail IDs
              <textarea
                rows={8}
                value={text}
                onChange={(e) => setText(e.target.value)}
                placeholder={'https://zkillboard.com/related/30000142/202605011200/\n123456789, 987654321\nkillmail_id,hash\n123456789,abcdef0123456789abcdef0123456789'}
              />
            </label>

            <label className="row small combat-check-row">
              <input type="checkbox" checked={group} onChange={(e) => setGroup(e.target.checked)} />
              Group related killmails into a battle cluster
            </label>

            {formError && <div className="notice error" role="alert">{formError}</div>}

            <div className="row">
              <button type="submit" className="primary" disabled={submitting}>{submitting ? 'Starting import…' : 'Start import'}</button>
              <button type="button" className="ghost" onClick={() => { setText(''); setTitle(''); setSourceUrl(''); clearFile(); setFormError('') }} disabled={submitting}>
                Clear form
              </button>
            </div>
          </form>
        </Card>

        <Card title="Current import" subtitle={job ? `Job ${job.job_id ?? ''} · polls every second until terminal.` : 'Submit an import to track its progress here.'}>
          <ErrorBox error={jobError} />
          {job ? <ImportProgress job={job} /> : (
            <div className="combat-soft-empty">
              <span className="muted">No import running. Submit the form to create a job.</span>
            </div>
          )}
        </Card>
      </div>

      <Card title="Example inputs" subtitle="Click Use to load an example into the text area.">
        <div className="grid grid-2 combat-examples">
          {EXAMPLES.map((ex) => (
            <div className="combat-example" key={ex.label}>
              <div className="row spread">
                <b>{ex.label}</b>
                <button type="button" className="ghost" onClick={() => { setText(ex.value); setFormError('') }}>Use</button>
              </div>
              <p className="small muted">{ex.hint}</p>
              <pre>{ex.value}</pre>
            </div>
          ))}
        </div>
      </Card>

      <Card
        title="Recent imports"
        subtitle="Latest import jobs and their outcomes."
        actions={<button type="button" className="ghost" onClick={() => setRefreshKey((k) => k + 1)} disabled={recent.loading}>{recent.loading ? 'Refreshing…' : 'Refresh'}</button>}
      >
        <ErrorBox error={recent.error} />
        <SortTable
          rows={combinedImports}
          rowKey={(j) => j.job_id ?? `${j.requested_at}-${j.reference}`}
          initialSort="requested_at"
          initialDir="desc"
          pageSize={20}
          empty="No import jobs recorded yet."
          columns={[
            {
              key: 'reference',
              label: 'Import',
              className: 'name',
              value: (j) => j.title || j.reference || j.job_id || '',
              render: (j) => (
                <span className="combat-import-cell">
                  <span>{j.title || j.reference || j.job_id || 'Import job'}</span>
                  <span className="small muted">
                    {sourceLabel(j.source)}{j.killmail_count != null ? ` · ${fmtCount(j.killmail_count)} killmails` : ''}
                    {progressPct(j.progress) != null ? ` · ${progressPct(j.progress)}%` : ''}
                  </span>
                </span>
              ),
            },
            {
              key: 'status',
              label: 'Status',
              render: (j) => (
                <span title={j.error || (Array.isArray(j.warnings) && j.warnings.length ? j.warnings.join(' · ') : undefined)}>
                  <JobStatusPill status={j.status} />
                </span>
              ),
            },
            { key: 'requested_at', label: 'Requested', render: (j) => fmtTime(j.requested_at) },
            {
              key: 'result',
              label: 'Result',
              sortable: false,
              render: (j) => (j.result_battle_id ? <Link to={`/combat/battles/${j.result_battle_id}`}>Battle #{j.result_battle_id} →</Link> : <span className="muted">{j.error ? 'failed' : '—'}</span>),
            },
          ]}
        />
      </Card>
    </>
  )
}
