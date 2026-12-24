import { useMemo } from 'react'
import { api, csvUrl } from '../../api.js'
import { useApi, usePersistentState } from '../../hooks.js'
import { isk, num } from '../../format.js'
import { Card, ErrorBox, Loading, Seg } from '../../components/ui.jsx'
import { ContractRegionSelect, OpportunityTable, ParamsBar } from '../../components/contracts.jsx'
import { apiParams, useContractParams } from '../../contracts.js'
import { OPPORTUNITY_SORTS, opportunitySort, opportunitySortForColumn } from '../../contractsLogic.js'

const DEFAULTS = { region: 0, type: 'item_exchange,auction', minProfit: 1e6, minMargin: 5, maxTTL: 30, maxRisk: 60, maxCost: 0, q: '', sort: 'score' }

// parseISK accepts plain numbers and k/m/b suffixes ("250m", "1.5b").
function parseISK(s) {
  const m = String(s).trim().toLowerCase().replace(/[, ]/g, '').match(/^(-?\d*\.?\d+)([kmbt]?)$/)
  if (!m) return null
  return Number(m[1]) * { '': 1, k: 1e3, m: 1e6, b: 1e9, t: 1e12 }[m[2]]
}

export default function ContractOpportunities() {
  const [params, setParams] = useContractParams()
  const [f, setF] = usePersistentState('contracts.filters', DEFAULTS)
  const set = (k) => (v) => setF({ ...f, [k]: v })
  const query = {
    ...apiParams(params), region: f.region || undefined, type: f.type, min_profit: f.minProfit || undefined, min_margin: f.minMargin || undefined,
    max_ttl: f.maxTTL || undefined, max_risk: f.maxRisk || undefined, max_cost: f.maxCost || undefined, q: f.q || undefined, sort: f.sort, limit: 1000,
  }
  const opp = useApi((signal) => api.contracts.opportunities(query, signal), [JSON.stringify(query)])
  const rows = opp.data?.rows ?? []
  const sortMap = useMemo(() => Object.fromEntries(OPPORTUNITY_SORTS.map((s) => [s.column, s.value])), [])
  const sortInfo = opportunitySort(f.sort)
  const onSortChange = (column) => {
    const next = opportunitySortForColumn(column)
    if (next && next !== f.sort) setF({ ...f, sort: next })
  }

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Contract opportunities</h1>
          <p>Item exchanges and auctions whose items are worth more at Jita than the asking price, after sales tax{params.mode === 'list' ? ' and broker fee' : ''}. Time to sell assumes you capture a fifth of Jita&apos;s daily volume; “Profit @1σ” subtracts a one-sigma price drop over that time. Canonical Jita value excludes blueprint copies; modelled BPC value, when available, is shown separately and is not a market quote.</p>
        </div>
        <a className="btn-link" href={csvUrl('/contracts/opportunities', query)} download>Export CSV</a>
      </div>

      <Card>
        <div className="controls" style={{ alignItems: 'flex-end' }}>
          <ContractRegionSelect value={f.region} onChange={set('region')} />
          <div className="field"><span>Contract type</span>
            <Seg value={f.type} onChange={set('type')} options={[['item_exchange,auction', 'Both'], ['item_exchange', 'Item exchange'], ['auction', 'Auctions']]} />
          </div>
          <ISKField label="Min net profit" value={f.minProfit} onChange={set('minProfit')} />
          <NumField label="Min margin %" value={f.minMargin} onChange={set('minMargin')} />
          <NumField label="Max days to sell" value={f.maxTTL} onChange={set('maxTTL')} title="0 = any" />
          <NumField label="Max risk" value={f.maxRisk} onChange={set('maxRisk')} title="0-100, 0 = any" />
          <ISKField label="Max cost" value={f.maxCost} onChange={set('maxCost')} />
          <label className="field">Sort
            <select value={f.sort} onChange={(e) => set('sort')(e.target.value)}>
              {OPPORTUNITY_SORTS.map((s) => <option key={s.value} value={s.value}>{s.label}</option>)}
            </select>
          </label>
          <label className="field">Search
            <input type="search" value={f.q} onChange={(e) => set('q')(e.target.value)} placeholder="Item, title, region…" style={{ width: 180 }} />
          </label>
          <button type="button" className="ghost" onClick={() => setF(DEFAULTS)}>Reset</button>
        </div>
        <div style={{ marginTop: 12 }}><ParamsBar params={params} onChange={setParams} /></div>
        {rows.some((o) => o?.bpc_modelled_value != null) && (
          <div className="small muted" style={{ marginTop: 8 }}>
            BPC modelled values and with-BPC totals are modelled estimates shown in extra columns; they are excluded from the canonical Jita value and are not market quotes.
          </div>
        )}
      </Card>

      <ErrorBox error={opp.error} />
      <Card title={opp.data ? `${num(opp.data.total)} contracts` : 'Contracts'}
        subtitle={opp.data ? `${rows.length < opp.data.total ? `Showing the first ${rows.length}. ` : ''}Total net profit ${isk(rows.reduce((s, o) => s + Math.max(o.net_profit ?? 0, 0), 0))} ISK.` : ''}>
        {opp.loading && !opp.data ? <Loading /> : (
          <OpportunityTable rows={rows} sortKey={sortInfo.column} sortDir={sortInfo.dir}
            onSortChange={onSortChange} serverSortMap={sortMap} />
        )}
      </Card>
    </>
  )
}

function NumField({ label, value, onChange, title }) {
  return (
    <label className="field" title={title}>{label}
      <input type="number" min="0" value={value} onChange={(e) => onChange(Number(e.target.value) || 0)} style={{ width: 90 }} />
    </label>
  )
}

function ISKField({ label, value, onChange }) {
  return (
    <label className="field" title="Accepts 500k, 250m, 1.5b">{label}
      <input key={value} defaultValue={value ? isk(value, 1).replace('.0', '') : ''} placeholder="any" style={{ width: 90 }}
        onBlur={(e) => { const v = e.target.value.trim() === '' ? 0 : parseISK(e.target.value); if (v !== null) onChange(v) }}
        onKeyDown={(e) => e.key === 'Enter' && e.currentTarget.blur()} />
    </label>
  )
}
