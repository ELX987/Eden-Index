package ingestion

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalMonthsMapsLegacyMERFileNames(t *testing.T) {
	dir := t.TempDir()
	monthDir := filepath.Join(dir, "EVEOnline_MER_202601", "data")
	if err := os.MkdirAll(monthDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"0_mining_production_destruction.csv", "1_key_economic_figures_by_region.csv", "money_supply.csv"} {
		if err := os.WriteFile(filepath.Join(monthDir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := NewMERImporter(nil, dir, "", "ua", 0)
	months, err := m.localMonths()
	if err != nil {
		t.Fatal(err)
	}
	if len(months) != 1 {
		t.Fatalf("expected 1 month, got %d", len(months))
	}
	var files map[string]merFile
	for _, f := range months {
		files = f
	}
	for _, canonical := range []string{"mining_production_destruction.csv", "key_economic_figures_by_region.csv", "money_supply.csv"} {
		if _, ok := files[canonical]; !ok {
			t.Errorf("canonical file %q missing; got keys %v", canonical, mapKeys(files))
		}
	}
	if _, ok := files["0_mining_production_destruction.csv"]; ok {
		t.Errorf("legacy name should not be kept as a duplicate")
	}
}

func mapKeys(m map[string]merFile) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
