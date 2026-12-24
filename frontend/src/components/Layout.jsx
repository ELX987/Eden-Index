import { Suspense, useEffect, useState } from 'react'
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import ErrorBoundary from './ErrorBoundary.jsx'
import TypeSearch from './TypeSearch.jsx'
import { api, localStorageGet, localStorageSet } from '../api.js'
import { useAdmin, useApi, useSharedLoaderErrors } from '../hooks.js'
import { checkLocalAlerts } from '../alertCheck.js'
import { ago } from '../format.js'
import { Loading, Toaster } from './ui.jsx'

const NAV = [
  ['Analysis', [
    ['/', 'Dashboard', 'M3 12l9-8 9 8M5 10v10h14V10'],
    ['/market', 'Market Browser', 'M4 6h16M4 12h16M4 18h10'],
    ['/compare', 'Regional Compare', 'M4 20V10M10 20V4M16 20v-8M22 20H2'],
    ['/heatmap', 'Divergence Heatmap', 'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z'],
    ['/trade', 'Trade Routes', 'M4 7h13l-3-3M20 17H7l3 3'],
    ['/cross-market', 'Cross-Market Gaps', 'M3 6h18M3 12h18M3 18h10M15 15l3 3-3 3'],
    ['/vulnerability', 'System Threat', 'M12 3l8 3v6c0 5-3.5 8.5-8 10-4.5-1.5-8-5-8-10V6z'],
    ['/regions', 'Regions', 'M12 2a10 10 0 100 20 10 10 0 000-20zM2 12h20M12 2c3 3 3 17 0 20M12 2c-3 3-3 17 0 20'],
  ]],
  ['Economics', [
    ['/economics', 'Economy Overview', 'M3 3v18h18M7 15l4-4 3 3 5-6'],
    ['/economics/mining', 'Mining', 'M14 4l6 6M4 20l9-9M12 6l6 6-3 3-6-6z'],
    ['/economics/destruction', 'Destruction', 'M12 2l2.5 6.5L21 9l-5 4.5L17.5 21 12 17l-5.5 4L8 13.5 3 9l6.5-.5z'],
    ['/economics/sinks', 'Sinks & Faucets', 'M12 3v12M7 10l5 5 5-5M5 21h14'],
    ['/economics/indices', 'Price Indices', 'M4 19h16M6 15l4-6 4 3 4-7'],
    ['/economics/regions', 'Regional Figures', 'M4 6h16M4 12h16M4 18h16M9 6v12'],
  ]],
  ['Industry', [
    ['/industry', 'Industry Overview', 'M3 20h18M5 20V9l7-5 7 5v11M9 20v-6h6v6'],
    ['/industry/calculator', 'Cost Calculator', 'M6 3h12v18H6zM9 7h6M9 11h2M13 11h2M9 15h2M13 15h2'],
    ['/industry/opportunities', 'Margins & Opportunities', 'M4 19V5M4 19h16M8 15l3-4 3 2 4-6'],
    ['/industry/blueprints', 'Blueprints & BPCs', 'M6 3h9l4 4v14H6zM15 3v5h4M9 13h6M9 17h6'],
    ['/industry/plans', 'Plans', 'M4 5h16v15H4zM8 3v4M16 3v4M8 11h8M8 15h5'],
  ]],
  ['Combat', [
    ['/combat', 'Combat Overview', 'M12 2l3 7h7l-5.5 4 2 7L12 16l-6.5 4 2-7L2 9h7z'],
    ['/combat/battles', 'Battles', 'M4 6h16M4 12h16M4 18h10M18 16l2 2-2 2'],
    ['/combat/import', 'Battle Import', 'M12 3v12M7 10l5 5 5-5M5 21h14'],
  ]],
  ['Tools', [
    ['/appraisal', 'Appraisal', 'M9 4h6l1 3H8zM6 7h12v13H6zM9 12h6M9 16h4'],
    ['/prediction', 'Price Forecast', 'M3 17l6-6 4 4 8-8M14 7h7v7'],
    ['/watchlist', 'Watchlist', 'M12 17l-5 3 1-6-4-4 6-1 2-5 2 5 6 1-4 4 1 6z'],
    ['/alerts', 'Price Alerts', 'M6 8a6 6 0 0112 0c0 7 3 9 3 9H3s3-2 3-9M10 21h4'],
    ['/status', 'Data Sources', 'M4 6h16v4H4zM4 14h16v4H4zM7 8h.01M7 16h.01'],
    ['/about', 'About', 'M12 2a10 10 0 100 20 10 10 0 000-20zM12 11v6M12 7h.01'],
  ]],
]

