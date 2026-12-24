import { useMemo, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api, FORGE } from '../../api.js'
import { useApi, useRegions } from '../../hooks.js'
import { isk, num, pct } from '../../format.js'
import { Card, ChartTooltip, ErrorBox, Loading, RegionSelect, Seg, SortTable, TypeLink } from '../../components/ui.jsx'
import TypeSearch from '../../components/TypeSearch.jsx'
import { copyText } from '../../clipboard.js'
import {
  BottleneckTable,
  BreakdownTable,
  ChainExplorer,
  Confidence,
  CostKpis,
  ModeSelect,
  ProfileSelect,
  WarningList,
} from './shared.jsx'
import {
  DEFAULT_CARGO_M3,
  DEFAULT_FREIGHT_ISK_PER_M3,
  buildCalculatorShareQuery,
  buildSourcingParams,
  encodeProfileCode,
  formatM3,
  parseCalculatorQuery,
  parseProfileImport,
} from './industryLogic.js'

const N = (v) => (Number.isFinite(Number(v)) ? Number(v) : 0)

const DEFAULT_EDIT = {
  me: 0, te: 0,
  industry_level: 0, advanced_industry_level: 0, reactions_level: 0, required_skill_level: 0,
  structure: 'npc', rig_mat_bonus: 0, rig_time_bonus: 0, implant_time_bonus: 0,
  facility_tax_pct: 0.25, scc_surcharge_pct: 4, alpha_tax_pct: 0,
  exordium_surcharge_pct: 0, sales_tax_pct: 3.37, broker_fee_pct: 1.5,
  price_basis: 'sell_p5', include_invention: true, invention_skill_factor: 1, copy_cost: 0,
}

function defaultEdit(p) {
  const src = p ?? {}
  return {
    me: src.me ?? DEFAULT_EDIT.me,
    te: src.te ?? DEFAULT_EDIT.te,
    industry_level: src.industry_level ?? DEFAULT_EDIT.industry_level,
    advanced_industry_level: src.advanced_industry_level ?? DEFAULT_EDIT.advanced_industry_level,
    reactions_level: src.reactions_level ?? DEFAULT_EDIT.reactions_level,
    required_skill_level: src.required_skill_level ?? DEFAULT_EDIT.required_skill_level,
    structure: src.structure ?? DEFAULT_EDIT.structure,
    rig_mat_bonus: src.rig_mat_bonus ?? DEFAULT_EDIT.rig_mat_bonus,
    rig_time_bonus: src.rig_time_bonus ?? DEFAULT_EDIT.rig_time_bonus,
    implant_time_bonus: src.implant_time_bonus ?? DEFAULT_EDIT.implant_time_bonus,
    facility_tax_pct: src.facility_tax_pct ?? DEFAULT_EDIT.facility_tax_pct,
    scc_surcharge_pct: src.scc_surcharge_pct ?? DEFAULT_EDIT.scc_surcharge_pct,
    alpha_tax_pct: src.alpha_tax_pct ?? DEFAULT_EDIT.alpha_tax_pct,
    exordium_surcharge_pct: src.exordium_surcharge_pct ?? DEFAULT_EDIT.exordium_surcharge_pct,
    sales_tax_pct: src.sales_tax_pct ?? DEFAULT_EDIT.sales_tax_pct,
    broker_fee_pct: src.broker_fee_pct ?? DEFAULT_EDIT.broker_fee_pct,
    price_basis: src.price_basis ?? DEFAULT_EDIT.price_basis,
    include_invention: src.include_invention ?? DEFAULT_EDIT.include_invention,
    invention_skill_factor: src.invention_skill_factor ?? DEFAULT_EDIT.invention_skill_factor,
    copy_cost: src.copy_cost ?? DEFAULT_EDIT.copy_cost,
  }
}

function formatSci(v) {
  if (v === null || v === undefined || Number.isNaN(Number(v))) return '—'
  const n = Number(v)
  return `${(Math.abs(n) <= 1 ? n * 100 : n).toFixed(2)}%`
}

