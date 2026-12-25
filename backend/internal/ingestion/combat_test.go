package ingestion

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"eden-index/internal/service"
)

const (
	combatTestHash1001 = "1111111111111111111111111111111111111111"
	combatTestHash2001 = "2222222222222222222222222222222222222222"
	combatTestHash2002 = "3333333333333333333333333333333333333333"
)

type combatKillmailFixture struct {
	hash string
	body []byte
}

type combatIngestFixture struct {
	db                *service.Database
	combat            *service.Combat
	imp               *CombatImporter
	esiSrv            *httptest.Server
	zkillSrv          *httptest.Server
	esiRequests       atomic.Int64
	zkillRequests     atomic.Int64
	insuranceRequests atomic.Int64
	relatedURL        string
	relatedTimestamp  string
	killHash1001      string
	killHash2001      string
	killHash2002      string
	now               time.Time
}

func newCombatIngestFixture(t *testing.T) *combatIngestFixture {
	t.Helper()
	ctx := context.Background()
	db, err := service.NewDatabase("sqlite", filepath.Join(t.TempDir(), "combat-ingest.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	seed := []string{
		`INSERT INTO regions (region_id, name, space_class) VALUES (10000002, 'The Forge', 'Empire')`,
		`INSERT INTO solar_systems (system_id, name, region_id, security, security_band, constellation) VALUES (30000142, 'Jita', 10000002, 0.95, 'high', 'Kimotoro')`,
		`INSERT INTO sde_types (type_id, name, group_name, category_name, category_id, base_price) VALUES
			(587, 'Rifter', 'Frigate', 'Ship', 6, 500000),
			(670, 'Hurricane', 'Battlecruiser', 'Ship', 6, 30000000),
			(34, 'Tritanium', 'Mineral', 'Material', 4, 5)`,
		`INSERT INTO types (type_id, name, average_price, adjusted_price) VALUES
			(587, 'Rifter', 1000000, 900000),
			(670, 'Hurricane', 30000000, 28000000),
			(34, 'Tritanium', 5, 4)`,
	}
	for _, stmt := range seed {
		if _, err := db.DB.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	relatedTS := now.Add(-2 * time.Hour).Format("200601021504")
	makePayload := func(id int64, at string, victimChar int64) []byte {
		payload := map[string]any{
			"killmail_id":     id,
			"killmail_time":   at,
			"solar_system_id": 30000142,
			"victim": map[string]any{
				"character_id":   victimChar,
				"corporation_id": 98000001,
				"alliance_id":    99000001,
				"ship_type_id":   587,
				"damage_taken":   1200,
				"items": []map[string]any{
					{"item_type_id": 34, "quantity_destroyed": 100, "quantity_dropped": 25, "flag": 5, "singleton": 0},
					{"item_type_id": 587, "quantity_destroyed": 1, "flag": 0, "singleton": 0},
				},
			},
			"attackers": []map[string]any{
				{
					"character_id": 90000002, "corporation_id": 98000002, "alliance_id": 99000002,
					"ship_type_id": 670, "weapon_type_id": 35, "damage_done": 1200,
					"final_blow": true, "security_status": 1.5,
				},
			},
		}
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}

	killmails := map[int64]combatKillmailFixture{
		1001: {hash: combatTestHash1001, body: makePayload(1001, now.Add(-time.Hour).Format(time.RFC3339), 90000001)},
		2001: {hash: combatTestHash2001, body: makePayload(2001, now.Add(-2*time.Hour).Format(time.RFC3339), 90000001)},
		2002: {hash: combatTestHash2002, body: makePayload(2002, now.Add(-2*time.Hour).Add(5*time.Minute).Format(time.RFC3339), 90000003)},
	}
	zkillHashes := map[int64]string{
		1001: combatTestHash1001,
		2001: combatTestHash2001,
		2002: combatTestHash2002,
	}
	nameTable := map[int]ESIName{
		90000001: {ID: 90000001, Name: "Victim Pilot", Category: "character"},
		90000002: {ID: 90000002, Name: "Attacker Pilot", Category: "character"},
		90000003: {ID: 90000003, Name: "Second Victim", Category: "character"},
		98000001: {ID: 98000001, Name: "Victim Corp", Category: "corporation"},
		98000002: {ID: 98000002, Name: "Attacker Corp", Category: "corporation"},
		99000001: {ID: 99000001, Name: "Victim Alliance", Category: "alliance"},
		99000002: {ID: 99000002, Name: "Attacker Alliance", Category: "alliance"},
	}
	insuranceBody := []byte(`[
		{"type_id":587,"levels":[
			{"name":"Basic","cost":1000,"payout":2000},
			{"name":"Platinum","cost":5000,"payout":10000},
			{"name":"","cost":1,"payout":2},
			{"name":"Gold","cost":-1,"payout":5}
		]},
		{"type_id":0,"levels":[{"name":"Basic","cost":1,"payout":2}]},
		{"type_id":670,"levels":[{"name":"Gold","cost":10,"payout":20}]}
	]`)

	f := &combatIngestFixture{
		db:               db,
		relatedURL:       fmt.Sprintf("https://zkillboard.com/related/30000142/%s/", relatedTS),
		relatedTimestamp: relatedTS,
		killHash1001:     combatTestHash1001,
		killHash2001:     combatTestHash2001,
		killHash2002:     combatTestHash2002,
		now:              now,
	}

	f.esiSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.esiRequests.Add(1)
		switch {
		case r.URL.Path == "/universe/names/" && r.Method == http.MethodPost:
			var ids []int
			if err := json.NewDecoder(r.Body).Decode(&ids); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			out := make([]ESIName, 0, len(ids))
			for _, id := range ids {
				if n, ok := nameTable[id]; ok {
					out = append(out, n)
					continue
				}
				cat := "character"
				switch {
				case id >= 98000000 && id < 99000000:
					cat = "corporation"
				case id >= 99000000 && id < 100000000:
					cat = "alliance"
				}
				out = append(out, ESIName{ID: id, Name: "Entity " + strconv.Itoa(id), Category: cat})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(out)
		case r.URL.Path == "/insurance/prices/":
			f.insuranceRequests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(insuranceBody)
		case strings.HasPrefix(r.URL.Path, "/killmails/"):
			parts := splitPathSegments(r.URL.Path)
			if len(parts) != 3 || parts[0] != "killmails" {
				http.NotFound(w, r)
				return
			}
			id, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			km, ok := killmails[id]
			if !ok || !strings.EqualFold(km.hash, parts[2]) {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(km.body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.esiSrv.Close)

	f.zkillSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.zkillRequests.Add(1)
		parts := splitPathSegments(r.URL.Path)
		if len(parts) < 2 {
			http.NotFound(w, r)
			return
		}
		switch parts[0] {
		case "killID":
			if len(parts) != 2 {
				http.NotFound(w, r)
				return
			}
			id, err := strconv.ParseInt(parts[1], 10, 64)
			hash, ok := zkillHashes[id]
			if err != nil || !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `[{"killmail_id":%d,"zkb":{"hash":%q}}]`, id, hash)
		case "related":
			if len(parts) != 3 || parts[1] != "30000142" || parts[2] != relatedTS {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{
				"summary": {
					"teamA": {"kills": {
						"2001": {"killID": 2001, "zkb": {"hash": %q}, "victim": {"killID": 2001}}
					}, "list": [{"killID": 2001, "zkb": {"hash": %q}}]},
					"teamB": {"kills": {
						"2002": {"killID": 2002, "zkb": {"hash": %q}}
					}}
				}
			}`, combatTestHash2001, combatTestHash2001, combatTestHash2002)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.zkillSrv.Close)

	esi := NewESIClient(f.esiSrv.URL, "test-agent", 1000, 8)
	zk := NewZkillClient(f.zkillSrv.URL, "test-agent", 1000)
	zk.HTTP = f.zkillSrv.Client()
	f.imp = NewCombatImporter(db, esi, zk, CombatOptions{
		MaxKillmails: 100,
		RefreshDays:  45,
		RefreshLimit: 50,
	})
	f.combat = f.imp.Combat
	return f
}

func TestZkillRelatedRetriesIncompleteAndAcceptsLargeResponses(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("nocache") == "" {
			_, _ = w.Write([]byte(`{"complete":false}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"padding":%q,"complete":true,"summary":{"teamA":{"kills":{"2001":{"killID":2001,"zkb":{"hash":%q}}}},"teamB":{"kills":{"2002":{"killID":2002,"zkb":{"hash":%q}}}}}}`,
			strings.Repeat("a", 9<<20), combatTestHash2001, combatTestHash2002)
	}))
	defer srv.Close()
	zk := NewZkillClient(srv.URL, "test", 1000)
	zk.HTTP = srv.Client()
	refs, body, err := zk.relatedRefs(context.Background(), 30000142, "202605011200")
	if err != nil {
		t.Fatalf("relatedRefs: %v", err)
	}
	if requests.Load() < 2 {
		t.Fatalf("expected incomplete response to be retried, requests=%d", requests.Load())
	}
	if len(body) <= 8<<20 {
		t.Fatalf("expected large body to be preserved, len=%d", len(body))
	}
	if len(refs) != 2 || refs[0].KillmailID != 2001 || refs[1].KillmailID != 2002 {
		t.Fatalf("refs = %+v", refs)
	}

	alwaysIncomplete := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"complete":false}`))
	}))
	defer alwaysIncomplete.Close()
	zk2 := NewZkillClient(alwaysIncomplete.URL, "test", 1000)
	zk2.HTTP = alwaysIncomplete.Client()
	_, _, err = zk2.relatedRefs(context.Background(), 30000142, "202605011200")
	if err == nil || !strings.Contains(err.Error(), "complete=false") {
		t.Fatalf("expected incomplete report error, got %v", err)
	}
}

