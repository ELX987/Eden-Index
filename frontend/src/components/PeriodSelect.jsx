import { TRADE_PERIODS } from '../trade.js'

export default function PeriodSelect({ value, onChange }) {
  return (
    <label className="field">Period
      <select value={value} onChange={(e) => onChange(e.target.value)} aria-label="Trade period">
        {TRADE_PERIODS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
      </select>
    </label>
  )
}