export default function IndustryCalculator() {
  const params = useParams()
  const nav = useNavigate()
  const regions = useRegions()
  const profiles = useApi(() => api.industry.profiles(), [])
  const [initial] = useState(() => parseCalculatorQuery(typeof window !== 'undefined' ? window.location.search : ''))
  const [selectedTypeId, setSelectedTypeId] = useState(initial.typeId)
  const [regionId, setRegionId] = useState(initial.regionId ?? FORGE)
  const [profileId, setProfileId] = useState(initial.profileId ?? 'npc-max')
  const [mode, setMode] = useState(initial.mode ?? 'direct')
  const [quantity, setQuantity] = useState(initial.quantity ?? 1)
  const [runs, setRuns] = useState(initial.runs ?? 0)
  const [freight, setFreight] = useState(initial.freight ?? DEFAULT_FREIGHT_ISK_PER_M3)
  const [cargo, setCargo] = useState(initial.cargo ?? DEFAULT_CARGO_M3)
  const [view, setView] = useState(initial.view ?? 'summary')
  const [editState, setEditState] = useState(initial.overrides)
  const [savedProfiles, setSavedProfiles] = useState(() => {
    try { return JSON.parse(localStorage.getItem('eden.industry.profiles.v1') || '[]') } catch { return [] }
  })
  const [saveName, setSaveName] = useState('')
  const [importText, setImportText] = useState('')
  const [importMsg, setImportMsg] = useState('')
  const [importError, setImportError] = useState(false)

  const typeId = params.typeId ? Number(params.typeId) : selectedTypeId
  const profileList = profiles.data?.profiles ?? []
  const activeProfile = profileList.find((p) => p.id === profileId)
  const edit = useMemo(() => {
    if (!editState && !activeProfile) return null
    const base = defaultEdit(activeProfile)
    return editState ? { ...base, ...editState } : base
  }, [editState, activeProfile])

  const set = (k, v) => setEditState((e) => ({ ...(e ?? defaultEdit(activeProfile)), [k]: v }))
  const persistProfiles = (list) => {
    setSavedProfiles(list)
    try { localStorage.setItem('eden.industry.profiles.v1', JSON.stringify(list)) } catch { /* storage full/blocked */ }
  }
  const saveProfile = () => {
    if (!edit) return
    const name = saveName.trim() || `Profile ${savedProfiles.length + 1}`
    const item = { id: `custom-${Date.now()}`, name, edit, createdAt: new Date().toISOString() }
    persistProfiles([item, ...savedProfiles.filter((p) => p.name !== name)].slice(0, 30))
    setSaveName('')
  }
  const loadSavedProfile = (id) => {
    const found = savedProfiles.find((p) => p.id === id)
    if (found) setEditState({ ...defaultEdit(activeProfile), ...(found.edit ?? {}) })
  }
  const deleteSavedProfile = (id) => {
    persistProfiles(savedProfiles.filter((p) => p.id !== id))
  }
  const applyImportedProfile = () => {
    const parsed = parseProfileImport(importText)
    if (!parsed) {
      setImportMsg('Could not parse that link, code or JSON.')
      setImportError(true)
      return
    }
    const st = parsed.state
    if (st) {
      if (st.mode) setMode(st.mode)
      if (st.regionId) setRegionId(st.regionId)
      if (st.profileId) setProfileId(st.profileId)
      if (st.quantity) setQuantity(st.quantity)
      if (st.runs != null) setRuns(st.runs)
      if (st.freight != null) setFreight(st.freight)
      if (st.cargo != null) setCargo(st.cargo)
    }
    if (parsed.overrides) {
      setEditState((e) => ({ ...(e ?? defaultEdit(activeProfile)), ...parsed.overrides }))
    }
    if (parsed.name && !saveName.trim()) setSaveName(parsed.name)
    setImportText('')
    setImportMsg('Profile imported into assumptions.')
    setImportError(false)
  }
  const runsOverride = runs > 0 ? Math.max(1, Math.floor(runs)) : null

  const body = useMemo(() => {
    if (!typeId || !edit) return null
    const overrides = runsOverride ? { ...edit, runs: runsOverride } : edit
    return {
      type_id: typeId, quantity: Math.max(1, N(quantity)), mode, profile: profileId,
      region_id: regionId, location_id: regionId,
      overrides,
    }
  }, [typeId, quantity, mode, profileId, regionId, edit, runsOverride])

  const cost = useApi(() => (body ? api.industry.cost(body) : Promise.resolve(null)), [body ? JSON.stringify(body) : 'none'])
  const res = cost.data
  const editKey = edit ? JSON.stringify(edit) : 'none'
  const hist = useApi(() => (typeId && edit ? api.industry.history({ type_id: typeId, days: 90, mode, profile: profileId, region: regionId, price_basis: edit.price_basis, ...edit }) : Promise.resolve(null)), [typeId, mode, profileId, regionId, editKey])
  const fc = useApi(() => (typeId && edit ? api.industry.forecast({ type_id: typeId, horizon: 30, mode, profile: profileId, region: regionId, price_basis: edit.price_basis, ...edit }) : Promise.resolve(null)), [typeId, mode, profileId, regionId, editKey])

  const sourcingParams = useMemo(() => {
    if (!typeId || !edit) return null
    return buildSourcingParams({
      typeId,
      regionId,
      profileId,
      mode,
      quantity: Math.max(1, N(quantity)),
      runs: runsOverride,
      me: edit.me,
      te: edit.te,
      priceBasis: edit.price_basis,
      freight: Math.max(0, N(freight)),
      cargo: Math.max(1, N(cargo)),
      limit: 12,
    })
  }, [typeId, regionId, profileId, mode, quantity, runsOverride, edit, freight, cargo])
  const sourcing = useApi(
    (signal) => (sourcingParams ? api.industry.sourcing(sourcingParams, signal) : Promise.resolve(null)),
    [sourcingParams ? JSON.stringify(sourcingParams) : 'none'],
  )

  const ser = hist.data?.series?.map((p) => ({ ...p, day: p.day.slice(5) })) ?? []
  const latestHist = hist.data?.series?.length ? hist.data.series[hist.data.series.length - 1] : null
  const structure = profiles.data?.structures?.find((s) => s.key === edit?.structure)

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Industry cost calculator</h1>
          <p>
            Model the materials, job fee, invention and output margin for any buildable item. Edit the assumption profile to match your skills,
            structure, rigs and market location; the backend formula is transparent and returns the full cost tree, sourcing options and build locations.
          </p>
        </div>
      </div>

      <Card>
        <form className="controls" onSubmit={(e) => e.preventDefault()}>
          <RegionSelect label="Market region" regions={regions} value={regionId} onChange={(v) => setRegionId(v ?? FORGE)} onlyActive />
          <ProfileSelect profiles={profileList} value={profileId} onChange={(id) => { setProfileId(id); setEditState(null) }} />
          <ModeSelect value={mode} onChange={setMode} />
          <label className="field">Quantity
            <input type="number" min="1" step="1" value={quantity} onChange={(e) => setQuantity(Math.max(1, Math.floor(N(e.target.value))))} />
          </label>
          <label className="field" title="0 = automatic (derived from quantity and blueprint max runs)">Runs override
            <input type="number" min="0" step="1" value={runs} onChange={(e) => setRuns(Math.max(0, Math.floor(N(e.target.value))))} />
          </label>
          <TypeSearch onSelect={(t) => { setSelectedTypeId(t.type_id); nav(`/industry/calculator/${t.type_id}`, { replace: true }) }} placeholder="Search item to build…" />
        </form>
        {typeId && (
          <div className="row spread small muted" style={{ marginTop: 10 }}>
            <span className="row">
              Selected: <TypeLink id={res?.type_id ?? typeId} name={res?.type_name ?? `#${typeId}`} size={18} />
              <Link className="btn-link" to={`/industry/plans?type=${res?.type_id ?? typeId}${edit ? `&me=${edit.me}&te=${edit.te}` : ''}${runsOverride ? `&runs=${runsOverride}` : ''}`}>Make a production plan →</Link>
            </span>
            <Seg
              value={view}
              onChange={setView}
              options={[['summary', 'Full breakdown'], ['tree', 'Chain explorer']]}
            />
          </div>
        )}
      </Card>

      <ErrorBox error={cost.error} />
      {typeId && cost.loading && !res && <Loading label="Calculating cost and tree…" />}
      {res && (
        <>
          <CostKpis res={res} />
          <WarningList warnings={res.warnings} />

          {view === 'summary' && (
            <Card
              title={`Build ${res.type_name}`}
              subtitle={`${res.activity} from ${res.blueprint_type_id ? `blueprint #${res.blueprint_type_id}` : 'recipe'} · ${res.quantity.toLocaleString()} requested · ${res.runs} run${res.runs === 1 ? '' : 's'} · ${res.profile.name || res.profile.id}`}
              actions={<span className="small muted">SDE {res.sde_version || 'unknown'} · snapshot {res.as_of}</span>}
            >
              <BreakdownTable res={res} />
            </Card>
          )}

          {edit && (
            <Card
              title="Assumptions"
              subtitle={`Editable ME/TE, skills, structure, rigs and fees. ${structure ? `${structure.name}: ${structure.note}` : ''}`}
              actions={<button type="button" className="ghost" onClick={() => setEditState(null)}>Reset to profile</button>}
            >
              <div className="ind-form-grid">
                <label className="field">ME %<input type="number" min="0" max="10" step="1" value={edit.me} onChange={(e) => set('me', N(e.target.value))} /></label>
                <label className="field">TE %<input type="number" min="0" max="20" step="1" value={edit.te} onChange={(e) => set('te', N(e.target.value))} /></label>
                <label className="field">Structure
                  <select value={edit.structure} onChange={(e) => set('structure', e.target.value)}>
                    {(profiles.data?.structures ?? []).map((s) => <option key={s.key} value={s.key}>{s.name}</option>)}
                  </select>
                </label>
                <label className="field">Industry skill
                  <select value={edit.industry_level} onChange={(e) => set('industry_level', N(e.target.value))}>{[0, 1, 2, 3, 4, 5].map((v) => <option key={v} value={v}>{['0', 'I', 'II', 'III', 'IV', 'V'][v]}</option>)}</select>
                </label>
                <label className="field">Advanced Industry
                  <select value={edit.advanced_industry_level} onChange={(e) => set('advanced_industry_level', N(e.target.value))}>{[0, 1, 2, 3, 4, 5].map((v) => <option key={v} value={v}>{['0', 'I', 'II', 'III', 'IV', 'V'][v]}</option>)}</select>
                </label>
                <label className="field">Reactions skill
                  <select value={edit.reactions_level} onChange={(e) => set('reactions_level', N(e.target.value))}>{[0, 1, 2, 3, 4, 5].map((v) => <option key={v} value={v}>{['0', 'I', 'II', 'III', 'IV', 'V'][v]}</option>)}</select>
                </label>
                <label className="field" title="Required skill level for the selected blueprint activity (0-5)">Required skill level
                  <input type="number" min="0" max="5" step="1" value={edit.required_skill_level ?? 0} onChange={(e) => set('required_skill_level', Math.max(0, Math.min(5, Math.floor(N(e.target.value)))))} />
                </label>
                <label className="field" title="Negative = faster. Enter as a decimal, e.g. -0.048 for -4.8%">Rig material bonus
                  <input type="number" step="0.001" value={edit.rig_mat_bonus} onChange={(e) => set('rig_mat_bonus', N(e.target.value))} />
                </label>
                <label className="field" title="Negative = faster. e.g. -0.48 for two T2 time rigs">Rig time bonus
                  <input type="number" step="0.01" value={edit.rig_time_bonus} onChange={(e) => set('rig_time_bonus', N(e.target.value))} />
                </label>
                <label className="field">Implant time bonus
                  <input type="number" step="0.01" min="0" max="0.5" value={edit.implant_time_bonus} onChange={(e) => set('implant_time_bonus', N(e.target.value))} />
                </label>
                <label className="field">Facility tax %<input type="number" step="0.05" min="0" value={edit.facility_tax_pct} onChange={(e) => set('facility_tax_pct', N(e.target.value))} /></label>
                <label className="field">SCC surcharge %<input type="number" step="0.1" min="0" value={edit.scc_surcharge_pct} onChange={(e) => set('scc_surcharge_pct', N(e.target.value))} /></label>
                <label className="field">Sales tax %<input type="number" step="0.01" min="0" value={edit.sales_tax_pct} onChange={(e) => set('sales_tax_pct', N(e.target.value))} /></label>
                <label className="field">Broker fee %<input type="number" step="0.01" min="0" value={edit.broker_fee_pct} onChange={(e) => set('broker_fee_pct', N(e.target.value))} /></label>
                <label className="field">Input valuation
                  <select value={edit.price_basis} onChange={(e) => set('price_basis', e.target.value)}>
                    <option value="sell_p5">Sell p5 (robust ask)</option>
                    <option value="sell_min">Sell minimum</option>
                    <option value="buy_max">Buy maximum</option>
                    <option value="average">CCP average price</option>
                  </select>
                </label>
                <label className="field">Invention skill factor
                  <input type="number" step="0.01" min="0.5" max="2" value={edit.invention_skill_factor} onChange={(e) => set('invention_skill_factor', N(e.target.value))} />
                </label>
                <label className="field">Copy cost per success (ISK)
                  <input type="number" step="1000" min="0" value={edit.copy_cost} onChange={(e) => set('copy_cost', N(e.target.value))} />
                </label>
                <label className="row small" style={{ alignSelf: 'end', paddingBottom: 8 }}>
                  <input type="checkbox" checked={!!edit.include_invention} onChange={(e) => set('include_invention', e.target.checked)} /> Include invention cost for T2/T3 BPCs
                </label>
              </div>
              <p className="small muted" style={{ margin: '8px 0 0' }}>
                Formula: material qty = max(runs, ceil(round(runs × base × (1 − ME) × M_structure × (1 + rig modifier), 2))).
                Job fee = EIV × (SCI × (1 − structure cost bonus) + facility tax + SCC + alpha tax + exordium); EIV uses CCP adjusted prices and base (ME 0) quantities.
              </p>
              <div className="controls" style={{ marginTop: 12, alignItems: 'flex-end' }}>
                <label className="field">Save this profile as
                  <input type="text" value={saveName} onChange={(e) => setSaveName(e.target.value)} placeholder="e.g. Raitaru T2 rigs, ME10" maxLength={60} />
                </label>
                <button type="button" className="ghost" onClick={saveProfile}>Save profile</button>
                <button type="button" className="ghost" onClick={() => copyText(JSON.stringify({ name: saveName.trim() || 'Custom profile', overrides: edit }, null, 2), 'Copied profile JSON')}>Copy profile JSON</button>
                <button type="button" className="ghost" onClick={() => copyText(encodeProfileCode(edit), 'Copied profile code')}>Copy profile code</button>
                <button type="button" className="ghost" onClick={() => {
                  try {
                    const qs = buildCalculatorShareQuery({
                      typeId,
                      mode,
                      regionId,
                      profileId,
                      quantity: Math.max(1, N(quantity)),
                      runs: runsOverride ?? 0,
                      freight: Math.max(0, N(freight)),
                      cargo: Math.max(1, N(cargo)),
                      overrides: edit,
                      view: view === 'tree' ? 'tree' : undefined,
                    })
                    const url = `${window.location.origin}/industry/calculator${typeId ? `/${typeId}` : ''}${qs ? `?${qs}` : ''}`
                    copyText(url, 'Copied shareable profile link')
                  } catch { copyText(JSON.stringify(edit), 'Copied profile JSON') }
                }}>Copy share link</button>
              </div>

              {savedProfiles.length > 0 && (
                <div className="ind-profile-list" aria-label="Saved profiles">
                  {savedProfiles.map((p) => (
                    <div className="ind-profile-row" key={p.id}>
                      <span className="ind-profile-name" title={p.name}>{p.name}</span>
                      {p.createdAt && <span className="small muted">{new Date(p.createdAt).toLocaleDateString()}</span>}
                      <button type="button" className="ghost small" onClick={() => loadSavedProfile(p.id)}>Load</button>
                      <button type="button" className="ghost small" aria-label={`Delete saved profile ${p.name}`} onClick={() => deleteSavedProfile(p.id)}>Delete</button>
                    </div>
                  ))}
                </div>
              )}

              <div className="ind-share-import">
                <label className="field" htmlFor="ind-profile-import">Import profile share link, code or JSON
                  <textarea
                    id="ind-profile-import"
                    value={importText}
                    onChange={(e) => { setImportText(e.target.value); setImportMsg(''); setImportError(false) }}
                    placeholder="Paste a share link, base64 profile code or {&quot;overrides&quot;:{…}} JSON…"
                  />
                </label>
                <div className="row">
                  <button type="button" className="ghost" disabled={!importText.trim()} onClick={applyImportedProfile}>Import profile</button>
                  {importMsg && <span className={`small ${importError ? 'ind-import-msg error' : 'muted'}`} role="status">{importMsg}</span>}
                </div>
              </div>
            </Card>
          )}

          {view === 'summary' && (
            <Card title="Cost drivers & bottlenecks" subtitle="Largest nodes in the evaluated tree with their pricing confidence.">
              <BottleneckTable rows={res.bottlenecks} />
            </Card>
          )}

          <Card
            title="Chain Explorer"
            subtitle={`Interactive production tree: every build/buy decision with costs, alternatives, confidence and component detail. ${res.mode} mode · expand branches, filter by name or decision, or show only the build path.`}
          >
            <ChainExplorer key={res.type_id ?? 'tree'} tree={res.cost_tree} />
          </Card>

          {res.coverage?.unpriced?.length > 0 && (
            <div className="notice">Unpriced inputs: {res.coverage.unpriced.join(', ')}. Add a market snapshot or fall back to CCP prices to improve coverage.</div>
          )}

          <SourcingPanel
            data={sourcing.data}
            loading={sourcing.loading}
            error={sourcing.error}
            freight={freight}
            cargo={cargo}
            onFreightChange={(v) => setFreight(Math.max(0, N(v)))}
            onCargoChange={(v) => setCargo(Math.max(1, N(v)))}
            regionId={regionId}
          />

          {view === 'summary' && (
            <Card title="Cost vs price history · 90 days" subtitle="Daily build cost recomputed from stored snapshot days for the reachable recipe inputs.">
              {hist.loading && !hist.data ? <Loading label="Loading history…" /> : !ser.length ? (
                <div className="small muted">{hist.data?.warnings?.join(' ') || 'No stored daily snapshots cover the reachable inputs yet.'}</div>
              ) : (
                <>
                  <ResponsiveContainer width="100%" height={260}>
                    <LineChart data={ser} margin={{ top: 8, right: 12, left: 0, bottom: 4 }}>
                      <CartesianGrid stroke="var(--border)" vertical={false} />
                      <XAxis dataKey="day" stroke="var(--text-muted)" fontSize={11} />
                      <YAxis tickFormatter={(v) => isk(v, 1)} stroke="var(--text-muted)" fontSize={11} width={58} />
                      <Tooltip content={<ChartTooltip labelFormat={(d) => d} />} />
                      <Line type="monotone" dataKey="unit_cost" name="Unit cost" stroke="var(--series-1)" dot={false} strokeWidth={2} />
                      <Line type="monotone" dataKey="net_sell" name="Net sell" stroke="var(--series-2)" dot={false} strokeWidth={2} />
                    </LineChart>
                  </ResponsiveContainer>
                  {latestHist && (
                    <div className="ind-history-meta small muted">
                      <span>Latest <b>{latestHist.day}</b></span>
                      <span>Unit cost <b>{isk(latestHist.unit_cost, 2)}</b></span>
                      <span>Net sell <b>{isk(latestHist.net_sell, 2)}</b></span>
                      <span>Margin <b>{pct(latestHist.margin_pct)}</b></span>
                      <span>Confidence <b>{Math.round(latestHist.confidence ?? 0)}%</b></span>
                      {(latestHist.total_inputs != null || hist.data?.coverage?.total_inputs != null) && (
                        <span>
                          Coverage <b>{latestHist.priced_inputs ?? hist.data?.coverage?.priced_inputs}/{latestHist.total_inputs ?? hist.data?.coverage?.total_inputs}</b>
                        </span>
                      )}
                      {hist.data?.from_day && <span>Window <b>{hist.data.from_day} → {latestHist.day}</b></span>}
                    </div>
                  )}
                </>
              )}
            </Card>
          )}

          <ForecastPanel data={fc.data} loading={fc.loading} error={fc.error} />
        </>
      )}
    </>
  )
}

