package service

import "strings"

// EVE metaGroup IDs used by the SDE type export.
const (
	metaTechI           = 1
	metaTechII          = 2
	metaStoryline       = 3
	metaFaction         = 4
	metaOfficer         = 5
	metaDeadspace       = 6
	metaTechIII         = 14
	metaAbyssal         = 15
	metaPremium         = 17
	metaLimited         = 19
	metaStructureFaction = 52
	metaStructureTechII  = 53
	metaStructureTechI   = 54
	metaAberrant         = 63
)

func metaIn(mg int, allowed ...int) bool {
	for _, a := range allowed {
		if mg == a {
			return true
		}
	}
	return false
}

// isRegularlyBuildable decides whether a manufacturable type belongs on the
// margins & opportunities screen. It keeps T1/T2/T3 ships, T1/T2 modules,
// charges, drones, fighters, rigs, T3 subsystems, components, reaction
// products and structures, while excluding faction, event/limited, deadspace,
// officer and storyline items and other special editions.
func isRegularlyBuildable(t SDEType) bool {
	if !t.Published || t.SpecialEdition || t.TypeID <= 0 {
		return false
	}
	lowName := strings.ToLower(t.Name)
	for _, prefix := range []string{"defunct ", "expired ", "old ", "deprecated ", "depricated ", "qa ", "test "} {
		if strings.HasPrefix(lowName, prefix) {
			return false
		}
	}
	if strings.Contains(lowName, "tournament") || strings.Contains(t.Name, "♦") ||
		strings.HasPrefix(lowName, "civilian") || strings.HasPrefix(lowName, "frostline") ||
		strings.Contains(lowName, "spectre fleet") {
		return false
	}
	mg := t.MetaGroupID
	if mg < 0 {
		mg = 0
	}
	category := t.CategoryID
	group := strings.ToLower(t.GroupName)

	// These meta groups are never regular builds, in any category.
	switch mg {
	case metaStoryline, metaFaction, metaOfficer, metaDeadspace, metaAbyssal, metaPremium, metaLimited, metaStructureFaction, metaAberrant:
		return false
	}

	switch category {
	case 6: // Ship: T1/T2/T3 subcaps, capitals and supercapitals
		if !metaIn(mg, 0, metaTechI, metaTechII, metaTechIII) {
			return false
		}
		if mg == 0 && t.MetaLevel > 4 {
			return false
		}
		// Event/rookie/special hulls that lack a faction meta group in the
		// SDE but are not regular T1/T2/T3 builds.
		switch {
		case strings.Contains(lowName, "civilian"),
			strings.Contains(lowName, "interbus"),
			strings.Contains(lowName, "media shuttle"),
			strings.Contains(lowName, "police"),
			strings.Contains(lowName, "peacekeeper"),
			strings.HasPrefix(lowName, "soct "):
			return false
		}
		return true
	case 7, 8, 18, 22: // Module, Charge, Drone, Deployable
		if !metaIn(mg, 0, metaTechI, metaTechII) {
			return false
		}
		if mg == 0 && t.MetaLevel > 4 {
			return false
		}
		return true
	case 87: // Fighter (T1/T2 capital fighters and Standup T1/T2 structure fighters)
		return metaIn(mg, 0, metaTechI, metaTechII, metaStructureTechII, metaStructureTechI)
	case 32: // T3 Subsystem
		return mg == metaTechIII || t.TechLevel == 3
	case 65, 66, 40, 46: // Structure, Structure Module, Sovereignty Structures, Orbitals
		return metaIn(mg, 0, metaTechI, metaTechII, metaStructureTechII, metaStructureTechI)
	case 4: // Material: reaction products and fuel blocks
		return metaIn(mg, 0, metaTechI, metaTechII)
	case 17: // Commodity: only construction/capital/structure/hybrid components
		if !metaIn(mg, 0, metaTechI, metaTechII) {
			return false
		}
		if strings.Contains(group, "component") {
			return true
		}
		// Mutadaptive Construction Component lives in the Miscellaneous group.
		return strings.Contains(lowName, "construction component")
	}
	return false
}

// IsRegularlyBuildable reports whether a type is eligible for the margins and
// opportunities rankings.
func (g *IndustryGraph) IsRegularlyBuildable(typeID int) bool {
	if g == nil {
		return false
	}
	t, ok := g.Types[typeID]
	return ok && isRegularlyBuildable(t)
}

// IndustryCaution is a dismissible location/eligibility note for an item page.
type IndustryCaution struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// IndustryCautionsFor returns location cautions for capitals, supercapitals
// and reaction products.
func IndustryCautionsFor(t SDEType, activity string) []IndustryCaution {
	var out []IndustryCaution
	if t.CategoryID == 6 {
		group := strings.ToLower(t.GroupName)
		switch group {
		case "supercarrier", "titan":
			out = append(out, IndustryCaution{
				ID: "supercapital-construction", Title: "Supercapital construction location",
				Body: "Supercarriers and titans can only be built in a Sotiyo engineering complex with a Standup Supercapital Shipyard in a sovereignty null-security system that has the Supercapital Construction Facilities infrastructure upgrade. They cannot be built in high-sec, low-sec or wormhole space, and can only dock again at a Keepstar.",
			})
		case "dreadnought", "lancer dreadnought", "carrier", "command carrier", "force auxiliary", "capital industrial ship":
			out = append(out, IndustryCaution{
				ID: "capital-construction", Title: "Capital construction location",
				Body: "This capital ship cannot be built in high-security space. Build it in a low-sec or null-sec NPC station with a manufacturing facility, or at a Fortizar, Azbel, Keepstar or Sotiyo with a Standup Capital Shipyard module (which can only be online in low-sec or null-sec).",
			})
		}
	}
	if strings.EqualFold(activity, "reaction") {
		out = append(out, IndustryCaution{
			ID: "reaction-location", Title: "Reaction location",
			Body: "Reactions must be run in a refinery structure (Athanor or Tatara) in low-security, null-security, wormhole or Pochven space; reaction jobs cannot be installed in high-security space. Structure rigs and refinery role bonuses change reaction time and material efficiency.",
		})
	}
	return out
}
