import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from './api.js'

// useApi runs an async loader whenever deps change and tracks loading/error.
// Polls pause while the tab is hidden, skip while a request is in flight and
// honour a server Retry-After backoff. Stale data stays visible with an error.
export function useApi(loader, deps, { pollMs } = {}) {
  const [state, setState] = useState({ data: null, error: null, loading: true, updatedAt: null, stale: false })
  const loaderRef = useRef(loader)
  loaderRef.current = loader
  const seqRef = useRef(0)
  const abortRef = useRef(null)
  const inFlightRef = useRef(false)
  const retryTimerRef = useRef(null)
  const mountedRef = useRef(true)
  const runRef = useRef(null)

  const run = useCallback(() => {
    seqRef.current += 1
    const seq = seqRef.current
    abortRef.current?.abort()
    const ctrl = new AbortController()
    abortRef.current = ctrl
    inFlightRef.current = true
    if (retryTimerRef.current) {
      clearTimeout(retryTimerRef.current)
      retryTimerRef.current = null
    }
    setState((s) => ({ ...s, loading: true, error: null }))
    Promise.resolve()
      .then(() => loaderRef.current(ctrl.signal))
      .then((data) => {
        if (seq !== seqRef.current || !mountedRef.current) return
        inFlightRef.current = false
        if (abortRef.current === ctrl) abortRef.current = null
        setState({ data, error: null, loading: false, updatedAt: Date.now(), stale: false })
      })
      .catch((error) => {
        if (seq !== seqRef.current || !mountedRef.current) return
        if (error?.name === 'AbortError') return
        inFlightRef.current = false
        if (abortRef.current === ctrl) abortRef.current = null
        setState((s) => {
          const stale = s.data != null
          if (error && typeof error === 'object') {
            try { error.stale = stale } catch { /* frozen error */ }
          }
          return { data: s.data, error, loading: false, updatedAt: s.updatedAt, stale }
        })
        if (Number.isFinite(error?.retryAfterMs)) {
          const wait = Math.min(Math.max(error.retryAfterMs, 1000), 120000)
          retryTimerRef.current = setTimeout(() => {
            retryTimerRef.current = null
            if (!document.hidden && !inFlightRef.current) runRef.current?.()
          }, wait)
        }
      })
  }, [])
  runRef.current = run
  const reload = useCallback(() => runRef.current?.(), [])

  useEffect(() => {
    runRef.current?.()
    return () => {
      seqRef.current += 1
      abortRef.current?.abort()
      abortRef.current = null
      inFlightRef.current = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps])

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      abortRef.current?.abort()
      if (retryTimerRef.current) clearTimeout(retryTimerRef.current)
    }
  }, [])

  useEffect(() => {
    if (!pollMs) return
    const id = setInterval(() => { if (!document.hidden && !inFlightRef.current) runRef.current?.() }, pollMs)
    const onShow = () => { if (!document.hidden && !inFlightRef.current) runRef.current?.() }
    document.addEventListener('visibilitychange', onShow)
    return () => { clearInterval(id); document.removeEventListener('visibilitychange', onShow) }
  }, [pollMs])

  return { ...state, reload }
}

// ---------------------------------------------------------------------------
// Shared loaders (regions, groups, hubs, months, contract config). Errors are
// kept alongside the data so pages can show a retryable error instead of an
// empty list, and old pages keep their array/null return values.

const sharedDefs = {
  regions: { initial: [], load: () => api.regions() },
  groups: { initial: null, load: () => api.groups() },
  hubs: { initial: [], load: () => api.hubs() },
  months: { initial: [], load: () => api.months() },
  contractConfig: { initial: null, load: () => api.contracts.config() },
}
const sharedState = {}

function hasData(data) {
  return Array.isArray(data) ? data.length > 0 : data != null
}

function sharedEntry(key) {
  if (!sharedState[key]) {
    sharedState[key] = {
      data: sharedDefs[key].initial,
      error: null,
      loading: false,
      started: false,
      promise: null,
      updatedAt: null,
      seq: 0,
      listeners: new Set(),
    }
  }
  return sharedState[key]
}

function notifyShared(key) {
  for (const fn of sharedEntry(key).listeners) fn()
}

function loadShared(key, force = false) {
  const s = sharedEntry(key)
  if (!force && s.started) return s.promise ?? Promise.resolve(s.data)
  const gen = ++s.seq
  s.started = true
  s.loading = true
  s.error = null
  notifyShared(key)
  const p = Promise.resolve()
    .then(() => sharedDefs[key].load())
    .then((data) => {
      if (gen !== s.seq) return data
      s.promise = null
      s.data = data
      s.error = null
      s.loading = false
      s.updatedAt = Date.now()
      notifyShared(key)
      return data
    }, (err) => {
      if (gen !== s.seq) return null
      s.promise = null
      s.error = err
      s.loading = false
      if (err && typeof err === 'object') {
        try { err.stale = hasData(s.data) } catch { /* frozen error */ }
      }
      notifyShared(key)
      return null
    })
  s.promise = p
  return p
}

