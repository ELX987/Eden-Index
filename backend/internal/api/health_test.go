package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestHealthReflectsDatabaseAvailability(t *testing.T) {
	h, db := newTestServerDB(t, "")
	for _, path := range []string{"/api/v1/health", "/healthz"} {
		rec := get(t, h, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s healthy = %d %s", path, rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s body is not JSON: %v", path, err)
		}
		if body["ok"] != true {
			t.Fatalf("%s healthy body = %v", path, body)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/health", "/healthz"} {
		rec := get(t, h, path)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s unhealthy = %d %s", path, rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s error body is not JSON: %v", path, err)
		}
		if body["ok"] != false {
			t.Fatalf("%s unhealthy body = %v", path, body)
		}
	}
}
