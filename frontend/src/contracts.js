// Contract-mode hooks and helpers (components live in components/contracts.jsx).
import { useEffect, useState } from 'react'
import { api } from './api.js'
import { usePersistentState } from './hooks.js'

// useContractParams keeps the trading assumptions (sell mode, tax, broker fee)
// for every contract page.
export function useContractParams() {
  const [p, setP] = usePersistentState('contracts.params', { mode: 'list', tax: 3.37, broker: 1.5 })
  return [p, setP]
}

let configPromise = null
export function useContractConfig() {
  const [cfg, setCfg] = useState(null)
  useEffect(() => {
    configPromise ??= api.contracts.config().catch((e) => { configPromise = null; throw e })
    configPromise.then(setCfg).catch(() => {})
  }, [])
  return cfg
}

export function short(name) {
  if (!name) return '?'
  return name.split(' - ')[0]
}

// apiParams turns the persisted params into query parameters.
export const apiParams = (p) => ({ mode: p.mode, tax: p.tax, broker: p.mode === 'list' ? p.broker : undefined })
