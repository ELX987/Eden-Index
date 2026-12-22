# Industry Intelligence methodology

*Last verified: 2026-12-19 against `backend/internal/service/industry_models.go`,
`industry_engine.go` and `industry_service.go`.*

Eden Index Industry Intelligence estimates build costs, job fees, production
time, invention costs, margins, blueprint-copy values and production plans from
the EVE static data export (SDE), public ESI system cost indices and Eden
Index's own order-book snapshots. It is a transparent model, not a market
quote. Treat every result as an estimate and verify important numbers in game.

## Sources and update cadence

| Input | Source | Job / refresh |
|---|---|---|
| Blueprints, recipes, types and skills | CCP SDE JSONL via the EVE Ref mirror (`EDEN_SDE_URL`), or a local ZIP/extracted directory (`EDEN_SDE_DIR`; takes precedence) | `sde` job, weekly by default (also available as `go run ./cmd -run sde`) |
| System cost indices (SCI) | ESI `/industry/systems/` | `industry` job, daily (also refreshable as `go run ./cmd -run industry`) |
| Component and product prices | Eden Index order-book snapshots (sell p5, sell min, buy max) and CCP global adjusted/average prices | `snapshots` and `prices` jobs |
| Stored price forecasts | Eden Index `type_predictions` table | `prediction` job |

The SDE importer copies the latest successful import into `sde_imports` and
replaces the recipe graph (`sde_types`, `industry_recipe`,
`industry_recipe_input`, `industry_recipe_skill`, `industry_system_index`,
`industry_opportunities`) atomically. Until an SDE import exists, the industry
pages show an "static data not imported yet" gate.

Built-in assumption profiles (`GET /api/v1/industry/profiles`):

| Profile | ME / TE | Skills | Structure | Fees / taxes |
|---|---|---|---|---|
| `npc-max` | 10 / 20 | Industry 5, Advanced Industry 5, Reactions 5 | NPC station | facility tax 0.25%, SCC 4%, sales tax 3.37%, broker 1.5% |
| `engineering-t2` | 10 / 20 | same | Raitaru with T2 rigs (rig material −4.8%, time −48%) | facility tax 1% |
| `casual` | 6 / 10 | Industry 3, Advanced Industry 3, Reactions 3 | NPC station | same as `npc-max` |
| `capital` | 10 / 20 | max | Sotiyo with T2 rigs (time −72%) | facility tax 1% |

Every request can override ME, TE, runs, skill levels, structure, rig/implant
bonuses, fees/taxes, price basis, region/location/system, invention inclusion,
invention skill factor and copy cost. Structure role bonuses are defined in
`IndustryStructures` (NPC, Raitaru, Azbel, Sotiyo, Tatara, The Fulcrum);
reaction jobs ignore ME/TE. All assumptions are returned with the result.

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
time = base_time_seconds
     * (1 - TE/100)
     * (1 - 0.04 * IndustryLevel)
     * (1 - 0.03 * AdvancedIndustryLevel)
     * (1 - StructureTimeBonus)
     * (1 + RigTimeBonus)
     * (1 - ImplantTimeBonus)
```

Reactions use `1 - 0.04 * ReactionsLevel` instead of the Industry and Advanced
Industry factors, and TE is forced to 0. Negative rig time bonuses (for example
−0.48 for two T2 time rigs) reduce the multiplier. Implant time bonus is
clamped to 0–50%; all factors are clamped at zero.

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
- **`full_chain`** and **`optimal`**: recursively evaluate buildable inputs.
  A component is built when its evaluated unit cost is no greater than its
  market buy price (or no market price exists); otherwise it is bought.
  Evaluation is memoized, capped at depth 24 and 1000 nodes, and cycles fall
  back to a market purchase with a warning.

In the current engine `full_chain` and `optimal` use the same
build-if-cheaper comparison; they differ only in the mode label. The cost tree
reports each node as `build` or `buy`, its quantity, unit cost, total cost,
cost share, price source and confidence flags.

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
cycle/depth fallback, and 2 if any input used a fallback price source; it is
clamped to 0–100. `coverage` reports priced/total inputs, unpriced names and
thin names. Bottlenecks rank the largest cost nodes.

## Rankings, history, forecast and plans

- **Margins & opportunities** (`GET /api/v1/industry/margin`): stored rankings
  are computed with direct costs for a region/profile. The scheduled `industry`
  job defaults to The Forge (region 10000002) with `npc-max` and
  `engineering-t2`, skips outputs without a sell p5 or buy max price, retains
  partially priced items (confidence is lowered), sorts by margin and stores
  at most 2000 rows in `industry_opportunities`. `recompute=1` (or an empty
  stored table) recomputes on demand for any region/profile.
- **History** (`GET /api/v1/industry/history`): recomputes daily cost from
  stored order-book snapshots for the reachable recipe inputs (up to 2000
  types, 1–365 days) using current CCP global prices and SCI. Days without
  snapshots for an input are skipped; a warning is returned if no days cover
  the recipe.
- **Forecast** (`GET /api/v1/industry/forecast`): uses the current cost plus
  the stored 30-day price prediction for the output type/region (predicted
  sell p5 and 80% interval). If none is stored, the current price is used with
  a warning. Horizons are clamped to 1–90 days; stored predictions are 30-day
  models. The top five direct cost inputs receive ±20% one-at-a-time
  sensitivities.
- **Production plans** (`POST /api/v1/industry/plan`): calculates cost and
  shopping list (aggregated buy leaves), output units, job count
  `ceil(runs / max_runs)` using the SDE `max_production_limit` (1 job if the
  limit is unknown), build time, budget check and deadline check.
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

## Assumptions and limitations

- **SDE version and game patches:** recipes, probabilities, times and structure
  role bonuses depend on the imported SDE and hardcoded `IndustryStructures`
  values. New or changed game mechanics require a fresh SDE import and formula
  review. Unknown types missing from the SDE are shown as `#<id>` placeholders.
- **Skills:** recipe skill requirements are imported and displayed, and profile
  skill levels affect job time, but required-time-skill bonuses and individual
  skill prerequisites are not separately simulated. Profile skill levels are
  the assumptions used.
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
  trade is possible. Order-book depth, hauling costs, time to sell, competition
  and order fees beyond sales tax/broker fee are not deducted.
- **Rankings vs calculator:** stored opportunity rankings use direct costs for
  speed; open the calculator for full-chain build/buy comparisons, invention
  details and sensitivities. `full_chain` and `optimal` currently share the
  same comparison rule.
- **History and forecast:** history uses stored snapshot days and current
  global prices/SCI; forecasts reuse 30-day price predictions and assume
  current build costs remain representative. They are statistical estimates,
  not guarantees.
- **No financial advice:** all figures are estimates built from public data;
  verify in game before committing ISK.

## Related API fields and code

- Endpoints: `GET /api/v1/industry/profiles`, `GET /api/v1/industry/overview`,
  `GET /api/v1/industry/recipes`, `GET /api/v1/industry/items/{type_id}`,
  `POST /api/v1/industry/cost`, `POST /api/v1/industry/tree`,
  `GET /api/v1/industry/margin`, `GET /api/v1/industry/history`,
  `GET /api/v1/industry/forecast`, `POST /api/v1/industry/plan`,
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
