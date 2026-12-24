// Package config loads runtime configuration for Eden Index from environment
// variables, with sensible defaults so the service runs with zero setup.
package config

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the full runtime configuration.
type Config struct {
	// HTTP
	ListenAddr  string // EDEN_LISTEN (default ":8080")
	FrontendDir string // EDEN_FRONTEND_DIR, directory with built frontend (optional)
	AdminToken  string // EDEN_ADMIN_TOKEN, static API token for scripts (optional)
	AdminUser   string // EDEN_ADMIN_USER, admin panel login name (default "admin")
	// EDEN_ADMIN_PASSWORD, admin panel password. When neither it nor
	// EDEN_ADMIN_TOKEN is set a random password is generated at startup and
	// printed to the server log, so admin features are never left open.
	AdminPassword  string
	CORSOrigin     string  // EDEN_CORS_ORIGIN, extra origin allowed to call the API cross-site (default none: same origin only)
	TrustProxy     bool    // EDEN_TRUST_PROXY=1 when behind a reverse proxy that sets X-Forwarded-For / X-Forwarded-Proto
	RateLimit      float64 // EDEN_RATE_LIMIT, sustained API requests per second per client IP (default 10; 0 disables)
	RateBurst      int     // EDEN_RATE_BURST, burst size per client IP (default 60)
	APIConcurrency int     // EDEN_API_CONCURRENCY, max in-flight API requests (default 16)

	// Database
	DBDriver string // EDEN_DB_DRIVER: "sqlite" (default) or "postgres"
	DBDSN    string // EDEN_DB_DSN: file path for sqlite, connection string for postgres

	// ESI
	ESIBaseURL     string  // EDEN_ESI_BASE (default https://esi.evetech.net)
	UserAgent      string  // EDEN_USER_AGENT; CCP asks for contact info here
	ESIRate        float64 // EDEN_ESI_RPS, max requests per second (default 15)
	ESIConcurrency int     // EDEN_ESI_CONCURRENCY (default 8)

	// Ingestion schedule
	DisableIngestion bool          // EDEN_NO_INGEST=1 disables background jobs (API only)
	SnapshotInterval time.Duration // EDEN_SNAPSHOT_INTERVAL (default 1h)
	HistoryInterval  time.Duration // EDEN_HISTORY_INTERVAL (default 6h)
	StaticInterval   time.Duration // EDEN_STATIC_INTERVAL (default 168h)
	SnapshotRetain   int           // EDEN_SNAPSHOT_RETAIN_DAYS (default 120; 0 disables pruning)
	AlertWebhook     string        // EDEN_ALERT_WEBHOOK, optional Discord/Slack webhook for price alerts
	// EDEN_HISTORY_SWEEP, top N most-ordered items per region whose trade
	// history is refreshed daily for the regional trade totals (default 150, 0 = off)
	HistorySweep int

	// CCP Monthly Economic Report (Economics pages)
	DisableMER  bool   // EDEN_NO_MER=1 disables the MER importer
	MERBaseURL  string // EDEN_MER_BASE (default https://data.everef.net/ccp/mer)
	MERBackfill int    // EDEN_MER_BACKFILL, months of regional MER data to import on first run (default 12)
	MERDir      string // EDEN_MER_DIR, folder of extracted reports, one YYYYMM subfolder each (default ../MER)

	// Public contracts (no login: only /contracts/public routes are used)
	DisableContracts    bool          // EDEN_NO_CONTRACTS=1 disables the contract scanner
	ContractRegions     []int         // EDEN_CONTRACT_REGIONS: comma-separated region ids, or "all" (nil)
	ContractInterval    time.Duration // EDEN_CONTRACT_INTERVAL (default 30m; 0 disables the scanner)
	ContractItemBudget  int           // EDEN_CONTRACT_ITEM_BUDGET, max contract item fetches per scan (default 4000)
	ContractAlertProfit float64       // EDEN_CONTRACT_ALERT_PROFIT, post contracts with at least this net profit to the webhook (0 = off)

	// Zkillboard (external public killboard; supplements MER/ESI on the system
	// threat page). The API is rate-limited and has no authentication.
	DisableZkill bool    // EDEN_NO_ZKILL=1 disables Zkillboard ingestion
	ZkillBaseURL string  // EDEN_ZKILL_BASE (default https://zkillboard.com/api)
	ZkillRate    float64 // EDEN_ZKILL_RPS, max requests per second (default 1)
	ZkillLimit   int     // EDEN_ZKILL_LIMIT, systems refreshed per run (default 300; 0 = off)

	// Static data export for Industry Intelligence.
	DisableSDE bool   // EDEN_NO_SDE=1 disables the SDE recipe importer
	SDEURL     string // EDEN_SDE_URL, JSONL SDE archive URL
	SDEDir     string // EDEN_SDE_DIR, local ZIP or extracted directory (takes precedence over URL)
	SDECache   string // EDEN_SDE_CACHE, downloaded archive cache path

	// Combat & Battle Intelligence.
	DisableCombat      bool          // EDEN_NO_COMBAT=1 disables the combat import/rollup job
	CombatInterval     time.Duration // EDEN_COMBAT_INTERVAL (default 1h)
	CombatImportLimit  int           // EDEN_COMBAT_IMPORT_LIMIT, max killmails per import job (default 2000)
	CombatRefreshDays  int           // EDEN_COMBAT_REFRESH_DAYS, recent battles revalued per run (default 45)
	CombatRefreshLimit int           // EDEN_COMBAT_REFRESH_LIMIT, battles revalued per run (default 50)

	// loadErr records malformed environment values so Validate fails instead of
	// silently falling back to defaults.
	loadErr error
}

