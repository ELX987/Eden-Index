// Package config loads runtime configuration for Eden Index from environment
// variables, with sensible defaults so the service runs with zero setup.
package config

import (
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
	AdminPassword string
	CORSOrigin    string  // EDEN_CORS_ORIGIN, extra origin allowed to call the API cross-site (default none: same origin only)
	TrustProxy    bool    // EDEN_TRUST_PROXY=1 when behind a reverse proxy that sets X-Forwarded-For / X-Forwarded-Proto
	RateLimit     float64 // EDEN_RATE_LIMIT, sustained API requests per second per client IP (default 10)
	RateBurst     int     // EDEN_RATE_BURST, burst size per client IP (default 60)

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
	SnapshotRetain   int           // EDEN_SNAPSHOT_RETAIN_DAYS (default 120)
	AlertWebhook     string        // EDEN_ALERT_WEBHOOK, optional Discord/Slack webhook for price alerts
	// EDEN_HISTORY_SWEEP, top N most-ordered items per region whose trade
	// history is refreshed daily for the regional trade totals (default 150, 0 = off)
	HistorySweep int

	// CCP Monthly Economic Report (Economics pages)
	DisableMER  bool   // EDEN_NO_MER=1 disables the MER importer
	MERBaseURL  string // EDEN_MER_BASE (default https://web.ccpgamescdn.com/aws/community)
	MERBackfill int    // EDEN_MER_BACKFILL, months of regional MER data to import on first run (default 12)
	MERDir      string // EDEN_MER_DIR, folder of extracted reports, one YYYYMM subfolder each (default ../MER)

	// Public contracts (no login: only /contracts/public routes are used)
	DisableContracts    bool          // EDEN_NO_CONTRACTS=1 disables the contract scanner
	ContractRegions     []int         // EDEN_CONTRACT_REGIONS: comma-separated region ids, or "all" (nil)
	ContractInterval    time.Duration // EDEN_CONTRACT_INTERVAL (default 30m; ESI caches public contracts for 30 min)
	ContractItemBudget  int           // EDEN_CONTRACT_ITEM_BUDGET, max contract item fetches per scan (default 4000)
	ContractAlertProfit float64       // EDEN_CONTRACT_ALERT_PROFIT, post contracts with at least this net profit to the webhook (0 = off)
}

// DefaultContractRegions are the five empire trade hub regions.
var DefaultContractRegions = []int{10000002, 10000043, 10000032, 10000042, 10000030}

// Load reads configuration from the environment.
func Load() *Config {
	return &Config{
		ListenAddr:    env("EDEN_LISTEN", ":8080"),
		FrontendDir:   env("EDEN_FRONTEND_DIR", "../frontend/dist"),
		AdminToken:    env("EDEN_ADMIN_TOKEN", ""),
		AdminUser:     env("EDEN_ADMIN_USER", "admin"),
		AdminPassword: env("EDEN_ADMIN_PASSWORD", ""),
		CORSOrigin:    env("EDEN_CORS_ORIGIN", ""),
		TrustProxy:    envBool("EDEN_TRUST_PROXY"),
		RateLimit:     envFloat("EDEN_RATE_LIMIT", 10),
		RateBurst:     envInt("EDEN_RATE_BURST", 60),

		DBDriver: strings.ToLower(env("EDEN_DB_DRIVER", "sqlite")),
		DBDSN:    env("EDEN_DB_DSN", "eden-index.db"),

		ESIBaseURL:     strings.TrimRight(env("EDEN_ESI_BASE", "https://esi.evetech.net"), "/"),
		UserAgent:      env("EDEN_USER_AGENT", "EdenIndex/1.0 (market analysis; set EDEN_USER_AGENT to include contact info)"),
		ESIRate:        envFloat("EDEN_ESI_RPS", 15),
		ESIConcurrency: envInt("EDEN_ESI_CONCURRENCY", 8),

		DisableIngestion: envBool("EDEN_NO_INGEST"),
		SnapshotInterval: envDuration("EDEN_SNAPSHOT_INTERVAL", time.Hour),
		HistoryInterval:  envDuration("EDEN_HISTORY_INTERVAL", 6*time.Hour),
		StaticInterval:   envDuration("EDEN_STATIC_INTERVAL", 7*24*time.Hour),
		SnapshotRetain:   envInt("EDEN_SNAPSHOT_RETAIN_DAYS", 120),
		AlertWebhook:     env("EDEN_ALERT_WEBHOOK", ""),
		HistorySweep:     envIntOrZero("EDEN_HISTORY_SWEEP", 150),

		DisableMER:  envBool("EDEN_NO_MER"),
		MERBaseURL:  strings.TrimRight(env("EDEN_MER_BASE", "https://web.ccpgamescdn.com/aws/community"), "/"),
		MERBackfill: envIntOrZero("EDEN_MER_BACKFILL", 12),
		MERDir:      env("EDEN_MER_DIR", "../MER"),

		DisableContracts:    envBool("EDEN_NO_CONTRACTS"),
		ContractRegions:     regionList(env("EDEN_CONTRACT_REGIONS", "")),
		ContractInterval:    envDuration("EDEN_CONTRACT_INTERVAL", 30*time.Minute),
		ContractItemBudget:  envInt("EDEN_CONTRACT_ITEM_BUDGET", 4000),
		ContractAlertProfit: envFloat("EDEN_CONTRACT_ALERT_PROFIT", 0),
	}
}

// regionList parses EDEN_CONTRACT_REGIONS. Empty means the hub regions;
// "all" (nil) means every region with a market.
func regionList(s string) []int {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "all" {
		return nil
	}
	var out []int
	for _, p := range strings.Split(s, ",") {
		if v, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && v > 0 {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return DefaultContractRegions
	}
	return out
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil && v > 0 {
		return v
	}
	return def
}

// envIntOrZero is envInt but accepts an explicit 0 (to switch a feature off).
func envIntOrZero(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil && v >= 0 {
		return v
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v, err := strconv.ParseFloat(os.Getenv(key), 64); err == nil && v > 0 {
		return v
	}
	return def
}

func envBool(key string) bool {
	v := strings.ToLower(os.Getenv(key))
	return v == "1" || v == "true" || v == "yes"
}

func envDuration(key string, def time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(key)); err == nil && v > 0 {
		return v
	}
	return def
}
