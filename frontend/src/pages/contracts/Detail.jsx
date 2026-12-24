import { Link, useParams } from 'react-router-dom'
import { Area, AreaChart, CartesianGrid, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api } from '../../api.js'
import { useApi } from '../../hooks.js'
import { ago, CONTRACT_TYPES, hoursLeft, isk, iskFull, num, ttl } from '../../format.js'
import { Card, ChartTooltip, Delta, ErrorBox, Loading, Price, SortTable, SpacePill, Stat, TypeLink } from '../../components/ui.jsx'
import { Meter, ParamsBar, Tags } from '../../components/contracts.jsx'
import { apiParams, short, useContractParams } from '../../contracts.js'
import { bpcSummary } from '../../contractsLogic.js'

export default function ContractDetail() {
  const { id } = useParams()
  const [params, setParams] = useContractParams()
  const res = useApi(() => api.contracts.detail(id, apiParams(params)), [id, params.mode, params.tax, params.broker])
  const d = res.data
  if (res.loading && !d) return <Loading />
  if (res.error && !d) return <><ErrorBox error={res.error} /><Link to="/contracts/opportunities">← Back to opportunities</Link></>
  const c = d.contract
  const o = d.opportunity
  const v = d.value
  const courier = c.type === 'courier'
  const bpc = bpcSummary(d.lines, v, o)
  const hasLineBpc = bpc.hasModel || (d.lines ?? []).some((l) => l.is_blueprint_copy || l.bpc_modelled_value != null || l.bpc_research_premium != null)
  const name = courier ? `Courier: ${short(o.start_name)} → ${short(o.end_name)}` : o.top_type_name ? `${o.top_type_name}${o.distinct_types > 1 ? ` + ${o.distinct_types - 1} more types` : ''}` : `Contract ${c.contract_id}`

  return (
    <>
      <div className="crumbs"><Link to="/contracts">Contracts</Link> / <Link to={courier ? '/contracts/couriers' : '/contracts/opportunities'}>{courier ? 'Couriers' : 'Opportunities'}</Link> / {c.contract_id}</div>
      <div className="page-head">
        <div>
          <h1>{name}</h1>
          <p>
            {CONTRACT_TYPES[c.type] ?? c.type}{c.title && <> · “{c.title}”</>} · {o.region_name} <SpacePill cls={d.space_class} />
            {!c.active && <> · <span className="pill failed">no longer listed {c.gone_at ? ago(c.gone_at) : ''}</span></>}
          </p>
        </div>
        {!courier && <ParamsBar params={params} onChange={setParams} />}
      </div>

      <div className="grid grid-4">
        {courier ? (
          <>
            <Stat label="Reward" value={<Price value={c.reward} />} sub={o.reward_collateral_pct != null ? `${o.reward_collateral_pct.toFixed(2)}% of collateral` : ''} />
            <Stat label="Collateral" value={<Price value={c.collateral} />} sub={`${num(c.volume)} m³ · ${c.days_to_complete} days to complete`} />
            <Stat label="Route" value={o.jumps != null ? `${o.jumps} jumps` : '—'} sub={o.isk_per_jump ? `${isk(o.isk_per_jump)} ISK per jump (high-sec route)` : 'structure endpoints or unknown route'} />
            <Stat label="ISK per m³" value={isk(o.isk_per_m3)} sub={`expires in ${hoursLeft(o.hours_left)}`} />
          </>
        ) : (
          <>
            <Stat label="Cost" value={<Price value={o.cost} />} sub={c.buyout ? `buyout (starting bid ${isk(c.price)})` : v?.value_wanted ? `incl. ${isk(v.value_wanted)} of requested items` : 'asking price'} />
            <Stat label={params.mode === 'list' ? 'Jita sell value' : 'Jita buy value'} value={<Price value={o.value} />} sub={`sell ${isk(v?.value_sell)} · buy ${isk(v?.value_buy)}${bpc.hasBpc ? ' · BPCs excluded' : ''}`} />
            <Stat label="Net profit" value={<span style={{ color: o.net_profit > 0 ? 'var(--good)' : o.net_profit < 0 ? 'var(--bad)' : undefined }}>{isk(o.net_profit)}</span>} sub={<>margin <Delta value={o.margin_pct} goodUp /> · @1σ {isk(o.profit_1sigma)}</>} />
            <Stat label="Time to liquidate" value={ttl(o.ttl_days)} sub={`value-weighted ${ttl(o.ttl_weighted)} · ${o.liquid_7d != null ? `${(o.liquid_7d * 100).toFixed(0)}% sellable in 7d` : ''}`} />
          </>
        )}
      </div>

      <div className="grid grid-2">
        <Card title="Assessment" subtitle="Ported from EVE Contract Radar's risk and opportunity scoring, with liquidity from Jita trade history.">
          <div className="grid grid-3" style={{ gap: 10, marginBottom: 12 }}>
            <div><div className="stat-label">Score</div><Meter value={o.score} /></div>
            <div><div className="stat-label">Risk</div><Meter value={o.risk} invert /></div>
            <div><div className="stat-label">Confidence</div><Meter value={o.confidence} /></div>
            <div><div className="stat-label">Liquidity</div><Meter value={o.liquidity} /></div>
            <div><div className="stat-label">Volatility</div><span>{o.volatility != null ? `${o.volatility.toFixed(1)}%/day` : '—'}</span></div>
            <div><div className="stat-label">Classification</div><span>{o.classification.replaceAll('_', ' ')}</span></div>
          </div>
          <div className="why">{o.why}</div>
          <div style={{ marginTop: 10 }}><Tags tags={o.tags} /></div>
          {o.warnings.length > 0 && <ul className="warn-list">{o.warnings.map((w) => <li key={w}>{w}</li>)}</ul>}
        </Card>
        <Card title="Contract" subtitle="Find it in game: Contracts → Search, or the issuer's public contracts.">
          <dl className="kv">
            <dt>Contract id</dt><dd>{c.contract_id}</dd>
            <dt>Issuer</dt><dd>{o.issuer_name || c.issuer_id}{c.for_corporation ? ' (for corporation)' : ''}</dd>
            <dt>{courier ? 'Pick up' : 'Location'}</dt><dd>{o.start_name || '—'}</dd>
            {courier && <><dt>Deliver to</dt><dd>{o.end_name || '—'}</dd></>}
            <dt>Issued</dt><dd>{new Date(c.date_issued).toLocaleString()}</dd>
            <dt>Expires</dt><dd>{new Date(c.date_expired).toLocaleString()} ({hoursLeft(o.hours_left)})</dd>
            <dt>First seen</dt><dd>{ago(c.first_seen)}</dd>
            {!courier && <><dt>Volume</dt><dd>{num(c.volume)} m³</dd></>}
            {v && <><dt>Priced lines</dt><dd>{v.items_priced} of {v.items_total}{v.bpcs ? ` · ${v.bpcs} BPC` : ''}{v.unpriced_est ? ` · unpriced ≈ ${isk(v.unpriced_est)} (FC avg)` : ''}</dd></>}
            {!courier && bpc.hasBpc && <><dt>BPC policy</dt><dd>Canonical value excludes BPCs{bpc.hasModel ? '; modelled BPC value shown separately' : ''}</dd></>}
          </dl>
        </Card>
      </div>

      {!courier && bpc.hasBpc && (
        <Card
          title="Blueprint copies (modelled)"
          subtitle="Canonical Jita value excludes BPCs because they are not market-priced. Modelled BPC value is shown separately and is not a market quote."
        >
          <div className="grid grid-4">
            <div className="stat">
              <div className="stat-label">BPC modelled value</div>
              <div className="stat-value">{bpc.hasModel ? isk(bpc.total) : '—'}</div>
              <div className="stat-sub">
                {bpc.count} BPC line{bpc.count === 1 ? '' : 's'}
                {bpc.confidence != null ? ` · confidence ${Math.round(bpc.confidence)}%` : ''}
              </div>
            </div>
            {bpc.valueWithBpc != null && (
              <div className="stat">
                <div className="stat-label">Value with modelled BPCs</div>
                <div className="stat-value">{isk(bpc.valueWithBpc)}</div>
                <div className="stat-sub">{params.mode === 'list' ? 'Jita sell' : 'Jita buy'} value incl. modelled BPCs</div>
              </div>
            )}
            {bpc.hasPremium && (
              <div className="stat">
                <div className="stat-label">Research premium</div>
                <div className="stat-value">{isk(bpc.premium)}</div>
                <div className="stat-sub">modelled, across BPC lines</div>
              </div>
            )}
            {bpc.profitWithBpc != null && (
              <div className="stat">
                <div className="stat-label">Net profit incl. modelled BPCs</div>
                <div className="stat-value" style={{ color: bpc.profitWithBpc > 0 ? 'var(--good)' : bpc.profitWithBpc < 0 ? 'var(--bad)' : undefined }}>{isk(bpc.profitWithBpc)}</div>
                <div className="stat-sub">{bpc.marginWithBpc != null ? <>margin <Delta value={bpc.marginWithBpc} goodUp /></> : 'incl. modelled BPCs'}</div>
              </div>
            )}
          </div>
          {bpc.notes.length > 0 && (
            <ul className="ind-bpc-list">
              {bpc.notes.map((n) => <li key={n}>{n}</li>)}
            </ul>
          )}
          <p className="ind-bpc-note">
            Modelled BPC values estimate what a blueprint copy could be worth from its expected output margin; they are not market prices and are
            reported separately from the canonical contract value{params.mode === 'list' ? ' used for Jita sell valuation' : ' used for Jita buy valuation'}.
          </p>
        </Card>
      )}

      {!courier && d.liquidation_curve.length > 1 && (
        <Card title="Liquidation curve" subtitle="Share of the contract's Jita value sold over time when every item type is listed at once and sells at a fifth of its Jita daily volume.">
          <ResponsiveContainer width="100%" height={220}>
            <AreaChart data={d.liquidation_curve} margin={{ top: 8, right: 16, left: 0, bottom: 0 }}>
              <defs>
                <linearGradient id="liq" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor="var(--series-1)" stopOpacity={0.45} />
                  <stop offset="100%" stopColor="var(--series-1)" stopOpacity={0.02} />
                </linearGradient>
              </defs>
              <CartesianGrid stroke="var(--border)" vertical={false} />
              <XAxis dataKey="day" type="number" domain={[0, 'dataMax']} tickFormatter={(x) => `${x}d`} stroke="var(--text-muted)" fontSize={11} />
              <YAxis domain={[0, 1]} tickFormatter={(x) => `${Math.round(x * 100)}%`} stroke="var(--text-muted)" fontSize={11} width={44} />
              <ReferenceLine y={o.cost / (v?.value_sell || 1)} stroke="var(--accent-2, var(--accent))" strokeDasharray="4 3" label={{ value: 'cost recovered', fill: 'var(--text-muted)', fontSize: 11, position: 'insideTopLeft' }} />
              <Tooltip content={<ChartTooltip labelFormat={(x) => `After ${ttl(x)}`} valueFormat={(x) => `${(x * 100).toFixed(1)}%`} />} />
              <Area dataKey="share" name="Value sold" stroke="var(--series-1)" strokeWidth={2} fill="url(#liq)" isAnimationActive={false} />
            </AreaChart>
          </ResponsiveContainer>
        </Card>
      )}

      {!courier && (
        <Card
          title={`Items (${d.lines.length})`}
          subtitle={`Unit prices are Jita 4-4 robust sell (p5) and buy; velocity and volatility come from the last 30 days of The Forge trade history.${bpc.hasBpc ? ' Canonical line values exclude BPCs; modelled BPC values are shown separately and are not market quotes.' : ''}`}
        >
          <SortTable rows={d.lines} rowKey={(l) => l.record_id} initialSort="line_sell" pageSize={100}
            rowClass={(l) => (l.is_included ? '' : 'ref')}
            columns={[
              { key: 'name', label: 'Item', render: (l) => <TypeLink id={l.type_id} name={l.name} size={20} />, className: 'name' },
              { key: 'quantity', label: 'Qty', num: true, render: (l) => num(l.quantity) },
              { key: 'unit_sell', label: 'Unit sell', num: true, render: (l) => <Price value={l.unit_sell} /> },
              { key: 'unit_buy', label: 'Unit buy', num: true, render: (l) => <Price value={l.unit_buy} /> },
              { key: 'line_sell', label: 'Line value', num: true, render: (l) => <span title={iskFull(l.line_sell)}>{isk(l.line_sell)}</span> },
              ...(hasLineBpc ? [{
                key: 'bpc_modelled_value',
                label: 'BPC modelled',
                num: true,
                title: 'Modelled BPC value, not a market price; canonical line value excludes BPCs',
                render: (l) => ((l.bpc_modelled_value != null || l.bpc_research_premium != null) ? (
                  <span className="ind-bpc-value" title={l.bpc_modelled_note || 'Modelled BPC value, not a market quote'}>
                    {l.bpc_modelled_value != null && (
                      <span>{isk(l.bpc_modelled_value)}<span className="ind-bpc-badge">modelled</span></span>
                    )}
                    {l.bpc_modelled_confidence != null && <span className="small muted">confidence {Math.round(l.bpc_modelled_confidence)}%</span>}
                    {l.bpc_research_premium != null && l.bpc_research_premium !== 0 && <span className="small muted">research premium {isk(l.bpc_research_premium)}</span>}
                    {l.is_blueprint_copy && l.bpc_modelled_value == null && l.bpc_research_premium == null && <span className="small muted">BPC · modelled value unavailable</span>}
                  </span>
                ) : (l.is_blueprint_copy ? <span className="small muted">BPC · not market-priced</span> : '—')),
              }] : []),
              { key: 'share', label: 'Share', num: true, render: (l) => (l.share ? `${(l.share * 100).toFixed(1)}%` : '—') },
              { key: 'velocity', label: 'Jita vol/day', num: true, value: (l) => l.liquidity?.daily_volume, render: (l) => (l.liquidity ? num(l.liquidity.daily_volume) : '—') },
              { key: 'ttl_days', label: 'Time to sell', num: true, render: (l) => ttl(l.ttl_days) },
              { key: 'vol', label: 'Volatility', num: true, value: (l) => l.liquidity?.volatility, render: (l) => (l.liquidity?.volatility != null ? `${l.liquidity.volatility.toFixed(1)}%` : '—') },
              { key: 'price_risk_pct', label: '1σ move', num: true, title: 'One-sigma price move over the time to sell', render: (l) => (l.price_risk_pct != null ? `±${l.price_risk_pct.toFixed(1)}%` : '—') },
              {
                key: 'note',
                label: 'Note',
                sortable: false,
                render: (l) => (
                  <span className="small muted">
                    {[
                      l.note,
                      l.is_singleton && 'assembled',
                      l.is_blueprint_copy && l.runs != null && `${l.runs} runs`,
                      l.material_efficiency != null && `ME ${l.material_efficiency}`,
                      l.bpc_modelled_note,
                      l.bpc_modelled_confidence != null && `BPC model confidence ${Math.round(l.bpc_modelled_confidence)}%`,
                      l.bpc_research_premium != null && l.bpc_research_premium !== 0 && `research premium ${isk(l.bpc_research_premium)}`,
                    ].filter(Boolean).join(' · ')}
                  </span>
                ),
              },
            ]} />
          {d.lines.some((l) => !l.is_included) && <div className="small muted" style={{ marginTop: 8 }}>Highlighted rows are items the issuer asks you to provide.</div>}
        </Card>
      )}
    </>
  )
}
