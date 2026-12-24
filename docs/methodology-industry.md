# Industry Intelligence methodology

*Last verified: 2026-12-24 against `backend/internal/service/industry_models.go`,
`industry_engine.go`, `industry_service.go`, `contract_analysis.go` and
`backend/internal/ingestion/sde.go`.*

Eden Index Industry Intelligence estimates build costs, job fees, production
time, invention costs, margins, blueprint-copy values and production plans from
the EVE static data export (SDE), public ESI system cost indices and Eden
Index's own order-book snapshots. It is a transparent model, not a market
quote. Treat every result as an estimate and verify important numbers in game.

## Sources and update cadence

| Input | Source | Job / refresh |
|---|---|---|
| Blueprints, recipes, types, skills and dogma time bonuses | CCP SDE JSONL via the EVE Ref mirror (`EDEN_SDE_URL`), or a local ZIP/extracted directory (`EDEN_SDE_DIR`; takes precedence) | `sde` job, weekly by default (also available as `go run ./cmd -run sde`) |
| System cost indices (SCI) | ESI `/industry/systems/` | `industry` job, daily (also refreshable as `go run ./cmd -run industry`) |
| Component and product prices | Eden Index order-book snapshots (sell p5, sell min, buy max) and CCP global adjusted/average prices | `snapshots` and `prices` jobs |
| Stored price forecasts | Eden Index `type_predictions` table | `prediction` job |

The SDE importer copies the latest successful import into `sde_imports` and
replaces the recipe graph (`sde_types`, `industry_recipe`,
`industry_recipe_input`, `industry_recipe_skill`, `industry_system_index`,
`industry_opportunities`) atomically. Until an SDE import exists, the industry
pages show an "static data not imported yet" gate.

Built-in assumption profiles (`GET /api/v1/industry/profiles`):

| Profile | ME / TE | Skills / required level | Structure | Fees / taxes |
|---|---|---|---|---|
| `npc-max` | 10 / 20 | Industry 5, Advanced Industry 5, Reactions 5; blueprint required level 5 | NPC station | facility tax 0.25%, SCC 4%, sales tax 3.37%, broker 1.5% |
| `engineering-t2` | 10 / 20 | same; blueprint required level 5 | Raitaru with T2 rigs (rig material −4.8%, time −48%) | facility tax 1% |
| `casual` | 6 / 10 | Industry 3, Advanced Industry 3, Reactions 3; blueprint required level 3 | NPC station | same as `npc-max` |
| `capital` | 10 / 20 | max; blueprint required level 5 | Sotiyo with T2 rigs (time −72%) | facility tax 1% |

Every request can override ME, TE, runs, skill levels (including
`required_skill_level`, 0–5), structure, rig/implant bonuses, fees/taxes, price
basis, region/location/system, invention inclusion, invention skill factor and
copy cost. `time_bonus_per_level` on `sde_types` is imported from SDE
`typeDogma.jsonl` attribute `1982` (`manufactureTimePerLevel`); negative values
reduce job time, e.g. `-1` = 1% per level and `-2` = 2% per level.
Structure role bonuses are defined in `IndustryStructures` (NPC, Raitaru, Azbel,
Sotiyo, Tatara, The Fulcrum); reaction jobs ignore ME/TE. All assumptions are
returned with the result.

## Cost formulas

### Material quantity per job

For each recipe input (excluding `decryptor` and `skill` consumption classes):

```text
matMod         = 1 - ME / 100
structureMatMod = 1 - structure_mat_bonus
rigMatMod      = 1 + rig_mat_bonus
raw            = runs * base_quantity * matMod * structureMatMod * rigMatMod
quantity       = max(runs, ceil(round(raw, 2)))
```

ME/TE are forced to 0 for reactions. `quantity` is the job-level material
quantity; output quantity per job is `output_quantity` (the SDE product
quantity, at least 1). A requested `quantity` is converted to
`runs = max(1, ceil(quantity / output_quantity))`.

### Prices and fallbacks

The default input valuation is `sell_p5` (the volume-weighted best 5% ask).
Other options are `sell_min`, `buy_max` and `average` (CCP average). For each
input the engine tries:

