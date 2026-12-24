package config

import (
	"strings"
	"testing"
)

func TestSQLiteDerivedAuxiliaryDSNs(t *testing.T) {
	cases := []struct {
		name      string
		base      string
		contracts string
		industry  string
		combat    string
	}{
		{
			name:      "plain file",
			base:      "eden-index.db",
			contracts: "eden-index-contracts.db",
			industry:  "eden-index-industry.db",
			combat:    "eden-index-combat.db",
		},
		{
			name:      "directory path",
			base:      "data/eden.db",
			contracts: "data/eden-contracts.db",
			industry:  "data/eden-industry.db",
			combat:    "data/eden-combat.db",
		},
		{
			name:      "file URI with query",
			base:      "file:eden-index.db?cache=shared&_pragma=busy_timeout(5000)",
			contracts: "file:eden-index-contracts.db?cache=shared&_pragma=busy_timeout(5000)",
			industry:  "file:eden-index-industry.db?cache=shared&_pragma=busy_timeout(5000)",
			combat:    "file:eden-index-combat.db?cache=shared&_pragma=busy_timeout(5000)",
		},
		{
			name:      "no extension",
			base:      "eden",
			contracts: "eden-contracts",
			industry:  "eden-industry",
			combat:    "eden-combat",
		},
		{
			name:      "in memory",
			base:      ":memory:",
			contracts: ":memory:",
			industry:  ":memory:",
			combat:    ":memory:",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv("EDEN_DB_DSN", tc.base)
			c := Load()
			if err := c.Validate(); err != nil {
				t.Fatalf("config rejected: %v", err)
			}
			if c.DBDSN != tc.base || c.ContractsDSN != tc.contracts ||
				c.IndustryDSN != tc.industry || c.CombatDSN != tc.combat {
				t.Fatalf("derived DSNs = %q %q %q %q", c.DBDSN, c.ContractsDSN, c.IndustryDSN, c.CombatDSN)
			}
		})
	}
}

func TestSQLiteExplicitAuxiliaryDSNsPreserved(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("EDEN_DB_DSN", "data/eden.db")
	t.Setenv("EDEN_CONTRACTS_DSN", "custom/contracts.db")
	t.Setenv("EDEN_INDUSTRY_DSN", "custom/industry.db")
	t.Setenv("EDEN_COMBAT_DSN", "custom/combat.db")
	c := Load()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.ContractsDSN != "custom/contracts.db" || c.IndustryDSN != "custom/industry.db" || c.CombatDSN != "custom/combat.db" {
		t.Fatalf("explicit DSNs overwritten: %+v", c)
	}
}

func TestDeriveSQLiteDSNEmpty(t *testing.T) {
	if got := deriveSQLiteDSN("", "-contracts"); got != "" {
		t.Fatalf("derive empty = %q", got)
	}
}

func TestSQLiteRejectsCollidingAuxiliaryDSNs(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("EDEN_DB_DSN", "eden.db")
	t.Setenv("EDEN_CONTRACTS_DSN", "eden.db")
	err := Load().Validate()
	if err == nil {
		t.Fatal("expected collision error")
	}
	if !strings.Contains(err.Error(), "EDEN_CONTRACTS_DSN") || !strings.Contains(err.Error(), "EDEN_DB_DSN") {
		t.Fatalf("error %q does not identify colliding DSNs", err)
	}

	clearConfigEnv(t)
	t.Setenv("EDEN_DB_DSN", "eden.db")
	t.Setenv("EDEN_CONTRACTS_DSN", "c.db")
	t.Setenv("EDEN_INDUSTRY_DSN", "i.db")
	t.Setenv("EDEN_COMBAT_DSN", "i.db")
	err = Load().Validate()
	if err == nil {
		t.Fatal("expected auxiliary collision error")
	}
	if !strings.Contains(err.Error(), "EDEN_COMBAT_DSN") || !strings.Contains(err.Error(), "EDEN_INDUSTRY_DSN") {
		t.Fatalf("error %q does not identify auxiliary collision", err)
	}
}

func TestPostgresRequiresAuxiliaryDSNs(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("EDEN_DB_DRIVER", "postgres")
	err := Load().Validate()
	if err == nil {
		t.Fatal("expected missing DSN error")
	}
	for _, key := range []string{"EDEN_CONTRACTS_DSN", "EDEN_INDUSTRY_DSN", "EDEN_COMBAT_DSN"} {
		if !strings.Contains(err.Error(), key) {
			t.Fatalf("error %q does not mention %s", err, key)
		}
	}

	for _, missing := range []string{"EDEN_CONTRACTS_DSN", "EDEN_INDUSTRY_DSN", "EDEN_COMBAT_DSN"} {
		t.Run(missing, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv("EDEN_DB_DRIVER", "postgres")
			t.Setenv("EDEN_CONTRACTS_DSN", "postgres://contracts")
			t.Setenv("EDEN_INDUSTRY_DSN", "postgres://industry")
			t.Setenv("EDEN_COMBAT_DSN", "postgres://combat")
			t.Setenv(missing, "")
			err := Load().Validate()
			if err == nil {
				t.Fatalf("missing %s was accepted", missing)
			}
			if !strings.Contains(err.Error(), missing) {
				t.Fatalf("error %q does not mention %s", err, missing)
			}
		})
	}

	clearConfigEnv(t)
	t.Setenv("EDEN_DB_DRIVER", "postgres")
	t.Setenv("EDEN_DB_DSN", "postgres://market")
	t.Setenv("EDEN_CONTRACTS_DSN", "postgres://contracts")
	t.Setenv("EDEN_INDUSTRY_DSN", "postgres://industry")
	t.Setenv("EDEN_COMBAT_DSN", "postgres://combat")
	c := Load()
	if err := c.Validate(); err != nil {
		t.Fatalf("complete postgres config rejected: %v", err)
	}
	if !c.IsPostgres() {
		t.Fatal("IsPostgres() = false")
	}
}

func TestIsPostgres(t *testing.T) {
	for _, driver := range []string{"postgres", "postgresql", "pgx", "Postgres"} {
		c := &Config{DBDriver: driver}
		if !c.IsPostgres() {
			t.Fatalf("IsPostgres(%q) = false", driver)
		}
	}
	for _, driver := range []string{"sqlite", "sqlite3", ""} {
		c := &Config{DBDriver: driver}
		if c.IsPostgres() {
			t.Fatalf("IsPostgres(%q) = true", driver)
		}
	}
}