function SourcingPanel({ data, loading, error, freight, cargo, onFreightChange, onCargoChange, regionId }) {
  const logi = data?.estimated_logistics ?? {}
  const buildLocations = data?.build_locations ?? []
  const inputs = data?.input_sourcing ?? []
  const shopperVol = logi.shopping_volume_m3 ?? data?.shopping_volume_m3
  const totalVol = logi.total_volume_m3 ?? data?.total_volume_m3
  const trips = logi.trips ?? data?.trips
  const cargoUsed = logi.cargo_m3 ?? data?.cargo_m3 ?? cargo
  const freightRate = logi.freight_isk_per_m3 ?? data?.freight_isk_per_m3 ?? freight
  const freightTotal = logi.estimated_freight_isk ?? data?.estimated_freight_isk
  const hasInputVolumes = inputs.some((r) => r.packaged_volume != null || r.volume_m3 != null)
  const hasInputLiquidity = inputs.some((r) => r.sell_volume != null || r.buy_volume != null)

  const buildColumns = [
    {
      key: 'system_name',
      label: 'System',
      className: 'name',
      render: (r) => (
        <div className="ind-location-cell">
          <b>{r.system_name || `System #${r.system_id}`}</b>
          <span className="small muted">
            {r.region_id ? <Link to={`/regions/${r.region_id}`}>{r.region_name || `Region ${r.region_id}`}</Link> : (r.region_name || '—')}
            {r.structure ? ` · ${r.structure}` : ''}
            {r.warnings?.length > 0 ? <span className="pill partial" title={r.warnings.join(' · ')}> {r.warnings.length} warn</span> : null}
          </span>
        </div>
      ),
    },
    {
      key: 'security',
      label: 'Security',
      num: true,
      value: (r) => r.security ?? -99,
      render: (r) => (
        <span title={r.security_band || ''}>
          {r.security != null ? Number(r.security).toFixed(1) : '—'}
          {r.security_band && <span className="small muted"> {r.security_band}</span>}
        </span>
      ),
    },
    { key: 'sci_manufacturing', label: 'SCI', num: true, render: (r) => formatSci(r.sci_manufacturing) },
    { key: 'unit_cost', label: 'Unit cost', num: true, render: (r) => isk(r.unit_cost, 2) },
    {
      key: 'margin_pct',
      label: 'Margin',
      num: true,
      render: (r) => <span style={{ color: (r.margin_pct ?? 0) >= 0 ? 'var(--good)' : 'var(--bad)' }}>{pct(r.margin_pct)}</span>,
    },
    { key: 'roi_pct', label: 'ROI', num: true, render: (r) => pct(r.roi_pct) },
    { key: 'profit_per_job', label: 'Profit/job', num: true, render: (r) => isk(r.profit_per_job) },
    { key: 'confidence', label: 'Confidence', num: true, render: (r) => (r.confidence != null ? <Confidence value={r.confidence} /> : '—') },
    {
      key: 'coverage',
      label: 'Inputs',
      num: true,
      value: (r) => (r.coverage?.total_inputs ? r.coverage.priced_inputs / r.coverage.total_inputs : 0),
      render: (r) => (r.coverage ? `${r.coverage.priced_inputs ?? 0}/${r.coverage.total_inputs ?? 0}` : '—'),
    },
  ]

  const inputColumns = [
    { key: 'name', label: 'Material', className: 'name', render: (r) => <TypeLink id={r.material_type_id} name={r.name || `#${r.material_type_id}`} size={18} /> },
    {
      key: 'adjusted_quantity',
      label: 'Qty',
      num: true,
      value: (r) => r.adjusted_quantity ?? r.base_quantity ?? 0,
      render: (r) => num(r.adjusted_quantity ?? r.base_quantity),
    },
    ...(hasInputVolumes ? [{
      key: 'volume_m3',
      label: 'Volume',
      num: true,
      render: (r) => <span className="ind-volume">{formatM3(r.volume_m3)}</span>,
    }] : []),
    {
      key: 'local_unit_price',
      label: 'Local price',
      num: true,
      render: (r) => (
        <span title={r.local_source || ''}>
          {isk(r.local_unit_price, 2)}
          {r.local_source && <span className="small muted"> {r.local_source}</span>}
        </span>
      ),
    },
    {
      key: 'best_region_name',
      label: 'Best region',
      value: (r) => r.best_region_name ?? '',
      render: (r) => (
        <span className="ind-location-cell">
          {r.best_region_id ? <Link to={`/regions/${r.best_region_id}`}>{r.best_region_name || `Region ${r.best_region_id}`}</Link> : (r.best_region_name || '—')}
          {r.best_source && <span className="small muted">{r.best_source}</span>}
        </span>
      ),
    },
    { key: 'best_unit_price', label: 'Best price', num: true, render: (r) => isk(r.best_unit_price, 2) },
    { key: 'freight_estimate', label: 'Freight', num: true, render: (r) => isk(r.freight_estimate) },
    { key: 'landed_unit_cost', label: 'Landed/unit', num: true, render: (r) => isk(r.landed_unit_cost, 2) },
    { key: 'landed_total', label: 'Landed total', num: true, render: (r) => isk(r.landed_total) },
    {
      key: 'saving_total',
      label: 'Savings',
      num: true,
      render: (r) => <span style={{ color: (r.saving_total ?? 0) > 0 ? 'var(--good)' : undefined }}>{isk(r.saving_total)}</span>,
    },
    ...(hasInputLiquidity ? [
      { key: 'sell_volume', label: 'Sell vol', num: true, render: (r) => num(r.sell_volume) },
      { key: 'buy_volume', label: 'Buy vol', num: true, render: (r) => num(r.buy_volume) },
    ] : []),
    {
      key: 'recommended_source',
      label: 'Recommended',
      render: (r) => (r.recommended_source
        ? (
          <span className={`ind-source-badge${String(r.recommended_source).startsWith('local') ? ' neutral' : ''}`}>
            {String(r.recommended_source).replaceAll('_', ' ')}
          </span>
        )
        : <span className="muted">—</span>),
    },
    { key: 'confidence', label: 'Confidence', num: true, render: (r) => (r.confidence != null ? <Confidence value={r.confidence} /> : '—') },
  ]

  return (
    <Card
      title="Sourcing & build locations"
      subtitle={`${data?.type_name || 'Selected item'} · ${data?.region_name || `Region ${regionId}`} · profile ${data?.profile || '—'} · ${data?.mode || '—'} mode${data?.as_of ? ` · snapshot ${data.as_of}` : ''}`}
    >
      <form className="controls ind-panel-controls" onSubmit={(e) => e.preventDefault()}>
        <label className="field" title="Editable estimate of hauling cost per m³; not a live courier quote">Freight estimate (ISK/m³)
          <input type="number" min="0" step="100" value={freight} onChange={(e) => onFreightChange(e.target.value)} />
        </label>
        <label className="field" title="Cargo capacity per trip in m³">Cargo per trip (m³)
          <input type="number" min="1" step="1000" value={cargo} onChange={(e) => onCargoChange(e.target.value)} />
        </label>
        {data && <span className="small muted">updated from {data.as_of || 'latest snapshot'}</span>}
      </form>
      <p className="small muted ind-sourcing-note">
        Freight is an editable estimate: packaged volume × your ISK/m³ rate and trip count at the cargo capacity you enter, not a live hauling quote.
      </p>
      {loading && !data && <Loading label="Sourcing inputs and build locations…" />}
      <ErrorBox error={error} />
      {!loading && !error && !data && <div className="small muted">No sourcing data returned for this item yet.</div>}
      {data && (
        <>
          <div className="grid grid-4" style={{ marginTop: 12 }}>
            <div className="stat"><div className="stat-label">Shopping volume</div><div className="stat-value">{formatM3(shopperVol)}</div><div className="stat-sub">inputs to buy</div></div>
            <div className="stat"><div className="stat-label">Total volume</div><div className="stat-value">{formatM3(totalVol)}</div><div className="stat-sub">shopping + build materials</div></div>
            <div className="stat"><div className="stat-label">Trips</div><div className="stat-value">{trips ?? '—'}</div><div className="stat-sub">{formatM3(cargoUsed)} cargo per trip</div></div>
            <div className="stat"><div className="stat-label">Estimated freight</div><div className="stat-value">{isk(freightTotal)}</div><div className="stat-sub">{isk(freightRate, 0)} ISK/m³ · editable estimate</div></div>
          </div>
          {data.warnings?.length > 0 && (
            <ul className="ind-warn-list">{data.warnings.map((w) => <li key={w}>{w}</li>)}</ul>
          )}

          <div className="row spread" style={{ marginTop: 16, marginBottom: 6 }}>
            <h3>Build locations</h3>
            <span className="small muted">Lowest landed cost first</span>
          </div>
          {buildLocations.length > 0 ? (
            <SortTable
              rows={buildLocations}
              rowKey={(r) => `${r.system_id}-${r.structure || ''}`}
              initialSort="unit_cost"
              initialDir="asc"
              pageSize={15}
              empty="No build locations returned."
              columns={buildColumns}
            />
          ) : <div className="small muted">No build locations returned. Add SDE/system cost index data and try again.</div>}

          <div className="row spread" style={{ marginTop: 16, marginBottom: 6 }}>
            <h3>Input sourcing</h3>
            <span className="small muted">Compare local buy vs best region plus freight</span>
          </div>
          {inputs.length > 0 ? (
            <SortTable
              rows={inputs}
              rowKey={(r) => r.material_type_id}
              initialSort="landed_total"
              initialDir="desc"
              pageSize={30}
              filterKey={(r) => r.name ?? ''}
              filterPlaceholder="Filter materials…"
              empty="No input sourcing rows returned."
              columns={inputColumns}
            />
          ) : <div className="small muted">No input sourcing rows returned.</div>}
        </>
      )}
    </Card>
  )
}

