import { useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { api, FORGE } from '../../api.js'
import { useApi, useRegions } from '../../hooks.js'
import { isk, num, pct } from '../../format.js'
import { downloadText } from '../../download.js'
import { copyText } from '../../clipboard.js'
import { Card, ErrorBox, Loading, Price, RegionSelect, SortTable, TypeLink } from '../../components/ui.jsx'
import TypeSearch from '../../components/TypeSearch.jsx'
import { formatDuration, ModeSelect, ProfileSelect, WarningList } from './shared.jsx'
import {
  DEFAULT_CARGO_M3,
  DEFAULT_FREIGHT_ISK_PER_M3,
  buildPlanQuery,
  formatM3,
  parsePlanImport,
  parsePlanQuery,
  planShoppingCsv,
} from './industryLogic.js'

export default function IndustryPlans() {
  const regions = useRegions()
  const [search] = useSearchParams()
  const [initial] = useState(() => parsePlanQuery(search.toString()))
  const profiles = useApi(() => api.industry.profiles(), [])
  const [type, setType] = useState(null)
  const [quantity, setQuantity] = useState(initial.quantity ?? 100)
  const [profileId, setProfileId] = useState(initial.profileId ?? 'npc-max')
  const [mode, setMode] = useState(initial.mode ?? 'direct')
  const [regionId, setRegionId] = useState(initial.regionId ?? FORGE)
  const [deadlineDays, setDeadlineDays] = useState(initial.deadlineDays ?? 7)
  const [budget, setBudget] = useState(initial.budget ?? 0)
  const [meOverride, setMeOverride] = useState(initial.me != null ? String(initial.me) : '')
  const [teOverride, setTeOverride] = useState(initial.te != null ? String(initial.te) : '')
  const [runsOverride, setRunsOverride] = useState(initial.runs != null ? String(initial.runs) : '')
  const [cargoM3, setCargoM3] = useState(initial.cargo ?? DEFAULT_CARGO_M3)
  const [freightIskPerM3, setFreightIskPerM3] = useState(initial.freight ?? DEFAULT_FREIGHT_ISK_PER_M3)
  const [result, setResult] = useState(null)
  const [error, setError] = useState(null)
  const [loading, setLoading] = useState(false)
  const [savedPlans, setSavedPlans] = useState(() => {
    try { return JSON.parse(localStorage.getItem('eden.industry.plans.v1') || '[]') } catch { return [] }
  })
  const [planName, setPlanName] = useState('')
  const [importText, setImportText] = useState('')
  const [importMsg, setImportMsg] = useState('')
  const [importError, setImportError] = useState(false)

  const prefill = initial.typeId
  useEffect(() => {
    if (!prefill) return
    api.type(prefill).then((d) => setType({ type_id: prefill, name: d?.type?.name || `#${prefill}` })).catch(() => setType({ type_id: prefill, name: `#${prefill}` }))
  }, [prefill])

  const submit = async (e) => {
    e.preventDefault()
    if (!type) return
    setLoading(true); setError(null)
    try {
      const overrides = {}
      if (meOverride !== '') overrides.me = Math.max(0, Math.min(10, Number(meOverride) || 0))
      if (teOverride !== '') overrides.te = Math.max(0, Math.min(20, Number(teOverride) || 0))
      if (runsOverride !== '') overrides.runs = Math.max(1, Math.min(1000000, Math.floor(Number(runsOverride) || 1)))
      const body = {
        type_id: type.type_id, quantity: Math.max(1, Number(quantity) || 1), mode, profile: profileId,
        region_id: regionId, location_id: regionId,
        deadline_days: Math.max(0, Number(deadlineDays) || 0), budget_isk: Math.max(0, Number(budget) || 0),
        cargo_m3: Math.max(1, Number(cargoM3) || DEFAULT_CARGO_M3),
        freight_isk_per_m3: Math.max(0, Number(freightIskPerM3) || 0),
      }
      if (Object.keys(overrides).length) body.overrides = overrides
      const data = await api.industry.plan(body)
      setResult({ ...data, _request: body })
    } catch (err) { setError(err); setResult(null) } finally { setLoading(false) }
  }

  const exportJSON = () => {
    if (!result) return
    const clean = { ...result }
    delete clean._request
    delete clean.summary
    const payload = {
      version: 1,
      exported_at: new Date().toISOString(),
      request: result._request ?? null,
      result: clean,
    }
    downloadText(`industry-plan-${result.type_id}.json`, JSON.stringify(payload, null, 2), 'application/json')
  }
  const exportCSV = () => {
    if (!result) return
    downloadText(`industry-plan-${result.type_id}-shopping.csv`, planShoppingCsv(result.shopping_list ?? []), 'text/csv')
  }
  const copyShareLink = () => {
    const shareTypeId = result?.type_id ?? type?.type_id
    if (!shareTypeId) return
    const qs = buildPlanQuery({
      typeId: shareTypeId,
      quantity: Math.max(1, Number(quantity) || 1),
      profileId,
      mode,
      regionId,
      deadlineDays: Math.max(0, Number(deadlineDays) || 0),
      budget: Math.max(0, Number(budget) || 0),
      me: meOverride !== '' ? Number(meOverride) : null,
      te: teOverride !== '' ? Number(teOverride) : null,
      runs: runsOverride !== '' ? Number(runsOverride) : null,
      cargo: Math.max(1, Number(cargoM3) || DEFAULT_CARGO_M3),
      freight: Math.max(0, Number(freightIskPerM3) || 0),
    }).toString()
    const url = `${window.location.origin}/industry/plans${qs ? `?${qs}` : ''}`
    copyText(url, 'Copied plan share link')
  }
  const persistPlans = (list) => {
    setSavedPlans(list)
    try { localStorage.setItem('eden.industry.plans.v1', JSON.stringify(list)) } catch { /* ignore */ }
  }
  const savePlan = () => {
    if (!result) return
    const name = planName.trim() || `${result.type_name} × ${result._request?.quantity ?? result.output_quantity}`
    const item = { id: `plan-${Date.now()}`, name, createdAt: new Date().toISOString(), request: result._request, result: { ...result, _request: undefined, summary: undefined } }
    persistPlans([item, ...savedPlans.filter((p) => p.name !== name)].slice(0, 20))
    setPlanName('')
  }
  const loadPlan = (id) => {
    const found = savedPlans.find((p) => p.id === id)
    if (!found) return
    const req = found.request ?? {}
    setResult({ ...found.result, _request: found.request })
    setType({ type_id: found.result.type_id, name: found.result.type_name })
    setQuantity(req.quantity ?? found.result.output_quantity ?? 1)
    setProfileId(req.profile || 'npc-max')
    setMode(req.mode || 'direct')
    setRegionId(req.region_id || FORGE)
    setDeadlineDays(req.deadline_days ?? 0)
    setBudget(req.budget_isk ?? 0)
    setMeOverride(req.overrides?.me != null ? String(req.overrides.me) : '')
    setTeOverride(req.overrides?.te != null ? String(req.overrides.te) : '')
    setRunsOverride(req.overrides?.runs != null ? String(req.overrides.runs) : '')
    if (req.cargo_m3 != null) setCargoM3(Number(req.cargo_m3))
    if (req.freight_isk_per_m3 != null) setFreightIskPerM3(Number(req.freight_isk_per_m3))
    setError(null)
  }
  const importPlanText = (text) => {
    const parsed = parsePlanImport(text)
    if (!parsed) {
      setImportMsg('Could not parse that plan JSON. Expected a saved/exported plan or a plan request.')
      setImportError(true)
      return false
    }
    const req = parsed.request ?? {}
    if (parsed.result?.type_id ?? req.type_id) {
      const tid = parsed.result?.type_id ?? req.type_id
      setType({ type_id: tid, name: parsed.result?.type_name || `#${tid}` })
    }
    if (req.quantity != null) setQuantity(Math.max(1, Math.floor(Number(req.quantity) || 1)))
    if (req.profile) setProfileId(req.profile)
    if (req.mode) setMode(req.mode)
    if (req.region_id) setRegionId(req.region_id)
    if (req.deadline_days != null) setDeadlineDays(Math.max(0, Number(req.deadline_days) || 0))
    if (req.budget_isk != null) setBudget(Math.max(0, Number(req.budget_isk) || 0))
    setMeOverride(req.overrides?.me != null ? String(req.overrides.me) : '')
    setTeOverride(req.overrides?.te != null ? String(req.overrides.te) : '')
    setRunsOverride(req.overrides?.runs != null ? String(req.overrides.runs) : '')
    if (req.cargo_m3 != null) setCargoM3(Number(req.cargo_m3))
    if (req.freight_isk_per_m3 != null) setFreightIskPerM3(Number(req.freight_isk_per_m3))
    if (parsed.result) {
      setResult({ ...parsed.result, _request: parsed.request })
      setPlanName(parsed.name || '')
    } else {
      setResult(null)
      setPlanName(parsed.name || '')
    }
    setError(null)
    setImportMsg(parsed.result ? 'Plan imported into the calculator view.' : 'Plan request loaded into the form.')
    setImportError(false)
    return true
  }
  const onImportFile = (e) => {
    const file = e.target.files?.[0]
    if (!file) return
    file.text()
      .then((text) => { setImportText(text); importPlanText(text) })
      .catch(() => { setImportMsg('Could not read that file.'); setImportError(true) })
    e.target.value = ''
  }

  const shopping = result?.shopping_list ?? []
  const hasVolumes = shopping.some((r) => r.packaged_volume != null || r.volume_m3 != null)
  const hasLogistics = result && (
    result.total_volume_m3 != null || result.shopping_volume_m3 != null ||
    result.trips != null || result.estimated_freight_isk != null
  )

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Production plans</h1>
          <p>
            Turn a production target into a shopping list, job count, build time, budget check and expected margin. Plan responses are computed
            on demand and nothing is stored on the server; saved plans, inputs and exports stay in this browser (localStorage and local file downloads).
          </p>
        </div>
      </div>

      <Card>
        <form className="controls" onSubmit={submit}>
          <TypeSearch onSelect={setType} placeholder="Search item to produce…" />
          {type && <span className="small muted">Target: <TypeLink id={type.type_id} name={type.name} size={18} /></span>}
          <label className="field">Quantity<input type="number" min="1" step="1" value={quantity} onChange={(e) => setQuantity(Math.max(1, Math.floor(Number(e.target.value) || 1)))} /></label>
          <ProfileSelect profiles={profiles.data?.profiles} value={profileId} onChange={setProfileId} />
          <ModeSelect value={mode} onChange={setMode} />
          <RegionSelect label="Market region" regions={regions} value={regionId} onChange={(v) => setRegionId(v ?? FORGE)} onlyActive={false} />
          <label className="field">Deadline (days)<input type="number" min="0" step="1" value={deadlineDays} onChange={(e) => setDeadlineDays(Math.max(0, Number(e.target.value) || 0))} /></label>
          <label className="field">Budget (ISK, 0 = none)<input type="number" min="0" step="1000000" value={budget} onChange={(e) => setBudget(Math.max(0, Number(e.target.value) || 0))} /></label>
          <label className="field">ME % override<input type="number" min="0" max="10" value={meOverride} onChange={(e) => setMeOverride(e.target.value)} placeholder="profile" /></label>
          <label className="field">TE % override<input type="number" min="0" max="20" value={teOverride} onChange={(e) => setTeOverride(e.target.value)} placeholder="profile" /></label>
          <label className="field">Runs override<input type="number" min="1" step="1" value={runsOverride} onChange={(e) => setRunsOverride(e.target.value)} placeholder="auto" /></label>
          <label className="field" title="Cargo capacity per trip in m³">Cargo per trip (m³)<input type="number" min="1" step="1000" value={cargoM3} onChange={(e) => setCargoM3(Math.max(1, Number(e.target.value) || DEFAULT_CARGO_M3))} /></label>
          <label className="field" title="Editable freight estimate per m³; not a live courier quote">Freight estimate (ISK/m³)<input type="number" min="0" step="100" value={freightIskPerM3} onChange={(e) => setFreightIskPerM3(Math.max(0, Number(e.target.value) || 0))} /></label>
          <button className="primary" type="submit" disabled={!type || loading}>{loading ? 'Planning…' : 'Build plan'}</button>
          <button type="button" className="ghost" disabled={!type} onClick={copyShareLink}>Copy plan link</button>
        </form>
        <p className="small muted" style={{ margin: '10px 0 0' }}>
          Job count uses the blueprint&apos;s max production limit. Cost and margin use the selected profile and optional ME/TE/runs overrides.
          Volumes, trips and freight are editable estimates; the plan API is stateless and saved plans remain browser-side only.
        </p>
      </Card>

      <ErrorBox error={error} />
      {loading && !result && <Loading label="Building plan…" />}
      {result && (
        <>
          <div className="grid grid-4">
            <div className="stat"><div className="stat-label">Target</div><div className="stat-value" style={{ fontSize: 18 }}><TypeLink id={result.type_id} name={result.type_name} size={20} /></div><div className="stat-sub">{result._request?.quantity != null && result._request.quantity !== result.output_quantity ? `${result._request.quantity.toLocaleString()} requested · ` : ''}{result.output_quantity.toLocaleString()} produced · {result.runs} run{result.runs === 1 ? '' : 's'}</div></div>
            <div className="stat"><div className="stat-label">Estimated cost</div><div className="stat-value">{isk(result.total_cost)}</div><div className="stat-sub">{isk(result.unit_cost, 2)} / unit · budget {result.budget_ok ? 'OK' : 'exceeded'}</div></div>
            <div className="stat"><div className="stat-label">Expected revenue</div><div className="stat-value">{isk(result.expected_revenue)}</div><div className="stat-sub">profit {isk(result.expected_profit)} · margin {pct(result.margin_pct)}</div></div>
            <div className="stat"><div className="stat-label">Jobs &amp; time</div><div className="stat-value">{result.jobs} job{result.jobs === 1 ? '' : 's'}</div><div className="stat-sub">{formatDuration(result.job_time_seconds)} · deadline {result.deadline_ok ? 'OK' : 'missed'}</div></div>
            <div className="stat"><div className="stat-label">ROI</div><div className="stat-value">{pct(result.roipct ?? result.roi_pct)}</div><div className="stat-sub">{result.profile?.name || result.profile?.id}</div></div>
            <div className="stat"><div className="stat-label">Shopping list</div><div className="stat-value">{result.shopping_list?.length ?? 0}</div><div className="stat-sub">distinct purchased inputs</div></div>
            {hasLogistics && (
              <>
                <div className="stat">
                  <div className="stat-label">Volumes &amp; trips</div>
                  <div className="stat-value">{formatM3(result.total_volume_m3)}</div>
                  <div className="stat-sub">
                    shopping {formatM3(result.shopping_volume_m3)} · {result.trips ?? '—'} trip{(result.trips ?? 0) === 1 ? '' : 's'} at {formatM3(result.cargo_m3 ?? cargoM3)}
                  </div>
                </div>
                <div className="stat">
                  <div className="stat-label">Estimated freight</div>
                  <div className="stat-value">{isk(result.estimated_freight_isk)}</div>
                  <div className="stat-sub">{isk(result.freight_isk_per_m3 ?? freightIskPerM3, 0)} ISK/m³ · editable estimate</div>
                </div>
              </>
            )}
          </div>

          <WarningList warnings={result.warnings} />

          <Card
            title="Shopping list"
            subtitle="Adjusted materials for the whole job, aggregated across all runs; priced with the plan profile's valuation basis. Freight is an editable estimate."
            actions={
              <>
                <button type="button" className="ghost" onClick={exportCSV}>Export shopping CSV</button>
                <button type="button" className="ghost" onClick={exportJSON}>Export JSON</button>
                <Link className="btn-link" to={`/industry/calculator/${result.type_id}`}>Open full calculator →</Link>
              </>
            }
          >
            <SortTable
              rows={shopping}
              rowKey={(r) => r.type_id}
              initialSort="total_cost"
              pageSize={100}
              filterKey="type_name"
              empty="No purchased inputs (recipe may have no materials)."
              columns={[
                { key: 'type_name', label: 'Item', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.type_name} size={20} /> },
                { key: 'quantity', label: 'Quantity', num: true, render: (r) => num(r.quantity) },
                ...(hasVolumes ? [
                  { key: 'packaged_volume', label: 'Packaged m³/unit', num: true, render: (r) => (r.packaged_volume != null ? Number(r.packaged_volume).toLocaleString(undefined, { maximumFractionDigits: 3 }) : '—') },
                  { key: 'volume_m3', label: 'Volume m³', num: true, render: (r) => <span className="ind-volume">{formatM3(r.volume_m3)}</span> },
                ] : []),
                { key: 'unit_price', label: 'Unit price', num: true, render: (r) => <Price value={r.unit_price} /> },
                { key: 'total_cost', label: 'Total', num: true, render: (r) => isk(r.total_cost) },
                { key: 'priced', label: 'Price status', render: (r) => r.priced ? (r.thin ? 'thin market' : 'priced') : 'unpriced' },
              ]}
            />
          </Card>

          {result.summary?.bottlenecks?.length > 0 && (
            <Card title="Cost drivers" subtitle="Largest components in this plan.">
              <div className="table-wrap">
                <table>
                  <thead><tr><th>Item</th><th className="num">Total</th><th className="num">Share</th><th>Decision</th><th>Note</th></tr></thead>
                  <tbody>
                    {result.summary.bottlenecks.slice(0, 8).map((b) => (
                      <tr key={`${b.type_id}-${b.decision}`}>
                        <td className="name"><TypeLink id={b.type_id} name={b.type_name} size={18} /></td>
                        <td className="num">{isk(b.total_cost)}</td>
                        <td className="num">{b.share_pct.toFixed(1)}%</td>
                        <td>{b.decision}</td>
                        <td className="small muted">{b.reason}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Card>
          )}

          <Card title="Save this plan" subtitle="Saved plans stay in this browser only.">
            <div className="controls">
              <label className="field">Plan name<input type="text" value={planName} onChange={(e) => setPlanName(e.target.value)} placeholder={`${result.type_name} × ${result._request?.quantity ?? result.output_quantity}`} maxLength={80} /></label>
              <button type="button" className="ghost" onClick={savePlan}>Save plan</button>
              <button type="button" className="ghost" onClick={exportJSON}>Export plan JSON</button>
              <button type="button" className="ghost" onClick={copyShareLink}>Copy plan link</button>
            </div>
          </Card>
        </>
      )}

      <Card title="Import plan JSON" subtitle="Load a previously saved or exported plan file, or paste its JSON. Nothing leaves this browser.">
        <div className="ind-import-box">
          <div className="ind-plan-import-row">
            <label className="field">Choose JSON file
              <input type="file" accept="application/json,.json" onChange={onImportFile} />
            </label>
            <span className="small muted">or paste JSON below</span>
          </div>
          <label className="field">Plan JSON
            <textarea
              value={importText}
              onChange={(e) => { setImportText(e.target.value); setImportMsg(''); setImportError(false) }}
              placeholder='{"request": {"type_id": …}, "result": {…}}'
            />
          </label>
          <div className="row">
            <button type="button" className="ghost" disabled={!importText.trim()} onClick={() => importPlanText(importText)}>Import pasted JSON</button>
            {importMsg && <span className={`small ${importError ? 'ind-import-msg error' : 'muted'}`} role="status">{importMsg}</span>}
          </div>
        </div>
      </Card>

      {savedPlans.length > 0 && (
        <Card title="Saved plans" subtitle="Stored locally in this browser.">
          <div className="table-wrap">
            <table>
              <thead><tr><th>Name</th><th>Type</th><th className="num">Qty</th><th className="num">Cost</th><th>Saved</th><th></th></tr></thead>
              <tbody>
                {savedPlans.map((p) => (
                  <tr key={p.id}>
                    <td>{p.name}</td>
                    <td className="name"><TypeLink id={p.result.type_id} name={p.result.type_name} size={18} /></td>
                    <td className="num">{p.result.output_quantity?.toLocaleString()}</td>
                    <td className="num">{isk(p.result.total_cost)}</td>
                    <td className="small muted">{new Date(p.createdAt).toLocaleDateString()}</td>
                    <td className="row"><button type="button" className="ghost small" onClick={() => loadPlan(p.id)}>Load</button><button type="button" className="ghost small" onClick={() => persistPlans(savedPlans.filter((x) => x.id !== p.id))}>Delete</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Card>
      )}
    </>
  )
}
