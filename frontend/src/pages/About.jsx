import { Link } from 'react-router-dom'
import { Card } from '../components/ui.jsx'

const CHARACTER_ID = 2112358875
const EVEWHO = `https://evewho.com/character/${CHARACTER_ID}`
const PORTRAIT = `https://images.evetech.net/characters/${CHARACTER_ID}/portrait?size=256`

const GOALS = [
  ['See the whole market, not just Jita', 'Every region with a public market is indexed: empire, NPC and sovereign nullsec, Pochven, Zarzakh and wormhole space.'],
  ['Make price differences obvious', 'The Eden Index puts a single number on how expensive each region is compared with Jita, so haulers and buyers can see where to buy and where to sell.'],
  ['Track the economy over time', 'Month-over-month price movement, regional trade totals and FC’s Monthly Economic Report sit side by side so long-term trends are easy to read.'],
  ['Stay public, free and lightweight', 'Only public data is used. No logins, ads or tracking, and the code is open source so anyone can run their own copy.'],
]

const FEATURES = [
  ['Dashboard', '/', 'Customisable bubbles for the Eden Index, Jita basket inflation, biggest movers and the trade hub board.'],
  ['Market Browser', '/market', 'The full market group tree with live prices, Jita comparison and month-over-month change in any region.'],
  ['Regional Compare', '/compare', 'One item across every region, with price history and trade volume.'],
  ['Divergence Heatmap', '/heatmap', 'A whole market group against selected regions at once, with a searchable category tree, region visibility controls and an adjustable colour scale.'],
  ['Trade Routes', '/trade', 'Hub-to-hub and region-to-region arbitrage after taxes, with jump counts and ISK per m³.'],
  ['Cross-Market Gaps', '/cross-market', 'Region-versus-hub sell-book gaps ranked by profit, liquidity, order depth and confidence.'],
  ['System Threat', '/vulnerability', 'MER/ESI vulnerability scores plus public Zkillboard kills, ISK, capital/supercapital/black-ops and mining/ratting activity for each solar system.'],
  ['Price Forecast', '/prediction', 'Damped Holt-trend price forecasts with model intervals, uncapped volume and live cross-region gaps.'],
  ['Regions', '/regions', 'Every market region with live orders, its Eden Index, and ISK, m³ and units traded over a week, month, quarter or year, including the Global PLEX Market and a Non-PLEX trade total.'],
  ['Economics', '/economics', 'FC’s Monthly Economic Report: money supply, mining (ore, ice, moon, gas), production, destruction, sinks and faucets, and price indices.'],
  ['Appraisal', '/appraisal', 'Paste an inventory, contract or EFT fit to value it at any hub or region, with price scaling, historical value, forecasts, refining and ore/ice/gas compression.'],
  ['Watchlist & alerts', '/watchlist', 'Your own items and price alerts, stored only in your browser, with CSV import to evaluate your own basket.'],
  ['Contracts', '/contracts', 'Public contract radar: under-priced item exchanges, liquidity estimates and courier routes.'],
]

const QA = [
  ['What does Eden Index do?', 'It downloads public market data published by Fenris Creations (FC, formerly CCP), aggregates it and shows it as comparisons, charts and tables. Regional price levels, month-over-month changes, trade volume, arbitrage routes, contract opportunities and economy-wide statistics are all derived from that data.'],
  ['What doesn’t it do?', 'It never trades, never logs into a game account and has no access to any character, wallet, asset or private data. Forecasts are statistical estimates, not financial advice, and it isn’t affiliated with or endorsed by Fenris Creations or CCP Games. Its numbers are estimates built from public snapshots and can be incomplete or out of date.'],
  ['What data does it access?', <>Only public, unauthenticated sources: the <a href="https://developers.eveonline.com/" target="_blank" rel="noreferrer">EVE Swagger Interface (ESI)</a> for regional order books, daily market history, the global PLEX market, market groups, item names, public contracts and server status, the raw data files FC publishes with each <a href="https://www.eveonline.com/news" target="_blank" rel="noreferrer">Monthly Economic Report</a>, and the public <a href="https://zkillboard.com/" target="_blank" rel="noreferrer">Zkillboard</a> stats API for system activity. Item and character images come from FC’s image server.</>],
  ['How is the data collected?', 'A background worker calls ESI on a schedule: order books hourly, trade history every few hours, public contracts every 30 minutes and the economic report once it is published each month. Zkillboard is polled slowly once a day for the highest-scoring systems only. Requests are rate-limited, follow each provider’s cache and error rules, and identify the app with a contact User-Agent. Data is stored in the site’s own database.'],
  ['What do you store about me?', 'Nothing on the server. Your watchlist, price alerts, appraisal text, dashboard layout and menu selections are kept in your own browser (localStorage). Clear your site data to remove them. The server keeps short-lived technical logs (request paths and IP addresses for rate limiting and abuse prevention) and no accounts besides the operator’s admin login.'],
  ['Are the numbers exact?', 'No. Prices use robust statistics (for example the 5th-percentile sell price) to resist manipulation. Regional trade totals only include items whose history has been fetched, and outlier days are excluded. FC’s own MER figures are shown alongside for an official reference.'],
  ['Is it fair to other players?', 'Everything shown is information any player can see in game or through ESI. Eden Index just saves the time of collecting it. It doesn’t automate gameplay, reveal anyone’s private information or give an edge that isn’t available to everyone. Public contracts are shown as published, and issuer names are never highlighted.'],
  ['What about the ethics of AI-built software?', 'This project was built with various AI software and tools under human direction, review and testing. AI can make mistakes, so the code is open for anyone to inspect. Please report bugs or questionable numbers rather than relying on them blindly.'],
  ['Does it put load on FC’s servers?', 'It is designed to be a polite ESI citizen: it shares one cache between all visitors, honours rate limits and the error budget, and only fetches history for items people actually look at plus a bounded daily sweep. Visitors never cause direct calls to ESI.'],
]

export default function About() {
  return (
    <>
      <div className="page-head">
        <div>
          <h1>About Eden Index</h1>
          <p>Market intelligence for New Eden: regional prices, trade volume and the wider EVE Online economy, built entirely from the public data of Fenris Creations (FC, formerly CCP).</p>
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
        <p><b>Fenris Creations &amp; CCP notice.</b> EVE Online, the EVE logo, EVE and all associated logos and designs are the intellectual property of Fenris Creations (FC) and of CCP hf. (CCP Games, originally Crowd Control Productions), the name under which the company created and published EVE Online before becoming Fenris Creations. All artwork, screenshots, characters, vehicles, storylines, world facts and other recognizable features of that intellectual property, and all game data shown on this site, belong to their respective owners, FC and CCP hf. EVE Online and the EVE logo are registered trademarks of their owner. All rights are reserved worldwide. All other trademarks are the property of their respective owners. Eden Index is an independent fan project. It is not affiliated with or endorsed by Fenris Creations or CCP, and neither is responsible for its content or functioning or liable for any damage arising from its use.</p>
        <p><b>No warranty.</b> Data is provided “as is”, without warranty of any kind, and may be delayed, incomplete or wrong. Nothing on this site is financial or trading advice; in-game decisions are your own.</p>
        <p><b>AI usage.</b> This application’s code and text were produced with the help of various AI software and tools under human direction and review. AI output can contain errors; verify important figures in game.</p>
      </footer>
    </>
  )
}
