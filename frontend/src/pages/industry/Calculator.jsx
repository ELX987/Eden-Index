import { useMemo, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api, FORGE } from '../../api.js'
import { useApi, useRegions } from '../../hooks.js'
import { isk, pct } from '../../format.js'
import { Card, ChartTooltip, ErrorBox, Loading, RegionSelect, SortTable, TypeLink } from '../../components/ui.jsx'
import TypeSearch from '../../components/TypeSearch.jsx'
import { copyText } from '../../clipboard.js'
import { BottleneckTable, BreakdownTable, CostKpis, CostTree, ModeSelect, ProfileSelect, WarningList } from './shared.jsx'

const N = (v) => (Number.isFinite(Number(v)) ? Number(v) : 0)

function defaultEdit(p) {
  return {
    me: p.me, te: p.te,
    industry_level: p.industry_level, advanced_industry_level: p.advanced_industry_level, reactions_level: p.reactions_level,
    structure: p.structure, rig_mat_bonus: p.rig_mat_bonus, rig_time_bonus: p.rig_time_bonus, implant_time_bonus: p.implant_time_bonus,
    facility_tax_pct: p.facility_tax_pct, scc_surcharge_pct: p.scc_surcharge_pct, alpha_tax_pct: p.alpha_tax_pct,
    exordium_surcharge_pct: p.exordium_surcharge_pct, sales_tax_pct: p.sales_tax_pct, broker_fee_pct: p.broker_fee_pct,
    price_basis: p.price_basis, include_invention: p.include_invention, invention_skill_factor: p.invention_skill_factor,
    copy_cost: p.copy_cost,
  }
}

