package ingestion

import (
	"math"
	"testing"
	"time"
)

func TestAggregateOrders(t *testing.T) {
	orders := []ESIOrder{
		{TypeID: 34, Price: 5, VolumeRemain: 100},
		{TypeID: 34, Price: 4, VolumeRemain: 50},
		{TypeID: 34, Price: 100, VolumeRemain: 1850}, // deep, expensive wall
		{TypeID: 34, IsBuyOrder: true, Price: 3, VolumeRemain: 1000},
		{TypeID: 34, IsBuyOrder: true, Price: 0.01, VolumeRemain: 1e6},
		{TypeID: 35, Price: 10, VolumeRemain: 1},
	}
	rows := AggregateOrders(orders)
	if len(rows) != 2 {
		t.Fatalf("want 2 types, got %d", len(rows))
	}
	trit := rows[0]
	if trit.TypeID != 34 || *trit.SellMin != 4 || *trit.BuyMax != 3 {
		t.Fatalf("unexpected book: %+v", trit)
	}
	if trit.SellVolume != 2000 || trit.SellOrders != 3 || trit.BuyOrders != 2 {
		t.Fatalf("unexpected volumes: %+v", trit)
	}
	// 5% of 2000 = 100 units: 50 @4 + 50 @5 = 4.5
	if math.Abs(*trit.SellP5-4.5) > 1e-9 {
		t.Fatalf("sell p5 = %v, want 4.5", *trit.SellP5)
	}
	// 5% of 1,001,000 buy volume = 50,050 units: 1000 @3 + 49,050 @0.01
	want := (1000*3 + 49050*0.01) / 50050
	if math.Abs(*trit.BuyP5-want) > 1e-9 {
		t.Fatalf("buy p5 = %v, want %v", *trit.BuyP5, want)
	}
	if rows[1].BuyMax != nil || *rows[1].SellP5 != 10 {
		t.Fatalf("single order type wrong: %+v", rows[1])
	}
}

func TestHistoryBoundary(t *testing.T) {
	before := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)
	if got := HistoryBoundary(before); !got.Equal(time.Date(2026, 3, 9, 11, 10, 0, 0, time.UTC)) {
		t.Fatalf("before refresh: %v", got)
	}
	after := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	if got := HistoryBoundary(after); !got.Equal(time.Date(2026, 3, 10, 11, 10, 0, 0, time.UTC)) {
		t.Fatalf("after refresh: %v", got)
	}
}

func TestClassifyRegion(t *testing.T) {
	cases := []struct {
		id         int
		name, want string
	}{
		{10000002, "The Forge", "Empire"},
		{10001004, "Exordium", "Empire"}, // starter region
		{10000070, "Pochven", "Pochven"},
		{10001000, "Yasna Zakh", "Zarzakh"},
		{11000031, "G-R00031", "Wormhole"},
		{10000012, "Curse", "NPC Null"},
		{10000060, "Delve", "Sov Null"},
	}
	for _, c := range cases {
		if got := ClassifyRegion(c.id, c.name); got != c.want {
			t.Errorf("%s: got %s want %s", c.name, got, c.want)
		}
	}
}

func TestTruncateUTF8(t *testing.T) {
	s := "abcé" // é is 2 bytes
	if got := truncateUTF8(s, 4); got != "abc" {
		t.Fatalf("got %q", got)
	}
	if got := truncateUTF8(s, 5); got != s {
		t.Fatalf("got %q", got)
	}
}

func TestDedupeOrders(t *testing.T) {
	in := []ESIOrder{{OrderID: 1}, {OrderID: 2}, {OrderID: 1}, {OrderID: 3}, {OrderID: 2}}
	if out := dedupeOrders(in); len(out) != 3 {
		t.Fatalf("got %d orders", len(out))
	}
}
