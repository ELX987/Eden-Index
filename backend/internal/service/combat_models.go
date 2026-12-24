package service

import (
	"encoding/json"
	"time"
)

// Combat methodology and default grouping configuration.
const (
	CombatMethodologyVersion  = "combat-v1"
	combatForgeRegionID       = 10000002
	combatDefaultGap          = 15 * time.Minute
	combatMaxGroupDuration    = 4 * time.Hour
	combatMinKills            = 2
	combatMinDestroyedISK     = 50e6
	combatMaxKillmailsJob     = 2000
	combatMaxItemsPerKill     = 1000
	combatMaxAttackersPerKill = 1000
	combatInsuranceAssumeProb = 0.5
	combatImpactScaleCapISK   = 100e9
)

// ImportJob is one asynchronous battle import request and its status.
// Request holds the parsed original request for workers; it is not rendered in
// job API responses.
type ImportJob struct {
	JobID          string           `json:"job_id"`
	Source         string           `json:"source"`
	Reference      string           `json:"reference"`
	Status         string           `json:"status"`
	Progress       string           `json:"progress"`
	Warnings       []string         `json:"warnings"`
	ResultBattleID int              `json:"result_battle_id"`
	Error          string           `json:"error"`
	KillmailCount  int              `json:"killmail_count"`
	RequestedAt    string           `json:"requested_at"`
	StartedAt      string           `json:"started_at"`
	FinishedAt     string           `json:"finished_at"`
	Request        ImportJobRequest `json:"-"`
}

// ImportJobRequest is the bounded user request accepted by POST /battles/import.
type ImportJobRequest struct {
	Source           string            `json:"source"`
	Reference        string            `json:"reference"`
	Title            string            `json:"title"`
	SourceURL        string            `json:"source_url"`
	KillmailIDs      []int64           `json:"killmail_ids"`
	KillmailHashes   []string          `json:"killmail_hashes"`
	References       []string          `json:"references"`
	KillmailPayloads []json.RawMessage `json:"killmail_payloads"`
	CSV              string            `json:"csv"`
	Group            bool              `json:"group"`
	Scope            string            `json:"scope"`
	StartedAt        string            `json:"started_at"`
	EndedAt          string            `json:"ended_at"`
	IdempotencyKey   string            `json:"idempotency_key"`
}

// AttackerInput is one attacker on a killmail. The name fields are filled from
// the request Names map or eve_names before storage so display never needs a
// second lookup.
type AttackerInput struct {
	CharacterID     int64   `json:"character_id"`
	CorporationID   int64   `json:"corporation_id"`
	AllianceID      int64   `json:"alliance_id"`
	ShipTypeID      int     `json:"ship_type_id"`
	WeaponTypeID    int     `json:"weapon_type_id"`
	DamageDone      int64   `json:"damage_done"`
	FinalBlow       bool    `json:"final_blow"`
	SecurityStatus  float64 `json:"security_status"`
	CharacterName   string  `json:"character_name,omitempty"`
	CorporationName string  `json:"corporation_name,omitempty"`
	AllianceName    string  `json:"alliance_name,omitempty"`
	ShipName        string  `json:"ship_name,omitempty"`
}

// ItemInput is one item stack on a killmail as reported by the source.
type ItemInput struct {
	ItemTypeID        int  `json:"item_type_id"`
	QuantityDestroyed int  `json:"quantity_destroyed"`
	QuantityDropped   int  `json:"quantity_dropped"`
	Flag              int  `json:"flag"`
	Singleton         bool `json:"singleton"`
	IsBPC             bool `json:"is_bpc,omitempty"`
}

