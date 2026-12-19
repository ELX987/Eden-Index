import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { api } from '../api.js'
import { useApi, useGroups, usePersistentState, useRegions } from '../hooks.js'
import { divergeColor, isk, pct } from '../format.js'
import { Card, ErrorBox, Loading, Seg, SpacePill, TypeIcon } from '../components/ui.jsx'
import GroupPicker from '../components/GroupPicker.jsx'

const REFERENCE_REGION = 10000002 // The Forge (Jita)
const SPECIAL_SPACE = new Set(['Pochven', 'Zarzakh'])

export default function Heatmap() {
  const [params, setParams] = useSearchParams()
  const group = Number(params.get('group') ?? 1857) // Minerals
  const [max, setMax] = usePersistentState('heatmap.max', '40')
  const [span, setSpan] = usePersistentState('heatmap.span', 30)
  const spanValue = Number(span) || 30
  const [visible, setVisible] = usePersistentState('heatmap.regions', null)
  const [regionQuery, setRegionQuery] = useState('')
  const [seedError, setSeedError] = useState(null)
  const regions = useRegions()
  const groups = useGroups()
  const booted = useRef(false)

  // First visit: the backend picks a sensible default set. Fetch once without
  // `regions` and adopt exactly what it returned. A ref prevents any loop.
  useEffect(() => {
    if (booted.current) return
    booted.current = true
    if (visible != null) return
    api.heatmap({ group, max })
      .then((d) => setVisible((d.regions ?? []).map((r) => r.region_id)))
      .catch((e) => { setSeedError(e); setVisible([]) })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const visibleSet = useMemo(() => new Set(visible ?? []), [visible])

  // Every region with live orders, plus anything already selected.
  const available = useMemo(() => {
    const list = (regions ?? []).filter((r) => r.active_orders > 0 || visibleSet.has(r.region_id))
    list.sort((a, b) => (b.active_orders - a.active_orders) || a.name.localeCompare(b.name))
    return list
  }, [regions, visibleSet])

  // Request order: busiest first, then any selected ids we have not seen yet.
  const orderedVisible = useMemo(() => {
    const known = new Set()
    const out = []
    for (const r of available) {
      if (visibleSet.has(r.region_id)) { out.push(r.region_id); known.add(r.region_id) }
    }
    for (const id of visible ?? []) {
      if (!known.has(id)) { out.push(id); known.add(id) }
    }
    return out
  }, [available, visibleSet, visible])
  const regionKey = orderedVisible.join(',')

  const hm = useApi(
    () => (orderedVisible.length ? api.heatmap({ group, max, regions: regionKey }) : Promise.resolve(null)),
    [group, max, regionKey],
  )
  const d = hm.data
  const dTypes = d?.types ?? []
  const dRegions = d?.regions ?? []
  const dCells = d?.cells ?? []
  const dRefPrices = d?.ref_prices ?? []
  const dRegionMedian = d?.region_median ?? []

  const subcategories = useMemo(() => {
    if (!groups) return null
    return groups
      .filter((g) => g.parent_id === group)
      .sort((a, b) => a.name.localeCompare(b.name))
  }, [groups, group])

  const shownRegions = useMemo(() => {
    const f = regionQuery.trim().toLowerCase()
    if (!f) return available
    return available.filter((r) => r.name.toLowerCase().includes(f) || (r.space_class ?? '').toLowerCase().includes(f))
  }, [available, regionQuery])

  const toggleRegion = (id) => {
    setVisible((prev) => {
      const list = prev ?? []
      return list.includes(id) ? list.filter((x) => x !== id) : [...list, id]
    })
  }
  const setRegionSelection = (ids) => setVisible([...new Set(ids)])
  const allWithOrders = () => {
    setRegionSelection((regions ?? []).filter((r) => r.active_orders > 0).map((r) => r.region_id))
  }
  const hubsAndSpecial = () => {
    const active = (regions ?? [])
      .filter((r) => r.active_orders > 0)
      .sort((a, b) => b.active_orders - a.active_orders)
    const ids = active.slice(0, 6).map((r) => r.region_id)
    if (active.some((r) => r.region_id === REFERENCE_REGION) && !ids.includes(REFERENCE_REGION)) {
      ids.push(REFERENCE_REGION)
    }
    for (const r of active) {
      if (SPECIAL_SPACE.has(r.space_class) && !ids.includes(r.region_id)) ids.push(r.region_id)
    }
    setRegionSelection(ids)
  }

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Price divergence heatmap</h1>
          <p>How far each region&apos;s robust sell price sits from Jita for every item in a market group. Blue cells are cheaper than Jita, red cells are pricier; gray means near parity. Pick which regions to show, and set how strong the colour scale is.</p>
        </div>
      </div>
      <Card>
        <div className="controls">
          <GroupPicker value={group} onChange={(g) => setParams({ group: String(g) })} />
            <div className="field"><span>Items</span><Seg value={max} onChange={setMax} options={[['20', '20'], ['40', '40'], ['80', '80']]} /></div>
          <label className="field heat-span">
            <span>Colour scale <span className="heat-span-value">±{spanValue}%</span></span>
            <input
              type="range"
              min="5"
              max="200"
              step="5"
              value={spanValue}
              onChange={(e) => setSpan(Number(e.target.value))}
              aria-label="Colour scale percentage"
            />
            <span className="small muted">Lower = more contrast, higher = softer</span>
          </label>
          <div className="row small muted" style={{ marginLeft: 'auto' }}>
            <span>cheaper</span>
            {[-1, -0.5, 0, 0.5, 1].map((t) => <span key={t} className="swatch" style={{ background: divergeColor(t * spanValue, spanValue), width: 22 }} aria-hidden="true" />)}
            <span>pricier</span>
          </div>
        </div>

        <div className="subcats">
          <span className="small muted">Subcategories</span>
          {subcategories == null ? null : subcategories.length ? (
            <div className="row">
              {subcategories.map((g) => (
                <button key={g.id} type="button" className="chip subcat-chip" onClick={() => setParams({ group: String(g.id) })}>
                  {g.name}
                </button>
              ))}
            </div>
          ) : <span className="small muted">No subcategories for this group.</span>}
        </div>

        <details className="regions-panel">
          <summary>
            Regions{' '}
            <span className="small muted">{orderedVisible.length} of {available.length} visible</span>
          </summary>
          <div className="regions-body">
            <div className="row">
              <input
                type="search"
                value={regionQuery}
                onChange={(e) => setRegionQuery(e.target.value)}
                placeholder="Search regions…"
                aria-label="Search regions"
              />
              <button type="button" onClick={allWithOrders}>All with orders</button>
              <button type="button" onClick={hubsAndSpecial}>Hubs + special</button>
              <button type="button" onClick={() => setVisible([])}>None</button>
            </div>
            {!regions.length ? <Loading label="Loading regions…" /> : (
              <div className="region-list">
                {shownRegions.map((r) => (
                  <label key={r.region_id} className="region-item">
                    <input type="checkbox" checked={visibleSet.has(r.region_id)} onChange={() => toggleRegion(r.region_id)} />
                    <span className="region-name">{r.name}</span>
                    <SpacePill cls={r.space_class} />
                  </label>
                ))}
                {!shownRegions.length && <div className="empty small">No regions match.</div>}
              </div>
            )}
          </div>
        </details>
      </Card>
      <ErrorBox error={seedError ?? hm.error} />
      {visible == null ? <Loading label="Choosing default regions…" /> : orderedVisible.length === 0 ? (
        <Card title="No regions selected" subtitle="Pick at least one region in the Regions panel to draw the heatmap.">
          <div className="empty">Nothing to show.</div>
        </Card>
      ) : hm.loading && !d ? <Loading /> : d && (
        <Card title={`${dTypes.length} items × ${dRegions.length} regions`} subtitle="Hover a cell for prices. Bottom row: median divergence per region.">
          {!dTypes.length ? <div className="empty">No items in this group are listed in Jita.</div> : (
            <div className="table-wrap heat">
              <table>
                <thead>
                  <tr>
                    <th>Item</th>
                    <th className="num">Jita</th>
                    {dRegions.map((r) => (
                      <th key={r.region_id} className="rot"><div><Link to={`/regions/${r.region_id}`}>{r.name}</Link></div></th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {dTypes.map((t, i) => (
                    <tr key={t.type_id}>
                      <td className="name"><Link to={`/item/${t.type_id}`} className="row" style={{ gap: 6, flexWrap: 'nowrap', color: 'var(--text-primary)' }}><TypeIcon id={t.type_id} size={20} />{t.name}</Link></td>
                      <td className="num">{isk(dRefPrices[i])}</td>
                      {(dCells[i] ?? []).map((v, j) => (
                        <td key={j} className="cell" style={{ background: divergeColor(v, spanValue), color: v == null ? 'var(--text-muted)' : Math.abs(v) > spanValue * 0.55 ? '#fff' : 'var(--text-primary)' }}
                          title={`${t.name} in ${dRegions[j]?.name}: ${v == null ? 'not listed' : pct(v) + ' vs Jita (' + isk(dRefPrices[i] * (1 + v / 100)) + ')'}`}
                          aria-label={`${t.name} in ${dRegions[j]?.name}: ${v == null ? 'not listed' : pct(v) + ' vs Jita'}`}>
                          {v == null ? '·' : `${v > 0 ? '+' : ''}${v.toFixed(0)}%`}
                        </td>
                      ))}
                    </tr>
                  ))}
                  <tr>
                    <td className="name"><b>Median</b></td>
                    <td />
                    {dRegionMedian.map((v, j) => (
                      <td key={j} className="cell" style={{ background: divergeColor(v, spanValue), color: 'var(--text-primary)', fontWeight: 700 }}
                        aria-label={`${dRegions[j]?.name} median: ${v == null ? 'not listed' : pct(v) + ' vs Jita'}`}>{v == null ? '·' : `${v > 0 ? '+' : ''}${v.toFixed(0)}%`}</td>
                    ))}
                  </tr>
                  <tr>
                    <td className="muted small">Space</td>
                    <td />
                    {dRegions.map((r) => <td key={r.region_id} style={{ textAlign: 'center' }}><SpacePill cls={r.space_class} /></td>)}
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
