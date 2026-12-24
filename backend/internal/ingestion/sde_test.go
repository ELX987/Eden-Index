package ingestion

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSDEZipFixture(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sde.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	write := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	write("blueprints.jsonl",
		`{"_key": 9000, "activities": {"manufacturing": {"time": 120, "materials": [{"typeID": 34, "quantity": 10}], "products": [{"typeID": 100, "quantity": 1}]}, "copying": {"time": 60}}, "maxProductionLimit": 300}`+"\n"+
			`{"_key": 9001, "activities": {"invention": {"time": 600, "materials": [{"typeID": 34, "quantity": 2}], "products": [{"typeID": 9000, "quantity": 1, "probability": 0.4}], "skills": [{"typeID": 11442, "level": 1}]}}, "maxProductionLimit": 1}`+"\n")
	write("groups.jsonl", `{"_key": 10, "categoryID": 4, "name": "Components"}`+"\n")
	write("types.jsonl",
		`{"_key": 34, "name": {"en": "Tritanium"}, "groupID": 18, "volume": 0.01, "packagedVolume": 0.01, "portionSize": 1, "published": true, "basePrice": 1}`+"\n"+
			`{"_key": 100, "name": {"en": "Widget"}, "groupID": 10, "volume": 1, "packagedVolume": 1, "portionSize": 1, "published": true, "basePrice": 50}`+"\n"+
			`{"_key": 9000, "name": {"en": "Widget Blueprint"}, "groupID": 105, "volume": 0.01, "portionSize": 1, "published": true}`+"\n"+
			`{"_key": 9001, "name": {"en": "Widget Blueprint Copy"}, "groupID": 105, "volume": 0.01, "portionSize": 1, "published": true}`+"\n"+
			`{"_key": 11442, "name": {"en": "Datacore"}, "groupID": 333, "published": true}`+"\n")
	write("typeDogma.jsonl",
		`{"_key": 11442, "dogmaAttributes": [{"attributeID": 1982, "value": -2.0}]}`+"\n"+
			`{"_key": 34, "dogmaAttributes": [{"attributeID": 1982, "value": -1.0}]}`+"\n")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseSDEZip(path, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	if parsed.BlueprintCount != 2 {
		t.Fatalf("blueprints = %d", parsed.BlueprintCount)
	}
	if len(parsed.Recipes) != 3 { // 2 manufacturing/copying + 1 invention
		t.Fatalf("recipes = %d: %+v", len(parsed.Recipes), parsed.Recipes)
	}
	if len(parsed.Types) != 5 {
		t.Fatalf("types = %d", len(parsed.Types))
	}
	found := false
	for _, r := range parsed.Recipes {
		if r.BlueprintTypeID == 9001 && r.Activity == "invention" {
			found = true
			if r.Probability != 0.4 || r.OutputTypeID != 9000 || len(r.Skills) != 1 {
				t.Fatalf("unexpected invention recipe: %+v", r)
			}
			if r.Inputs[0].ConsumptionClass != "invention_material" {
				t.Fatalf("expected invention material class: %+v", r.Inputs)
			}
		}
	}
	if !found {
		t.Fatal("invention recipe missing")
	}
	// Category mapping from groups and dogma time bonuses from typeDogma.
	typeBonuses := map[int]float64{}
	for _, ty := range parsed.Types {
		if ty.TypeID == 100 && ty.CategoryID != 4 {
			t.Fatalf("widget category = %d want 4", ty.CategoryID)
		}
		typeBonuses[ty.TypeID] = ty.TimeBonusPerLevel
	}
	if typeBonuses[11442] != -2 || typeBonuses[34] != -1 || typeBonuses[100] != 0 {
		t.Fatalf("time bonus per level = %+v", typeBonuses)
	}
}

func TestParseSDEStreamsWithDogma(t *testing.T) {
	blueprints := `{"_key": 9000, "activities": {"manufacturing": {"time": 120, "materials": [{"typeID": 34, "quantity": 10}], "products": [{"typeID": 100, "quantity": 1}]}}}`
	types := `{"_key": 34, "name": {"en": "Tritanium"}, "groupID": 18, "volume": 0.01, "packagedVolume": 0.01, "published": true}` + "\n" +
		`{"_key": 100, "name": {"en": "Widget"}, "groupID": 10, "volume": 1, "packagedVolume": 1, "published": true}`
	dogma := `{"_key": 34, "dogmaAttributes": [{"attributeID": 1982, "value": -1.5}]}`
	parsed, err := ParseSDEStreamsWithDogma(strings.NewReader(blueprints), strings.NewReader(types), strings.NewReader(dogma), "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, ty := range parsed.Types {
		if ty.TypeID == 34 && ty.TimeBonusPerLevel != -1.5 {
			t.Fatalf("tritanium time bonus = %v want -1.5", ty.TimeBonusPerLevel)
		}
	}
}