// KillmailInput is the canonical killmail form accepted by ImportKillmails.
// DestroyedISK is optional and only used by the pure grouping helper to judge
// the skirmish value threshold before prices are applied.
type KillmailInput struct {
	KillmailID          int64           `json:"killmail_id"`
	Hash                string          `json:"hash"`
	OccurredAt          time.Time       `json:"occurred_at"`
	SystemID            int             `json:"system_id"`
	RegionID            int             `json:"region_id"`
	VictimCharacterID   int64           `json:"victim_character_id"`
	VictimCorporationID int64           `json:"victim_corporation_id"`
	VictimAllianceID    int64           `json:"victim_alliance_id"`
	VictimShipTypeID    int             `json:"victim_ship_type_id"`
	Attackers           []AttackerInput `json:"attackers"`
	Items               []ItemInput     `json:"items"`
	Source              string          `json:"source"`
	DestroyedISK        float64         `json:"destroyed_isk,omitempty"`
}

// ImportRequest is the batch passed to ImportKillmails. It is also what the
// ingestion worker builds after resolving external references to ESI killmails.
type ImportRequest struct {
	Source             string
	SourceID           string
	SourceURL          string
	Title              string
	Scope              string
	GroupingMethod     string
	GroupingConfidence float64
	ExplicitBattle     bool
	Killmails          []KillmailInput
	Names              map[int]string
	Provenance         map[string]any
	RawPayload         []byte
	RawRef             string
}

// ImportResult reports what an import created, merged or skipped.
type ImportResult struct {
	Battles       []BattleSummary `json:"battles"`
	BattleIDs     []int           `json:"battle_ids"`
	KillmailCount int             `json:"killmail_count"`
	NewKillmails  int             `json:"new_killmails"`
	MergedInto    []int           `json:"merged_into"`
	Warnings      []string        `json:"warnings"`
}

// BattleGroup is one inferred or explicit grouping of killmails.
type BattleGroup struct {
	Killmails  []KillmailInput
	StartedAt  time.Time
	EndedAt    time.Time
	SystemID   int
	IsSkirmish bool
	Method     string
	Confidence float64
	Scope      string
}

// BattleGroupOptions tunes the pure grouping algorithm. Zero values use the
// documented defaults (15 minute gap, 4 hour max span, 2 kills, 50M ISK).
type BattleGroupOptions struct {
	Gap             time.Duration
	MaxDuration     time.Duration
	MinKills        int
	MinDestroyedISK float64
	Scope           string
}

// BattleSummary is the compact battle row used in lists and drill-downs.
type BattleSummary struct {
	ID                   int     `json:"id"`
	Source               string  `json:"source"`
	SourceID             string  `json:"source_id"`
	SourceURL            string  `json:"source_url"`
	Title                string  `json:"title"`
	StartedAt            string  `json:"started_at"`
	EndedAt              string  `json:"ended_at"`
	RegionID             int     `json:"region_id"`
	RegionName           string  `json:"region_name"`
	SystemID             int     `json:"system_id"`
	SystemName           string  `json:"system_name"`
	Constellation        string  `json:"constellation"`
	Security             float64 `json:"security"`
	SecurityBand         string  `json:"security_band"`
	Scope                string  `json:"scope"`
	GroupingMethod       string  `json:"grouping_method"`
	GroupingConfidence   float64 `json:"grouping_confidence"`
	IsSkirmish           bool    `json:"is_skirmish"`
	KillmailCount        int     `json:"killmail_count"`
	DestroyedISK         float64 `json:"destroyed_isk"`
	DroppedISK           float64 `json:"dropped_isk"`
	GrossLossISK         float64 `json:"gross_loss_isk"`
	InsuranceEstISK      float64 `json:"insurance_est_isk"`
	NetLossISK           float64 `json:"net_loss_isk"`
	ReplacementDemandISK float64 `json:"replacement_demand_isk"`
	Confidence           float64 `json:"confidence"`
	ImpactScore          float64 `json:"impact_score"`
	ValuationAsOf        string  `json:"valuation_as_of"`
	ImportedAt           string  `json:"imported_at"`
}

// BattleHeader adds provenance and the latest valuation/impact to a summary
// for GET /battles/{id}.
type BattleHeader struct {
	BattleSummary
	Provenance map[string]any  `json:"provenance,omitempty"`
	Valuation  ValuationDetail `json:"valuation"`
	Impact     ImpactDetail    `json:"impact"`
}