function ForecastPanel({ data, loading, error }) {
  if (loading && !data) return <Card title="Price-aware forecast"><Loading label="Reading stored forecasts…" /></Card>
  if (error) return <Card title="Price-aware forecast"><ErrorBox error={error} /></Card>
  if (!data) return null
  const hasAfterCost = data.sensitivities?.some((r) => r.unit_cost_after != null)
  const hasAfterMargin = data.sensitivities?.some((r) => r.margin_pct_after != null)
  const sensColumns = [
    { key: 'type_name', label: 'Input', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.type_name} size={20} /> },
    { key: 'share_pct', label: 'Share of cost', num: true, render: (r) => (r.share_pct != null ? `${r.share_pct.toFixed(1)}%` : '—') },
    { key: 'base_unit_cost', label: 'Base unit cost', num: true, render: (r) => isk(r.base_unit_cost, 2) },
    { key: 'up_unit_cost', label: '+20% input', num: true, render: (r) => isk(r.up_unit_cost, 2) },
    { key: 'down_unit_cost', label: '−20% input', num: true, render: (r) => isk(r.down_unit_cost, 2) },
    { key: 'up_margin_pct', label: 'Margin at +20%', num: true, render: (r) => pct(r.up_margin_pct) },
    { key: 'down_margin_pct', label: 'Margin at −20%', num: true, render: (r) => pct(r.down_margin_pct) },
    ...(hasAfterCost ? [{ key: 'unit_cost_after', label: 'Unit cost after', num: true, render: (r) => isk(r.unit_cost_after, 2) }] : []),
    ...(hasAfterMargin ? [{ key: 'margin_pct_after', label: 'Margin after', num: true, render: (r) => pct(r.margin_pct_after) }] : []),
  ]
  return (
    <Card
      title={`Forecast & sensitivity · ${data.type_name}`}
      subtitle={`${data.horizon_days}-day outlook using stored 30-day predictions where available. Sensitivities move one top input ±20% while holding everything else fixed.`}
    >
      <div className="grid grid-4">
        <div className="stat">
          <div className="stat-label">Forecast unit cost</div>
          <div className="stat-value">{isk(data.forecast_unit_cost ?? data.current_unit_cost, 2)}</div>
          <div className="stat-sub">
            {data.cost_low_80 != null || data.cost_high_80 != null
              ? `80% ${isk(data.cost_low_80)} – ${isk(data.cost_high_80)}`
              : `current build cost ${isk(data.current_unit_cost, 2)}`}
          </div>
        </div>
        <div className="stat">
          <div className="stat-label">Forecast cost band</div>
          <div className="stat-value" style={{ fontSize: 16 }}>
            {data.cost_low_95 != null || data.cost_high_95 != null
              ? `${isk(data.cost_low_95)} – ${isk(data.cost_high_95)}`
              : '—'}
          </div>
          <div className="stat-sub">
            95% band{data.cost_low_80 != null || data.cost_high_80 != null ? ` · 80% ${isk(data.cost_low_80)} – ${isk(data.cost_high_80)}` : ''}
          </div>
        </div>
        <div className="stat">
          <div className="stat-label">Predicted sell p5</div>
          <div className="stat-value">{isk(data.predicted_sell_p5)}</div>
          <div className="stat-sub">range {isk(data.predicted_low)} – {isk(data.predicted_high)}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Predicted margin</div>
          <div className="stat-value" style={{ color: (data.predicted_margin_pct ?? 0) >= 0 ? 'var(--good)' : 'var(--bad)' }}>{pct(data.predicted_margin_pct)}</div>
          <div className="stat-sub">
            ROI {pct(data.predicted_roi_pct)}
            {data.predicted_profit_per_job != null ? ` · profit/job ${isk(data.predicted_profit_per_job)}` : ''}
          </div>
        </div>
        <div className="stat">
          <div className="stat-label">Current build cost</div>
          <div className="stat-value">{isk(data.current_unit_cost, 2)}</div>
          <div className="stat-sub">as of {data.as_of ?? '—'}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Inputs with forecasts</div>
          <div className="stat-value">{data.inputs_with_forecast ?? '—'}{data.inputs_total != null ? ` / ${data.inputs_total}` : ''}</div>
          <div className="stat-sub">method {data.method || 'live cost + stored forecasts'}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Forecast confidence</div>
          <div className="stat-value">{Math.round(data.confidence ?? 0)}%</div>
          <div className="stat-sub">{data.warnings?.length ? data.warnings[0] : 'stored forecast combined with live cost'}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Predicted profit per job</div>
          <div className="stat-value">{isk(data.predicted_profit_per_job)}</div>
          <div className="stat-sub">{pct(data.predicted_margin_pct)} margin · ROI {pct(data.predicted_roi_pct)}</div>
        </div>
      </div>
      {data.sensitivities?.length > 0 && (
        <SortTable
          rows={data.sensitivities}
          rowKey={(r) => r.type_id}
          initialSort="share_pct"
          pageSize={10}
          columns={sensColumns}
        />
      )}
    </Card>
  )
}