1. the selected basis from the current region/hub snapshot;
2. any available snapshot side (`sell_p5`, `buy_max`, `sell_min`, `buy_p5`);
3. CCP `average_price`;
4. CCP `adjusted_price`.

If the requested location has no snapshots at all (and is not The Forge), the
engine falls back to Jita 4-4 hub snapshots. A quote is marked **thin** when
both sell and buy volume are below 1000 units. Unpriced inputs remain in the
tree with zero cost and are listed in `coverage.unpriced`.

### Job installation fee and EIV

Estimated Item Value (EIV) uses base (ME 0) material quantities and CCP adjusted
prices (falling back to average, then the snapshot quote):

```text
EIV = sum(base_material_qty_i * eiv_price_i) * runs   # per top-level recipe

SCI term = sci_rate * (1 - structure_cost_bonus)
job_fee  = EIV * (SCI term + SCC/100 + facility_tax/100
                  + alpha_tax/100 + exordium_surcharge/100)
```

`sci_rate` is read from `industry_system_index` for the profile's system
(default Jita, system 30000142; falls back to Jita if the requested system has
no stored indices). ESI activity names are mapped for `research_material` and
`research_time`. If no SCI is available the engine uses a **0.05 fallback**,
adds a warning and reduces confidence by 5 points. Defaults: SCC surcharge 4%,
NPC facility tax 0.25% (1% in player structures in built-in profiles), Alpha
tax 0, Exordium surcharge 0.

### Job time

```text
base_time = base_time_seconds
          * (1 - TE/100)
          * (1 - 0.04 * IndustryLevel)
          * (1 - 0.03 * AdvancedIndustryLevel)
          * (1 - StructureTimeBonus)
          * (1 + RigTimeBonus)
          * (1 - ImplantTimeBonus)

skill_factor = product over recipe skills with time_bonus_per_level != 0 of:
                 max(0.1, 1 + (time_bonus_per_level / 100) * min(required_skill_level, 5))
time = base_time * skill_factor
```

Reactions use `1 - 0.04 * ReactionsLevel` instead of the Industry and Advanced
Industry factors, force TE to 0 and do not apply blueprint-skill time bonuses.
Negative rig time bonuses (for example −0.48 for two T2 time rigs) reduce the
multiplier. Implant time bonus is clamped to 0–50%; all factors are clamped at
zero. `required_skill_level` is validated to 0–5 and included in every returned
profile. If any recipe skill requires a higher level than the profile assumes,
the result adds a warning (`blueprint skill <name> requires level X; profile
assumes Y`) and confidence loses 3 points per unmet requirement (floor 0).

### Invention

Invention is included for manufacturing recipes when the profile enables it
(enabled for `npc-max`, `engineering-t2`, `casual` and `capital`) and the SDE
graph has an invention recipe producing that blueprint:

```text
p                  = clamp(SDE_probability * invention_skill_factor, 0.001, 1)
attempt_cost       = sum(invention_input.base_quantity * input_price)
expected_attempts  = 1 / p
expected_success   = expected_attempts * attempt_cost + copy_cost
runs_per_success   = max(invention_output_quantity, 1)
needed_copies      = max(1, ceil(job_runs / runs_per_success))
invention_for_job  = expected_success * needed_copies
```

Invention materials use the same price basis/fallback chain as other inputs.
The expected invention cost is added to the job cost and amortized over the
job's output units. Decryptors and T3 relic/faction acquisition rules are not
modelled.

### Build vs buy modes

- **`direct`** (default for rankings and plans): buy every input at market
  price; do not build components.
- **`full_chain`**: recursively build every buildable component, regardless
  of market price.
- **`optimal`**: recursively evaluate buildable inputs and build a component
  only when its evaluated unit cost is no greater than its market buy price
  (or no market price exists); otherwise it is bought.
  Evaluation is memoized, capped at depth 24 and 1000 nodes, and cycles fall
  back to a market purchase with a warning.

