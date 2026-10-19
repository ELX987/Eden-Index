package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf8"
)

func TestParseAppraisal(t *testing.T) {
	text := "Tritanium\t1,000\tMineral\t\t\t10 m3\n" + // inventory window
		"Pyerite\t2.500\n" +
		"tritanium x500\n" + // merged with the first line, case-insensitively
		"3x Mexallon\n" +
		"Isogen 1 000\n" +
		"[Rifter, My fit]\n" +
		"[Empty High slot]\n" +
		"200mm AutoCannon II, EMP S\n" +
		"125mm Gatling AutoCannon II\n" + // leading digits are part of the name
		"Damage Control II*\n" + // offline module marker
		"\n   \n"
	got := ParseAppraisal(text)
	want := []AppraisalLine{
		{Name: "Tritanium", Qty: 1500},
		{Name: "Pyerite", Qty: 2500},
		{Name: "Mexallon", Qty: 3, Raw: "3x Mexallon"},
		{Name: "Isogen", Qty: 1000, Raw: "Isogen 1 000"},
		{Name: "Rifter", Qty: 1},
		{Name: "200mm AutoCannon II, EMP S", Qty: 1},
		{Name: "125mm Gatling AutoCannon II", Qty: 1},
		{Name: "Damage Control II", Qty: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d lines: %+v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: got %+v want %+v", i, got[i], want[i])
		}
	}
}

func TestParseQty(t *testing.T) {
	for in, want := range map[string]int64{"1,000": 1000, "1.000": 1000, "1 000": 1000, "12'345": 12345, "7": 7} {
		if n, ok := parseQty(in); !ok || n != want {
			t.Errorf("parseQty(%q) = %d,%v", in, n, ok)
		}
	}
	for _, in := range []string{"", "abc", "0", "1e5"} {
		if _, ok := parseQty(in); ok {
			t.Errorf("parseQty(%q) should fail", in)
		}
	}
}

func TestAppraise(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := 1857
	v := 0.01
	_ = db.UpsertTypeNames(ctx, []Type{
		{TypeID: 34, Name: "Tritanium", MarketGroupID: &g},
		{TypeID: 35, Name: "Pyerite", MarketGroupID: &g},
		{TypeID: 2205, Name: "200mm AutoCannon II", MarketGroupID: &g},
		{TypeID: 12608, Name: "EMP S", MarketGroupID: &g},
	})
	_, _ = db.DB.Exec(`UPDATE types SET packaged_volume=? WHERE type_id=34`, v)
	day := time.Now().UTC().Format("2006-01-02")
	p := func(x float64) *float64 { return &x }
	if err := db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{
		{TypeID: 34, SellP5: p(4), SellMin: p(3.9), BuyMax: p(3.5), SellVolume: 1e6, BuyVolume: 1e6},
		{TypeID: 2205, SellP5: p(1e6), BuyMax: p(9e5), SellVolume: 10, BuyVolume: 10},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceSnapshot(ctx, 60008494, day, []Snapshot{
		{TypeID: 34, SellP5: p(4.5), BuyMax: p(3.8), SellVolume: 1e6, BuyVolume: 1e6},
	}); err != nil {
		t.Fatal(err)
	}

	a := NewAnalysis(db)
	res, err := a.Appraise(ctx, "Tritanium 1000\n200mm AutoCannon II, EMP S\nPyerite\t5\nNot An Item\n", ReferenceHub)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Unknown) != 1 || res.Unknown[0] != "Not An Item" {
		t.Errorf("unknown: %v", res.Unknown)
	}
	if len(res.Items) != 4 {
		t.Fatalf("items: %+v", res.Items)
	}
	// Sorted by value: the autocannon first.
	if res.Items[0].TypeID != 2205 {
		t.Errorf("first item %d", res.Items[0].TypeID)
	}
	if want := 1e6 + 4*1000.0; res.Totals.Sell != want {
		t.Errorf("sell total %v want %v", res.Totals.Sell, want)
	}
	if res.Totals.Missing != 2 { // Pyerite and EMP S have no orders
		t.Errorf("missing %d", res.Totals.Missing)
	}
	if res.VolumeM3 != 10 {
		t.Errorf("volume %v", res.VolumeM3)
	}
	for _, it := range res.Items {
		if it.TypeID == 34 && it.BestBuyHub != 60008494 {
			t.Errorf("best buy hub for Tritanium: %d", it.BestBuyHub)
		}
	}
	if len(res.Hubs) != len(Hubs) {
		t.Errorf("hub totals: %d", len(res.Hubs))
	}
}

func TestTruncateUTF8(t *testing.T) {
	s := "Jita – 4·4" // multi-byte runes
	for n := 0; n <= len(s)+1; n++ {
		got := TruncateUTF8(s, n)
		if len(got) > n || !utf8.ValidString(got) {
			t.Fatalf("TruncateUTF8(%q, %d) = %q", s, n, got)
		}
	}
}
