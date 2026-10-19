import { Link, useSearchParams } from 'react-router-dom'
import { api } from '../api.js'
import { useApi, usePersistentState } from '../hooks.js'
import { divergeColor, isk, pct } from '../format.js'
import { Card, ErrorBox, Loading, Seg, SpacePill, TypeIcon } from '../components/ui.jsx'
import GroupPicker from '../components/GroupPicker.jsx'

export default function Heatmap() {
  const [params, setParams] = useSearchParams()
  const group = Number(params.get('group') ?? 1857) // Minerals
  const [max, setMax] = usePersistentState('heatmap.max', '40')
  const [span, setSpan] = usePersistentState('heatmap.span', 30)
  const hm = useApi(() => api.heatmap({ group, max }), [group, max])
  const d = hm.data

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Price divergence heatmap</h1>
          <p>How far each region&apos;s robust sell price sits from Jita for every item in a market group. Blue cells are cheaper than Jita, red cells are pricier; gray means near parity. Columns are the busiest markets plus Pochven and Zarzakh.</p>
        </div>
      </div>
      <Card>
        <div className="controls">
          <GroupPicker value={group} onChange={(g) => setParams({ group: g })} />
          <label className="field">Items<Seg value={max} onChange={setMax} options={[['20', '20'], ['40', '40'], ['80', '80']]} /></label>
          <label className="field">Colour scale<Seg value={span} onChange={setSpan} options={[[10, '±10%'], [30, '±30%'], [100, '±100%']]} /></label>
          <div className="row small muted" style={{ marginLeft: 'auto' }}>
            <span>cheaper</span>
            {[-1, -0.5, 0, 0.5, 1].map((t) => <span key={t} className="swatch" style={{ background: divergeColor(t * span, span), width: 22 }} />)}
            <span>pricier</span>
          </div>
        </div>
      </Card>
      <ErrorBox error={hm.error} />
      {hm.loading && !d ? <Loading /> : d && (
        <Card title={`${d.types.length} items × ${d.regions.length} regions`} subtitle="Hover a cell for prices. Bottom row: median divergence per region.">
          {!d.types.length ? <div className="empty">No items in this group are listed in Jita.</div> : (
            <div className="table-wrap heat">
              <table>
                <thead>
                  <tr>
                    <th>Item</th>
                    <th className="num">Jita</th>
                    {d.regions.map((r) => (
                      <th key={r.region_id} className="rot"><div><Link to={`/regions/${r.region_id}`}>{r.name}</Link></div></th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {d.types.map((t, i) => (
                    <tr key={t.type_id}>
                      <td className="name"><Link to={`/item/${t.type_id}`} className="row" style={{ gap: 6, flexWrap: 'nowrap', color: 'var(--text-primary)' }}><TypeIcon id={t.type_id} size={20} />{t.name}</Link></td>
                      <td className="num">{isk(d.ref_prices[i])}</td>
                      {d.cells[i].map((v, j) => (
                        <td key={j} className="cell" style={{ background: divergeColor(v, span), color: v == null ? 'var(--text-muted)' : Math.abs(v) > span * 0.55 ? '#fff' : 'var(--text-primary)' }}
                          title={`${t.name} in ${d.regions[j].name}: ${v == null ? 'not listed' : pct(v) + ' vs Jita (' + isk(d.ref_prices[i] * (1 + v / 100)) + ')'}`}>
                          {v == null ? '·' : `${v > 0 ? '+' : ''}${v.toFixed(0)}%`}
                        </td>
                      ))}
                    </tr>
                  ))}
                  <tr>
                    <td className="name"><b>Median</b></td>
                    <td />
                    {d.region_median.map((v, j) => (
                      <td key={j} className="cell" style={{ background: divergeColor(v, span), color: 'var(--text-primary)', fontWeight: 700 }}>{v == null ? '·' : `${v > 0 ? '+' : ''}${v.toFixed(0)}%`}</td>
                    ))}
                  </tr>
                  <tr>
                    <td className="muted small">Space</td>
                    <td />
                    {d.regions.map((r) => <td key={r.region_id} style={{ textAlign: 'center' }}><SpacePill cls={r.space_class} /></td>)}
                  </tr>
                </tbody>
              </table>
            </div>
          )}
        </Card>
      )}
    </>
  )
}
