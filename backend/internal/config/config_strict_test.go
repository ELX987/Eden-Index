package config

import (
	"strings"
	"testing"
	"time"
)

var configEnvKeys = []string{
	"EDEN_LISTEN", "EDEN_FRONTEND_DIR", "EDEN_ADMIN_TOKEN", "EDEN_ADMIN_USER", "EDEN_ADMIN_PASSWORD",
	"EDEN_CORS_ORIGIN", "EDEN_TRUST_PROXY", "EDEN_RATE_LIMIT", "EDEN_RATE_BURST", "EDEN_API_CONCURRENCY",
	"EDEN_DB_DRIVER", "EDEN_DB_DSN", "EDEN_CONTRACTS_DSN", "EDEN_INDUSTRY_DSN", "EDEN_COMBAT_DSN",
	"EDEN_ESI_BASE", "EDEN_USER_AGENT", "EDEN_ESI_RPS", "EDEN_ESI_CONCURRENCY",
	"EDEN_NO_INGEST", "EDEN_SNAPSHOT_INTERVAL", "EDEN_HISTORY_INTERVAL", "EDEN_STATIC_INTERVAL",
	"EDEN_SNAPSHOT_RETAIN_DAYS", "EDEN_ALERT_WEBHOOK", "EDEN_HISTORY_SWEEP", "EDEN_NO_MER", "EDEN_MER_BASE",
	"EDEN_MER_BACKFILL", "EDEN_MER_DIR", "EDEN_NO_CONTRACTS", "EDEN_CONTRACT_REGIONS", "EDEN_CONTRACT_INTERVAL",
	"EDEN_CONTRACT_ITEM_BUDGET", "EDEN_CONTRACT_ALERT_PROFIT", "EDEN_NO_ZKILL", "EDEN_ZKILL_BASE",
	"EDEN_ZKILL_RPS", "EDEN_ZKILL_LIMIT", "EDEN_NO_SDE", "EDEN_SDE_URL", "EDEN_SDE_DIR", "EDEN_SDE_CACHE",
	"EDEN_NO_COMBAT", "EDEN_COMBAT_INTERVAL", "EDEN_COMBAT_IMPORT_LIMIT", "EDEN_COMBAT_REFRESH_DAYS",
	"EDEN_COMBAT_REFRESH_LIMIT", "EDEN_NO_COMBAT_ARCHIVE", "EDEN_COMBAT_ARCHIVE_INTERVAL",
	"EDEN_ZKILL_ARCHIVE_BASE", "EDEN_ZKILL_ARCHIVE_DIR", "EDEN_ZKILL_ARCHIVE_START",
	"EDEN_ZKILL_ARCHIVE_MAX_DAYS", "EDEN_ZKILL_ARCHIVE_MAX_BYTES",
}

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, k := range configEnvKeys {
		t.Setenv(k, "")
	}
}

func TestConfigExplicitZeroAccepted(t *testing.T) {
	cases := []struct {
		key  string
		val  string
		want func(*Config) bool
	}{
		{"EDEN_RATE_LIMIT", "0", func(c *Config) bool { return c.RateLimit == 0 }},
		{"EDEN_SNAPSHOT_RETAIN_DAYS", "0", func(c *Config) bool { return c.SnapshotRetain == 0 }},
		{"EDEN_CONTRACT_INTERVAL", "0", func(c *Config) bool { return c.ContractInterval == 0 }},
		{"EDEN_HISTORY_SWEEP", "0", func(c *Config) bool { return c.HistorySweep == 0 }},
		{"EDEN_MER_BACKFILL", "0", func(c *Config) bool { return c.MERBackfill == 0 }},
		{"EDEN_ZKILL_LIMIT", "0", func(c *Config) bool { return c.ZkillLimit == 0 }},
		{"EDEN_CONTRACT_ALERT_PROFIT", "0", func(c *Config) bool { return c.ContractAlertProfit == 0 }},
		{"EDEN_TRUST_PROXY", "0", func(c *Config) bool { return !c.TrustProxy }},
		{"EDEN_COMBAT_ARCHIVE_INTERVAL", "0", func(c *Config) bool { return c.CombatArchiveInterval == 0 }},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv(tc.key, tc.val)
			c := Load()
			if err := c.Validate(); err != nil {
				t.Fatalf("%s=%s rejected: %v", tc.key, tc.val, err)
			}
			if !tc.want(c) {
				t.Fatalf("%s=%s did not take effect", tc.key, tc.val)
			}
		})
	}
}

func TestConfigRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name string
		key  string
		val  string
		want string
	}{
		{"zero rate burst", "EDEN_RATE_BURST", "0", "EDEN_RATE_BURST"},
		{"zero api concurrency", "EDEN_API_CONCURRENCY", "0", "EDEN_API_CONCURRENCY"},
		{"zero esi rate", "EDEN_ESI_RPS", "0", "EDEN_ESI_RPS"},
		{"zero esi concurrency", "EDEN_ESI_CONCURRENCY", "0", "EDEN_ESI_CONCURRENCY"},
		{"zero snapshot interval", "EDEN_SNAPSHOT_INTERVAL", "0", "ingestion intervals"},
		{"negative snapshot interval", "EDEN_SNAPSHOT_INTERVAL", "-1h", "ingestion intervals"},
		{"zero history interval", "EDEN_HISTORY_INTERVAL", "0", "ingestion intervals"},
		{"zero static interval", "EDEN_STATIC_INTERVAL", "0", "ingestion intervals"},
		{"negative contract interval", "EDEN_CONTRACT_INTERVAL", "-30m", "ingestion intervals"},
		{"zero contract budget", "EDEN_CONTRACT_ITEM_BUDGET", "0", "EDEN_CONTRACT_ITEM_BUDGET"},
		{"negative risk rate", "EDEN_ZKILL_RPS", "-1", "EDEN_ZKILL_RPS"},
		{"zero risk rate", "EDEN_ZKILL_RPS", "0", "EDEN_ZKILL_RPS"},
		{"negative risk limit", "EDEN_ZKILL_LIMIT", "-1", "EDEN_ZKILL_LIMIT"},
		{"negative rate limit", "EDEN_RATE_LIMIT", "-1", "EDEN_RATE_LIMIT"},
		{"negative snapshot retain", "EDEN_SNAPSHOT_RETAIN_DAYS", "-1", "EDEN_SNAPSHOT_RETAIN_DAYS"},
		{"negative history sweep", "EDEN_HISTORY_SWEEP", "-1", "EDEN_HISTORY_SWEEP"},
		{"negative mer backfill", "EDEN_MER_BACKFILL", "-1", "EDEN_MER_BACKFILL"},
		{"negative contract profit", "EDEN_CONTRACT_ALERT_PROFIT", "-1", "EDEN_CONTRACT_ALERT_PROFIT"},
		{"malformed int", "EDEN_RATE_BURST", "many", "EDEN_RATE_BURST"},
		{"malformed float", "EDEN_RATE_LIMIT", "fast", "EDEN_RATE_LIMIT"},
		{"nan float", "EDEN_ESI_RPS", "NaN", "EDEN_ESI_RPS"},
		{"malformed duration", "EDEN_SNAPSHOT_INTERVAL", "soon", "EDEN_SNAPSHOT_INTERVAL"},
		{"malformed bool", "EDEN_TRUST_PROXY", "maybe", "EDEN_TRUST_PROXY"},
		{"malformed disable flag", "EDEN_NO_MER", "sometimes", "EDEN_NO_MER"},
		{"malformed regions", "EDEN_CONTRACT_REGIONS", "10000002,abc", "EDEN_CONTRACT_REGIONS"},
		{"negative region", "EDEN_CONTRACT_REGIONS", "10000002,-1", "EDEN_CONTRACT_REGIONS"},
		{"negative combat archive interval", "EDEN_COMBAT_ARCHIVE_INTERVAL", "-1h", "EDEN_COMBAT_ARCHIVE_INTERVAL"},
		{"zero archive max days", "EDEN_ZKILL_ARCHIVE_MAX_DAYS", "0", "EDEN_ZKILL_ARCHIVE_MAX_DAYS"},
		{"large archive max days", "EDEN_ZKILL_ARCHIVE_MAX_DAYS", "31", "EDEN_ZKILL_ARCHIVE_MAX_DAYS"},
		{"malformed archive max days", "EDEN_ZKILL_ARCHIVE_MAX_DAYS", "two", "EDEN_ZKILL_ARCHIVE_MAX_DAYS"},
		{"small archive max bytes", "EDEN_ZKILL_ARCHIVE_MAX_BYTES", "1048575", "EDEN_ZKILL_ARCHIVE_MAX_BYTES"},
		{"malformed archive max bytes", "EDEN_ZKILL_ARCHIVE_MAX_BYTES", "big", "EDEN_ZKILL_ARCHIVE_MAX_BYTES"},
		{"empty archive base", "EDEN_ZKILL_ARCHIVE_BASE", "   ", "EDEN_ZKILL_ARCHIVE_BASE"},
		{"bad archive base scheme", "EDEN_ZKILL_ARCHIVE_BASE", "ftp://example.com", "EDEN_ZKILL_ARCHIVE_BASE"},
		{"malformed archive base", "EDEN_ZKILL_ARCHIVE_BASE", "://bad", "EDEN_ZKILL_ARCHIVE_BASE"},
		{"malformed archive start", "EDEN_ZKILL_ARCHIVE_START", "2026-01-01", "EDEN_ZKILL_ARCHIVE_START"},
		{"impossible archive start", "EDEN_ZKILL_ARCHIVE_START", "20260230", "EDEN_ZKILL_ARCHIVE_START"},
		{"out of range archive start", "EDEN_ZKILL_ARCHIVE_START", "20261301", "EDEN_ZKILL_ARCHIVE_START"},
		{"malformed archive flag", "EDEN_NO_COMBAT_ARCHIVE", "maybe", "EDEN_NO_COMBAT_ARCHIVE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv(tc.key, tc.val)
			err := Load().Validate()
			if err == nil {
				t.Fatalf("%s=%s was accepted", tc.key, tc.val)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func TestConfigValidOverridesPreserved(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("EDEN_RATE_LIMIT", "2.5")
	t.Setenv("EDEN_RATE_BURST", "30")
	t.Setenv("EDEN_SNAPSHOT_INTERVAL", "45m")
	t.Setenv("EDEN_CONTRACT_INTERVAL", "0")
	t.Setenv("EDEN_CONTRACT_REGIONS", "10000002, 10000043")
	t.Setenv("EDEN_TRUST_PROXY", "yes")
	t.Setenv("EDEN_NO_MER", "off")
	c := Load()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.RateLimit != 2.5 || c.RateBurst != 30 || c.SnapshotInterval != 45*time.Minute ||
		c.ContractInterval != 0 || !c.TrustProxy || c.DisableMER {
		t.Fatalf("unexpected config: %+v", c)
	}
	if len(c.ContractRegions) != 2 || c.ContractRegions[0] != 10000002 || c.ContractRegions[1] != 10000043 {
		t.Fatalf("contract regions = %v", c.ContractRegions)
	}
	clearConfigEnv(t)
	t.Setenv("EDEN_CONTRACT_REGIONS", "all")
	c = Load()
	if err := c.Validate(); err != nil || c.ContractRegions != nil {
		t.Fatalf("regions=all: %v %v", c.ContractRegions, err)
	}
}

func TestArchiveConfigDefaultsAndOverrides(t *testing.T) {
	clearConfigEnv(t)
	c := Load()
	if err := c.Validate(); err != nil {
		t.Fatalf("default archive config rejected: %v", err)
	}
	if c.DisableCombatArchive || c.CombatArchiveInterval != time.Hour ||
		c.ZkillArchiveBaseURL != "https://r2z2.zkillboard.com" || c.ZkillArchiveDir != "" ||
		c.ZkillArchiveStartDay != "" || c.ZkillArchiveMaxDays != 2 || c.ZkillArchiveMaxBytes != 512<<20 {
		t.Fatalf("unexpected archive defaults: %+v", c)
	}

	clearConfigEnv(t)
	t.Setenv("EDEN_NO_COMBAT_ARCHIVE", "1")
	t.Setenv("EDEN_COMBAT_ARCHIVE_INTERVAL", "30m")
	t.Setenv("EDEN_ZKILL_ARCHIVE_BASE", "https://archive.example.com/")
	t.Setenv("EDEN_ZKILL_ARCHIVE_DIR", "/var/lib/eden-archives")
	t.Setenv("EDEN_ZKILL_ARCHIVE_START", "20260131")
	t.Setenv("EDEN_ZKILL_ARCHIVE_MAX_DAYS", "14")
	t.Setenv("EDEN_ZKILL_ARCHIVE_MAX_BYTES", "1073741824")
	c = Load()
	if err := c.Validate(); err != nil {
		t.Fatalf("archive overrides rejected: %v", err)
	}
	if !c.DisableCombatArchive || c.CombatArchiveInterval != 30*time.Minute ||
		c.ZkillArchiveBaseURL != "https://archive.example.com" || c.ZkillArchiveDir != "/var/lib/eden-archives" ||
		c.ZkillArchiveStartDay != "20260131" || c.ZkillArchiveMaxDays != 14 || c.ZkillArchiveMaxBytes != 1<<30 {
		t.Fatalf("archive overrides not preserved: %+v", c)
	}
}