// DefaultContractRegions are the five empire trade hub regions.
var DefaultContractRegions = []int{10000002, 10000043, 10000032, 10000042, 10000030}

// Load reads configuration from the environment. Malformed values are recorded
// and reported by Validate.
func Load() *Config {
	l := &loader{}
	c := &Config{
		ListenAddr:     l.str("EDEN_LISTEN", ":8080"),
		FrontendDir:    l.str("EDEN_FRONTEND_DIR", "../frontend/dist"),
		AdminToken:     l.str("EDEN_ADMIN_TOKEN", ""),
		AdminUser:      l.str("EDEN_ADMIN_USER", "admin"),
		AdminPassword:  l.str("EDEN_ADMIN_PASSWORD", ""),
		CORSOrigin:     l.str("EDEN_CORS_ORIGIN", ""),
		TrustProxy:     l.boolean("EDEN_TRUST_PROXY"),
		RateLimit:      l.float("EDEN_RATE_LIMIT", 10),
		RateBurst:      l.integer("EDEN_RATE_BURST", 60),
		APIConcurrency: l.integer("EDEN_API_CONCURRENCY", 16),

		DBDriver: strings.ToLower(l.str("EDEN_DB_DRIVER", "sqlite")),
		DBDSN:    l.str("EDEN_DB_DSN", "eden-index.db"),

		ESIBaseURL:     strings.TrimRight(l.str("EDEN_ESI_BASE", "https://esi.evetech.net"), "/"),
		UserAgent:      l.str("EDEN_USER_AGENT", "EdenIndex/1.0 (market analysis; set EDEN_USER_AGENT to include contact info)"),
		ESIRate:        l.float("EDEN_ESI_RPS", 15),
		ESIConcurrency: l.integer("EDEN_ESI_CONCURRENCY", 8),

		DisableIngestion: l.boolean("EDEN_NO_INGEST"),
		SnapshotInterval: l.duration("EDEN_SNAPSHOT_INTERVAL", time.Hour),
		HistoryInterval:  l.duration("EDEN_HISTORY_INTERVAL", 6*time.Hour),
		StaticInterval:   l.duration("EDEN_STATIC_INTERVAL", 7*24*time.Hour),
		SnapshotRetain:   l.integer("EDEN_SNAPSHOT_RETAIN_DAYS", 120),
		AlertWebhook:     l.str("EDEN_ALERT_WEBHOOK", ""),
		HistorySweep:     l.integer("EDEN_HISTORY_SWEEP", 150),

		DisableMER:  l.boolean("EDEN_NO_MER"),
		MERBaseURL:  strings.TrimRight(l.str("EDEN_MER_BASE", "https://data.everef.net/ccp/mer"), "/"),
		MERBackfill: l.integer("EDEN_MER_BACKFILL", 12),
		MERDir:      l.str("EDEN_MER_DIR", "../MER"),

		DisableContracts:    l.boolean("EDEN_NO_CONTRACTS"),
		ContractRegions:     l.regions("EDEN_CONTRACT_REGIONS"),
		ContractInterval:    l.duration("EDEN_CONTRACT_INTERVAL", 30*time.Minute),
		ContractItemBudget:  l.integer("EDEN_CONTRACT_ITEM_BUDGET", 4000),
		ContractAlertProfit: l.float("EDEN_CONTRACT_ALERT_PROFIT", 0),

		DisableZkill: l.boolean("EDEN_NO_ZKILL"),
		ZkillBaseURL: strings.TrimRight(l.str("EDEN_ZKILL_BASE", "https://zkillboard.com/api"), "/"),
		ZkillRate:    l.float("EDEN_ZKILL_RPS", 1),
		ZkillLimit:   l.integer("EDEN_ZKILL_LIMIT", 300),

		DisableSDE: l.boolean("EDEN_NO_SDE"),
		SDEURL:     strings.TrimSpace(l.str("EDEN_SDE_URL", "https://data.everef.net/ccp/sde/eve-online-static-data-latest-jsonl.zip")),
		SDEDir:     strings.TrimSpace(l.str("EDEN_SDE_DIR", "")),
		SDECache:   strings.TrimSpace(l.str("EDEN_SDE_CACHE", "")),

		DisableCombat:      l.boolean("EDEN_NO_COMBAT"),
		CombatInterval:     l.duration("EDEN_COMBAT_INTERVAL", time.Hour),
		CombatImportLimit:  l.integer("EDEN_COMBAT_IMPORT_LIMIT", 2000),
		CombatRefreshDays:  l.integer("EDEN_COMBAT_REFRESH_DAYS", 45),
		CombatRefreshLimit: l.integer("EDEN_COMBAT_REFRESH_LIMIT", 50),
	}
	if len(l.errs) > 0 {
		c.loadErr = fmt.Errorf("%s", strings.Join(l.errs, "; "))
	}
	return c
}

