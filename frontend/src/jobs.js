// Plain-language descriptions of the server ingestion jobs.
export const JOB_HELP = {
  static: 'Regions, market group tree and item names (ESI universe/markets endpoints).',
  snapshots: 'Every order in every region, aggregated into per-item order-book stats.',
  history: 'Daily trade history for watchlist items in every region where they trade.',
  prices: 'FC (formerly CCP) global average / adjusted prices.',
  rollup: 'Rolls daily order-book snapshots into permanent monthly averages (MoM for every item).',
  sweep: 'Daily trade history for the most-ordered items in every region, behind the regional ISK / volume traded totals.',
  mer: 'FC Monthly Economic Report raw data (MER/ folder first, then download): money supply, mining, production, destruction, sinks & faucets, price indices.',
  contracts: 'Public contracts in the scanned regions (no login), their items, Jita valuation, courier routes and the daily contract indexes.',
}