func TestParseZkillRelatedRefsShapes(t *testing.T) {
	realShape := []byte(`{
		"summary": {
			"teamA": {
				"kills": {"2001": {"killID": 2001, "zkb": {"hash": "` + combatTestHash2001 + `"}, "victim": {"killID": 2001}}},
				"list": [{"killID": 2001}]
			},
			"teamB": {"kills": {"2002": {"killID": 2002, "zkb": {"hash": "` + combatTestHash2002 + `"}}}}
		}
	}`)
	refs, err := parseZkillRelatedRefs(realShape)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0].KillmailID != 2001 || refs[0].Hash != combatTestHash2001 ||
		refs[1].KillmailID != 2002 || refs[1].Hash != combatTestHash2002 {
		t.Fatalf("real-shape refs = %+v", refs)
	}
	flat := []byte(`[{"killmail_id":2001,"zkb":{"hash":"` + combatTestHash2001 + `"}},{"killID":2002,"zkb":{"hash":"` + combatTestHash2002 + `"}}]`)
	refs, err = parseZkillRelatedRefs(flat)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0].KillmailID != 2001 || refs[1].KillmailID != 2002 {
		t.Fatalf("flat-shape refs = %+v", refs)
	}
}

func TestCombatReferenceParsing(t *testing.T) {
	f := newCombatIngestFixture(t)
	tokens := splitReferenceText("https://esi.evetech.net/latest/killmails/123/abcdef0123456789/\n456:abcdef0123456789, https://zkillboard.com/kill/789/; 42")
	wantTokens := []string{
		"https://esi.evetech.net/latest/killmails/123/abcdef0123456789/",
		"456:abcdef0123456789",
		"https://zkillboard.com/kill/789/",
		"42",
	}
	if len(tokens) != len(wantTokens) {
		t.Fatalf("tokens = %#v, want %#v", tokens, wantTokens)
	}
	for i := range wantTokens {
		if tokens[i] != wantTokens[i] {
			t.Errorf("token[%d] = %q, want %q", i, tokens[i], wantTokens[i])
		}
	}

	hash := combatTestHash1001
	cases := []struct {
		raw        string
		wantKind   string
		wantID     int64
		wantHash   string
		wantSystem int
		wantTS     string
	}{
		{raw: "https://esi.evetech.net/latest/killmails/123/" + hash + "/", wantKind: combatSourceESI, wantID: 123, wantHash: hash},
		{raw: "https://esi.evetech.net/v1/killmails/123/" + hash + "/", wantKind: combatSourceESI, wantID: 123, wantHash: hash},
		{raw: f.esiSrv.URL + "/killmails/123/" + hash + "/", wantKind: combatSourceESI, wantID: 123, wantHash: hash},
		{raw: "456:" + hash, wantKind: combatSourceESI, wantID: 456, wantHash: hash},
		{raw: "789", wantKind: combatSourceBare, wantID: 789},
		{raw: "https://zkillboard.com/kill/789/", wantKind: combatSourceZkill, wantID: 789},
		{raw: "https://www.zkillboard.com/related/30000142/202605011200/page/1/Battle/?x=1#frag", wantSystem: 30000142, wantTS: "202605011200"},
	}
	for _, tc := range cases {
		got, err := f.imp.parseReferenceToken(tc.raw)
		if err != nil {
			t.Errorf("parse %q: %v", tc.raw, err)
			continue
		}
		if tc.wantSystem > 0 {
			if got.Related == nil || got.Related.SystemID != tc.wantSystem || got.Related.Timestamp != tc.wantTS {
				t.Errorf("related %q = %+v", tc.raw, got.Related)
			}
			if got.Related != nil && got.Related.CanonicalURL != "https://zkillboard.com/related/30000142/202605011200/" {
				t.Errorf("canonical related url = %q", got.Related.CanonicalURL)
			}
			continue
		}
		if got.Ref == nil {
			t.Errorf("parse %q returned no ref", tc.raw)
			continue
		}
		if got.Ref.Kind != tc.wantKind || got.Ref.ID != tc.wantID || got.Ref.Hash != tc.wantHash {
			t.Errorf("parse %q = %+v", tc.raw, got.Ref)
		}
	}

	invalid := []string{
		"https://example.com/kill/123/",
		"https://zkillboard.com/kill/abc/",
		"https://zkillboard.com/related/30000142/202613011200/",
		"https://zkillboard.com/related/0/202605011200/",
		"https://zkillboard.com/battle/12345678/",
		"https://esi.evetech.net/latest/killmails/0/" + hash + "/",
		"https://esi.evetech.net/latest/killmails/123/short/",
		"ftp://esi.evetech.net/latest/killmails/123/" + hash + "/",
		"123:zzzz",
		"not-a-reference",
	}
	for _, raw := range invalid {
		if parsed, err := f.imp.parseReferenceToken(raw); err == nil {
			t.Errorf("parse %q unexpectedly succeeded: %+v", raw, parsed)
		}
	}

	req := service.ImportJobRequest{References: []string{
		"https://zkillboard.com/kill/1001/",
		"2001:" + hash,
		"2001:" + combatTestHash2002,
		"2001:" + hash,
	}}
	refs, related, warnings, err := f.imp.parseJobReferences(req)
	if err != nil {
		t.Fatal(err)
	}
	if related != nil || len(refs) != 2 {
		t.Fatalf("refs = %+v related=%+v", refs, related)
	}
	if refs[0].ID != 1001 || refs[0].Kind != combatSourceZkill || refs[1].ID != 2001 || refs[1].Hash != hash {
		t.Fatalf("deduped refs = %+v", refs)
	}
	foundConflict := false
	for _, w := range warnings {
		if strings.Contains(w, "conflicting hash") {
			foundConflict = true
		}
	}
	if !foundConflict {
		t.Fatalf("expected conflicting hash warning, got %v", warnings)
	}
}