The cost tree reports each node as `build` or `buy`, its quantity, unit cost,
total cost, cost share, price source and confidence flags. Chain Explorer nodes
also report additive fields: `confidence` (0–100, based on immediate child
coverage/thinness; buy leaves are 100 priced, 55 thin, 10 unpriced),
`alternative_cost` and `alternative_decision` (the cost and decision of the
unchosen build/buy branch), `savings = (alternative_cost - unit_cost) * quantity`
(positive when the chosen decision is cheaper), `materials_unit`,
`job_fee_unit`, `invention_unit` (unit cost components), `volume_m3`
(packaged volume fallback volume × node quantity), and `priced_children` /
`total_children` (immediate child coverage on build nodes). `optimal` and
`full_chain` report both build and buy alternatives for components; `direct`
reports buy alternatives on root/build nodes and deliberately skips recursively
pricing build alternatives for buy leaves (their `alternative_cost` is 0).

### Margin, ROI, confidence

For the output, the engine reads snapshot `sell_p5` (falling back to buy max
or quote price) and `buy_max`:

```text
net_sell        = sell_p5 * (1 - (sales_tax_pct + broker_fee_pct) / 100)
profit_per_unit = net_sell - unit_cost
margin_pct      = 100 * (net_sell - unit_cost) / net_sell
produced        = output_quantity * runs
profit_per_job  = profit_per_unit * produced
roi_pct         = 100 * profit_per_job / job_cost
isk_per_hour    = profit_per_job / (job_time_seconds / 3600)
```

Confidence starts at 100 and loses 60 × the unpriced input fraction, up to 20
for thin inputs (5 per thin input), 5 for an SCI fallback, 15 for a recipe
cycle/depth fallback, 2 if any input used a fallback price source, and 3 per
unmet blueprint skill requirement; it is clamped to 0–100. `coverage` reports
priced/total inputs, unpriced names and thin names. Bottlenecks rank the largest
cost nodes.

## Rankings, history, forecast and plans

- **Margins & opportunities** (`GET /api/v1/industry/margin`): stored rankings
  are computed with direct costs for a region/profile. The scheduled `industry`
  job defaults to The Forge (region 10000002) with `npc-max` and
  `engineering-t2`, skips outputs without a sell p5 or buy max price, retains
  partially priced items (confidence is lowered), sorts by margin and stores
  at most 10,000 rows in `industry_opportunities`. `recompute=1` (or an empty
  stored table) recomputes on demand for any region/profile. Each row stores
  output order-book `sell_volume`, `buy_volume` and
  `liquidity_score = clamp(100 * (0.5*log10(1+sell_volume)/6 +
  0.5*log10(1+buy_volume)/6), 0, 100)` where `log10(1e6)=6` (so 10^6 units on
  both sides scores 100); `sort=liquidity` is supported. The CSV export appends
  `sell_volume`, `buy_volume` and `liquidity_score` columns.
- **History** (`GET /api/v1/industry/history`): recomputes daily cost from
  stored order-book snapshots for the reachable recipe inputs (up to 2000
  types, 1–365 days) using current CCP global prices and SCI. Days without
  snapshots for an input are skipped; a warning is returned if no days cover
  the recipe.
- **Forecast** (`GET /api/v1/industry/forecast`): uses the current cost plus
  the stored 30-day price prediction for the output type/region (predicted
  sell p5 and 80% interval). If none is stored, the current price is used with
  a warning. Horizons are clamped to 1–90 days; stored predictions are 30-day
  models. For forecast cost bands the engine loads stored
  `type_predictions` for the profile region for all distinct non-skill,
  non-decryptor input types reachable from the top-level recipe (including
  child recipes and invention materials, excluding the output itself). Inputs
  with predictions are valued at predicted sell p5 for the mid cost and at
  `low_80` / `high_80` / `low_95` / `high_95` for the bands; inputs without a
  prediction fall back to current quotes. Recursive/full-chain modes propagate
  the same input overrides through every build node. Result fields:
  `current_unit_cost` (live quotes), `forecast_unit_cost` (mid predicted input
  cost; equals current cost when no input predictions exist),
  `cost_low_80`, `cost_high_80`, `cost_low_95`, `cost_high_95`,
  `predicted_profit_per_job = (net_predicted_sell - forecast_unit_cost) *
  produced`, `predicted_margin_pct`, `predicted_roi_pct` (using forecast total
  cost), `inputs_with_forecast`, `inputs_total`, and `method`
  (`predicted_inputs_mid` or `current_cost`). Warnings note partial input
  forecast coverage or missing forecasts. The top five direct cost inputs
  receive ±20% one-at-a-time sensitivities, each with `unit_cost_after` and
  `margin_pct_after` (the +20% shock values).