export default function IndustryCalculator() {
  const params = useParams()
  const nav = useNavigate()
  const regions = useRegions()
  const profiles = useApi(() => api.industry.profiles(), [])
  const [selectedTypeId, setSelectedTypeId] = useState(null)
  const [regionId, setRegionId] = useState(FORGE)
  const [profileId, setProfileId] = useState('npc-max')
  const [mode, setMode] = useState('direct')
  const [quantity, setQuantity] = useState(1)
  const [editState, setEditState] = useState(() => {
    try {
      const raw = new URLSearchParams(window.location.search).get('p')
      if (!raw) return null
      const parsed = JSON.parse(atob(raw))
      return parsed && typeof parsed === 'object' ? parsed : null
    } catch { return null }
  })
  const [savedProfiles, setSavedProfiles] = useState(() => {
    try { return JSON.parse(localStorage.getItem('eden.industry.profiles.v1') || '[]') } catch { return [] }
  })
  const [saveName, setSaveName] = useState('')

  const typeId = params.typeId ? Number(params.typeId) : selectedTypeId
  const profileList = profiles.data?.profiles ?? []
  const activeProfile = profileList.find((p) => p.id === profileId)
  const edit = editState ?? (activeProfile ? defaultEdit(activeProfile) : null)

  const set = (k, v) => setEditState((e) => ({ ...(e ?? (activeProfile ? defaultEdit(activeProfile) : {})), [k]: v }))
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
    if (found) setEditState({ ...defaultEdit(activeProfile || { me: 0, te: 0, industry_level: 0, advanced_industry_level: 0, reactions_level: 0, structure: 'npc', rig_mat_bonus: 0, rig_time_bonus: 0, implant_time_bonus: 0, facility_tax_pct: 0.25, scc_surcharge_pct: 4, alpha_tax_pct: 0, exordium_surcharge_pct: 0, sales_tax_pct: 3.37, broker_fee_pct: 1.5, price_basis: 'sell_p5', include_invention: true, invention_skill_factor: 1, copy_cost: 0 }), ...found.edit })
  }
  const body = useMemo(() => {
    if (!typeId || !edit) return null
    return {
      type_id: typeId, quantity: Math.max(1, N(quantity)), mode, profile: profileId,
      region_id: regionId, location_id: regionId,
      overrides: edit,
    }
  }, [typeId, quantity, mode, profileId, regionId, edit])

  const cost = useApi(() => (body ? api.industry.cost(body) : Promise.resolve(null)), [body ? JSON.stringify(body) : 'none'])
  const res = cost.data
  const editKey = edit ? JSON.stringify(edit) : 'none'
  const hist = useApi(() => (typeId && edit ? api.industry.history({ type_id: typeId, days: 90, mode, profile: profileId, region: regionId, price_basis: edit.price_basis, ...edit }) : Promise.resolve(null)), [typeId, mode, profileId, regionId, editKey])
  const fc = useApi(() => (typeId && edit ? api.industry.forecast({ type_id: typeId, horizon: 30, mode, profile: profileId, region: regionId, price_basis: edit.price_basis, ...edit }) : Promise.resolve(null)), [typeId, mode, profileId, regionId, editKey])

  const ser = hist.data?.series?.map((p) => ({ ...p, day: p.day.slice(5) })) ?? []
  const structure = profiles.data?.structures?.find((s) => s.key === edit?.structure)

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Industry cost calculator</h1>
          <p>
            Model the materials, job fee, invention and output margin for any buildable item. Edit the assumption profile to match your skills,
            structure, rigs and market location; the backend formula is transparent and returns the full cost tree.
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
          <TypeSearch onSelect={(t) => { setSelectedTypeId(t.type_id); nav(`/industry/calculator/${t.type_id}`, { replace: true }) }} placeholder="Search item to build…" />
        </form>
        {typeId && (
          <div className="row small muted" style={{ marginTop: 10 }}>
            Selected: <TypeLink id={res?.type_id ?? typeId} name={res?.type_name ?? `#${typeId}`} size={18} />
            <Link className="btn-link" to={`/industry/plans?type=${res?.type_id ?? typeId}`}>Make a production plan →</Link>
          </div>
        )}
      </Card>

      <ErrorBox error={cost.error} />
      {typeId && cost.loading && !res && <Loading label="Calculating cost and tree…" />}
      {res && (
        <>
          <CostKpis res={res} />
          <WarningList warnings={res.warnings} />
          <Card
            title={`Build ${res.type_name}`}
            subtitle={`${res.activity} from ${res.blueprint_type_id ? `blueprint #${res.blueprint_type_id}` : 'recipe'} · ${res.quantity.toLocaleString()} requested · ${res.runs} run${res.runs === 1 ? '' : 's'} · ${res.profile.name || res.profile.id}`}
            actions={<span className="small muted">SDE {res.sde_version || 'unknown'} · snapshot {res.as_of}</span>}
          >
            <BreakdownTable res={res} />
          </Card>

          {edit && (
            <Card
              title="Assumptions"
              subtitle={`Editable ME/TE, skills, structure, rigs and fees. ${structure ? `${structure.name}: ${structure.note}` : ''}`}
              actions={<button className="ghost" onClick={() => setEditState(null)}>Reset to profile</button>}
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
                <label className="field">Load saved profile
                  <select value="" onChange={(e) => { if (e.target.value) loadSavedProfile(e.target.value) }}>
                    <option value="">{savedProfiles.length ? `${savedProfiles.length} saved locally…` : 'none saved yet'}</option>
                    {savedProfiles.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                  </select>
                </label>
                {savedProfiles.length > 0 && <button type="button" className="ghost" onClick={() => persistProfiles(savedProfiles.slice(1))}>Delete latest</button>}
                <button type="button" className="ghost" onClick={() => copyText(JSON.stringify({ name: saveName.trim() || 'Custom profile', overrides: edit }, null, 2), 'Copied profile JSON')}>Copy profile JSON</button>
                <button type="button" className="ghost" onClick={() => {
                  try {
                    const encoded = btoa(JSON.stringify(edit))
                    const url = `${window.location.origin}/industry/calculator${typeId ? `/${typeId}` : ''}?p=${encodeURIComponent(encoded)}`
                    copyText(url, 'Copied shareable profile link')
                  } catch { copyText(JSON.stringify(edit), 'Copied profile JSON') }
                }}>Copy share link</button>
              </div>
            </Card>
          )}

          <Card title="Cost drivers & bottlenecks" subtitle="Largest nodes in the evaluated tree with their pricing confidence.">
            <BottleneckTable rows={res.bottlenecks} />
          </Card>

          <Card title="Production tree" subtitle="Every build/buy decision with quantities, unit costs and share of the total job cost.">
            <CostTree tree={res.cost_tree} />
          </Card>

          {res.coverage?.unpriced?.length > 0 && (
            <div className="notice">Unpriced inputs: {res.coverage.unpriced.join(', ')}. Add a market snapshot or fall back to CCP prices to improve coverage.</div>
          )}

          <Card title="Cost vs price history · 90 days" subtitle="Daily build cost recomputed from stored snapshot days for the reachable recipe inputs.">
            {hist.loading && !hist.data ? <Loading label="Loading history…" /> : !ser.length ? (
              <div className="small muted">{hist.data?.warnings?.join(' ') || 'No stored daily snapshots cover the reachable inputs yet.'}</div>
            ) : (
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
            )}
          </Card>

          <ForecastPanel data={fc.data} loading={fc.loading} error={fc.error} />
        </>
      )}
    </>
  )
}

