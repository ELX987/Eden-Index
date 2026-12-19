// Contract-mode hooks and helpers (components live in components/contracts.jsx).
import { useContractConfigState as useContractConfigStateHook, usePersistentState } from './hooks.js'

// useContractParams keeps the trading assumptions (sell mode, tax, broker fee)
// for every contract page.
export function useContractParams() {
  const [p, setP] = usePersistentState('contracts.params', { mode: 'list', tax: 3.37, broker: 1.5 })
  return [p, setP]
}

export function useContractConfigState() {
  return useContractConfigStateHook()
}

export function useContractConfig() {
  return useContractConfigStateHook().data
}

export function short(name) {
  if (!name) return '?'
  return name.split(' - ')[0]
}

// apiParams turns the persisted params into query parameters.
export const apiParams = (p) => ({ mode: p.mode, tax: p.tax, broker: p.mode === 'list' ? p.broker : undefined })
