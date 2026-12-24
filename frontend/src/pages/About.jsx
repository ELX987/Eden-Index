import { Link } from 'react-router-dom'
import { Card } from '../components/ui.jsx'

const CHARACTER_ID = 2112358875
const EVEWHO = `https://evewho.com/character/${CHARACTER_ID}`
const PORTRAIT = `https://images.evetech.net/characters/${CHARACTER_ID}/portrait?size=256`

const GOALS = [
  ['See the whole market, not just Jita', 'Every region with a public market is indexed: empire, NPC and sovereign nullsec, Pochven, Zarzakh and wormhole space, plus the global PLEX market.'],
  ['Make price differences obvious', 'The Eden Index puts a single number on how expensive each region is compared with Jita, so haulers and buyers can see where to buy and where to sell.'],
  ['Track the economy over time', 'Month-over-month price movement, regional trade totals, public contracts and Fenris Creations’ Monthly Economic Report sit side by side so long-term trends are easy to read.'],
  ['Plan builds with transparent assumptions', 'Industry Intelligence turns the public static data export and live order books into cost, fee, time, invention, margin and plan estimates with every assumption exposed.'],
  ['Put battles in economic context', 'Combat Intelligence values public killmails with our own market data, deduplicates them into canonical battles and scores their regional economic impact with every component explained.'],
  ['Stay public, free and lightweight', 'Only public data is used. No logins, ads or tracking, and the code is open source so anyone can run their own copy.'],
]

const FEATURES = [
  ['Dashboard', '/', 'Customisable bubbles for the Eden Index, Jita basket inflation, biggest movers and the trade hub board.'],
  ['Market Browser', '/market', 'The full market group tree with live prices, Jita comparison and month-over-month change in any region.'],
  ['Regional Compare', '/compare', 'Several items side by side across chosen regions: price matrix, relative-price chart and monthly trend.'],
  ['Divergence Heatmap', '/heatmap', 'A whole market group against selected regions at once, with a searchable category tree, region visibility controls and an adjustable colour scale.'],
  ['Trade Routes', '/trade', 'Arbitrage between two regions or two hub stations after taxes and fees, with demand caps, jump counts and ISK per m³.'],
  ['Cross-Market Gaps', '/cross-market', 'Region-versus-hub sell-book gaps ranked by profit, liquidity, order depth and confidence.'],
  ['System Threat', '/vulnerability', 'Estimated 0-100 system risk from MER battles, contract activity, regional figures, solar-system security/geometry and optional public Zkillboard activity and hull groups.'],
  ['Price Forecast', '/prediction', 'Damped Holt-trend price forecasts with model intervals, uncapped volume and live cross-region gaps.'],
  ['Regions', '/regions', 'Every market region with live orders, its Eden Index, and ISK, m³ and units traded over a week, month, quarter or year, including the Global PLEX Market and a Non-PLEX trade total.'],
  ['Economics', '/economics', 'MER data: money supply, mining (ore, ice, moon, gas), production, destruction, kills and battles, sinks and faucets, price indices and regional key figures.'],
  ['Appraisal', '/appraisal', 'Paste an inventory, contract or EFT fit to value it at any hub or region, with price scaling, historical value, forecasts, refining and ore/ice/gas compression.'],
  ['Watchlist & alerts', '/watchlist', 'Your own items and price alerts, stored only in your browser, with CSV import to evaluate your own basket.'],
  ['Contracts', '/contracts', 'Public contract valuation and scoring, contract price/liquidity indexes, time-to-liquidate and courier routes (public ESI only).'],
  ['Industry Overview', '/industry', 'SDE and system-index freshness, top margin/ROI/profit opportunities, and entry points to the industry tools.'],
  ['Cost Calculator', '/industry/calculator', 'Direct or recursive build-vs-buy cost tree, material/fee/time/invention breakdown, margin, ROI and ISK per hour for an item and profile.'],
  ['Industry Margins', '/industry/opportunities', 'Ranked manufacturing and reaction margins, ROI and profit per item for a region and profile, with stored daily rankings or on-demand recompute.'],
  ['Blueprints & BPCs', '/industry/blueprints', 'Blueprint details and copy (BPC) valuation with ME/TE, runs, research premium and replacement cost using invention or blueprint market price.'],
  ['Production Plans', '/industry/plans', 'Plan a quantity: job count, build time, aggregated shopping list, budget check and deadline check.'],
  ['Combat Overview', '/combat', 'Battle workspace: recent fights, top regions by destruction, import jobs, insurance freshness and rollup status, fed by automatic daily archive imports and on-demand imports.'],
  ['Battles', '/combat/battles', 'Search and filter canonical battles by region, system, value, impact, confidence and ship class, with valuation and regional context.'],
  ['Battle Import', '/combat/import', 'Daily completed UTC days are imported automatically from zKillboard’s R2Z2 full killmail archive; on-demand Battle Import still accepts ESI/Zkillboard references, ESI-format killmail JSON or a killmail_id,hash CSV, tracked asynchronously with progress and provenance.'],
]

