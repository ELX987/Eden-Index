import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from './api.js'

// useApi runs an async loader whenever deps change and tracks loading/error.
export function useApi(loader, deps, { pollMs } = {}) {
  const [state, setState] = useState({ data: null, error: null, loading: true })
  const loaderRef = useRef(loader)
  loaderRef.current = loader
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((t) => t + 1), [])

  useEffect(() => {
    let alive = true
    setState((s) => ({ ...s, loading: true, error: null }))
    loaderRef.current()
      .then((data) => alive && setState({ data, error: null, loading: false }))
      .catch((error) => alive && setState((s) => ({ data: s.data, error, loading: false })))
    return () => { alive = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick])

  useEffect(() => {
    if (!pollMs) return
    // Skip polls while the tab is hidden; refresh as soon as it is shown again.
    const id = setInterval(() => { if (!document.hidden) reload() }, pollMs)
    const onShow = () => { if (!document.hidden) reload() }
    document.addEventListener('visibilitychange', onShow)
    return () => { clearInterval(id); document.removeEventListener('visibilitychange', onShow) }
  }, [pollMs, reload])

  return { ...state, reload }
}

let regionsPromise = null
let groupsPromise = null

// Regions and market groups are loaded once and shared across pages.
export function useRegions() {
  const [regions, setRegions] = useState([])
  useEffect(() => {
    regionsPromise ??= api.regions().catch((e) => { regionsPromise = null; throw e })
    regionsPromise.then(setRegions).catch(() => {})
  }, [])
  return regions
}

export function useGroups() {
  const [groups, setGroups] = useState(null)
  useEffect(() => {
    groupsPromise ??= api.groups().catch((e) => { groupsPromise = null; throw e })
    groupsPromise.then(setGroups).catch(() => setGroups([]))
  }, [])
  return groups
}

let hubsPromise = null
export function useHubs() {
  const [hubs, setHubs] = useState([])
  useEffect(() => {
    hubsPromise ??= api.hubs().catch((e) => { hubsPromise = null; throw e })
    hubsPromise.then(setHubs).catch(() => {})
  }, [])
  return hubs
}

export function useMonths() {
  const [months, setMonths] = useState([])
  useEffect(() => { api.months().then(setMonths).catch(() => {}) }, [])
  return months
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
export function useTypeNames(ids) {
  const key = ids.join(',')
  const [names, setNames] = useState(() => pick(ids))
  useEffect(() => {
    const missing = ids.filter((id) => !(id in nameCache))
    if (!missing.length) { setNames(pick(ids)); return }
    api.types(missing).then((list) => {
      for (const t of list) nameCache[t.type_id] = t.name
      setNames(pick(ids))
    }).catch(() => {})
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
