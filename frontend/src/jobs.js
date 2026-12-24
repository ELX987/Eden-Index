// Plain-language descriptions of the server ingestion jobs.
export const JOB_HELP = {
  static: 'Regions, market group tree and item names (ESI universe/markets endpoints).',
  sde: 'EVE static data export: blueprints, recipes, invention data, item volumes and type metadata for industry calculations.',
  snapshots: 'Every order in every region, aggregated into per-item order-book stats.',
  history: 'Daily trade history for the site basket, watchlist and on-demand items in every region where they trade.',
  prices: 'FC (formerly CCP) global average / adjusted prices.',
  rollup: 'Rolls daily order-book snapshots into permanent monthly averages (MoM for every item).',
  sweep: 'Daily trade history for the most-ordered items in every region, behind the regional ISK / volume traded totals.',
  mer: 'FC Monthly Economic Report raw data (MER/ folder first, then download): money supply, mining, production, destruction, sinks & faucets, price indices.',
  contracts: 'Public contracts in the scanned regions (no login), their items, Jita valuation, courier routes and the daily contract indexes.',
  crossmarket: 'Scans region order books against trade hubs and stores cross-market gaps and profit estimates for the last 2 days.',
  prediction: 'Fits 30-day Holt-trend price forecasts for tracked and actively traded items in every region.',
  vulnerability: 'Recomputes per-system security threat/vulnerability scores from recent kills, contracts and regional metrics.',
  zkill: 'Folds public Zkillboard activity into vulnerability scores for high-scoring systems.',
  industry: 'Refreshes ESI industry cost indices and precomputed build-margin rankings for manufacturing and invention.',
  combat: 'Refreshes insurance prices from ESI, processes queued battle imports, revalues recent battles, rebuilds regional combat baselines and daily battle rollups.',
  'combat-archive': 'Pulls zKillboard daily full killmail archives from R2Z2, then groups, values and rolls them up into battles; retries failed days and catches up after downtime.',
}