function ForecastPanel({ data, loading, error }) {
  if (loading && !data) return <Card title="Price-aware forecast"><Loading label="Reading stored forecasts…" /></Card>
  if (error) return <Card title="Price-aware forecast"><ErrorBox error={error} /></Card>
  if (!data) return null
  return (
    <Card
      title={`Forecast & sensitivity · ${data.type_name}`}
      subtitle={`${data.horizon_days}-day outlook using stored 30-day predictions where available. Sensitivities move one top input ±20% while holding everything else fixed.`}
    >
      <div className="grid grid-4">
        <div className="stat"><div className="stat-label">Predicted sell p5</div><div className="stat-value">{isk(data.predicted_sell_p5)}</div><div className="stat-sub">range {isk(data.predicted_low)} – {isk(data.predicted_high)}</div></div>
        <div className="stat"><div className="stat-label">Predicted margin</div><div className="stat-value" style={{ color: data.predicted_margin_pct >= 0 ? 'var(--good)' : 'var(--bad)' }}>{pct(data.predicted_margin_pct)}</div><div className="stat-sub">ROI {pct(data.predicted_roi_pct)}</div></div>
        <div className="stat"><div className="stat-label">Current build cost</div><div className="stat-value">{isk(data.current_unit_cost, 2)}</div><div className="stat-sub">as of {data.as_of}</div></div>
        <div className="stat"><div className="stat-label">Forecast confidence</div><div className="stat-value">{Math.round(data.confidence)}%</div><div className="stat-sub">{data.warnings?.length ? data.warnings[0] : 'stored forecast combined with live cost'}</div></div>
      </div>
      {data.sensitivities?.length > 0 && (
        <SortTable
          rows={data.sensitivities}
          rowKey={(r) => r.type_id}
          initialSort="share_pct"
          pageSize={10}
          columns={[
            { key: 'type_name', label: 'Input', className: 'name', render: (r) => <TypeLink id={r.type_id} name={r.type_name} size={20} /> },
            { key: 'share_pct', label: 'Share of cost', num: true, render: (r) => r.share_pct.toFixed(1) + '%' },
            { key: 'base_unit_cost', label: 'Base unit cost', num: true, render: (r) => isk(r.base_unit_cost, 2) },
            { key: 'up_unit_cost', label: '+20% input', num: true, render: (r) => isk(r.up_unit_cost, 2) },
            { key: 'down_unit_cost', label: '−20% input', num: true, render: (r) => isk(r.down_unit_cost, 2) },
            { key: 'up_margin_pct', label: 'Margin at +20%', num: true, render: (r) => pct(r.up_margin_pct) },
            { key: 'down_margin_pct', label: 'Margin at −20%', num: true, render: (r) => pct(r.down_margin_pct) },
          ]}
        />
      )}
    </Card>
  )
}