// BattleAggregate is the input to ComputeBattleImpact.
type BattleAggregate struct {
	ID                   int
	RegionID             int
	RegionName           string
	SystemID             int
	StartedAt            string
	EndedAt              string
	DestroyedISK         float64
	DroppedISK           float64
	GrossLossISK         float64
	InsuranceEstISK      float64
	NetLossISK           float64
	ReplacementDemandISK float64
	KillmailCount        int
	Confidence           float64
	IsSkirmish           bool
}

// BasisShare is one price-basis contribution to a valuation.
type BasisShare struct {
	Basis    string  `json:"basis"`
	ISK      float64 `json:"isk"`
	SharePct float64 `json:"share_pct"`
}

// InsuranceBreakdown records the versioned insurance payout assumptions.
type InsuranceBreakdown struct {
	Basic                   float64 `json:"basic"`
	Expected                float64 `json:"expected"`
	Max                     float64 `json:"max"`
	AssumedLevelProbability float64 `json:"assumed_level_probability"`
}

// TopItem is one of the highest-value item lines in a valuation.
type TopItem struct {
	TypeID   int     `json:"type_id"`
	Name     string  `json:"name"`
	Quantity int     `json:"quantity"`
	ISK      float64 `json:"isk"`
}

// ValuationBreakdown is the stored breakdown_json payload.
type ValuationBreakdown struct {
	BasisMix      []BasisShare       `json:"basis_mix"`
	ItemCount     int                `json:"item_count"`
	PricedItems   int                `json:"priced_items"`
	UnpricedItems int                `json:"unpriced_items"`
	CoveragePct   float64            `json:"coverage_pct"`
	LagDays       int                `json:"lag_days"`
	Insurance     InsuranceBreakdown `json:"insurance"`
	TopItems      []TopItem          `json:"top_items"`
	Warnings      []string           `json:"warnings"`
}

// BattleValuation is a versioned battle valuation (also the ValuationDetail
// response shape).
type BattleValuation struct {
	ID                   int                `json:"id,omitempty"`
	BattleID             int                `json:"battle_id"`
	AsOf                 string             `json:"as_of"`
	MethodologyVersion   string             `json:"methodology_version"`
	DestroyedISK         float64            `json:"destroyed_isk"`
	DroppedISK           float64            `json:"dropped_isk"`
	GrossLossISK         float64            `json:"gross_loss_isk"`
	InsuranceBasicISK    float64            `json:"insurance_basic_isk"`
	InsuranceExpectedISK float64            `json:"insurance_expected_isk"`
	InsuranceMaxISK      float64            `json:"insurance_max_isk"`
	NetLossISK           float64            `json:"net_loss_isk"`
	ReplacementDemandISK float64            `json:"replacement_demand_isk"`
	MarketBasis          string             `json:"market_basis"`
	Coverage             float64            `json:"coverage"`
	Confidence           float64            `json:"confidence"`
	LagDays              int                `json:"lag_days"`
	Breakdown            ValuationBreakdown `json:"breakdown"`
}

// ValuationDetail is an alias for BattleValuation.
type ValuationDetail = BattleValuation

// BattleImpact is the stored regional impact row and ImpactDetail response.
type BattleImpact struct {
	BattleID           int            `json:"battle_id"`
	RegionID           int            `json:"region_id"`
	ImpactScore        float64        `json:"impact_score"`
	ScaleScore         float64        `json:"scale_score"`
	RarityPct          float64        `json:"rarity_pct"`
	AbsorptionScore    float64        `json:"absorption_score"`
	ProductionScore    float64        `json:"production_score"`
	StrategicShare     float64        `json:"strategic_share"`
	TempoScore         float64        `json:"tempo_score"`
	TradeAbsorptionPct float64        `json:"trade_absorption_pct"`
	ProductionPct      float64        `json:"production_pct"`
	BaselineWindow     int            `json:"baseline_window"`
	BaselineSample     int            `json:"baseline_sample"`
	BaselineSource     string         `json:"baseline_source"`
	Confidence         float64        `json:"confidence"`
	ComputedAt         string         `json:"computed_at"`
	Components         map[string]any `json:"components"`
}

