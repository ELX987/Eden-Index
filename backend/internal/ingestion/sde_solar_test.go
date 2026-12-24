package ingestion

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestApplySDESolarSystems(t *testing.T) {
	files := map[string]string{
		"mapConstellations.jsonl": `{"_key":20000001,"name":{"en":"San Matar"}}` + "\n",
		"mapSolarSystems.jsonl": `{"_key":30000142,"name":{"en":"Jita"},"constellationID":20000001,"regionID":10000002,"securityStatus":0.9459,"position":{"x":1.5,"y":2.5,"z":3.5}}` + "\n" +
			`{"_key":31000001,"name":{"en":"Sentinel MZ"},"constellationID":21000001,"regionID":11000033,"securityStatus":-1,"position":{"x":0,"y":0,"z":0}}` + "\n" +
			`{"_key":0,"name":{"en":""},"regionID":10000002}` + "\n",
	}
	open := func(name string) (io.ReadCloser, error) {
		if body, ok := files[name]; ok {
			return io.NopCloser(strings.NewReader(body)), nil
		}
		return nil, errors.New("not found")
	}
	parsed := &ParsedSDE{}
	applySDESolarSystems(open, parsed)
	if len(parsed.SolarSystems) != 2 {
		t.Fatalf("solar systems = %d, want 2", len(parsed.SolarSystems))
	}
	jita := parsed.SolarSystems[0]
	if jita.SystemID != 30000142 || jita.Name != "Jita" || jita.RegionID != 10000002 || jita.Constellation != "San Matar" {
		t.Fatalf("jita = %+v", jita)
	}
	if jita.SecurityBand != "high" || jita.X != 1.5 || jita.Y != 2.5 || jita.Z != 3.5 {
		t.Fatalf("jita geometry/security = %+v", jita)
	}
	wh := parsed.SolarSystems[1]
	if wh.SecurityBand != "wormhole" {
		t.Fatalf("wormhole band = %q", wh.SecurityBand)
	}
}

func TestApplySDESolarSystemsMissingTables(t *testing.T) {
	open := func(string) (io.ReadCloser, error) { return nil, errors.New("absent") }
	parsed := &ParsedSDE{}
	applySDESolarSystems(open, parsed)
	if len(parsed.SolarSystems) != 0 {
		t.Fatalf("expected no solar systems, got %d", len(parsed.SolarSystems))
	}
}