- **Production plans** (`POST /api/v1/industry/plan`): calculates cost and
  shopping list (aggregated buy leaves), output units, job count
  `ceil(runs / max_runs)` using the SDE `max_production_limit` (1 job if the
  limit is unknown), build time, budget check and deadline check. Optional
  hauling inputs: `cargo_m3` (default 60,000, valid 1–2,000,000) and
  `freight_isk_per_m3` (default 0, ≥ 0). Result additions:
  `shopping_volume_m3` (sum of shopping item packaged volume fallback volume ×
  quantity), `total_volume_m3` (shopping plus output packaged volume × produced),
  `trips = max(1, ceil(shopping_volume_m3 / cargo_m3))` when shopping volume is
  positive (0 otherwise), `cargo_m3`, `freight_isk_per_m3`,
  `estimated_freight_isk = shopping_volume_m3 * freight_isk_per_m3`, and
  per-item `packaged_volume` / `volume_m3`.
- **Blueprint copy value** (`GET /api/v1/industry/blueprints/{id}/bpc-value`):
  `total_margin` is expected output margin across the remaining runs at the
  given ME/TE; `raw_value = max(0, total_margin) × 0.80 liquidity discount ×
  (1 − 0.15 risk haircut)`. The value is capped by replacement cost: expected
  invention cost per successful copy when an invention recipe exists, otherwise
  the blueprint's market price when available, otherwise uncapped with a
  warning. `base_value` is the same model at ME 0; `research_premium` is
  `max(0, value − base_value)`. Confidence is the cost confidence, reduced by
  15% when no replacement estimate exists. This is a modelled value, not a
  market quote — blueprint copies are not directly market-priced.

## Regional sourcing and build-location comparison

`GET /api/v1/industry/sourcing` returns `SourcingResult` for one product.
Query parameters: `type_id` (required; blueprint ids resolve to their
manufacturing/reaction product), `region` (default `10000002` The Forge),
`profile` (default `npc-max`), `mode` (`direct|full_chain|optimal`, default
`optimal`), `quantity` (default 1, 1–100000), optional `runs` (1–100000; when
set it overrides quantity as `output_quantity * runs`), `me` / `te` /
`required_skill_level` etc overrides via the normal override query fields,
`price_basis`, `freight` (ISK/m³, default 1000, ≥ 0), `cargo` (m³, default
60000, 1–2000000) and `limit` (candidate systems 1–15, default 8). Invalid
parameters return `ErrInvalidInput` (HTTP 400); missing SDE returns the normal
"static data not imported" `ErrInvalidInput`-style error. Responses are cached
for 2 minutes keyed by all request parameters.

- **Build locations:** queries `industry_system_index` joined `solar_systems`
  for `activity = 'manufacturing'`, taking up to `limit` distinct systems
  globally with the lowest manufacturing SCI plus the best system in the
  requested region if not already included. Each candidate clones the resolved
  profile with `system_id`, `region_id` and `location_id` set from the solar
  system/region, and runs the normal cost engine with the requested mode,
  quantity and explicit runs. If no SCI/system index data exists, the result
  returns a warning and an empty `build_locations` array.