type loader struct{ errs []string }

func (l *loader) errf(format string, args ...any) {
	l.errs = append(l.errs, fmt.Sprintf(format, args...))
}

func lookup(key string) (string, bool) {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return "", false
	}
	return raw, true
}

func (l *loader) str(key, def string) string {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	return v
}

func (l *loader) integer(key string, def int) int {
	raw, ok := lookup(key)
	if !ok {
		return def
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		l.errf("%s must be an integer, got %q", key, raw)
		return def
	}
	return v
}

func (l *loader) float(key string, def float64) float64 {
	raw, ok := lookup(key)
	if !ok {
		return def
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		l.errf("%s must be a finite number, got %q", key, raw)
		return def
	}
	return v
}

func (l *loader) boolean(key string) bool {
	raw, ok := lookup(key)
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		l.errf("%s must be a boolean (1/0, true/false, yes/no, on/off), got %q", key, raw)
		return false
	}
}

func (l *loader) duration(key string, def time.Duration) time.Duration {
	raw, ok := lookup(key)
	if !ok {
		return def
	}
	v, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil {
		l.errf("%s must be a duration (e.g. 30m, 1h), got %q", key, raw)
		return def
	}
	return v
}

// regions parses EDEN_CONTRACT_REGIONS. Empty means the hub regions; "all"
// (nil) means every region with a market.
func (l *loader) regions(key string) []int {
	raw, ok := lookup(key)
	if !ok {
		return DefaultContractRegions
	}
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "all" {
		return nil
	}
	var out []int
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		v, err := strconv.Atoi(p)
		if err != nil || v <= 0 {
			l.errf("%s must be a comma-separated list of positive region ids or \"all\", got %q", key, raw)
			continue
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return DefaultContractRegions
	}
	return out
}