// ImpactDetail is an alias for BattleImpact.
type ImpactDetail = BattleImpact

// StoredAttacker is an attacker with display names, stored in attackers_json.
type StoredAttacker = AttackerInput

// KillmailItemDetail is one exploded item line with its valuation basis.
type KillmailItemDetail struct {
	ItemIndex         int     `json:"item_index"`
	TypeID            int     `json:"type_id"`
	Name              string  `json:"name"`
	QuantityDestroyed int     `json:"quantity_destroyed"`
	QuantityDropped   int     `json:"quantity_dropped"`
	Flag              int     `json:"flag"`
	Singleton         bool    `json:"singleton"`
	IsBPC             bool    `json:"is_bpc"`
	IsHull            bool    `json:"is_hull"`
	UnitValue         float64 `json:"unit_value"`
	ValueBasis        string  `json:"value_basis"`
	Confidence        float64 `json:"confidence"`
}

// KillmailSummary is one canonical killmail with its economic facts.
type KillmailSummary struct {
	KillmailID            int64                `json:"killmail_id"`
	BattleID              int                  `json:"battle_id"`
	OccurredAt            string               `json:"occurred_at"`
	SystemID              int                  `json:"system_id"`
	RegionID              int                  `json:"region_id"`
	VictimCharacterID     int64                `json:"victim_character_id"`
	VictimCharacterName   string               `json:"victim_character_name"`
	VictimCorporationID   int64                `json:"victim_corporation_id"`
	VictimCorporationName string               `json:"victim_corporation_name"`
	VictimAllianceID      int64                `json:"victim_alliance_id"`
	VictimAllianceName    string               `json:"victim_alliance_name"`
	VictimShipTypeID      int                  `json:"victim_ship_type_id"`
	VictimShipName        string               `json:"victim_ship_name"`
	VictimShipClass       string               `json:"victim_ship_class"`
	AttackerCount         int                  `json:"attacker_count"`
	DestroyedISK          float64              `json:"destroyed_isk"`
	DroppedISK            float64              `json:"dropped_isk"`
	GrossLossISK          float64              `json:"gross_loss_isk"`
	InsuranceEstISK       float64              `json:"insurance_est_isk"`
	NetLossISK            float64              `json:"net_loss_isk"`
	TotalValueISK         float64              `json:"total_value_isk"`
	ValuationAsOf         string               `json:"valuation_as_of"`
	ValuationLagDays      int                  `json:"valuation_lag_days"`
	PriceCoverage         float64              `json:"price_coverage"`
	Confidence            float64              `json:"confidence"`
	Source                string               `json:"source"`
	Attackers             []StoredAttacker     `json:"attackers"`
	Items                 []KillmailItemDetail `json:"items"`
}

// KillmailDetail is a killmail with exploded attackers and items. The JSON is
// flat, matching KillmailSummary plus attackers/items.
type KillmailDetail struct {
	KillmailSummary
}

// KillmailResponse is the GET /killmails/{id} response.
type KillmailResponse struct {
	KillmailDetail
	Battle *BattleSummary `json:"battle,omitempty"`
}

// KillmailListResponse is the paginated killmail list for a battle.
type KillmailListResponse struct {
	Count     int              `json:"count"`
	Total     int              `json:"total"`
	Limit     int              `json:"limit"`
	Offset    int              `json:"offset"`
	Killmails []KillmailDetail `json:"killmails"`
}

// BattleTimelineBucket is one 5-minute timeline bucket.
type BattleTimelineBucket struct {
	Time         string  `json:"time"`
	Kills        int     `json:"kills"`
	DestroyedISK float64 `json:"destroyed_isk"`
	DroppedISK   float64 `json:"dropped_isk"`
}

// BattleShipBreakdown is victim hull losses inside a battle.
type BattleShipBreakdown struct {
	TypeID       int     `json:"type_id"`
	Name         string  `json:"name"`
	ShipClass    string  `json:"ship_class"`
	Losses       int     `json:"losses"`
	DestroyedISK float64 `json:"destroyed_isk"`
}