- **Input sourcing:** uses the top-level recipe inputs (excluding skill and
  decryptor classes) of the primary recipe. `base_quantity` is the SDE
  per-run quantity and `adjusted_quantity` is the job-level quantity from the
  material formula above. `packaged_volume` is the SDE packaged volume (fallback
  volume), `volume_m3 = packaged_volume * adjusted_quantity`. Local price uses
  the requested region's current quote with the profile price basis/fallback
  chain. Candidate regions are The Forge (10000002), Domain (10000043),
  Sinq Laison (10000032), Heimatar (10000030), Metropolis (10000042) and the
  requested region (deduplicated). For an external region:
  `freight_per_unit = packaged_volume * freight`, `landed_unit_cost =
  unit_price + freight_per_unit`, `landed_total = landed_unit_cost *
  adjusted_quantity`; `freight_estimate` (also `freight_per_unit`) is the
  per-unit freight and `freight_total` is the total freight for the input stack
  (`freight_per_unit * adjusted_quantity`). Local sourcing has zero freight. The lowest landed cost wins (ties keep local);
  `best_region_id/name`, `best_unit_price`, `best_source`, `recommended_source`
  and `saving_total = (local_unit_price - landed_unit_cost) * adjusted_quantity`
  are reported when an external source wins. If an input has no price anywhere
  it is zero-filled with an `unpriced` source, confidence 0 and a warning.
- **Logistics:** `shopping_volume_m3` sums input `volume_m3`,
  `total_volume_m3 = shopping_volume_m3 + output_packaged_volume * produced`,
  `trips = max(1, ceil(shopping_volume_m3 / cargo))` when volume is positive,
  and `estimated_freight_isk = shopping_volume_m3 * freight`. Only top-level
  inputs are sourced; recursive child purchases are not separately routed.

## Contract BPC modelled value

Contract valuation keeps canonical `value_sell`, `value_buy`, `net_profit` and
score based only on market-valued lines; blueprint copies remain excluded from
those canonical numbers and keep their `BPC` tag/warning. Where a blueprint-copy
line is included on an item-exchange contract, the analysis layer enriches it
using the industry cost engine's `BPCValue` model with the `npc-max` profile,
`direct` cost mode and The Forge region: blueprint type id is the item type id,
ME/TE default to 0 when absent, runs default to 1 when absent or ≤ 0 and are
capped at 1000, ME/TE are clamped to 0–10 / 0–20. Results are cached by
blueprint/ME/TE/runs (up to 500 entries; the contract state is invalidated by
the normal contract cache refresh). If SDE or the blueprint recipe is missing,
the modelled fields stay omitted and the existing warning remains.

Additive fields on each line: `bpc_modelled_value`,
`bpc_modelled_confidence`, `bpc_modelled_note`, `bpc_research_premium`.
On `ContractValue`: `bpc_modelled_total`, `bpc_modelled_lines`,
`value_sell_with_bpc = value_sell + bpc_modelled_total`. On `Opportunity`:
`bpc_modelled_value`, `value_sell_with_bpc`, `net_profit_with_bpc` (computed
from `value + bpc_modelled_total` under the same mode/fees) and
`margin_pct_with_bpc`; canonical `net_profit`/`score` are unchanged. The BPC
warning mentions that modelled value (when available) is shown separately.
Contract opportunities CSV appends these four fields. Detail JSON includes all
enriched line and value fields.

## Assumptions and limitations

- **SDE version and game patches:** recipes, probabilities, times and structure
  role bonuses depend on the imported SDE and hardcoded `IndustryStructures`
  values. New or changed game mechanics require a fresh SDE import and formula
  review. Unknown types missing from the SDE are shown as `#<id>` placeholders.
- **Skills:** recipe skill requirements are imported, profile required-skill
  level assumptions (0–5, default 5 for max profiles and 3 for casual) receive
  SDE dogma `manufactureTimePerLevel` (attribute 1982) time bonuses, and unmet
  requirements produce warnings and a confidence penalty. Individual skill
  prerequisite chains are not modelled, and reactions ignore blueprint-skill
  time bonuses.
- **Fees and facilities:** facility tax, SCC surcharge, Alpha/Exordium taxes
  and sales tax/broker fee are profile inputs. Planetary/industry system
  external bonuses, rig stacking penalties, security-band rig multipliers,
  structure fuel/tax owner settings and Corridor/Exordium-specific rules are
  not modelled beyond the profile fields.
- **Invention:** decryptors, optional inputs and T3/faction/pirate acquisition
  paths are not modelled; invention uses SDE success probability times the
  profile skill factor.
