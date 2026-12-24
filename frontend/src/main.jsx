// oxlint-disable react/only-export-components -- entry point, not a component module
import { lazy, StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Route, Routes } from 'react-router-dom'
import './index.css'
import Layout from './components/Layout.jsx'

// Pages are code-split so the first load only pulls what it needs.
const Dashboard = lazy(() => import('./pages/Dashboard.jsx'))
const MarketBrowser = lazy(() => import('./pages/MarketBrowser.jsx'))
const Item = lazy(() => import('./pages/Item.jsx'))
const Compare = lazy(() => import('./pages/Compare.jsx'))
const Heatmap = lazy(() => import('./pages/Heatmap.jsx'))
const Trade = lazy(() => import('./pages/Trade.jsx'))
const CrossMarket = lazy(() => import('./pages/CrossMarket.jsx'))
const Vulnerability = lazy(() => import('./pages/Vulnerability.jsx'))
const Prediction = lazy(() => import('./pages/Prediction.jsx'))
const Regions = lazy(() => import('./pages/Regions.jsx'))
const Region = lazy(() => import('./pages/Region.jsx'))
const Watchlist = lazy(() => import('./pages/Watchlist.jsx'))
const Alerts = lazy(() => import('./pages/Alerts.jsx'))
const Appraisal = lazy(() => import('./pages/Appraisal.jsx'))
const Status = lazy(() => import('./pages/Status.jsx'))
const Economics = lazy(() => import('./pages/Economics.jsx'))
const About = lazy(() => import('./pages/About.jsx'))
const Admin = lazy(() => import('./pages/Admin.jsx'))
const NotFound = lazy(() => import('./pages/NotFound.jsx'))
const ContractOverview = lazy(() => import('./pages/contracts/Overview.jsx'))
const ContractOpportunities = lazy(() => import('./pages/contracts/Opportunities.jsx'))
const ContractDetail = lazy(() => import('./pages/contracts/Detail.jsx'))
const ContractItems = lazy(() => import('./pages/contracts/Items.jsx'))
const ContractLiquidity = lazy(() => import('./pages/contracts/Liquidity.jsx'))
const ContractCouriers = lazy(() => import('./pages/contracts/Couriers.jsx'))
const IndustryOverview = lazy(() => import('./pages/industry/Overview.jsx'))
const IndustryCalculator = lazy(() => import('./pages/industry/Calculator.jsx'))
const IndustryOpportunities = lazy(() => import('./pages/industry/Opportunities.jsx'))
const IndustryBlueprints = lazy(() => import('./pages/industry/Blueprints.jsx'))
const IndustryPlans = lazy(() => import('./pages/industry/Plans.jsx'))
const CombatOverview = lazy(() => import('./pages/combat/Overview.jsx'))
const CombatBattles = lazy(() => import('./pages/combat/Battles.jsx'))
const CombatBattle = lazy(() => import('./pages/combat/Battle.jsx'))
const CombatImport = lazy(() => import('./pages/combat/Import.jsx'))
const CombatSystem = lazy(() => import('./pages/combat/System.jsx'))

createRoot(document.getElementById('root')).render(
  <StrictMode>
    <BrowserRouter>
      <Routes>
        <Route element={<Layout />}>
          <Route index element={<Dashboard />} />
          <Route path="market" element={<MarketBrowser />} />
          <Route path="market/:groupId" element={<MarketBrowser />} />
          <Route path="item/:id" element={<Item />} />
          <Route path="compare" element={<Compare />} />
          <Route path="heatmap" element={<Heatmap />} />
          <Route path="trade" element={<Trade />} />
          <Route path="cross-market" element={<CrossMarket />} />
          <Route path="vulnerability" element={<Vulnerability />} />
          <Route path="vulnerability/:id" element={<Vulnerability />} />
          <Route path="prediction" element={<Prediction />} />
          <Route path="prediction/:typeId/:regionId" element={<Prediction />} />
          <Route path="regions" element={<Regions />} />
          <Route path="regions/:id" element={<Region />} />
          <Route path="watchlist" element={<Watchlist />} />
          <Route path="alerts" element={<Alerts />} />
          <Route path="appraisal" element={<Appraisal />} />
          <Route path="status" element={<Status />} />
          <Route path="economics" element={<Economics />} />
          <Route path="economics/:section" element={<Economics />} />
          <Route path="about" element={<About />} />
          <Route path="admin" element={<Admin />} />
          <Route path="contracts" element={<ContractOverview />} />
          <Route path="contracts/opportunities" element={<ContractOpportunities />} />
          <Route path="contracts/items" element={<ContractItems />} />
          <Route path="contracts/liquidity" element={<ContractLiquidity />} />
          <Route path="contracts/couriers" element={<ContractCouriers />} />
          <Route path="contracts/status" element={<Status />} />
          <Route path="contracts/:id" element={<ContractDetail />} />
          <Route path="industry" element={<IndustryOverview />} />
          <Route path="industry/calculator" element={<IndustryCalculator />} />
          <Route path="industry/calculator/:typeId" element={<IndustryCalculator />} />
          <Route path="industry/opportunities" element={<IndustryOpportunities />} />
          <Route path="industry/blueprints" element={<IndustryBlueprints />} />
          <Route path="industry/plans" element={<IndustryPlans />} />
          <Route path="combat" element={<CombatOverview />} />
          <Route path="combat/battles" element={<CombatBattles />} />
          <Route path="combat/battles/:id" element={<CombatBattle />} />
          <Route path="combat/import" element={<CombatImport />} />
          <Route path="combat/systems/:id" element={<CombatSystem />} />
          <Route path="*" element={<NotFound />} />
        </Route>
      </Routes>
    </BrowserRouter>
  </StrictMode>,
)
