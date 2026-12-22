import { useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../api.js'
import { useApi } from '../hooks.js'
import { isk, pct } from '../format.js'
import { Card, Loading } from './ui.jsx'

export default function IndustryBuildCard({ id }) {
  const build = useApi(() => api.industry.item(id), [id])
  const [hiddenCautions, setHiddenCautions] = useState(() => {
    try { return JSON.parse(localStorage.getItem(`eden.industry.caution.${id}`) || '[]') } catch { return [] }
  })
  const d = build.data
  if (build.error || (!build.loading && !d?.buildable)) return null
  if (build.loading && !d) return <Card title={<Link to="/industry/calculator">Industry build</Link>}><Loading label="Checking recipe graph…" /></Card>
  if (!d?.buildable) return null
  const direct = d.direct
  const full = d.full_chain
  const cautions = d.cautions ?? []
  const visibleCautions = cautions.filter((c) => !hiddenCautions.includes(c.id))
  const hideCaution = (cid) => {
    const next = [...new Set([...hiddenCautions, cid])]
    setHiddenCautions(next)
    try { localStorage.setItem(`eden.industry.caution.${id}`, JSON.stringify(next)) } catch { /* ignore */ }
  }
  const restoreCautions = () => {
    setHiddenCautions([])
    try { localStorage.removeItem(`eden.industry.caution.${id}`) } catch { /* ignore */ }
  }
  return (
    <Card
      title={<Link to={`/industry/calculator/${d.type_id}`}>Industry build</Link>}
      subtitle={`${d.activity} from ${d.blueprint_name || `blueprint #${d.blueprint_type_id}`}${d.tech_level ? ` · Tech ${d.tech_level}` : ''}. Direct costs all inputs; full chain builds cheaper components (engineering-t2 profile).`}
      actions={<Link className="btn-link" to={`/industry/calculator/${d.type_id}`}>Open calculator →</Link>}
    >
      {visibleCautions.map((c) => (
        <div className="notice ind-caution" key={c.id} role="note">
          <b>{c.title}.</b> {c.body}
          <button type="button" className="ghost small" style={{ marginLeft: 8 }} onClick={() => hideCaution(c.id)}>Hide</button>
        </div>
      ))}
      {cautions.length > hiddenCautions.length && hiddenCautions.length > 0 && (
        <div className="small muted"><button type="button" className="ghost small" onClick={restoreCautions}>Show hidden location caution{cautions.length - hiddenCautions.length === 1 ? '' : 's'}</button></div>
      )}
      <div className="grid grid-4">
        <div className="stat">
          <div className="stat-label">Direct build cost</div>
          <div className="stat-value">{isk(direct?.unit_cost, 2)}</div>
          <div className="stat-sub">{direct ? `margin ${pct(direct.market.margin_pct)} · ${Math.round(direct.confidence)}% confidence` : 'not priced'}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Full-chain build cost</div>
          <div className="stat-value">{isk(full?.unit_cost, 2)}</div>
          <div className="stat-sub">{full ? `margin ${pct(full.market.margin_pct)} · ${Math.round(full.confidence)}% confidence` : 'not priced'}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Jita sell p5</div>
          <div className="stat-value">{isk(direct?.market.sell_p5)}</div>
          <div className="stat-sub">{direct ? `net after fees ${isk(direct.market.net_sell)}` : '—'}</div>
        </div>
        <div className="stat">
          <div className="stat-label">SDE build</div>
          <div className="stat-value" style={{ fontSize: 15 }}>{d.sde_version || 'unknown'}</div>
          <div className="stat-sub">{d.recipe ? `${d.recipe.inputs?.length ?? 0} inputs · ${d.recipe.skills?.length ?? 0} skills` : 'recipe details in calculator'}</div>
        </div>
      </div>
    </Card>
  )
}