// BattleItemBreakdown is aggregated item losses inside a battle.
type BattleItemBreakdown struct {
	TypeID            int     `json:"type_id"`
	Name              string  `json:"name"`
	QuantityDestroyed int     `json:"quantity_destroyed"`
	QuantityDropped   int     `json:"quantity_dropped"`
	ISKDestroyed      float64 `json:"isk_destroyed"`
	ISKDropped        float64 `json:"isk_dropped"`
}

// ParticipantShip is one hull flown by a battle participant.
type ParticipantShip struct {
	TypeID int    `json:"type_id"`
	Name   string `json:"name"`
	Count  int    `json:"count"`
}

// BattleParticipant is an aggregated character/corp/alliance participation row.
type BattleParticipant struct {
	EntityType   string            `json:"entity_type"`
	EntityID     int64             `json:"entity_id"`
	Name         string            `json:"name"`
	Role         string            `json:"role"`
	Kills        int               `json:"kills"`
	Losses       int               `json:"losses"`
	ISKDestroyed float64           `json:"isk_destroyed"`
	ISKLost      float64           `json:"isk_lost"`
	Ships        []ParticipantShip `json:"ships"`
	FirstSeen    string            `json:"first_seen"`
	LastSeen     string            `json:"last_seen"`
}

// ValuationHistoryRow is one versioned valuation in a battle's history.
type ValuationHistoryRow struct {
	ID           int     `json:"id"`
	AsOf         string  `json:"as_of"`
	DestroyedISK float64 `json:"destroyed_isk"`
	DroppedISK   float64 `json:"dropped_isk"`
	GrossLossISK float64 `json:"gross_loss_isk"`
	NetLossISK   float64 `json:"net_loss_isk"`
	Confidence   float64 `json:"confidence"`
	LagDays      int     `json:"lag_days"`
	MarketBasis  string  `json:"market_basis"`
}

// BattleDetail is the full GET /battles/{id} response.
type BattleDetail struct {
	Battle           BattleHeader           `json:"battle"`
	Valuation        ValuationDetail        `json:"valuation"`
	Impact           ImpactDetail           `json:"impact"`
	Timeline         []BattleTimelineBucket `json:"timeline"`
	ShipBreakdown    []BattleShipBreakdown  `json:"ship_breakdown"`
	ItemBreakdown    []BattleItemBreakdown  `json:"item_breakdown"`
	Participants     []BattleParticipant    `json:"participants"`
	Killmails        []KillmailDetail       `json:"killmails"`
	KillmailTotal    int                    `json:"killmail_total"`
	RegionalContext  RegionCombatSummary    `json:"regional_context"`
	ValuationHistory []ValuationHistoryRow  `json:"valuation_history"`
	Provenance       map[string]any         `json:"provenance"`
}

// BattleFilter selects and sorts the battle list.
type BattleFilter struct {
	RegionID      int
	SystemID      int
	From          string
	To            string
	Source        string
	MinValue      *float64
	MaxValue      *float64
	MinImpact     *float64
	MaxImpact     *float64
	MinConfidence *float64
	ShipClass     string
	TypeID        int
	Q             string
	Skirmish      *bool
	Sort          string
	Limit         int
	Offset        int
}

// BattleListSummary is the aggregate over the full filtered battle set.
type BattleListSummary struct {
	DestroyedISK  float64 `json:"destroyed_isk"`
	DroppedISK    float64 `json:"dropped_isk"`
	KillmailCount int     `json:"killmail_count"`
	Battles       int     `json:"battles"`
	AvgImpact     float64 `json:"avg_impact"`
	MaxImpact     float64 `json:"max_impact"`
}

// BattleListResponse is the GET /battles response.
type BattleListResponse struct {
	Count   int               `json:"count"`
	Total   int               `json:"total"`
	Limit   int               `json:"limit"`
	Offset  int               `json:"offset"`
	Battles []BattleSummary   `json:"battles"`
	Summary BattleListSummary `json:"summary"`
}

