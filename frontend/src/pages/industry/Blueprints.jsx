import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, FORGE } from '../../api.js'
import { useApi, useRegions } from '../../hooks.js'
import { isk } from '../../format.js'
import { Card, ErrorBox, Loading, RegionSelect, TypeLink } from '../../components/ui.jsx'
import TypeSearch from '../../components/TypeSearch.jsx'
import { IndustryGate, RecipeCard } from './shared.jsx'
import { haircutPct, liquidityDiscountPct } from './industryLogic.js'

export default function IndustryBlueprints() {
  const regions = useRegions()
  const [selected, setSelected] = useState(null)
  const [regionId, setRegionId] = useState(FORGE)
  const [me, setMe] = useState(0)
  const [te, setTe] = useState(0)
  const [runs, setRuns] = useState(10)

  const initial = useApi(() => (selected ? api.industry.recipes({ type_id: selected.type_id }) : Promise.resolve(null)), [selected?.type_id])
  const blueprintId = useMemo(() => {
    const recs = initial.data?.recipes ?? []
    const manuf = recs.find((r) => r.activity === 'manufacturing' || r.activity === 'reaction')
    if (manuf) return manuf.blueprint_type_id
    const bp = recs.find((r) => r.blueprint_type_id === selected?.type_id)
    return bp ? bp.blueprint_type_id : selected?.type_id
  }, [initial.data, selected?.type_id])
  const full = useApi(() => (blueprintId ? api.industry.recipes({ blueprint_id: blueprintId }) : Promise.resolve(null)), [blueprintId])
  const recipes = full.data?.recipes ?? initial.data?.recipes ?? []
  const manuf = recipes.find((r) => r.activity === 'manufacturing')
  const productTypeId = bpc.data?.product_type_id ?? manuf?.output_type_id ?? recipes[0]?.output_type_id ?? null
  const productName = bpc.data?.product_name || manuf?.output_name || recipes[0]?.output_name || null
  const liqDiscount = liquidityDiscountPct(bpc.data?.liquidity_discount)
  const riskHaircut = haircutPct(bpc.data?.risk_haircut)

  const bpc = useApi(
    () => (blueprintId && manuf && runs > 0 ? api.industry.bpcValue(blueprintId, { me, te, runs, region: regionId }) : Promise.resolve(null)),
    [blueprintId, manuf?.recipe_id, me, te, runs, regionId],
  )

  const setRunsSafe = (v) => setRuns(Math.max(1, Math.min(100000, Math.floor(Number(v) || 1))))

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Blueprints &amp; BPCs</h1>
          <p>
            Search a blueprint or a buildable product to inspect every activity in the static data export. The BPC model values a blueprint copy
            from expected output margin across its remaining runs, discounted for liquidity and risk and capped by replacement cost.
          </p>
        </div>
      </div>

      <Card>
        <form className="controls" onSubmit={(e) => e.preventDefault()}>
          <TypeSearch onSelect={setSelected} placeholder="Search blueprint or product…" />
          {selected && <span className="small muted">Selected: <TypeLink id={selected.type_id} name={selected.name} size={18} /></span>}
        </form>
      </Card>

      <ErrorBox error={initial.error || full.error} />
      {selected && (initial.loading || full.loading) && !recipes.length && <Loading label="Loading recipes…" />}
      {selected && !initial.loading && !full.loading && recipes.length === 0 && (
        <div className="notice">No blueprint activities found for {selected.name} in the current static data export. Try a blueprint type (e.g. “Bantam Blueprint”) or a T1/T2 ship or module.</div>
      )}

      {recipes.length > 0 && (
        <IndustryGate sde={{ imported: true }}>
          <Card
            title={recipes[0].blueprint_name}
            subtitle={`Blueprint type #${blueprintId} · ${recipes.length} activities: ${recipes.map((r) => r.activity).join(', ')}`}
            actions={productTypeId ? (
              <>
                <Link className="btn-link" to={`/industry/calculator/${productTypeId}`}>Open {productName || 'product'} in calculator →</Link>
                <Link className="btn-link" to={`/industry/plans?type=${productTypeId}&me=${me}&te=${te}&runs=${runs}`}>Prefill production plan →</Link>
              </>
            ) : null}
          >
            <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
              {recipes[0].output_name && <span className="pill">Product: {recipes[0].output_name}</span>}
              {productTypeId && <span className="pill">Product type #{productTypeId}</span>}
              {manuf && <span className="pill">Max {manuf.max_runs || '—'} runs / job</span>}
              {manuf && <span className="pill">Base time {manuf.time_seconds}s</span>}
              <span className="pill">SDE {recipes[0].sde_version}</span>
            </div>
          </Card>

          <div className="grid grid-2">
            {recipes.filter((r) => ['manufacturing', 'reaction'].includes(r.activity)).map((r) => <RecipeCard key={r.recipe_id} recipe={r} />)}
          </div>
          <details className="card ind-details">
            <summary>All activities, skills and materials ({recipes.length})</summary>
            <div className="grid grid-2" style={{ marginTop: 12 }}>
              {recipes.filter((r) => !['manufacturing', 'reaction'].includes(r.activity)).map((r) => <RecipeCard key={r.recipe_id} recipe={r} />)}
            </div>
          </details>

          {manuf && (
            <Card title="Blueprint copy (BPC) valuation" subtitle="Conservative modelled value, not a market quote. Blueprint copies are not directly market-priced.">
              <form className="controls" onSubmit={(e) => e.preventDefault()} style={{ marginBottom: 12 }}>
                <label className="field">ME %<input type="number" min="0" max="10" value={me} onChange={(e) => setMe(Math.max(0, Math.min(10, Number(e.target.value) || 0)))} /></label>
                <label className="field">TE %<input type="number" min="0" max="20" value={te} onChange={(e) => setTe(Math.max(0, Math.min(20, Number(e.target.value) || 0)))} /></label>
                <label className="field">Remaining runs<input type="number" min="1" max="100000" value={runs} onChange={(e) => setRunsSafe(e.target.value)} /></label>
                <RegionSelect label="Market region" regions={regions} value={regionId} onChange={(v) => setRegionId(v ?? FORGE)} onlyActive={false} />
              </form>
              <ErrorBox error={bpc.error} />
              {bpc.loading && !bpc.data ? <Loading label="Modelling BPC value…" /> : bpc.data && (
                <>
                  <div className="grid grid-4">
                    <div className="stat"><div className="stat-label">Modelled BPC value</div><div className="stat-value">{isk(bpc.data.modeled_value)}</div><div className="stat-sub">{liqDiscount != null || riskHaircut != null ? `after ${liqDiscount != null ? `${liqDiscount.toFixed(0)}% liquidity discount` : 'liquidity discount'} + ${riskHaircut != null ? `${riskHaircut.toFixed(0)}% risk haircut` : 'risk haircut'}` : 'after liquidity and risk discounts'}</div></div>
                    <div className="stat"><div className="stat-label">Total output margin</div><div className="stat-value">{isk(bpc.data.total_margin)}</div><div className="stat-sub">{isk(bpc.data.margin_per_run)} / run · {bpc.data.runs} runs</div></div>
                    <div className="stat"><div className="stat-label">Replacement cost cap</div><div className="stat-value">{isk(bpc.data.replacement_cost)}</div><div className="stat-sub">{bpc.data.invention ? 'expected invention cost per success' : (bpc.data.replacement_cost > 0 ? 'blueprint market price' : 'uncapped (no estimate)')}</div></div>
                    <div className="stat"><div className="stat-label">Research premium</div><div className="stat-value">{isk(bpc.data.research_premium)}</div><div className="stat-sub">vs unresearched ME 0 / TE 0</div></div>
                    <div className="stat"><div className="stat-label">Net sell / run</div><div className="stat-value">{isk(bpc.data.net_sell)}</div><div className="stat-sub">unit cost {isk(bpc.data.unit_cost)}</div></div>
                    <div className="stat"><div className="stat-label">Base (ME0/TE0) value</div><div className="stat-value">{isk(bpc.data.base_value)}</div><div className="stat-sub">same discount and cap model</div></div>
                    <div className="stat"><div className="stat-label">Confidence</div><div className="stat-value">{Math.round(bpc.data.confidence)}%</div><div className="stat-sub">as of {bpc.data.as_of}</div></div>
                  </div>
                  <div className="row" style={{ gap: 8, flexWrap: 'wrap', marginTop: 10 }}>
                    <span className="pill">Modelled value · not a market quote</span>
                    {liqDiscount != null && <span className="pill">Liquidity discount {liqDiscount.toFixed(0)}%</span>}
                    {riskHaircut != null && <span className="pill">Risk haircut {riskHaircut.toFixed(0)}%</span>}
                    <span className="pill">
                      Replacement cap {bpc.data.replacement_cost != null ? isk(bpc.data.replacement_cost) : '—'}
                      {bpc.data.invention ? ' · invention' : (bpc.data.replacement_cost > 0 ? ' · blueprint market' : ' · uncapped')}
                    </span>
                    {bpc.data.research_premium > 0 && <span className="pill">Research premium {isk(bpc.data.research_premium)}</span>}
                  </div>
                  <p className="small muted" style={{ margin: '10px 0 0' }}>
                    Assumptions &amp; limits: blueprint copies are not directly market-priced. The modelled value is expected output margin across the
                    remaining runs, discounted for liquidity and risk, then capped by replacement cost (expected invention cost per success where
                    invention applies, otherwise the blueprint&apos;s market price when available). The research premium is the difference between the
                    researched ME/TE copy and an unresearched ME 0 / TE 0 copy under the same model, so the replacement cap can limit it.
                  </p>
                  {bpc.data.invention && (
                    <div className="small muted" style={{ marginTop: 10 }}>
                      Invention: {Math.round(bpc.data.invention.success_chance * 100)}% success chance · {bpc.data.invention.expected_attempts.toFixed(2)} attempts ·
                      attempt cost {isk(bpc.data.invention.attempt_cost)} · expected success cost {isk(bpc.data.invention.expected_success_cost)} · {bpc.data.invention.runs_per_success} run(s)/success
                    </div>
                  )}
                  {bpc.data.assumptions?.length > 0 && (
                    <ul className="ind-bpc-list">
                      {bpc.data.assumptions.map((a) => <li key={a}>{a}</li>)}
                    </ul>
                  )}
                  {bpc.data.warnings?.length > 0 && <div className="notice" style={{ marginTop: 8 }}>{bpc.data.warnings.join(' ')}</div>}
                  {bpc.data.invention?.materials?.length > 0 && (
                    <div className="small muted" style={{ marginTop: 8 }}>Invention materials: {bpc.data.invention.materials.join(' · ')}</div>
                  )}
                </>
              )}
            </Card>
          )}
        </IndustryGate>
      )}
    </>
  )
}