function useShared(key) {
  const [, setTick] = useState(0)
  useEffect(() => {
    const s = sharedEntry(key)
    const listener = () => setTick((t) => t + 1)
    s.listeners.add(listener)
    loadShared(key)
    return () => { s.listeners.delete(listener) }
  }, [key])
  const s = sharedEntry(key)
  const reload = () => loadShared(key, true)
  return { data: s.data, error: s.error, loading: s.loading, updatedAt: s.updatedAt, stale: !!(s.error && hasData(s.data)), reload }
}

export function useRegionsState() { return useShared('regions') }
export function useGroupsState() { return useShared('groups') }
export function useHubsState() { return useShared('hubs') }
export function useMonthsState() { return useShared('months') }
export function useContractConfigState() { return useShared('contractConfig') }

export function useRegions() { return useShared('regions').data ?? [] }
export function useGroups() { return useShared('groups').data }
export function useHubs() { return useShared('hubs').data ?? [] }
export function useMonths() { return useShared('months').data ?? [] }
export function useContractConfig() { return useShared('contractConfig').data }

// useSharedLoaderErrors subscribes to errors from shared loaders for a global
// error banner with retry. It does not trigger any loads itself.
export function useSharedLoaderErrors() {
  const [, setTick] = useState(0)
  useEffect(() => {
    const tick = () => setTick((t) => t + 1)
    const keys = Object.keys(sharedDefs)
    for (const k of keys) sharedEntry(k).listeners.add(tick)
    nameErrorListeners.add(tick)
    return () => {
      for (const k of keys) sharedEntry(k).listeners.delete(tick)
      nameErrorListeners.delete(tick)
    }
  }, [])
  const keys = Object.keys(sharedDefs)
  const out = keys.filter((k) => sharedEntry(k).error).map((k) => ({
    key: k,
    error: sharedEntry(k).error,
    reload: () => loadShared(k, true),
  }))
  const nameErr = nameError
  if (nameErr) out.push({ key: 'typeNames', error: nameErr, reload: null })
  return out
}

// usePersistentState keeps a small UI preference in localStorage.
export function usePersistentState(key, initial) {
  const [v, setV] = useState(() => {
    try {
      const raw = localStorage.getItem('eden.' + key)
      return raw == null ? initial : JSON.parse(raw)
    } catch { return initial }
  })
  useEffect(() => {
    try { localStorage.setItem('eden.' + key, JSON.stringify(v)) } catch { /* ignore */ }
  }, [key, v])
  return [v, setV]
}

// useTypeNames resolves type names for a list of ids (cached per session).
const nameCache = {}
let nameError = null
const nameErrorListeners = new Set()
function setNameError(err) {
  if (nameError === err) return
  nameError = err
  for (const fn of nameErrorListeners) fn()
}
export function useTypeNames(ids) {
  const key = ids.join(',')
  const [names, setNames] = useState(() => pick(ids))
  useEffect(() => {
    let alive = true
    const missing = ids.filter((id) => !(id in nameCache))
    if (!missing.length) { setNames(pick(ids)); return }
    api.types(missing).then((list) => {
      if (!alive) return
      for (const t of list) nameCache[t.type_id] = t.name
      setNameError(null)
      setNames(pick(ids))
    }).catch((err) => { if (alive) setNameError(err) })
    return () => { alive = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key])
  return names
}
function pick(ids) {
  const m = {}
  for (const id of ids) if (nameCache[id]) m[id] = nameCache[id]
  return m
}

// Recently viewed items, kept in this browser only.
const RECENT_KEY = 'eden.recent'
const RECENT_MAX = 12
function readRecent() {
  try { return JSON.parse(localStorage.getItem(RECENT_KEY)) ?? [] } catch { return [] }
}
export function pushRecentItem(typeId, name) {
  if (!typeId || !name) return
  const list = [{ type_id: typeId, name }, ...readRecent().filter((r) => r.type_id !== typeId)].slice(0, RECENT_MAX)
  try { localStorage.setItem(RECENT_KEY, JSON.stringify(list)) } catch { /* storage unavailable */ }
  window.dispatchEvent(new Event('eden-recent'))
}
export function useRecentItems() {
  const [list, setList] = useState(readRecent)
  useEffect(() => {
    const on = () => setList(readRecent())
    window.addEventListener('eden-recent', on)
    window.addEventListener('storage', on)
    return () => { window.removeEventListener('eden-recent', on); window.removeEventListener('storage', on) }
  }, [])
  return list
}

// useAdmin tracks whether this browser holds an admin session (an HttpOnly
// cookie the page cannot read, so the server is asked).
let adminState = null
const adminListeners = new Set()
function setAdminState(v) {
  adminState = v
  for (const fn of adminListeners) fn(v)
}
export function refreshAdmin() {
  return api.admin.session().then((s) => setAdminState(s), () => setAdminState({ admin: false }))
}
export function useAdmin() {
  const [s, setS] = useState(adminState)
  useEffect(() => {
    adminListeners.add(setS)
    if (adminState == null) refreshAdmin()
    return () => adminListeners.delete(setS)
  }, [])
  return { admin: !!s?.admin, user: s?.user, checked: s != null, refresh: refreshAdmin, set: setAdminState }
}