// RegionCombatTotals is the regional summary KPI block.
type RegionCombatTotals struct {
	Battles              int     `json:"battles"`
	Kills                int     `json:"kills"`
	DestroyedISK         float64 `json:"destroyed_isk"`
	DroppedISK           float64 `json:"dropped_isk"`
	ReplacementDemandISK float64 `json:"replacement_demand_isk"`
	UniquePilots         int     `json:"unique_pilots"`
	CapitalLosses        int     `json:"capital_losses"`
	StructureLosses      int     `json:"structure_losses"`
	ImportedKills        int     `json:"imported_kills"`
	ImportedISKDestroyed float64 `json:"imported_isk_destroyed"`
	MERKills             float64 `json:"mer_kills"`
	MERISKDestroyed      float64 `json:"mer_isk_destroyed"`
	AvgImpact            float64 `json:"avg_impact"`
	MaxImpact            float64 `json:"max_impact"`
}

// RegionBaseline is the stored combat baseline for the region.
type RegionBaseline struct {
	WindowDays int     `json:"window_days"`
	SampleN    int     `json:"sample_n"`
	P50        float64 `json:"p50"`
	P75        float64 `json:"p75"`
	P90        float64 `json:"p90"`
	P95        float64 `json:"p95"`
	P99        float64 `json:"p99"`
	MaxValue   float64 `json:"max_value"`
	SourceMix  string  `json:"source_mix"`
}

// RegionCombatContext is the regional market/production context.
type RegionCombatContext struct {
	TradeDailyISK         float64 `json:"trade_daily_isk"`
	TradeAbsorptionPct    float64 `json:"trade_absorption_pct"`
	MonthlyProducedValue  float64 `json:"monthly_produced_value"`
	ProductionPressurePct float64 `json:"production_pressure_pct"`
	TradeSource           string  `json:"trade_source"`
	ProductionSource      string  `json:"production_source"`
}

// RegionDailyRow is one day of the regional combat rollup.
type RegionDailyRow struct {
	Day                  string  `json:"day"`
	Kills                int     `json:"kills"`
	ISKDestroyed         float64 `json:"isk_destroyed"`
	ISKDropped           float64 `json:"isk_dropped"`
	Battles              int     `json:"battles"`
	UniquePilots         int     `json:"unique_pilots"`
	CapitalLosses        int     `json:"capital_losses"`
	StructureLosses      int     `json:"structure_losses"`
	ImportedKills        int     `json:"imported_kills"`
	ImportedISKDestroyed float64 `json:"imported_isk_destroyed"`
	ImportedBattles      int     `json:"imported_battles"`
	MERKills             float64 `json:"mer_kills"`
	MERISKDestroyed      float64 `json:"mer_isk_destroyed"`
	SourceCoverage       string  `json:"source_coverage"`
}

// RegionSystemCombat is one system's activity inside a region window.
type RegionSystemCombat struct {
	SystemID     int     `json:"system_id"`
	SystemName   string  `json:"system_name"`
	Kills        int     `json:"kills"`
	ISKDestroyed float64 `json:"isk_destroyed"`
	Battles      int     `json:"battles"`
}

// RegionHullLoss is one hull in the region loss leaderboard.
type RegionHullLoss struct {
	TypeID       int     `json:"type_id"`
	Name         string  `json:"name"`
	ShipClass    string  `json:"ship_class"`
	Losses       int     `json:"losses"`
	ISKDestroyed float64 `json:"isk_destroyed"`
}

// RegionCombatSources flags which sources contributed.
type RegionCombatSources struct {
	MER      bool `json:"mer"`
	Imported bool `json:"imported"`
}

// RegionCombatSummary is the GET /regions/{id}/combat response.
type RegionCombatSummary struct {
	RegionID   int                  `json:"region_id"`
	RegionName string               `json:"region_name"`
	WindowDays int                  `json:"window_days"`
	AsOf       string               `json:"as_of"`
	Summary    RegionCombatTotals   `json:"summary"`
	Confidence float64              `json:"confidence"`
	Baseline   RegionBaseline       `json:"baseline"`
	Context    RegionCombatContext  `json:"context"`
	Series     []RegionDailyRow     `json:"series"`
	Systems    []RegionSystemCombat `json:"systems"`
	TopHulls   []RegionHullLoss     `json:"top_hulls"`
	Battles    []BattleSummary      `json:"battles"`
	Sources    RegionCombatSources  `json:"sources"`
	Warnings   []string             `json:"warnings"`
}

