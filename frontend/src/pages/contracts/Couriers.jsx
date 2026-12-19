import { useMemo } from 'react'
import { useNavigate } from 'react-router-dom'
import { CartesianGrid, Cell, ResponsiveContainer, Scatter, ScatterChart, Tooltip, XAxis, YAxis, ZAxis } from 'recharts'
import { api } from '../../api.js'
import { useApi, usePersistentState } from '../../hooks.js'
import { hoursLeft, isk, num } from '../../format.js'
import { Card, ErrorBox, Loading, Price, SortTable, Stat } from '../../components/ui.jsx'
import { ContractName, ContractRegionSelect, Meter, Tags } from '../../components/contracts.jsx'
import { courierCsv, courierFilter, courierQuery } from '../../contractsLogic.js'
import { downloadText } from '../../download.js'

const DEFAULTS = { region: 0, maxVolume: 0, maxCollateral: 0, maxJumps: 0, minReward: 0 }

export default function ContractCouriers() {
  const nav = useNavigate()
  const [f, setF] = usePersistentState('contracts.couriers', DEFAULTS)
  const set = (k) => (e) => setF({ ...f, [k]: Number(e.target.value) || 0 })
  const query = useMemo(() => courierQuery(f), [f])
  const res = useApi((signal) => api.contracts.opportunities(query, signal), [JSON.stringify(query)])
  const rows = useMemo(() => (res.data?.rows ?? []).filter((o) => courierFilter(o, f)), [res.data, f])
  const loaded = res.data?.rows?.length ?? 0
  const total = res.data?.total ?? 0
  const plot = rows.filter((o) => o.isk_per_jump > 0 && o.volume > 0)

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Courier contracts</h1>
          <p>Public courier contracts with their high-sec route length (ESI /route, “secure”), reward per jump and per m³, and the reward-to-collateral ratio. Routes from or to player structures can&apos;t be resolved without login and show no jump count.</p>
        </div>
        <button type="button" disabled={!rows.length} onClick={() => downloadText('courier-opportunities.csv', courierCsv(rows))}>Export CSV</button>
      </div>
      <Card>
        <div className="controls" style={{ alignItems: 'flex-end' }}>
          <ContractRegionSelect value={f.region} onChange={(v) => setF({ ...f, region: v })} label="Pick-up region" />
          <label className="field">Min reward (M ISK)<input type="number" min="0" value={f.minReward} onChange={set('minReward')} /></label>
          <label className="field">Max collateral (M ISK)<input type="number" min="0" value={f.maxCollateral} onChange={set('maxCollateral')} /></label>
          <label className="field">Max volume (m³)<input type="number" min="0" value={f.maxVolume} onChange={set('maxVolume')} /></label>
          <label className="field">Max jumps<input type="number" min="0" value={f.maxJumps} onChange={set('maxJumps')} /></label>
          <button type="button" className="ghost" onClick={() => setF(DEFAULTS)}>Reset</button>
        </div>
      </Card>
      <ErrorBox error={res.error} />
      {total > loaded && (
        <div className="notice" role="status">
          The API returns at most 2,000 courier contracts per query; {num(loaded)} of {num(total)} matching contracts are loaded and filters apply to those rows. CSV exports the {num(rows.length)} filtered rows currently loaded.
        </div>
      )}
      <div className="grid grid-4">
        <Stat label="Courier contracts" value={num(rows.length)} sub={`of ${num(res.data?.total)} in scanned regions`} />
        <Stat label="Total rewards" value={isk(rows.reduce((s, o) => s + o.reward, 0))} sub={`collateral ${isk(rows.reduce((s, o) => s + o.collateral, 0))}`} />
        <Stat label="Median ISK per jump" value={isk(median(rows.map((o) => o.isk_per_jump).filter(Boolean)))} sub="routes with a known jump count" />
        <Stat label="Median reward / collateral" value={(() => { const m = median(rows.map((o) => o.reward_collateral_pct).filter((x) => x != null)); return m != null ? `${m.toFixed(2)}%` : '—' })()} />
      </div>
      {plot.length > 0 && (
        <Card title="Reward per jump vs cargo" subtitle="Each bubble is a courier contract: volume (x, log) against ISK per jump (y, log). Bubble size is collateral; red means risk 50+. Click to open.">
          <ResponsiveContainer width="100%" height={280}>
            <ScatterChart margin={{ top: 10, right: 16, left: 0, bottom: 0 }}>
              <CartesianGrid stroke="var(--border)" />
              <XAxis type="number" dataKey="volume" name="m³" scale="log" domain={['auto', 'auto']} tickFormatter={(v) => num(v)} stroke="var(--text-muted)" fontSize={11} />
              <YAxis type="number" dataKey="isk_per_jump" name="ISK/jump" scale="log" domain={['auto', 'auto']} tickFormatter={(v) => isk(v, 0)} stroke="var(--text-muted)" fontSize={11} width={52} />
              <ZAxis type="number" dataKey="collateral" range={[20, 260]} />
              <Tooltip cursor={{ strokeDasharray: '3 3' }} content={({ active, payload }) => active && payload?.length ? (
                <div className="tt">
                  <div className="tt-title">{payload[0].payload.start_name?.split(' - ')[0]} → {payload[0].payload.end_name?.split(' - ')[0]}</div>
                  <div className="tt-row"><span>Reward</span><b>{isk(payload[0].payload.reward)}</b></div>
                  <div className="tt-row"><span>Jumps</span><b>{payload[0].payload.jumps}</b></div>
                  <div className="tt-row"><span>ISK/jump</span><b>{isk(payload[0].payload.isk_per_jump)}</b></div>
                  <div className="tt-row"><span>Volume</span><b>{num(payload[0].payload.volume)} m³</b></div>
                  <div className="tt-row"><span>Collateral</span><b>{isk(payload[0].payload.collateral)}</b></div>
                </div>
              ) : null} />
              <Scatter data={plot} isAnimationActive={false} onClick={(p) => p?.contract_id && nav(`/contracts/${p.contract_id}`)} style={{ cursor: 'pointer' }}>
                {plot.map((o) => <Cell key={o.contract_id} fill={o.risk >= 50 ? 'var(--bad)' : 'var(--series-2)'} fillOpacity={0.7} />)}
              </Scatter>
            </ScatterChart>
          </ResponsiveContainer>
        </Card>
      )}
      <Card title="Courier contracts">
        {res.loading && !res.data ? <Loading /> : (
          <SortTable rows={rows} rowKey={(o) => o.contract_id} initialSort="isk_per_jump" pageSize={100}
            filterKey={(o) => `${o.start_name} ${o.end_name} ${o.region_name}`} filterPlaceholder="Filter by station or region…"
            columns={[
              { key: 'route', label: 'Route', value: (o) => o.start_name ?? '', render: (o) => <ContractName o={o} />, className: 'name' },
              { key: 'jumps', label: 'Jumps', num: true, render: (o) => o.jumps ?? '—' },
              { key: 'reward', label: 'Reward', num: true, render: (o) => <Price value={o.reward} /> },
              { key: 'collateral', label: 'Collateral', num: true, render: (o) => isk(o.collateral) },
              { key: 'reward_collateral_pct', label: 'Reward/coll.', num: true, render: (o) => (o.reward_collateral_pct != null ? `${o.reward_collateral_pct.toFixed(2)}%` : '—') },
              { key: 'volume', label: 'Volume m³', num: true, render: (o) => num(o.volume) },
              { key: 'isk_per_jump', label: 'ISK/jump', num: true, render: (o) => isk(o.isk_per_jump) },
              { key: 'isk_per_m3', label: 'ISK/m³', num: true, render: (o) => isk(o.isk_per_m3) },
              { key: 'hours_left', label: 'Expires', num: true, render: (o) => hoursLeft(o.hours_left) },
              { key: 'risk', label: 'Risk', num: true, render: (o) => <Meter value={o.risk} invert title={o.warnings?.join('\n')} /> },
              { key: 'tags', label: 'Tags', sortable: false, render: (o) => <Tags tags={o.tags} max={3} /> },
            ]} />
        )}
      </Card>
    </>
  )
}

function median(v) {
  if (!v.length) return null
  const s = [...v].sort((a, b) => a - b)
  const m = s.length >> 1
  return s.length % 2 ? s[m] : (s[m - 1] + s[m]) / 2
}