const ADMIN_LINK = ['/admin', 'Admin Panel', 'M12 2l8 4v6c0 5-3.5 9-8 10-4.5-1-8-5-8-10V6z']

const CONTRACT_NAV = [
  ['Contracts', [
    ['/contracts', 'Overview', 'M12 2a10 10 0 100 20 10 10 0 000-20zM12 6v6l4 2'],
    ['/contracts/opportunities', 'Opportunities', 'M3 17l6-6 4 4 8-8M15 7h6v6'],
    ['/contracts/items', 'Items vs Market', 'M4 6h16M4 12h16M4 18h10M18 16l2 2-2 2'],
    ['/contracts/liquidity', 'Time to Liquidate', 'M12 8v4l3 3M3 12a9 9 0 1018 0 9 9 0 00-18 0'],
    ['/contracts/couriers', 'Courier Contracts', 'M3 7h11v9H3zM14 10h4l3 3v3h-7M7 19a2 2 0 100-4 2 2 0 000 4zM17 19a2 2 0 100-4 2 2 0 000 4z'],
  ]],
  ['Tools', [
    ['/contracts/status', 'Data Sources', 'M4 6h16v4H4zM4 14h16v4H4zM7 8h.01M7 16h.01'],
    ['/about', 'About', 'M12 2a10 10 0 100 20 10 10 0 000-20zM12 11v6M12 7h.01'],
  ]],
]

// Mode is derived from the URL: everything under /contracts is contract mode.
const isContractPath = (p) => p === '/contracts' || p.startsWith('/contracts/')

// ModeSwitch slides between the market and contract halves of the app,
// returning to the last page visited in the other mode.
function ModeSwitch({ contracts }) {
  const nav = useNavigate()
  const flip = () => nav(localStorageGet(`eden.lastPath.${contracts ? 'market' : 'contracts'}`) ?? (contracts ? '/' : '/contracts'))
  return (
    <button type="button" role="switch" aria-checked={contracts} className="mode-switch" onClick={flip}
      aria-label={contracts ? 'Contract mode on: switch to markets' : 'Market mode on: switch to contracts'}
      title="Switch between market and contract analysis">
      <span className="thumb" />
      <span className={`lbl ${contracts ? '' : 'on'}`}>Markets</span>
      <span className={`lbl ${contracts ? 'on' : ''}`}>Contracts</span>
    </button>
  )
}

function Icon({ d }) {
  return <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={d} /></svg>
}