// SystemCombatTotals is the system summary KPI block.
type SystemCombatTotals struct {
	Battles         int     `json:"battles"`
	Kills           int     `json:"kills"`
	DestroyedISK    float64 `json:"destroyed_isk"`
	DroppedISK      float64 `json:"dropped_isk"`
	UniquePilots    int     `json:"unique_pilots"`
	CapitalLosses   int     `json:"capital_losses"`
	StructureLosses int     `json:"structure_losses"`
}

// SystemCombatSummary is the GET /combat/systems/{id} response.
type SystemCombatSummary struct {
	SystemID        int                `json:"system_id"`
	SystemName      string             `json:"system_name"`
	RegionID        int                `json:"region_id"`
	RegionName      string             `json:"region_name"`
	Security        float64            `json:"security"`
	SecurityBand    string             `json:"security_band"`
	Constellation   string             `json:"constellation"`
	WindowDays      int                `json:"window_days"`
	Summary         SystemCombatTotals `json:"summary"`
	Battles         []BattleSummary    `json:"battles"`
	RecentKillmails []KillmailSummary  `json:"recent_killmails"`
	TopHulls        []RegionHullLoss   `json:"top_hulls"`
	Warnings        []string           `json:"warnings"`
}

// OverviewTotals is the global combat overview KPI block.
type OverviewTotals struct {
	Battles              int     `json:"battles"`
	Kills                int     `json:"kills"`
	DestroyedISK         float64 `json:"destroyed_isk"`
	DroppedISK           float64 `json:"dropped_isk"`
	ReplacementDemandISK float64 `json:"replacement_demand_isk"`
	ImportedKillmails    int     `json:"imported_killmails"`
	RegionsWithBattles   int     `json:"regions_with_battles"`
}

// OverviewRegionRow is a top region in the combat overview.
type OverviewRegionRow struct {
	RegionID     int     `json:"region_id"`
	RegionName   string  `json:"region_name"`
	Battles      int     `json:"battles"`
	Kills        int     `json:"kills"`
	ISKDestroyed float64 `json:"isk_destroyed"`
	MaxImpact    float64 `json:"max_impact"`
}

// OverviewInsurance reports insurance price freshness.
type OverviewInsurance struct {
	Types     int    `json:"types"`
	FetchedAt string `json:"fetched_at"`
	Stale     bool   `json:"stale"`
}

// OverviewRollup reports rollup table coverage.
type OverviewRollup struct {
	Rows      int    `json:"rows"`
	LatestDay string `json:"latest_day"`
}

// CombatOverview is the GET /combat/overview response.
type CombatOverview struct {
	AsOf          string              `json:"as_of"`
	Totals        OverviewTotals      `json:"totals"`
	RecentBattles []BattleSummary     `json:"recent_battles"`
	TopRegions    []OverviewRegionRow `json:"top_regions"`
	RecentImports []ImportJob         `json:"recent_imports"`
	Insurance     OverviewInsurance   `json:"insurance"`
	Rollup        OverviewRollup      `json:"rollup"`
	Warnings      []string            `json:"warnings"`
}

// RollupResult is returned by RunRollup.
type RollupResult struct {
	Rows            int     `json:"rows"`
	Days            int     `json:"days"`
	Regions         int     `json:"regions"`
	ImportedKills   int     `json:"imported_kills"`
	ImportedBattles int     `json:"imported_battles"`
	MERKills        float64 `json:"mer_kills"`
	FromDay         string  `json:"from_day"`
	ToDay           string  `json:"to_day"`
}

// InsurancePrice is one ESI /insurance/prices/ row accepted by
// UpsertInsurancePrices.
type InsurancePrice struct {
	TypeID int     `json:"type_id"`
	Level  string  `json:"level"`
	Cost   float64 `json:"cost"`
	Payout float64 `json:"payout"`
}
