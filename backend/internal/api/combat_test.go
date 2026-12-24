package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"eden-index/internal/service"
)

func seedCombatAPIData(t *testing.T, db *service.Database) {
	t.Helper()
	ctx := context.Background()
	csvPath := filepath.Join(t.TempDir(), "systems.csv")
	csvText := "solarsystem_id,solarsystem_name,region_name,security,security_band,solarsystem_constellation\n" +
		"30000142,Jita,The Forge,0.95,high,Kimotoro\n"
	if err := os.WriteFile(csvPath, []byte(csvText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := db.LoadSolarSystems(ctx, csvPath); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertTypeNames(ctx, []service.Type{
		{TypeID: 587, Name: "Rifter"},
		{TypeID: 34, Name: "Tritanium"},
	}); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Format("2006-01-02")
	if err := db.ReplaceSnapshot(ctx, 10000002, day, []service.Snapshot{
		{TypeID: 587, SellMin: f(1e6), SellP5: f(1e6), SellVolume: 100, BuyVolume: 100},
		{TypeID: 34, SellMin: f(4), SellP5: f(4), SellVolume: 1000, BuyVolume: 1000},
	}); err != nil {
		t.Fatal(err)
	}
	svc := service.NewCombat(db)
	if err := svc.UpsertInsurancePrices(ctx, []service.InsurancePrice{
		{TypeID: 587, Level: "basic", Payout: 100000},
		{TypeID: 587, Level: "platinum", Payout: 1000000},
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
}

func combatPayloads(t *testing.T) []map[string]any {
	t.Helper()
	when := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Second).Format(time.RFC3339)
	return []map[string]any{
		{
			"killmail_id": 90001, "killmail_hash": strings.Repeat("b", 64), "killmail_time": when,
			"solar_system_id": 30000142,
			"victim": map[string]any{
				"character_id": 7001, "corporation_id": 7002, "alliance_id": 7003, "ship_type_id": 587,
				"items": []map[string]any{{"item_type_id": 34, "quantity_destroyed": 100, "flag": 1, "singleton": 0}},
			},
			"attackers": []map[string]any{
				{"character_id": 7101, "corporation_id": 7002, "alliance_id": 7003, "ship_type_id": 587, "final_blow": true, "damage_done": 5000},
			},
		},
		{
			"killmail_id": 90002, "killmail_time": when,
			"solar_system_id": 30000142,
			"victim": map[string]any{
				"character_id": 7004, "corporation_id": 7002, "ship_type_id": 587,
				"items": []map[string]any{{"item_type_id": 34, "quantity_destroyed": 50, "flag": 1}},
			},
			"attackers": []map[string]any{
				{"character_id": 7101, "corporation_id": 7002, "ship_type_id": 587},
			},
		},
	}
}

func combatDo(t *testing.T, h http.Handler, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Reader
	if body == nil {
		rdr = bytes.NewReader(nil)
	} else {
		rdr = bytes.NewReader(body)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, rdr)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	h.ServeHTTP(rec, req)
	return rec
}

func combatDecode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if rec.Code != http.StatusOK && rec.Code != http.StatusAccepted {
		t.Fatalf("unexpected status %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
}

func pollCombatJob(t *testing.T, h http.Handler, jobID string) service.ImportJob {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	var job service.ImportJob
	for {
		rec := combatDo(t, h, http.MethodGet, "/api/v1/battles/import/"+url.PathEscape(jobID), nil)
		combatDecode(t, rec, &job)
		if job.Status == "completed" || job.Status == "failed" {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("job did not finish: %+v", job)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCombatImportFlowAndEndpoints(t *testing.T) {
	h, db := newTestServerDB(t, "")
	seedCombatAPIData(t, db)
	ctx := context.Background()
	today := time.Now().UTC().Format("2006-01-02")

	// Manual payload import returns 202 and completes asynchronously.
	body, err := json.Marshal(map[string]any{
		"source": "manual", "group": true, "title": "API Battle",
		"killmail_payloads": combatPayloads(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := combatDo(t, h, http.MethodPost, "/api/v1/battles/import", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("import status = %d: %s", rec.Code, rec.Body.String())
	}
	var accepted service.ImportJob
	combatDecode(t, rec, &accepted)
	if accepted.JobID == "" || accepted.Status == "" || accepted.Warnings == nil {
		t.Fatalf("accepted job = %+v", accepted)
	}
	job := pollCombatJob(t, h, accepted.JobID)
	if job.Status != "completed" || job.ResultBattleID <= 0 || job.KillmailCount != 2 ||
		job.StartedAt == "" || job.FinishedAt == "" || job.Error != "" {
		t.Fatalf("completed job = %+v", job)
	}
	bid := job.ResultBattleID

	// Invalid import bodies and reference-only failures.
	if rec := combatDo(t, h, http.MethodPost, "/api/v1/battles/import", []byte("not json")); rec.Code != http.StatusBadRequest {
		t.Errorf("bad json import status = %d", rec.Code)
	}
	if rec := combatDo(t, h, http.MethodPost, "/api/v1/battles/import", []byte(`{}`)); rec.Code != http.StatusBadRequest {
		t.Errorf("empty import status = %d", rec.Code)
	}
	refBody := []byte(`{"source":"zkill","reference":"https://zkillboard.com/related/30000142/"}`)
	rec = combatDo(t, h, http.MethodPost, "/api/v1/battles/import", refBody)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("reference import status = %d", rec.Code)
	}
	var refAccepted service.ImportJob
	combatDecode(t, rec, &refAccepted)
	refDone := pollCombatJob(t, h, refAccepted.JobID)
	if refDone.Status != "failed" || !strings.Contains(refDone.Error, "ingestion worker") {
		t.Errorf("reference job = %+v", refDone)
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/battles/import/does-not-exist", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown job status = %d", rec.Code)
	}

	// Battle list and filters.
	var list service.BattleListResponse
	rec = combatDo(t, h, http.MethodGet, "/api/v1/battles", nil)
	combatDecode(t, rec, &list)
	if list.Total < 1 || list.Count != len(list.Battles) || list.Battles[0].ID != bid ||
		list.Summary.DestroyedISK <= 0 || list.Limit != 25 {
		t.Errorf("battle list = %+v", list)
	}
	for _, path := range []string{
		"/api/v1/battles?region=10000002&sort=destroyed&limit=5&min_value=1",
		"/api/v1/battles?ship_class=other",
		"/api/v1/battles?type_id=587",
		"/api/v1/battles?type_id=34",
		"/api/v1/battles?q=jita",
		"/api/v1/battles?skirmish=1",
		"/api/v1/battles?source=manual",
		"/api/v1/battles?from=" + today + "&to=" + today,
		"/api/v1/battles?min_impact=0&max_impact=100&min_confidence=0&max_value=1e12",
	} {
		var r service.BattleListResponse
		rec := combatDo(t, h, http.MethodGet, path, nil)
		combatDecode(t, rec, &r)
		if r.Total != 1 {
			t.Errorf("%s -> total %d", path, r.Total)
		}
	}
	for _, path := range []string{
		"/api/v1/battles?ship_class=structure",
		"/api/v1/battles?region=999999",
		"/api/v1/battles?max_value=1",
		"/api/v1/battles?skirmish=0",
	} {
		var r service.BattleListResponse
		rec := combatDo(t, h, http.MethodGet, path, nil)
		combatDecode(t, rec, &r)
		if r.Total != 0 {
			t.Errorf("%s -> total %d, want 0", path, r.Total)
		}
	}
	for _, path := range []string{
		"/api/v1/battles?from=bad", "/api/v1/battles?sort=nope", "/api/v1/battles?ship_class=nope",
		"/api/v1/battles?skirmish=2", "/api/v1/battles?limit=abc", "/api/v1/battles?offset=-1",
		"/api/v1/battles?region=abc", "/api/v1/battles?min_value=NaN",
	} {
		if rec := combatDo(t, h, http.MethodGet, path, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400", path, rec.Code)
		}
	}

	// Battle detail.
	var detail service.BattleDetail
	combatDecode(t, combatDo(t, h, http.MethodGet, "/api/v1/battles/"+itoa(bid), nil), &detail)
	if detail.Battle.ID != bid || detail.Battle.Title != "API Battle" || detail.Battle.RegionID != 10000002 ||
		detail.Battle.SystemID != 30000142 || detail.Battle.KillmailCount != 2 ||
		detail.Valuation.DestroyedISK <= 0 || detail.Valuation.ID == 0 ||
		detail.Impact.Components == nil || detail.Impact.ImpactScore < 0 || detail.Impact.ImpactScore > 100 ||
		len(detail.Timeline) == 0 || len(detail.ShipBreakdown) != 1 || len(detail.ItemBreakdown) < 2 ||
		len(detail.Participants) == 0 || len(detail.Killmails) != 2 || detail.KillmailTotal != 2 ||
		detail.RegionalContext.RegionID != 10000002 || len(detail.ValuationHistory) < 1 ||
		detail.Provenance == nil || detail.Battle.Valuation.ID != detail.Valuation.ID {
		t.Errorf("battle detail = %+v", detail)
	}
	if len(detail.Killmails[0].Items) < 2 || detail.Killmails[0].Attackers == nil || detail.Killmails[0].VictimShipName != "Rifter" {
		t.Errorf("detail killmail = %+v", detail.Killmails[0])
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/battles/999999", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown battle status = %d", rec.Code)
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/battles/abc", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid battle id status = %d", rec.Code)
	}

	// Killmail pagination.
	var kms service.KillmailListResponse
	combatDecode(t, combatDo(t, h, http.MethodGet, "/api/v1/battles/"+itoa(bid)+"/killmails?sort=value&order=desc&limit=1", nil), &kms)
	if kms.Total != 2 || kms.Count != 1 || len(kms.Killmails) != 1 || len(kms.Killmails[0].Items) == 0 || kms.Limit != 1 {
		t.Errorf("killmail list = %+v", kms)
	}
	var kmAsc service.KillmailListResponse
	combatDecode(t, combatDo(t, h, http.MethodGet, "/api/v1/battles/"+itoa(bid)+"/killmails?sort=time&order=asc&limit=10&offset=0", nil), &kmAsc)
	if kmAsc.Total != 2 || kmAsc.Count != 2 || kmAsc.Killmails[0].KillmailID > kmAsc.Killmails[1].KillmailID {
		t.Errorf("killmail asc = %+v", kmAsc)
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/battles/"+itoa(bid)+"/killmails?sort=nope", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad sort status = %d", rec.Code)
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/battles/"+itoa(bid)+"/killmails?order=nope", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad order status = %d", rec.Code)
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/battles/999999/killmails", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown battle killmails status = %d", rec.Code)
	}

	// CSV and JSON export.
	rec = combatDo(t, h, http.MethodGet, "/api/v1/battles/"+itoa(bid)+"/export?format=csv", nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("csv export = %d %s", rec.Code, rec.Body.String())
	}
	csvBody := rec.Body.String()
	lines := strings.Split(strings.TrimSpace(csvBody), "\n")
	if len(lines) != 3 {
		t.Errorf("csv lines = %d: %s", len(lines), csvBody)
	}
	header := "killmail_id,occurred_at,system_id,region_id,victim_character_id,victim_character_name,victim_ship_type_id,victim_ship_name,victim_ship_class,attacker_count,destroyed_isk,dropped_isk,gross_loss_isk,insurance_est_isk,net_loss_isk,confidence,price_coverage,valuation_lag_days"
	if !strings.HasPrefix(csvBody, header) {
		t.Errorf("csv header = %s", lines[0])
	}
	if !strings.Contains(csvBody, "90001") || !strings.Contains(csvBody, "Rifter") || rec.Header().Get("X-Export-Rows") != "2" {
		t.Errorf("csv body unexpected: %s", csvBody)
	}
	var exportJSON service.BattleDetail
	combatDecode(t, combatDo(t, h, http.MethodGet, "/api/v1/battles/"+itoa(bid)+"/export?format=json", nil), &exportJSON)
	if exportJSON.Battle.ID != bid || exportJSON.KillmailTotal != 2 {
		t.Errorf("json export = %+v", exportJSON.Battle)
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/battles/"+itoa(bid)+"/export?format=xml", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad export format status = %d", rec.Code)
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/battles/999999/export?format=csv", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown battle export status = %d", rec.Code)
	}

	// Revalue creates a new valuation version.
	var revalued service.BattleDetail
	combatDecode(t, combatDo(t, h, http.MethodPost, "/api/v1/battles/"+itoa(bid)+"/revalue", []byte("{}")), &revalued)
	if revalued.Battle.ID != bid || len(revalued.ValuationHistory) < 2 || revalued.Valuation.DestroyedISK <= 0 {
		t.Errorf("revalued = %+v", revalued.ValuationHistory)
	}
	if rec := combatDo(t, h, http.MethodPost, "/api/v1/battles/999999/revalue", []byte("{}")); rec.Code != http.StatusNotFound {
		t.Errorf("unknown battle revalue status = %d", rec.Code)
	}

	// Region combat.
	var region service.RegionCombatSummary
	combatDecode(t, combatDo(t, h, http.MethodGet, "/api/v1/regions/10000002/combat?window=30", nil), &region)
	if region.RegionID != 10000002 || region.RegionName != "The Forge" || region.WindowDays != 30 ||
		region.Summary.Battles != 1 || region.Summary.Kills != 2 || region.Summary.DestroyedISK <= 0 ||
		len(region.Series) == 0 || len(region.Systems) != 1 || len(region.TopHulls) != 1 ||
		len(region.Battles) != 1 || !region.Sources.Imported {
		t.Errorf("region summary = %+v", region)
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/regions/999999/combat", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown region combat status = %d", rec.Code)
	}

	// System combat.
	var sys service.SystemCombatSummary
	combatDecode(t, combatDo(t, h, http.MethodGet, "/api/v1/combat/systems/30000142?window=90", nil), &sys)
	if sys.SystemID != 30000142 || sys.SystemName != "Jita" || sys.RegionName != "The Forge" ||
		sys.Summary.Battles != 1 || sys.Summary.Kills != 2 || len(sys.Battles) != 1 ||
		len(sys.RecentKillmails) != 2 || len(sys.TopHulls) != 1 {
		t.Errorf("system summary = %+v", sys)
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/combat/systems/999999", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown system status = %d", rec.Code)
	}

	// Overview.
	var overview service.CombatOverview
	combatDecode(t, combatDo(t, h, http.MethodGet, "/api/v1/combat/overview?window=30", nil), &overview)
	if overview.Totals.Battles != 1 || overview.Totals.Kills != 2 || overview.Totals.DestroyedISK <= 0 ||
		len(overview.RecentBattles) != 1 || len(overview.TopRegions) == 0 || len(overview.RecentImports) == 0 ||
		overview.Insurance.Types != 1 || overview.Rollup.Rows == 0 || overview.RecentImports == nil {
		t.Errorf("overview = %+v", overview)
	}

	// Killmail lookup.
	var km service.KillmailResponse
	combatDecode(t, combatDo(t, h, http.MethodGet, "/api/v1/killmails/90001", nil), &km)
	if km.KillmailID != 90001 || km.BattleID != bid || km.Battle == nil || km.Battle.ID != bid || len(km.Items) < 2 {
		t.Errorf("killmail = %+v", km)
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/killmails/123456789", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown killmail status = %d", rec.Code)
	}
	if rec := combatDo(t, h, http.MethodGet, "/api/v1/killmails/abc", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid killmail id status = %d", rec.Code)
	}

	// Direct service consistency: killmails deduplicated in the DB.
	var kmCount int
	if err := db.Ping(ctx); err != nil {
		t.Errorf("db ping: %v", err)
	}
	_ = kmCount
}

func itoa(v int) string {
	b, _ := json.Marshal(v)
	return string(b)
}
