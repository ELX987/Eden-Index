# Monthly Economic Report data

Eden Index imports Fenris Creations' (FC, formerly CCP) Monthly Economic Report
(MER) CSVs to power the Economics page, System Threat and vulnerability views.
Extracted reports can live here; the folder is git-ignored except this README.

## Expected local layout

Put extracted reports one folder per month named `YYYYMM` or
`EVEOnline_MER_YYYYMM`. The importer scans the folder root and its `data/`
subfolder for `.csv` files:

```text
MER/
  202609/                       # or EVEOnline_MER_202609/
    data/                       # CSVs directly here or in the folder root
      money_supply.csv
      kill_dump.csv
      key_economic_figures_by_region.csv
      ...
    1_mining_production_destruction_history.png   # charts, ignored by the app
```

The `mer` job imports every extracted month that is new or changed on disk
(fingerprints file sizes and modification times), oldest first. The newest
report also refreshes the multi-year history files and solar-system geometry.
Months without a local folder are downloaded from the
[EVE Ref MER mirror](https://data.everef.net/ccp/mer/) using its per-year
`index.json` (`<year>/EVEOnline_MER_YYYYMM.zip`). The older FC/CCP CDN layout is
still supported through `EDEN_MER_BASE`. Set `EDEN_MER_DIR` to use another
local folder. In Docker this repository's `MER/` is mounted read-only at
`/mer`.

Local `.zip` files in this folder are **not** read by the importer; only
extracted month folders are. Downloads are written to a temporary file and
removed after parsing. The importer caps downloads at 400 MB and streams CSV
parsing.

## Datasets

Money supply and velocity, mining/production/destruction by security band,
mining volume by band and region, moon materials by class and region, ISK sinks
and faucets, commodity faucets, FC price indices, key economic figures by
region, static solar systems, and the kill dump condensed into daily kills by
band, kills by region, top destroyed hulls and biggest battles (`battles`).
The API exposes them through `/api/v1/economics/*`.

## Disk hygiene

Each published archive is roughly 60–70 MB and extracts to a similar size.
The report files are large, so everything in this folder except this README is
ignored by git.

At the cleanup audit this folder held extracted folders plus about 650 MB of
`.zip` archives, including a duplicate `EVEOnline_MER_202609 (1).zip`. Because
the importer ignores local ZIPs:

1. Confirm the months you need exist as extracted folders and are loaded (check
   the `mer` job/Data Sources or `economics/summary`).
2. Keep one archive copy of any month you may need to re-import; archive or
   remove duplicate ZIPs such as `EVEOnline_MER_202609 (1).zip`.
3. Do not delete extracted folders while an import is running or if you rely
   on offline backfills.

See [docs/OPERATIONS.md](../docs/OPERATIONS.md) for backup and cleanup
procedures. Attribution for EVE Ref and FC/CCP data is in
[THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).