export default function Layout() {
  const [open, setOpen] = useState(false)
  const [compact, setCompact] = useState(() => typeof window !== 'undefined' && window.matchMedia('(max-width: 860px)').matches)
  const { pathname, search } = useLocation()
  const contracts = isContractPath(pathname)
  const st = useApi(() => api.status(), [], { pollMs: 30000 })
  const status = st.data
  const offline = !!st.error && (!st.error.status || st.error.status >= 500)
  const sharedErrors = useSharedLoaderErrors()
  useEffect(() => {
    document.documentElement.dataset.mode = contracts ? 'contracts' : 'market'
    localStorageSet(`eden.lastPath.${contracts ? 'contracts' : 'market'}`, pathname + search)
  }, [contracts, pathname, search])
  useEffect(() => {
    const mq = window.matchMedia('(max-width: 860px)')
    const on = () => setCompact(mq.matches)
    on()
    mq.addEventListener?.('change', on)
    return () => mq.removeEventListener?.('change', on)
  }, [])
  // Price alerts live in this browser, so they are checked while a tab is open.
  useEffect(() => {
    const run = () => { if (!document.hidden) checkLocalAlerts().catch(() => {}) }
    const first = setTimeout(run, 5000)
    const id = setInterval(run, 10 * 60 * 1000)
    return () => { clearTimeout(first); clearInterval(id) }
  }, [])
  const { admin } = useAdmin()
  useEffect(() => {
    if (!open) return
    const onKey = (e) => e.key === 'Escape' && setOpen(false)
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open])
  const snap = status?.last_success?.snapshots
  const running = status?.jobs?.filter((j) => j.running) ?? []

  return (
    <div className="app">
      <a className="skip-link" href="#main">Skip to content</a>
      <aside className={`sidebar ${open ? 'open' : ''}`} id="main-nav" aria-label="Main navigation" aria-hidden={compact && !open ? true : undefined} inert={compact && !open}>
        <div className="brand">
          <img src="/favicon.svg" width="30" height="30" alt="" />
          <div>
            <div className="brand-name">Eden<span>Index</span></div>
            <small>{contracts ? 'Public contract radar' : 'New Eden market intelligence'}</small>
          </div>
        </div>
        <ModeSwitch contracts={contracts} />
        <nav>
          {(contracts ? CONTRACT_NAV : NAV).map(([section, links]) => [section, section === 'Tools' && admin ? [...links, ADMIN_LINK] : links]).map(([section, links]) => (
            <div key={section}>
              <div className="nav-section">{section}</div>
              {links.map(([to, label, d]) => (
                <NavLink key={to} to={to} end={to === '/' || to === '/contracts' || to === '/economics' || to === '/industry' || to === '/combat'} onClick={() => setOpen(false)} className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
                  <Icon d={d} /> {label}
                </NavLink>
              ))}
            </div>
          ))}
        </nav>
        <div className="sidebar-foot">
          {running.length > 0 && <div><span className="spinner" /> {running.map((j) => j.name).join(', ')} running</div>}
          <div>Order books: {snap ? ago(snap.finished_at) : 'not yet loaded'}</div>
          {status?.tranquility && <div>Tranquility: {status.tranquility.players.toLocaleString()} pilots online</div>}
          <div style={{ marginTop: 8 }}>Data from the EVE Swagger Interface. EVE Online © Fenris Creations (FC) and CCP hf. Eden Index is open source (MIT).</div>
          <div style={{ marginTop: 4 }}><NavLink to="/about">About</NavLink> · <NavLink to="/admin">{admin ? 'Admin' : 'Admin login'}</NavLink></div>
        </div>
      </aside>
      {open && <button type="button" className="backdrop" aria-label="Close navigation" onClick={() => setOpen(false)} />}
      <div className="main">
        <header className="topbar">
          <button type="button" className="menu-btn ghost" onClick={() => setOpen(!open)} aria-label="Menu" aria-expanded={open} aria-controls="main-nav">☰</button>
          <TypeSearch hotkey />
          <ModeSwitch contracts={contracts} />
        </header>
        <main className="content" id="main">
          {sharedErrors.length > 0 && (
            <div className="notice error" role="alert">
              Some shared data could not be loaded ({sharedErrors.map((e) => e.key).join(', ')}): {sharedErrors[0].error?.message}{sharedErrors[0].error?.stale ? ' Showing previously loaded data.' : ''}
              {sharedErrors.some((e) => e.reload) && (
                <button type="button" className="ghost small" style={{ marginLeft: 8 }}
                  onClick={() => sharedErrors.forEach((e) => e.reload?.())}>Retry</button>
              )}
            </div>
          )}
          {offline && (
            <div className="notice error" role="alert">
              Can&apos;t reach the Eden Index server. Data on this page may be stale; it will reconnect automatically.
            </div>
          )}
          <ErrorBoundary key={pathname}>
            <Suspense fallback={<Loading />}>
              <Outlet />
            </Suspense>
          </ErrorBoundary>
        </main>
      </div>
      <Toaster />
    </div>
  )
}
