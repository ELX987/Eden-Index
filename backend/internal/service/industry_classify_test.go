package service

import "testing"

func TestRegularBuildableClassification(t *testing.T) {
	cases := []struct {
		name    string
		typ     SDEType
		allowed bool
	}{
		{"T1 ship", SDEType{TypeID: 1, Name: "Bantam", CategoryID: 6, GroupName: "Frigate", MetaGroupID: 1, TechLevel: 1, Published: true}, true},
		{"meta-group-less T1 battleship", SDEType{TypeID: 2, Name: "Abaddon", CategoryID: 6, GroupName: "Battleship", MetaGroupID: 0, TechLevel: 1, Published: true}, true},
		{"T2 ship", SDEType{TypeID: 3, Name: "Ishtar", CategoryID: 6, GroupName: "Heavy Assault Cruiser", MetaGroupID: 2, TechLevel: 2, Published: true}, true},
		{"T3 ship", SDEType{TypeID: 4, Name: "Loki", CategoryID: 6, GroupName: "Strategic Cruiser", MetaGroupID: 14, TechLevel: 3, Published: true}, true},
		{"supercapital", SDEType{TypeID: 5, Name: "Hel", CategoryID: 6, GroupName: "Supercarrier", MetaGroupID: 0, TechLevel: 1, Published: true}, true},
		{"faction ship", SDEType{TypeID: 6, Name: "Gila", CategoryID: 6, GroupName: "Cruiser", MetaGroupID: 4, Published: true}, false},
		{"storyline ship", SDEType{TypeID: 7, Name: "Some Storyline", CategoryID: 6, GroupName: "Frigate", MetaGroupID: 3, Published: true}, false},
		{"special edition ship", SDEType{TypeID: 8, Name: "Apotheosis", CategoryID: 6, GroupName: "Shuttle", Published: true, SpecialEdition: true}, false},
		{"civilian ship", SDEType{TypeID: 9, Name: "Civilian Amarr Shuttle", CategoryID: 6, GroupName: "Shuttle", Published: true}, false},
		{"T2 module", SDEType{TypeID: 10, Name: "Damage Control II", CategoryID: 7, GroupName: "Damage Control", MetaGroupID: 2, TechLevel: 2, Published: true}, true},
		{"deadspace module", SDEType{TypeID: 11, Name: "Pith X-Type", CategoryID: 7, GroupName: "Shield Booster", MetaGroupID: 6, Published: true}, false},
		{"officer module", SDEType{TypeID: 12, Name: "Estamel's", CategoryID: 7, GroupName: "Shield Booster", MetaGroupID: 5, Published: true}, false},
		{"limited/event module", SDEType{TypeID: 13, Name: "Event Module", CategoryID: 7, GroupName: "Module", MetaGroupID: 19, Published: true}, false},
		{"abyssal module", SDEType{TypeID: 14, Name: "Abyssal Module", CategoryID: 7, GroupName: "Module", MetaGroupID: 15, Published: true}, false},
		{"T1 charge", SDEType{TypeID: 15, Name: "Antimatter Charge S", CategoryID: 8, GroupName: "Hybrid Charge", MetaGroupID: 1, Published: true}, true},
		{"T1 drone", SDEType{TypeID: 16, Name: "Hammerhead I", CategoryID: 18, GroupName: "Combat Drone", MetaGroupID: 1, Published: true}, true},
		{"faction drone", SDEType{TypeID: 17, Name: "Faction Drone", CategoryID: 18, GroupName: "Combat Drone", MetaGroupID: 4, Published: true}, false},
		{"T1 fighter", SDEType{TypeID: 18, Name: "Templar I", CategoryID: 87, GroupName: "Light Fighter", MetaGroupID: 1, Published: true}, true},
		{"faction fighter", SDEType{TypeID: 19, Name: "Imperial Navy Templar", CategoryID: 87, GroupName: "Light Fighter", MetaGroupID: 4, Published: true}, false},
		{"T3 subsystem", SDEType{TypeID: 20, Name: "Loki Defensive", CategoryID: 32, GroupName: "Defensive Subsystem", MetaGroupID: 14, TechLevel: 3, Published: true}, true},
		{"construction component", SDEType{TypeID: 21, Name: "Core Temperature Regulator", CategoryID: 17, GroupName: "Construction Components", Published: true}, true},
		{"mutadaptive component", SDEType{TypeID: 22, Name: "Mutadaptive Construction Component", CategoryID: 17, GroupName: "Miscellaneous", Published: true}, true},
		{"data interface excluded", SDEType{TypeID: 23, Name: "Cryptic Data Interface", CategoryID: 17, GroupName: "Data Interfaces", Published: true}, false},
		{"reaction product", SDEType{TypeID: 24, Name: "Fernite Carbide", CategoryID: 4, GroupName: "Composite", Published: true}, true},
		{"structure", SDEType{TypeID: 25, Name: "Raitaru", CategoryID: 65, GroupName: "Engineering Complex", Published: true}, true},
		{"faction structure", SDEType{TypeID: 26, Name: "Faction Citadel", CategoryID: 65, GroupName: "Citadel", MetaGroupID: 52, Published: true}, false},
		{"T2 structure module", SDEType{TypeID: 27, Name: "Structure Armor Reinforcer II", CategoryID: 66, GroupName: "Structure Armor Reinforcer", MetaGroupID: 53, TechLevel: 2, Published: true}, true},
		{"faction structure module", SDEType{TypeID: 28, Name: "Structure ECM Battery", CategoryID: 66, GroupName: "Structure ECM Battery", MetaGroupID: 52, Published: true}, false},
		{"deployable", SDEType{TypeID: 29, Name: "Mobile Depot", CategoryID: 22, GroupName: "Mobile Depot", MetaGroupID: 1, Published: true}, true},
		{"defunct deployable", SDEType{TypeID: 30, Name: "Defunct Amarr Encounter Surveillance System", CategoryID: 22, GroupName: "Encounter Surveillance System", Published: true}, false},
		{"sovereignty hub", SDEType{TypeID: 31, Name: "Sovereignty Hub", CategoryID: 40, GroupName: "Sovereignty Hub", Published: true}, true},
		{"unpublished", SDEType{TypeID: 32, Name: "Hidden", CategoryID: 6, GroupName: "Frigate", MetaGroupID: 1, Published: false}, false},
		{"civilian module", SDEType{TypeID: 33, Name: "Civilian Damage Control", CategoryID: 7, GroupName: "Damage Control", Published: true}, false},
		{"frostline event module", SDEType{TypeID: 34, Name: "Frostline 'Omnivore' Harvester Upgrade", CategoryID: 7, GroupName: "Mining Upgrade", Published: true}, false},
		{"spectre special module", SDEType{TypeID: 35, Name: "Spectre Fleet's Modified Entosis Link", CategoryID: 7, GroupName: "Entosis Link", MetaGroupID: 1, Published: true}, false},
	}
	for _, c := range cases {
		if got := isRegularlyBuildable(c.typ); got != c.allowed {
			t.Errorf("%s: got %v want %v", c.name, got, c.allowed)
		}
	}
}

func TestIndustryCautions(t *testing.T) {
	capShip := SDEType{CategoryID: 6, GroupName: "Dreadnought"}
	if c := IndustryCautionsFor(capShip, "manufacturing"); len(c) != 1 || c[0].ID != "capital-construction" {
		t.Fatalf("capital cautions = %+v", c)
	}
	super := SDEType{CategoryID: 6, GroupName: "Titan"}
	if c := IndustryCautionsFor(super, "manufacturing"); len(c) != 1 || c[0].ID != "supercapital-construction" {
		t.Fatalf("supercapital cautions = %+v", c)
	}
	freighter := SDEType{CategoryID: 6, GroupName: "Freighter"}
	if c := IndustryCautionsFor(freighter, "manufacturing"); len(c) != 0 {
		t.Fatalf("freighter should not have construction restriction: %+v", c)
	}
	reaction := IndustryCautionsFor(SDEType{CategoryID: 4, GroupName: "Composite"}, "reaction")
	if len(reaction) != 1 || reaction[0].ID != "reaction-location" {
		t.Fatalf("reaction cautions = %+v", reaction)
	}
}