// Validate checks the loaded configuration before the server starts. It is
// deliberately strict: a typo in EDEN_ESI_RPS should fail at startup, not
// silently fall back to a different behaviour in the field.
func (c *Config) Validate() error {
	if c.loadErr != nil {
		return c.loadErr
	}
	if strings.TrimSpace(c.ListenAddr) == "" {
		return fmt.Errorf("EDEN_LISTEN must not be empty")
	}
	switch c.DBDriver {
	case "sqlite", "sqlite3", "postgres", "postgresql", "pgx":
	default:
		return fmt.Errorf("EDEN_DB_DRIVER must be sqlite or postgres, got %q", c.DBDriver)
	}
	if c.ESIRate <= 0 {
		return fmt.Errorf("EDEN_ESI_RPS must be greater than 0")
	}
	if c.ESIConcurrency < 1 {
		return fmt.Errorf("EDEN_ESI_CONCURRENCY must be at least 1")
	}
	if c.RateLimit < 0 {
		return fmt.Errorf("EDEN_RATE_LIMIT must be zero or greater")
	}
	if c.RateBurst < 1 {
		return fmt.Errorf("EDEN_RATE_BURST must be at least 1")
	}
	if c.APIConcurrency < 1 {
		return fmt.Errorf("EDEN_API_CONCURRENCY must be at least 1")
	}
	if c.SnapshotInterval <= 0 || c.HistoryInterval <= 0 || c.StaticInterval <= 0 || c.ContractInterval < 0 {
		return fmt.Errorf("ingestion intervals must be positive (contract interval may be zero to disable)")
	}
	if c.SnapshotRetain < 0 {
		return fmt.Errorf("EDEN_SNAPSHOT_RETAIN_DAYS must be zero or greater")
	}
	if c.HistorySweep < 0 {
		return fmt.Errorf("EDEN_HISTORY_SWEEP must be zero or greater")
	}
	if c.MERBackfill < 0 {
		return fmt.Errorf("EDEN_MER_BACKFILL must be zero or greater")
	}
	if c.ContractItemBudget < 1 {
		return fmt.Errorf("EDEN_CONTRACT_ITEM_BUDGET must be at least 1")
	}
	if c.ContractAlertProfit < 0 || math.IsNaN(c.ContractAlertProfit) || math.IsInf(c.ContractAlertProfit, 0) {
		return fmt.Errorf("EDEN_CONTRACT_ALERT_PROFIT must be zero or greater")
	}
	if c.ZkillRate <= 0 {
		return fmt.Errorf("EDEN_ZKILL_RPS must be greater than 0")
	}
	if c.ZkillLimit < 0 {
		return fmt.Errorf("EDEN_ZKILL_LIMIT must be zero or greater")
	}
	if c.CombatInterval < 0 {
		return fmt.Errorf("EDEN_COMBAT_INTERVAL must be zero or greater")
	}
	if c.CombatImportLimit < 1 || c.CombatImportLimit > 10000 {
		return fmt.Errorf("EDEN_COMBAT_IMPORT_LIMIT must be between 1 and 10000")
	}
	if c.CombatRefreshDays < 0 || c.CombatRefreshLimit < 0 {
		return fmt.Errorf("EDEN_COMBAT_REFRESH_DAYS and EDEN_COMBAT_REFRESH_LIMIT must be zero or greater")
	}
	if strings.TrimSpace(c.UserAgent) == "" {
		return fmt.Errorf("EDEN_USER_AGENT must not be empty")
	}
	return nil
}
