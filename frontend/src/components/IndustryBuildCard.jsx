import { Link } from 'react-router-dom'
import { api } from '../api.js'
import { useApi } from '../hooks.js'
import { isk, pct } from '../format.js'
import { Card, Loading } from './ui.jsx'

export default function IndustryBuildCard({ id }) {
  const build = useApi(() => api.industry.item(id), [id])
  const d = build.data
  if (build.error || (!build.loading && !d?.buildable)) return null
  if (build.loading && !d) return <Card title={<Link to="/industry/calculator">Industry build</Link>}><Loading label="Checking recipe graph…" /></Card>
  if (!d?.buildable) return null
  const direct = d.direct
  const full = d.full_chain
  return (
    <Card
      title={<Link to={`/industry/calculator/${d.type_id}`}>Industry build</Link>}
      subtitle={`${d.activity} from ${d.blueprint_name || `blueprint #${d.blueprint_type_id}`}${d.tech_level ? ` · Tech ${d.tech_level}` : ''}. Direct costs all inputs; full chain builds cheaper components (engineering-t2 profile).`}
      actions={<Link className="btn-link" to={`/industry/calculator/${d.type_id}`}>Open calculator →</Link>}
    >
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
