package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"eden-index/internal/service"
)

func TestContractEndpoints(t *testing.T) {
	h, db := newTestServerDB(t, "")
	ctx := context.Background()
	now := time.Now().UTC()
	seen := now.Format(time.RFC3339)
	c := service.Contract{ContractID: 4242, RegionID: 10000002, Type: "item_exchange", Title: "minerals", Price: 3000,
		DateIssued: seen, DateExpired: now.Add(48 * time.Hour).Format(time.RFC3339)}
	if _, err := db.UpsertContracts(ctx, 10000002, []service.Contract{c}, seen); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceContractItems(ctx, 4242, []service.ContractItem{{RecordID: 1, TypeID: 34, Quantity: 1000, Included: true}}); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{
		"/api/v1/contracts/config",
		"/api/v1/contracts/overview",
		"/api/v1/contracts/overview?mode=instant&region=10000002",
		"/api/v1/contracts/opportunities?type=item_exchange,courier&sort=profit",
		"/api/v1/contracts/index?days=30",
		"/api/v1/contracts/items?region=10000002",
		"/api/v1/contracts/liquidity",
		"/api/v1/contracts/4242?tax=0&broker=0",
	} {
		rec := get(t, h, p)
		if rec.Code != 200 || !json.Valid(rec.Body.Bytes()) {
			t.Errorf("%s -> %d: %s", p, rec.Code, rec.Body.String())
		}
	}

	// Valued at The Forge sell p5 (no hub snapshot in the fixture): 1000 x 4.
	var d service.ContractDetail
	_ = json.Unmarshal(get(t, h, "/api/v1/contracts/4242?tax=0&broker=0").Body.Bytes(), &d)
	if d.Value == nil || d.Value.ValueSell != 4000 || d.Opportunity.NetProfit == nil || *d.Opportunity.NetProfit != 1000 {
		t.Fatalf("detail value %+v opp %+v", d.Value, d.Opportunity)
	}
	var opp struct {
		Total int                   `json:"total"`
		Rows  []service.Opportunity `json:"rows"`
	}
	_ = json.Unmarshal(get(t, h, "/api/v1/contracts/opportunities?min_profit=1").Body.Bytes(), &opp)
	if opp.Total != 1 || opp.Rows[0].TopTypeName != "Tritanium" || opp.Rows[0].RegionName != "The Forge" {
		t.Fatalf("opportunities %+v", opp)
	}
	if rec := get(t, h, "/api/v1/contracts/opportunities?format=csv"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "4242") {
		t.Errorf("csv: %d %s", rec.Code, rec.Body.String())
	}
	for p, code := range map[string]int{"/api/v1/contracts/abc": 400, "/api/v1/contracts/999": 404} {
		if rec := get(t, h, p); rec.Code != code {
			t.Errorf("%s -> %d, want %d", p, rec.Code, code)
		}
	}
}