func TestCombatImportZkillKillPipelineAndDedupe(t *testing.T) {
	f := newCombatIngestFixture(t)
	ctx := context.Background()
	job, err := f.combat.CreateImportJob(ctx, service.ImportJobRequest{
		References: []string{"https://zkillboard.com/kill/1001/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.imp.ProcessJob(ctx, job.JobID); err != nil {
		t.Fatal(err)
	}
	got, err := f.combat.GetImportJob(ctx, job.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "completed" {
		t.Fatalf("job status = %q error=%q warnings=%v", got.Status, got.Error, got.Warnings)
	}
	if got.ResultBattleID <= 0 {
		t.Fatalf("result_battle_id = %d", got.ResultBattleID)
	}
	if got.KillmailCount != 1 {
		t.Fatalf("killmail_count = %d, want 1", got.KillmailCount)
	}
	detail, err := f.combat.GetBattleDetail(ctx, got.ResultBattleID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Battle.Source != "zkill" {
		t.Errorf("battle source = %q, want zkill", detail.Battle.Source)
	}
	if detail.Battle.KillmailCount != 1 || len(detail.Killmails) != 1 {
		t.Fatalf("battle killmails = %d (%d)", detail.Battle.KillmailCount, len(detail.Killmails))
	}
	if detail.Killmails[0].VictimCharacterName != "Victim Pilot" {
		t.Errorf("victim name = %q", detail.Killmails[0].VictimCharacterName)
	}
	if detail.Killmails[0].Source != "zkill" {
		t.Errorf("killmail source = %q", detail.Killmails[0].Source)
	}
	var rawCount int
	if err := f.db.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM combat_raw_payloads`).Scan(&rawCount); err != nil {
		t.Fatal(err)
	}
	if rawCount == 0 {
		t.Error("expected saved raw payload audit rows")
	}

	job2, err := f.combat.CreateImportJob(ctx, service.ImportJobRequest{
		References: []string{"https://zkillboard.com/kill/1001/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.imp.ProcessJob(ctx, job2.JobID); err != nil {
		t.Fatal(err)
	}
	got2, err := f.combat.GetImportJob(ctx, job2.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Status != "completed" || got2.ResultBattleID != got.ResultBattleID {
		t.Fatalf("dedupe job status=%q battle=%d want battle=%d", got2.Status, got2.ResultBattleID, got.ResultBattleID)
	}
	if got2.KillmailCount != 1 {
		t.Errorf("dedupe killmail_count = %d", got2.KillmailCount)
	}
	detail2, err := f.combat.GetBattleDetail(ctx, got.ResultBattleID)
	if err != nil {
		t.Fatal(err)
	}
	if detail2.Battle.KillmailCount != 1 || len(detail2.Killmails) != 1 {
		t.Fatalf("dedupe duplicated killmail: count=%d list=%d", detail2.Battle.KillmailCount, len(detail2.Killmails))
	}
}

func TestCombatImportRelatedReport(t *testing.T) {
	f := newCombatIngestFixture(t)
	ctx := context.Background()
	job, err := f.combat.CreateImportJob(ctx, service.ImportJobRequest{
		References: []string{f.relatedURL},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.imp.ProcessJob(ctx, job.JobID); err != nil {
		t.Fatal(err)
	}
	got, err := f.combat.GetImportJob(ctx, job.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "completed" || got.ResultBattleID <= 0 {
		t.Fatalf("job = %+v", got)
	}
	if got.KillmailCount != 2 {
		t.Fatalf("killmail_count = %d, want 2", got.KillmailCount)
	}
	detail, err := f.combat.GetBattleDetail(ctx, got.ResultBattleID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Battle.Source != "zkill-related" {
		t.Errorf("battle source = %q", detail.Battle.Source)
	}
	if detail.Battle.SourceURL != f.relatedURL {
		t.Errorf("battle source_url = %q, want %q", detail.Battle.SourceURL, f.relatedURL)
	}
	if detail.Battle.Scope != "system" {
		t.Errorf("battle scope = %q", detail.Battle.Scope)
	}
	if detail.Battle.GroupingMethod != "explicit" || detail.Battle.GroupingConfidence != 100 {
		t.Errorf("grouping = %s/%v", detail.Battle.GroupingMethod, detail.Battle.GroupingConfidence)
	}
	if !strings.Contains(detail.Battle.Title, "ZKillboard related report") || !strings.Contains(detail.Battle.Title, "30000142") {
		t.Errorf("title = %q", detail.Battle.Title)
	}
	if detail.Battle.KillmailCount != 2 || len(detail.Killmails) != 2 {
		t.Fatalf("battle killmails = %d (%d)", detail.Battle.KillmailCount, len(detail.Killmails))
	}
	names := map[string]bool{}
	for _, km := range detail.Killmails {
		names[km.VictimCharacterName] = true
		if km.Source != "zkill-related" {
			t.Errorf("killmail source = %q", km.Source)
		}
	}
	if !names["Victim Pilot"] || !names["Second Victim"] {
		t.Errorf("victim names = %v", names)
	}
}

func TestCombatImportRejectsDisallowedHost(t *testing.T) {
	f := newCombatIngestFixture(t)
	ctx := context.Background()
	job, err := f.combat.CreateImportJob(ctx, service.ImportJobRequest{
		References: []string{"https://evil.example.com/kill/1001/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	beforeESI := f.esiRequests.Load()
	beforeZkill := f.zkillRequests.Load()
	if err := f.imp.ProcessJob(ctx, job.JobID); err == nil {
		t.Fatal("expected invalid host to fail")
	}
	got, err := f.combat.GetImportJob(ctx, job.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "failed" {
		t.Fatalf("job status = %q", got.Status)
	}
	if !strings.Contains(got.Error, "host") {
		t.Errorf("job error = %q", got.Error)
	}
	if f.esiRequests.Load() != beforeESI || f.zkillRequests.Load() != beforeZkill {
		t.Errorf("disallowed reference triggered network requests: esi=%d->%d zkill=%d->%d",
			beforeESI, f.esiRequests.Load(), beforeZkill, f.zkillRequests.Load())
	}
}

func TestCombatImportZkillDisabledFailsGracefully(t *testing.T) {
	f := newCombatIngestFixture(t)
	ctx := context.Background()
	disabled := NewCombatImporter(f.db, NewESIClient(f.esiSrv.URL, "test-agent", 1000, 8), nil, CombatOptions{MaxKillmails: 100})
	job, err := disabled.Combat.CreateImportJob(ctx, service.ImportJobRequest{
		References: []string{"https://zkillboard.com/kill/1001/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	beforeESI := f.esiRequests.Load()
	if err := disabled.ProcessJob(ctx, job.JobID); err == nil {
		t.Fatal("expected zkill reference to fail with zkill disabled")
	}
	got, err := disabled.Combat.GetImportJob(ctx, job.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "failed" {
		t.Fatalf("job status = %q", got.Status)
	}
	if !strings.Contains(strings.ToLower(got.Error), "disabled") && !strings.Contains(got.Error, "EDEN_NO_ZKILL") {
		t.Errorf("job error = %q", got.Error)
	}
	if f.esiRequests.Load() != beforeESI {
		t.Errorf("ESI should not be called when zkill resolution is disabled")
	}

	job2, err := disabled.Combat.CreateImportJob(ctx, service.ImportJobRequest{
		References: []string{"1001"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := disabled.ProcessJob(ctx, job2.JobID); err == nil {
		t.Fatal("expected bare id without hash to fail with zkill disabled")
	}
	got2, err := disabled.Combat.GetImportJob(ctx, job2.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Status != "failed" || got2.Error == "" {
		t.Fatalf("bare id job = %+v", got2)
	}
}

type combatTestReporter struct {
	mu       sync.Mutex
	progress []string
	errs     []string
	items    int
}

func (r *combatTestReporter) Progress(msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.progress = append(r.progress, msg)
}

func (r *combatTestReporter) Error(ctx string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errs = append(r.errs, ctx+": "+err.Error())
}

func (r *combatTestReporter) AddItems(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items += n
}

func (r *combatTestReporter) errors() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.errs...)
}

func TestCombatScheduledRefreshesInsuranceAndProcessesJobs(t *testing.T) {
	f := newCombatIngestFixture(t)
	ctx := context.Background()
	job, err := f.combat.CreateImportJob(ctx, service.ImportJobRequest{
		References: []string{"1001:" + f.killHash1001},
	})
	if err != nil {
		t.Fatal(err)
	}
	rep := &combatTestReporter{}
	if err := f.imp.RunScheduled(ctx, rep); err != nil {
		t.Fatal(err)
	}
	if errs := rep.errors(); len(errs) != 0 {
		t.Fatalf("scheduled errors: %v", errs)
	}
	if f.insuranceRequests.Load() != 1 {
		t.Errorf("insurance requests = %d, want 1", f.insuranceRequests.Load())
	}
	var insuranceRows int
	if err := f.db.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM insurance_prices`).Scan(&insuranceRows); err != nil {
		t.Fatal(err)
	}
	if insuranceRows != 3 {
		t.Errorf("insurance rows = %d, want 3 valid rows", insuranceRows)
	}
	got, err := f.combat.GetImportJob(ctx, job.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "completed" || got.ResultBattleID <= 0 {
		t.Fatalf("pending job = %+v", got)
	}
	var dailyRows int
	if err := f.db.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM combat_region_daily`).Scan(&dailyRows); err != nil {
		t.Fatal(err)
	}
	if dailyRows == 0 {
		t.Error("expected combat_region_daily rows from rollup")
	}
	if !strings.Contains(strings.Join(rep.progress, "\n"), "combat rollup") {
		t.Errorf("expected rollup progress, got %v", rep.progress)
	}

	rep2 := &combatTestReporter{}
	if err := f.imp.RunScheduled(ctx, rep2); err != nil {
		t.Fatal(err)
	}
	if errs := rep2.errors(); len(errs) != 0 {
		t.Fatalf("second scheduled run errors: %v", errs)
	}
	if f.insuranceRequests.Load() != 1 {
		t.Errorf("insurance should be fresh on second run, requests = %d", f.insuranceRequests.Load())
	}
	if f.zkillRequests.Load() != 0 {
		t.Errorf("unexpected zkill requests: %d", f.zkillRequests.Load())
	}
}