const QA = [
  ['What does Eden Index do?', 'It downloads public market data published by Fenris Creations (FC, formerly CCP) and community mirrors, aggregates it and shows it as comparisons, charts and tables. Regional price levels, month-over-month changes, trade volume, arbitrage routes, contract opportunities, industry costs, system risk and economy-wide statistics are all derived from that data.'],
  ['What doesn’t it do?', 'It never trades, never logs into a game account and has no access to any character, wallet, asset or private data. Forecasts, contract scores and industry costs are estimates built from public snapshots, not financial advice, and Eden Index isn’t affiliated with or endorsed by Fenris Creations or CCP Games. Numbers can be incomplete or out of date.'],
  ['What data does it access?', <>Only public, unauthenticated sources: the <a href="https://developers.eveonline.com/" target="_blank" rel="noreferrer">EVE Swagger Interface (ESI)</a> for regional order books, daily market history, the global PLEX market, market groups, item names, public contracts, public killmails, public insurance prices, industry system cost indices and server status; the public <a href="https://data.everef.net/" target="_blank" rel="noreferrer">EVE Ref</a> mirrors of CCP’s Monthly Economic Report (MER) and static data export (SDE, JSONL archive); and the public <a href="https://zkillboard.com/" target="_blank" rel="noreferrer">Zkillboard</a> stats API for optional system activity and resolving supplied kill/related references, plus Zkillboard’s R2Z2 daily full killmail archive (<a href="https://zkillboard.com/api/docs/" target="_blank" rel="noreferrer">public archive documentation</a>) used by automatic daily combat imports. Item and character images come from FC’s image server.</>],
  ['How is the data collected?', 'A background worker calls public APIs on a schedule: order books hourly, trade history every few hours plus a bounded daily sweep, public contracts every 30 minutes, the static data export weekly, industry system indices and rankings daily, the economic report as it is published, Zkillboard slowly once a day for the highest-scoring systems only, and each completed UTC day’s full killmail archive from Zkillboard R2Z2 for Combat Intelligence. Requests are rate-limited, follow each provider’s cache and error rules, and identify the app with a contact User-Agent. Data is stored in four separate domain databases (market, contracts, industry and combat) to keep write loads isolated; SDE/MER archives can also be loaded from local files by the operator.'],
  ['How are Industry numbers calculated?', 'Industry Intelligence reads recipes, probabilities and times from the public SDE, uses ESI system cost indices and current Eden Index order books, applies the selected ME/TE, skill, structure, rig, implant, fee and tax assumptions, and shows confidence, price sources and warnings. Invention is amortized per successful blueprint copy; blueprint-copy value is a modelled margin capped by replacement cost. Full formulas and limitations are documented in docs/methodology-industry.md in the repository.'],
  ['How does Combat Intelligence value battles?', 'Public killmails — imported automatically each completed UTC day from Zkillboard’s R2Z2 full archive or on demand through Battle Import — are valued item by item against our own regional snapshots first, then monthly averages, The Forge, CCP average/adjusted prices and finally flagged SDE base-price estimates, so coverage and lag are visible. Insurance uses ESI public insurance payouts with an explicit expected-payout assumption. Battles are deduplicated by killmail id and never double counted. Impact is a six-component economic score (scale, rarity, trade absorption, production pressure, strategic share, tempo) with confidence. Full formulas and limitations are in docs/methodology-combat.md in the repository.'],
  ['What do you store about me?', 'No server-side visitor profiles or accounts. Your watchlist, price alerts, appraisal history, dashboard layout, theme and menu choices are kept in your own browser (localStorage); clear site data to remove them. To compute responses, your browser sends item ids/quantities, appraisal text, contract filters and watchlist ids to the public API, but those are not stored as visitor data or logged as request bodies. Access logs record method, request URI, status and duration for slow or failed API calls without client IPs; client IPs are used only for rate limiting, and admin login attempts log IP/username in the admin log.'],
  ['Are the numbers exact?', 'No. Prices use robust statistics (for example the 5th-percentile sell price) to resist manipulation. Regional trade totals only include items whose history has been fetched, and outlier days are excluded. FC’s own MER figures are shown alongside for an official reference. Contract, forecast and industry figures are models with stated assumptions and confidence; verify important values in game.'],
  ['Is it fair to other players?', 'Everything shown is information any player can see in game or through ESI, EVE Ref, Zkillboard or the MER. Eden Index just saves the time of collecting it. It doesn’t automate gameplay, reveal anyone’s private information or give an edge that isn’t available to everyone. Public contracts are shown as published, and issuer names are never highlighted.'],
  ['What about the ethics of AI-built software?', 'This project was built with various AI software and tools under human direction, review and testing. AI can make mistakes, so the code is open for anyone to inspect. Please report bugs or questionable numbers rather than relying on them blindly.'],
  ['Does it put load on FC’s and mirror servers?', 'It is designed to be a polite citizen: it shares one cache between all visitors, honours ESI rate limits and the error budget, only fetches history for items people actually look at plus a bounded daily sweep, polls Zkillboard at most one request per second for a bounded system list, downloads at most each completed day’s archive once (cached and retried politely with a descriptive User-Agent), and downloads SDE/MER archives on weekly/daily or monthly schedules. Visitors never cause direct calls to ESI. Operators can point the mirrors at their own copies.'],
]

