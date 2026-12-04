# Monthly Economic Report data

Drop extracted Monthly Economic Reports (MER) from Fenris Creations (FC, formerly
CCP) here, one folder per month named `YYYYMM`. Keep the layout of the
published zip:

```
MER/
  202609/
    data/                 the CSVs Eden Index imports
      money_supply.csv
      kill_dump.csv
      ...
    1_mining_production_destruction_history.png   charts (not used by the app)
    dark_mode/...
```

The `mer` job imports every month folder that is new or has changed on disk
(it fingerprints file sizes and modification times). The newest month also
refreshes the multi-year history files. Months that are not here are pulled from
the [EVE Ref MER mirror](https://data.everef.net/ccp/mer/) using its per-year
`index.json` (the archive is under `YYYY/EVEOnline_MER_YYYYMM.zip`). The older
CCP CDN layout is still supported with `EDEN_MER_BASE`. Set `EDEN_MER_DIR` to
use another local folder. In Docker this folder is mounted read-only at `/mer`.

Imported datasets: money supply and velocity, mining/production/destruction by
security band, mining volume by band and region, moon materials by class and
region, ISK sinks and faucets, commodity faucets, FC price indices, key economic
figures by region. The kill dump is condensed into daily kills by band, kills
by region, the most destroyed hulls and the biggest battles.

The report files are large (the kill dump alone is about 70 MB a month), so
everything in this folder except this README is ignored by git.