- **Market coverage:** input prices come from Eden Index snapshots and may be
  stale, thin or missing; fallback prices degrade confidence but cannot prove a
  trade is possible. Plan and sourcing estimates add packaged volume and simple
  ISK/m³ freight, but real jump routes, security/route risk, jump fuel,
  collateral, competition and order fees beyond sales tax/broker fee are not
  deducted. Liquidity scores are a log-depth heuristic, not live execution
  capacity.
- **Rankings vs calculator:** stored opportunity rankings use direct costs for
  speed; open the calculator for full-chain build/buy comparisons, invention
  details and sensitivities. `full_chain` builds every buildable component,
  while `optimal` chooses the cheaper of build or buy at each step.
- **History and forecast:** history uses stored snapshot days and current
  global prices/SCI; forecasts reuse 30-day price predictions for the output and
  reachable inputs, assume other inputs stay at current quotes, and are
  statistical estimates rather than guarantees.
- **No financial advice:** all figures are estimates built from public data;
  verify in game before committing ISK.

## Related API fields and code

- Endpoints: `GET /api/v1/industry/profiles`, `GET /api/v1/industry/overview`,
  `GET /api/v1/industry/recipes`, `GET /api/v1/industry/items/{type_id}`,
  `POST /api/v1/industry/cost`, `POST /api/v1/industry/tree`,
  `GET /api/v1/industry/margin`, `GET /api/v1/industry/history`,
  `GET /api/v1/industry/forecast`, `POST /api/v1/industry/plan`,
  `GET /api/v1/industry/sourcing`,
  `GET /api/v1/industry/blueprints/{blueprint_type_id}/bpc-value`.
- Main implementation: `backend/internal/service/industry_models.go`,
  `industry_engine.go`, `industry_service.go`, `industry_store.go`,
  `industry_schema.go`; importers in `backend/internal/ingestion/sde.go` and
  `industry.go`; HTTP handlers in `backend/internal/api/industry.go`.
- Related docs: [README](../README.md), [OPERATIONS](OPERATIONS.md),
  [THIRD_PARTY_NOTICES](../THIRD_PARTY_NOTICES.md).


## Basket build cost and region summaries

- `POST /api/v1/industry/basket` costs each buildable line in a mixed basket with the same cost engine, then compares it with the selected location's net sell value. Non-buildable lines are listed with a reason and excluded from savings.
- `GET /api/v1/industry/region` joins `industry_system_index` to `solar_systems` for the region's per-activity SCI summary and lowest-cost manufacturing systems, and returns the region's top direct-cost opportunities.
- Appraisal's build-vs-buy toggle uses the `npc-max` profile and the selected hub/region order book; open the calculator for custom ME/TE, structure, rigs and fees.
- `GET /api/v1/industry/margin?format=csv` exports the same ranked rows as the JSON response with `X-Export-Rows` metadata.


## Opportunity eligibility filter

Margins & Opportunities only includes regularly buildable types: T1/T2/T3 ships (subcaps, capitals, supercapitals), T1/T2 modules, charges, drones, fighters, rigs, T3 subsystems, construction/structure/capital components, reaction products/fuel blocks/boosters and Upwell/flex/deployable/sovereignty/orbital structures. The filter excludes SDE meta groups Storyline (3), Faction (4), Officer (5), Deadspace (6), Abyssal (15), Premium (17), Limited Time/event (19), Structure Faction (52) and Aberrant (63), plus special-edition market groups, civilian/Frostline/Spectre event items, defunct/expired/old/tournament names and unpublished types. `GET /api/v1/industry/margin?category=...` filters server-side and returns the available categories.

Individual item pages show dismissible location cautions for true capitals (not buildable in high-sec), supercapitals (Sov-null Sotiyo with Standup Supercapital Shipyard) and reaction recipes (refinery in low/null/wormhole/Pochven). The cautions are stored per item in browser localStorage when hidden.

Production Plans is intentionally browser-side for stored state: the `/industry/plan` API endpoint is stateless and read-only; saved plans, names and CSV/JSON exports live only in the browser (localStorage and local downloads).