export default function About() {
  return (
    <>
      <div className="page-head">
        <div>
          <h1>About Eden Index</h1>
          <p>Market and industry and combat intelligence for New Eden: regional prices, trade volume, public contracts, industry planning, battle valuation and the wider EVE Online economy, built entirely from public data and community mirrors of Fenris Creations (FC, formerly CCP) data.</p>
        </div>
      </div>

      <section className="credit-card" aria-label="Credits">
        <a href={EVEWHO} target="_blank" rel="noreferrer" className="credit-portrait">
          <img src={PORTRAIT} width="128" height="128" alt="Larrett G Yassavi character portrait" />
        </a>
        <div>
          <div className="credit-line">
            Vibecoded by <a href={EVEWHO} target="_blank" rel="noreferrer">Larrett G Yassavi</a> using various AI software and tools
          </div>
          <div className="small muted"><a href={EVEWHO} target="_blank" rel="noreferrer">{EVEWHO.replace('https://', '')}</a></div>
        </div>
      </section>

      <Card title="Goals">
        <div className="about-grid">
          {GOALS.map(([t, d]) => (
            <div key={t} className="about-item"><b>{t}</b><p>{d}</p></div>
          ))}
        </div>
      </Card>

      <Card title="Features">
        <div className="about-grid">
          {FEATURES.map(([t, to, d]) => (
            <div key={t} className="about-item"><Link to={to}><b>{t}</b></Link><p>{d}</p></div>
          ))}
        </div>
      </Card>

      <Card title="Questions & answers">
        <div className="qa">
          {QA.map(([q, a]) => (
            <details key={q}>
              <summary>{q}</summary>
              <p>{a}</p>
            </details>
          ))}
        </div>
      </Card>

      <footer className="legal">
        <p><b>Open source.</b> Eden Index is free, open source software released under the <a href="https://opensource.org/license/mit" target="_blank" rel="noreferrer">MIT License</a>. Vibecoded by Larrett G Yassavi using various AI software and tools. Anyone may use, copy, modify and redistribute it under the license terms.</p>
        <p><b>Data sources &amp; third-party notices.</b> Market, contract, industry-index and item data come from the public <a href="https://developers.eveonline.com/" target="_blank" rel="noreferrer">EVE Swagger Interface</a> and FC/CCP’s image server; the Static Data Export (SDE) and Monthly Economic Report (MER) are downloaded via the community <a href="https://everef.net/" target="_blank" rel="noreferrer">EVE Ref</a> mirrors (<a href="https://data.everef.net/" target="_blank" rel="noreferrer">data.everef.net</a>), with the legacy FC CDN layout still supported for MER. Optional system activity and the daily combat killmail archive (R2Z2) come from <a href="https://zkillboard.com/" target="_blank" rel="noreferrer">Zkillboard</a>. Contract mode is an original Go reimplementation inspired by EVE Contract Radar; credit goes to that upstream project and its authors (no upstream files are vendored; verify its license before redistributing derived code). Frontend and backend dependencies are open source under their respective licenses. Full attribution, license notes and the upstream-license caveat are in THIRD_PARTY_NOTICES.md in the repository.</p>
        <p><b>Fenris Creations &amp; CCP notice.</b> EVE Online, the EVE logo, EVE and all associated logos and designs are the intellectual property of Fenris Creations (FC) and of CCP hf. (CCP Games, originally Crowd Control Productions), the name under which the company created and published EVE Online before becoming Fenris Creations. All artwork, screenshots, characters, vehicles, storylines, world facts and other recognizable features of that intellectual property, and all game data shown on this site, belong to their respective owners, FC and CCP hf. EVE Online and the EVE logo are registered trademarks of their owner. All rights are reserved worldwide. All other trademarks are the property of their respective owners. Eden Index is an independent fan project. It is not affiliated with or endorsed by Fenris Creations or CCP, and neither is responsible for its content or functioning or liable for any damage arising from its use. EVE data is used for non-commercial fan use under the EVE Developer License Agreement; re-check its terms before any commercial use.</p>
        <p><b>No warranty.</b> Data is provided “as is”, without warranty of any kind, and may be delayed, incomplete or wrong. Nothing on this site is financial or trading advice; in-game decisions are your own.</p>
        <p><b>AI usage.</b> This application’s code and text were produced with the help of various AI software and tools under human direction and review. AI output can contain errors; verify important figures in game.</p>
      </footer>
    </>
  )
}
