package config

import (
	"strings"
	"testing"
)

func TestValidateAcceptsDefaults(t *testing.T) {
	if err := Load().Validate(); err != nil {
		t.Fatalf("default config rejected: %v", err)
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*Config)
		want string
	}{
		{"empty listen", func(c *Config) { c.ListenAddr = " " }, "LISTEN"},
		{"bad driver", func(c *Config) { c.DBDriver = "mssql" }, "DB_DRIVER"},
		{"bad esi rate", func(c *Config) { c.ESIRate = 0 }, "ESI_RPS"},
		{"bad concurrency", func(c *Config) { c.ESIConcurrency = 0 }, "ESI_CONCURRENCY"},
		{"negative rate limit", func(c *Config) { c.RateLimit = -1 }, "RATE_LIMIT"},
		{"bad burst", func(c *Config) { c.RateBurst = 0 }, "RATE_BURST"},
		{"bad api concurrency", func(c *Config) { c.APIConcurrency = 0 }, "API_CONCURRENCY"},
		{"negative snapshot interval", func(c *Config) { c.SnapshotInterval = 0 }, "ingestion intervals"},
		{"negative retain", func(c *Config) { c.SnapshotRetain = -1 }, "SNAPSHOT_RETAIN"},
		{"negative backfill", func(c *Config) { c.MERBackfill = -1 }, "MER_BACKFILL"},
		{"empty user agent", func(c *Config) { c.UserAgent = "  " }, "USER_AGENT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := Load()
			tc.mod(c)
			err := c.Validate()
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}
