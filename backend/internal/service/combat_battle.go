package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

func applyGroupDefaults(opt BattleGroupOptions) BattleGroupOptions {
	if opt.Gap <= 0 {
		opt.Gap = combatDefaultGap
	}
	if opt.MaxDuration <= 0 {
		opt.MaxDuration = combatMaxGroupDuration
	}
	if opt.MinKills <= 0 {
		opt.MinKills = combatMinKills
	}
	if opt.MinDestroyedISK <= 0 {
		opt.MinDestroyedISK = combatMinDestroyedISK
	}
	if opt.Scope == "" {
		opt.Scope = "system"
	}
	return opt
}

func sortKillmails(kms []KillmailInput) {
	sort.SliceStable(kms, func(i, j int) bool {
		ti, tj := kms[i].OccurredAt.UTC(), kms[j].OccurredAt.UTC()
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return kms[i].KillmailID < kms[j].KillmailID
	})
}

func dedupeKillmails(kms []KillmailInput) []KillmailInput {
	out := make([]KillmailInput, 0, len(kms))
	seen := map[int64]bool{}
	for _, km := range kms {
		km.OccurredAt = km.OccurredAt.UTC()
		if km.KillmailID > 0 {
			if seen[km.KillmailID] {
				continue
			}
			seen[km.KillmailID] = true
		}
		out = append(out, km)
	}
	sortKillmails(out)
	return out
}

type nodeUF struct {
	parent map[int64]int64
}

func newUF() *nodeUF { return &nodeUF{parent: map[int64]int64{}} }

func (u *nodeUF) add(x int64) {
	if _, ok := u.parent[x]; !ok {
		u.parent[x] = x
	}
}

func (u *nodeUF) find(x int64) int64 {
	u.add(x)
	for u.parent[x] != x {
		u.parent[x] = u.parent[u.parent[x]]
		x = u.parent[x]
	}
	return x
}

func (u *nodeUF) union(a, b int64) {
	ra, rb := u.find(a), u.find(b)
	if ra == rb {
		return
	}
	if ra < rb {
		u.parent[rb] = ra
	} else {
		u.parent[ra] = rb
	}
}

func participantNode(characterID, corpid, allianceID int64) int64 {
	if characterID > 0 {
		return characterID
	}
	if corpid > 0 {
		return corpid
	}
	if allianceID > 0 {
		return allianceID
	}
	return 0
}

func killmailNodes(km KillmailInput) []int64 {
	nodes := make([]int64, 0, 1+len(km.Attackers))
	if n := participantNode(km.VictimCharacterID, km.VictimCorporationID, km.VictimAllianceID); n > 0 {
		nodes = append(nodes, n)
	}
	for _, a := range km.Attackers {
		if n := participantNode(a.CharacterID, a.CorporationID, a.AllianceID); n > 0 {
			nodes = append(nodes, n)
		}
	}
	return nodes
}

// BuildBattleGroups is the pure grouping algorithm for non-explicit imports.
// Killmails are clustered by system, inactivity gap and maximum span; each
// cluster is then split by connected participant components (victim +
// attackers share edges per killmail). A killmail belongs to the component of
// its victim, falling back to its first attacker, and isolated kills become
// their own group.
func BuildBattleGroups(kms []KillmailInput, opt BattleGroupOptions) []BattleGroup {
	opt = applyGroupDefaults(opt)
	sorted := dedupeKillmails(kms)
	if len(sorted) == 0 {
		return []BattleGroup{}
	}
	bySystem := map[int][]KillmailInput{}
	for _, km := range sorted {
		bySystem[km.SystemID] = append(bySystem[km.SystemID], km)
	}
	systemIDs := make([]int, 0, len(bySystem))
	for id := range bySystem {
		systemIDs = append(systemIDs, id)
	}
	sort.Ints(systemIDs)
	groups := []BattleGroup{}
	for _, sysID := range systemIDs {
		kills := bySystem[sysID]
		var clusters [][]KillmailInput
		var cur []KillmailInput
		var curStart time.Time
		for _, km := range kills {
			if len(cur) > 0 {
				gap := km.OccurredAt.Sub(cur[len(cur)-1].OccurredAt)
				span := km.OccurredAt.Sub(curStart)
				if gap > opt.Gap || span > opt.MaxDuration {
					clusters = append(clusters, cur)
					cur = nil
				}
			}
			if len(cur) == 0 {
				curStart = km.OccurredAt
			}
			cur = append(cur, km)
		}
		if len(cur) > 0 {
			clusters = append(clusters, cur)
		}
		for _, cluster := range clusters {
			u := newUF()
			for _, km := range cluster {
				nodes := killmailNodes(km)
				for _, n := range nodes {
					u.add(n)
				}
				for i := 1; i < len(nodes); i++ {
					u.union(nodes[0], nodes[i])
				}
			}
			byRoot := map[int64][]KillmailInput{}
			var rootOrder []int64
			isoCounter := int64(0)
			for _, km := range cluster {
				root := int64(0)
				found := false
				if n := participantNode(km.VictimCharacterID, km.VictimCorporationID, km.VictimAllianceID); n > 0 {
					root = u.find(n)
					found = true
				}
				if !found {
					for _, a := range km.Attackers {
						if n := participantNode(a.CharacterID, a.CorporationID, a.AllianceID); n > 0 {
							root = u.find(n)
							found = true
							break
						}
					}
				}
				if !found {
					isoCounter++
					root = -isoCounter
				}
				if _, ok := byRoot[root]; !ok {
					rootOrder = append(rootOrder, root)
				}
				byRoot[root] = append(byRoot[root], km)
			}
			for _, root := range rootOrder {
				gKms := byRoot[root]
				sortKillmails(gKms)
				totalValue := 0.0
				hasValue := false
				for _, km := range gKms {
					if km.DestroyedISK > 0 {
						totalValue += km.DestroyedISK
						hasValue = true
					}
				}
				skirmish := len(gKms) < opt.MinKills || (hasValue && totalValue < opt.MinDestroyedISK)
				if len(gKms) == 0 {
					continue
				}
				groups = append(groups, BattleGroup{
					Killmails:  gKms,
					StartedAt:  gKms[0].OccurredAt,
					EndedAt:    gKms[len(gKms)-1].OccurredAt,
					SystemID:   sysID,
					IsSkirmish: skirmish,
					Method:     "participant_component",
					Confidence: 70,
					Scope:      opt.Scope,
				})
			}
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if !groups[i].StartedAt.Equal(groups[j].StartedAt) {
			return groups[i].StartedAt.Before(groups[j].StartedAt)
		}
		if groups[i].SystemID != groups[j].SystemID {
			return groups[i].SystemID < groups[j].SystemID
		}
		var ii, ij int64
		if len(groups[i].Killmails) > 0 {
			ii = groups[i].Killmails[0].KillmailID
		}
		if len(groups[j].Killmails) > 0 {
			ij = groups[j].Killmails[0].KillmailID
		}
		return ii < ij
	})
	return groups
}

// ---------------------------------------------------------------------------
// Import preparation

type importContext struct {
	req         ImportRequest
	meta        map[int]combatTypeMeta
	systems     map[int]SolarSystem
	regionNames map[int]string
	names       map[int64]string
	prepared    map[int64]*preparedKillmail
}

func (c *Combat) prepareKillmails(ctx context.Context, qr queryRunner, req ImportRequest) (*importContext, []*preparedKillmail, []string, error) {
	warnings := []string{}
	seen := map[int64]bool{}
	inputs := make([]KillmailInput, 0, len(req.Killmails))
	for i, km := range req.Killmails {
		if km.KillmailID <= 0 {
			return nil, nil, warnings, fmt.Errorf("%w: killmails[%d] has invalid killmail_id", ErrInvalidInput, i)
		}
		if km.OccurredAt.IsZero() {
			return nil, nil, warnings, fmt.Errorf("%w: killmail %d has no occurred_at", ErrInvalidInput, km.KillmailID)
		}
		if km.SystemID <= 0 {
			return nil, nil, warnings, fmt.Errorf("%w: killmail %d has no system_id", ErrInvalidInput, km.KillmailID)
		}
		if km.VictimShipTypeID <= 0 {
			return nil, nil, warnings, fmt.Errorf("%w: killmail %d has no victim_ship_type_id", ErrInvalidInput, km.KillmailID)
		}
		if seen[km.KillmailID] {
			warnings = append(warnings, fmt.Sprintf("duplicate killmail_id %d ignored", km.KillmailID))
			continue
		}
		seen[km.KillmailID] = true
		km.OccurredAt = km.OccurredAt.UTC().Truncate(time.Second)
		km.Hash = cleanString(km.Hash, 128)
		km.Source = cleanString(km.Source, 64)
		if km.Source == "" {
			km.Source = req.Source
		}
		inputs = append(inputs, km)
	}
	if len(inputs) == 0 {
		return nil, nil, warnings, fmt.Errorf("%w: no killmails to import", ErrInvalidInput)
	}
	systemIDs := make([]int, 0, len(inputs))
	typeIDs := make([]int, 0, len(inputs)*2)
	personIDs := make([]int64, 0, len(inputs)*4)
	for _, km := range inputs {
		systemIDs = append(systemIDs, km.SystemID)
		typeIDs = append(typeIDs, km.VictimShipTypeID)
		if km.VictimCharacterID > 0 {
			personIDs = append(personIDs, km.VictimCharacterID)
		}
		if km.VictimCorporationID > 0 {
			personIDs = append(personIDs, km.VictimCorporationID)
		}
		if km.VictimAllianceID > 0 {
			personIDs = append(personIDs, km.VictimAllianceID)
		}
		for _, a := range km.Attackers {
			if a.ShipTypeID > 0 {
				typeIDs = append(typeIDs, a.ShipTypeID)
			}
			if a.CharacterID > 0 {
				personIDs = append(personIDs, a.CharacterID)
			}
			if a.CorporationID > 0 {
				personIDs = append(personIDs, a.CorporationID)
			}
			if a.AllianceID > 0 {
				personIDs = append(personIDs, a.AllianceID)
			}
		}
		for _, it := range km.Items {
			if it.ItemTypeID > 0 {
				typeIDs = append(typeIDs, it.ItemTypeID)
			}
		}
	}
	systems, err := loadSolarSystemsQR(ctx, qr, systemIDs)
	if err != nil {
		return nil, nil, warnings, err
	}
	regionIDs := make([]int, 0, len(inputs))
	for _, km := range inputs {
		if km.RegionID > 0 {
			regionIDs = append(regionIDs, km.RegionID)
		}
		if sys, ok := systems[km.SystemID]; ok && sys.RegionID > 0 {
			regionIDs = append(regionIDs, sys.RegionID)
		}
	}
	regionNames, err := loadRegionNamesQR(ctx, qr, regionIDs)
	if err != nil {
		return nil, nil, warnings, err
	}
	meta, err := loadTypeMeta(ctx, qr, typeIDs)
	if err != nil {
		return nil, nil, warnings, err
	}
	names, err := resolveCombatNames(ctx, qr, personIDs, req.Names)
	if err != nil {
		return nil, nil, warnings, err
	}
	ic := &importContext{
		req:         req,
		meta:        meta,
		systems:     systems,
		regionNames: regionNames,
		names:       names,
		prepared:    make(map[int64]*preparedKillmail, len(inputs)),
	}
	out := make([]*preparedKillmail, 0, len(inputs))
	for _, km := range inputs {
		p := &preparedKillmail{
			Input:           km,
			Hash:            km.Hash,
			VictimShipName:  combatTypeName(meta, km.VictimShipTypeID),
			VictimShipClass: combatShipClass(meta, km.VictimShipTypeID),
		}
		if sys, ok := systems[km.SystemID]; ok {
			p.SystemName = cleanString(sys.Name, 200)
			if p.SystemName == "" {
				p.SystemName = fmt.Sprintf("#%d", km.SystemID)
			}
			p.Constellation = cleanString(sys.Constellation, 200)
			p.Security = sys.Security
			p.SecurityBand = cleanString(sys.SecurityBand, 32)
			if p.Input.RegionID == 0 {
				p.Input.RegionID = sys.RegionID
				km.RegionID = sys.RegionID
				p.Input.RegionID = sys.RegionID
			}
		} else {
			p.SystemName = fmt.Sprintf("#%d", km.SystemID)
			warnings = append(warnings, fmt.Sprintf("killmail %d: solar system %d not found", km.KillmailID, km.SystemID))
		}
		if p.Input.RegionID > 0 {
			p.RegionName = regionNames[p.Input.RegionID]
			if p.RegionName == "" {
				p.RegionName = fmt.Sprintf("#%d", p.Input.RegionID)
			}
		}
		p.VictimCharacterName = names[km.VictimCharacterID]
		p.VictimCorporationName = names[km.VictimCorporationID]
		p.VictimAllianceName = names[km.VictimAllianceID]
		attackers := km.Attackers
		if len(attackers) > combatMaxAttackersPerKill {
			warnings = append(warnings, fmt.Sprintf("killmail %d: attacker list truncated to %d", km.KillmailID, combatMaxAttackersPerKill))
			attackers = attackers[:combatMaxAttackersPerKill]
		}
		p.Attackers = make([]AttackerInput, 0, len(attackers))
		for _, a := range attackers {
			if a.CharacterID < 0 {
				a.CharacterID = 0
			}
			if a.CorporationID < 0 {
				a.CorporationID = 0
			}
			if a.AllianceID < 0 {
				a.AllianceID = 0
			}
			a.CharacterName = names[a.CharacterID]
			a.CorporationName = names[a.CorporationID]
			a.AllianceName = names[a.AllianceID]
			if a.ShipTypeID > 0 {
				a.ShipName = combatTypeName(meta, a.ShipTypeID)
			}
			p.Attackers = append(p.Attackers, a)
		}
		items := km.Items
		if len(items) > combatMaxItemsPerKill {
			warnings = append(warnings, fmt.Sprintf("killmail %d: item list truncated to %d", km.KillmailID, combatMaxItemsPerKill))
			items = items[:combatMaxItemsPerKill]
		}
		p.Items = make([]ItemInput, 0, len(items))
		for _, it := range items {
			if it.ItemTypeID <= 0 {
				continue
			}
			if it.QuantityDestroyed < 0 {
				it.QuantityDestroyed = 0
			}
			if it.QuantityDropped < 0 {
				it.QuantityDropped = 0
			}
			p.Items = append(p.Items, it)
		}
		ic.prepared[km.KillmailID] = p
		out = append(out, p)
	}
	return ic, out, warnings, nil
}

// ---------------------------------------------------------------------------
// Import and battle construction

type groupImportResult struct {
	BattleID     int
	Valuation    BattleValuation
	NewKillmails int
	MergedInto   []int
	Warnings     []string
}

// ImportKillmails persists canonical killmails, groups them (or uses the
// explicit single battle), dedupes/merges overlapping battles, values,
// aggregates participants and computes impact. It is the entry point used by
// both the manual processor and the ingestion worker, and refreshes regional
// rollups after the import.
func (c *Combat) ImportKillmails(ctx context.Context, req ImportRequest) (ImportResult, error) {
	return c.importKillmails(ctx, req, true)
}

// ImportKillmailsNoRollup behaves like ImportKillmails but skips the automatic
// full regional rollup at the end. Bulk archive ingestion calls this per system
// and runs RunBaselineRefresh/RunRollup once at the end of the archive day.
func (c *Combat) ImportKillmailsNoRollup(ctx context.Context, req ImportRequest) (ImportResult, error) {
	return c.importKillmails(ctx, req, false)
}

func (c *Combat) importKillmails(ctx context.Context, req ImportRequest, rollup bool) (ImportResult, error) {
	res := ImportResult{
		Battles:    []BattleSummary{},
		BattleIDs:  []int{},
		MergedInto: []int{},
		Warnings:   []string{},
	}
	req.Source = cleanString(req.Source, 64)
	if req.Source == "" {
		req.Source = "manual"
	}
	req.SourceID = cleanString(req.SourceID, 500)
	req.SourceURL = cleanString(req.SourceURL, 500)
	req.Title = cleanString(req.Title, 200)
	scope, err := validCombatScope(req.Scope)
	if err != nil {
		return res, err
	}
	req.Scope = scope
	req.GroupingMethod = cleanString(req.GroupingMethod, 64)
	req.RawRef = cleanString(req.RawRef, 200)
	if len(req.Killmails) == 0 {
		return res, fmt.Errorf("%w: no killmails to import", ErrInvalidInput)
	}
	if len(req.Killmails) > c.maxKillmails() {
		return res, fmt.Errorf("%w: import exceeds maximum of %d killmails", ErrInvalidInput, c.maxKillmails())
	}
	if len(req.RawPayload) > 0 {
		rawRef := req.RawRef
		if rawRef == "" {
			rawRef = req.SourceID
		}
		if err := c.SaveRawPayload(ctx, req.Source, rawRef, "", req.RawPayload, time.Time{}); err != nil {
			return res, err
		}
	}
	ic, prepared, warnings, err := c.prepareKillmails(ctx, c.DB, req)
	if err != nil {
		return res, err
	}
	res.Warnings = append(res.Warnings, warnings...)

	var groups []BattleGroup
	if req.ExplicitBattle {
		inputs := make([]KillmailInput, 0, len(prepared))
		systems := map[int]bool{}
		for _, p := range prepared {
			inputs = append(inputs, p.Input)
			systems[p.Input.SystemID] = true
		}
		sortKillmails(inputs)
		explicitScope := req.Scope
		if explicitScope == "" {
			if len(systems) > 1 {
				explicitScope = "constellation"
			} else {
				explicitScope = "system"
			}
		}
		totalValue := 0.0
		hasValue := false
		for _, km := range inputs {
			if km.DestroyedISK > 0 {
				totalValue += km.DestroyedISK
				hasValue = true
			}
		}
		grp := BattleGroup{
			Killmails:  inputs,
			StartedAt:  inputs[0].OccurredAt,
			EndedAt:    inputs[len(inputs)-1].OccurredAt,
			SystemID:   inputs[0].SystemID,
			IsSkirmish: len(inputs) < c.minKills() || (hasValue && totalValue < c.minDestroyedISK()),
			Method:     "explicit",
			Confidence: 100,
			Scope:      explicitScope,
		}
		if req.GroupingMethod != "" {
			grp.Method = req.GroupingMethod
		}
		if req.GroupingConfidence > 0 {
			grp.Confidence = clampF(req.GroupingConfidence, 0, 100)
		}
		groups = []BattleGroup{grp}
	} else {
		inputs := make([]KillmailInput, 0, len(prepared))
		for _, p := range prepared {
			inputs = append(inputs, p.Input)
		}
		groups = BuildBattleGroups(inputs, BattleGroupOptions{
			Gap:             c.gap(),
			MaxDuration:     c.maxDuration(),
			MinKills:        c.minKills(),
			MinDestroyedISK: c.minDestroyedISK(),
			Scope:           req.Scope,
		})
	}
	if len(groups) == 0 {
		return res, fmt.Errorf("%w: no battles could be built from the killmails", ErrInvalidInput)
	}
	battleOrder := []int{}
	seenBattles := map[int]bool{}
	for _, grp := range groups {
		grpKms := make([]*preparedKillmail, 0, len(grp.Killmails))
		for _, km := range grp.Killmails {
			if p, ok := ic.prepared[km.KillmailID]; ok {
				grpKms = append(grpKms, p)
			}
		}
		if len(grpKms) == 0 {
			continue
		}
		sort.SliceStable(grpKms, func(i, j int) bool {
			if !grpKms[i].Input.OccurredAt.Equal(grpKms[j].Input.OccurredAt) {
				return grpKms[i].Input.OccurredAt.Before(grpKms[j].Input.OccurredAt)
			}
			return grpKms[i].Input.KillmailID < grpKms[j].Input.KillmailID
		})
		gr, err := c.importGroup(ctx, grp, grpKms, ic)
		if err != nil {
			return res, err
		}
		res.NewKillmails += gr.NewKillmails
		res.MergedInto = append(res.MergedInto, gr.MergedInto...)
		res.Warnings = append(res.Warnings, gr.Warnings...)
		res.KillmailCount += len(grpKms)
		if !seenBattles[gr.BattleID] {
			seenBattles[gr.BattleID] = true
			battleOrder = append(battleOrder, gr.BattleID)
		}
	}
	res.BattleIDs = battleOrder
	for _, id := range battleOrder {
		sum, err := getBattleSummaryQR(ctx, c.DB, id)
		if err != nil {
			return res, err
		}
		res.Battles = append(res.Battles, sum)
	}
	res.Warnings = dedupeStrings(res.Warnings)
	if rollup {
		_, _ = c.RunRollup(ctx) // best-effort refresh of regional rollups
	}
	return res, nil
}

func dedupeStrings(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

type battleMetaRow struct {
	ID                 int
	Source             string
	SourceID           string
	SourceURL          string
	Title              string
	Scope              string
	GroupingMethod     string
	GroupingConfidence float64
	ProvenanceJSON     string
	ImportedAt         string
	RegionID           int
	RegionName         string
	SystemID           int
	SystemName         string
	Constellation      string
	Security           float64
	SecurityBand       string
}

func loadBattleMetaQR(ctx context.Context, qr queryRunner, id int) (*battleMetaRow, error) {
	var m battleMetaRow
	err := qr.queryRow(ctx, `SELECT id, source, source_id, source_url, title, scope, grouping_method,
		grouping_confidence, provenance_json, imported_at, region_id, region_name, system_id, system_name,
		constellation, security, security_band FROM battles WHERE id=?`, id).Scan(
		&m.ID, &m.Source, &m.SourceID, &m.SourceURL, &m.Title, &m.Scope, &m.GroupingMethod, &m.GroupingConfidence,
		&m.ProvenanceJSON, &m.ImportedAt, &m.RegionID, &m.RegionName, &m.SystemID, &m.SystemName,
		&m.Constellation, &m.Security, &m.SecurityBand)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (c *Combat) importGroup(ctx context.Context, grp BattleGroup, kms []*preparedKillmail, ic *importContext) (groupImportResult, error) {
	out := groupImportResult{MergedInto: []int{}, Warnings: []string{}}
	tx, err := c.DB.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	qr := &txRunner{tx: tx, d: c.DB}
	kmIDs := make([]int64, 0, len(kms))
	for _, p := range kms {
		kmIDs = append(kmIDs, p.Input.KillmailID)
	}
	battleOf := map[int64]int{}
	existingSet := map[int]bool{}
	for start := 0; start < len(kmIDs); start += 500 {
		chunk := kmIDs[start:min(start+500, len(kmIDs))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := qr.query(ctx, `SELECT killmail_id, battle_id FROM battle_killmails
			WHERE killmail_id IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var kid int64
			var bid int
			if err := rows.Scan(&kid, &bid); err != nil {
				rows.Close()
				return out, err
			}
			battleOf[kid] = bid
			existingSet[bid] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	existingIDs := make([]int, 0, len(existingSet))
	for id := range existingSet {
		existingIDs = append(existingIDs, id)
	}
	sort.Ints(existingIDs)
	target := 0
	if len(existingIDs) > 0 {
		target = existingIDs[0]
	}
	audits := []any{}
	now := nowStr()
	for _, other := range existingIDs {
		if other == target {
			continue
		}
		rows, err := qr.query(ctx, `SELECT killmail_id FROM battle_killmails WHERE battle_id=? ORDER BY killmail_id`, other)
		if err != nil {
			return out, err
		}
		moved := []int64{}
		for rows.Next() {
			var kid int64
			if err := rows.Scan(&kid); err != nil {
				rows.Close()
				return out, err
			}
			moved = append(moved, kid)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
		if _, err := qr.exec(ctx, `UPDATE battle_killmails SET battle_id=? WHERE battle_id=?`, target, other); err != nil {
			return out, err
		}
		for _, table := range []string{"battle_participants", "battle_impact", "battle_valuations"} {
			if _, err := qr.exec(ctx, `DELETE FROM `+table+` WHERE battle_id=?`, other); err != nil {
				return out, err
			}
		}
		if _, err := qr.exec(ctx, `DELETE FROM battles WHERE id=?`, other); err != nil {
			return out, err
		}
		out.MergedInto = append(out.MergedInto, other)
		audits = append(audits, map[string]any{
			"at":               now,
			"action":           "merge_battles",
			"target_battle_id": target,
			"merged_battle_id": other,
			"killmails":        moved,
			"reason":           "overlapping killmails imported",
		})
	}
	if target == 0 {
		first := kms[0]
		scope := grp.Scope
		if scope == "" {
			scope = ic.req.Scope
		}
		if scope == "" {
			scope = "system"
		}
		started := kms[0].Input.OccurredAt.UTC().Format(time.RFC3339)
		ended := kms[len(kms)-1].Input.OccurredAt.UTC().Format(time.RFC3339)
		err := qr.queryRow(ctx, `INSERT INTO battles (source, source_id, source_url, title, started_at, ended_at,
			region_id, region_name, system_id, system_name, constellation, security, security_band, scope,
			grouping_method, grouping_confidence, is_skirmish, methodology_version, imported_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`,
			ic.req.Source, ic.req.SourceID, ic.req.SourceURL, ic.req.Title, started, ended,
			first.Input.RegionID, first.RegionName, first.Input.SystemID, first.SystemName, first.Constellation,
			first.Security, first.SecurityBand, scope, grp.Method, grp.Confidence, b2i(grp.IsSkirmish),
			CombatMethodologyVersion, now, now).Scan(&target)
		if err != nil {
			return out, err
		}
	}
	// Build the batch price book for this group inside the transaction.
	typeSet := map[int]bool{}
	regionSet := map[int]bool{}
	var minDay, maxDay time.Time
	for _, p := range kms {
		if p.Input.VictimShipTypeID > 0 {
			typeSet[p.Input.VictimShipTypeID] = true
		}
		for _, it := range p.Items {
			if it.ItemTypeID > 0 {
				typeSet[it.ItemTypeID] = true
			}
		}
		if p.Input.RegionID > 0 {
			regionSet[p.Input.RegionID] = true
		}
		t := p.Input.OccurredAt.UTC()
		if minDay.IsZero() || t.Before(minDay) {
			minDay = t
		}
		if maxDay.IsZero() || t.After(maxDay) {
			maxDay = t
		}
	}
	typeIDs := make([]int, 0, len(typeSet))
	for id := range typeSet {
		typeIDs = append(typeIDs, id)
	}
	regions := make([]int, 0, len(regionSet))
	for id := range regionSet {
		regions = append(regions, id)
	}
	pb, err := loadPriceBook(ctx, c.Market, qr, ic.meta, typeIDs, regions, minDay, maxDay)
	if err != nil {
		return out, err
	}
	newCount := 0
	addedIDs := []int64{}
	for _, p := range kms {
		val := valueKillmail(p, pb)
		attackersJSON, _ := json.Marshal(p.Attackers)
		if len(p.Attackers) == 0 {
			attackersJSON = []byte("[]")
		}
		occurred := p.Input.OccurredAt.UTC().Format(time.RFC3339)
		prevBattle, existed := battleOf[p.Input.KillmailID]
		if existed {
			// It may have been reassigned from a merged battle; keep target.
			_ = prevBattle
			_, err := qr.exec(ctx, `UPDATE battle_killmails SET battle_id=?, killmail_hash=?, occurred_at=?, system_id=?,
				region_id=?, victim_character_id=?, victim_character_name=?, victim_corporation_id=?,
				victim_corporation_name=?, victim_alliance_id=?, victim_alliance_name=?, victim_ship_type_id=?,
				victim_ship_name=?, victim_ship_class=?, attacker_count=?, attackers_json=?, destroyed_isk=?,
				dropped_isk=?, gross_loss_isk=?, insurance_est_isk=?, net_loss_isk=?, total_value_isk=?,
				valuation_as_of=?, valuation_lag_days=?, price_coverage=?, confidence=?, source=?, raw_key=?
				WHERE killmail_id=?`,
				target, p.Hash, occurred, p.Input.SystemID, p.Input.RegionID,
				p.Input.VictimCharacterID, cleanString(p.VictimCharacterName, 200),
				p.Input.VictimCorporationID, cleanString(p.VictimCorporationName, 200),
				p.Input.VictimAllianceID, cleanString(p.VictimAllianceName, 200),
				p.Input.VictimShipTypeID, cleanString(p.VictimShipName, 200), p.VictimShipClass,
				len(p.Attackers), string(attackersJSON), val.DestroyedISK, val.DroppedISK, val.GrossLossISK,
				val.InsuranceExpectedISK, val.NetLossISK, val.GrossLossISK, now, val.LagDays, val.Coverage,
				val.Confidence, p.Input.Source, ic.req.RawRef, p.Input.KillmailID)
			if err != nil {
				return out, err
			}
		} else {
			_, err := qr.exec(ctx, `INSERT INTO battle_killmails (killmail_id, battle_id, killmail_hash, occurred_at,
				system_id, region_id, victim_character_id, victim_character_name, victim_corporation_id,
				victim_corporation_name, victim_alliance_id, victim_alliance_name, victim_ship_type_id,
				victim_ship_name, victim_ship_class, attacker_count, attackers_json, destroyed_isk, dropped_isk,
				gross_loss_isk, insurance_est_isk, net_loss_isk, total_value_isk, valuation_as_of,
				valuation_lag_days, price_coverage, confidence, source, raw_key, created_at)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				p.Input.KillmailID, target, p.Hash, occurred, p.Input.SystemID, p.Input.RegionID,
				p.Input.VictimCharacterID, cleanString(p.VictimCharacterName, 200),
				p.Input.VictimCorporationID, cleanString(p.VictimCorporationName, 200),
				p.Input.VictimAllianceID, cleanString(p.VictimAllianceName, 200),
				p.Input.VictimShipTypeID, cleanString(p.VictimShipName, 200), p.VictimShipClass,
				len(p.Attackers), string(attackersJSON), val.DestroyedISK, val.DroppedISK, val.GrossLossISK,
				val.InsuranceExpectedISK, val.NetLossISK, val.GrossLossISK, now, val.LagDays, val.Coverage,
				val.Confidence, p.Input.Source, ic.req.RawRef, now)
			if err != nil {
				return out, err
			}
			newCount++
			addedIDs = append(addedIDs, p.Input.KillmailID)
		}
		if err := insertValuedItems(ctx, qr, p.Input.KillmailID, val.Items); err != nil {
			return out, err
		}
	}
	valuation, err := computeBattleValuationQR(ctx, qr, target, pb)
	if err != nil {
		return out, err
	}
	// Dominant system/region and battle span.
	var domSystem, domRegion int
	var sysMin string
	err = qr.queryRow(ctx, `SELECT system_id, MIN(occurred_at) FROM battle_killmails WHERE battle_id=?
		GROUP BY system_id ORDER BY COUNT(*) DESC, MIN(occurred_at) ASC LIMIT 1`, target).Scan(&domSystem, &sysMin)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	var regMin string
	err = qr.queryRow(ctx, `SELECT region_id, MIN(occurred_at) FROM battle_killmails WHERE battle_id=?
		GROUP BY region_id ORDER BY COUNT(*) DESC, MIN(occurred_at) ASC LIMIT 1`, target).Scan(&domRegion, &regMin)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	var kmCount int
	var startedAt, endedAt string
	if err := qr.queryRow(ctx, `SELECT COUNT(*), COALESCE(MIN(occurred_at),''), COALESCE(MAX(occurred_at),'')
		FROM battle_killmails WHERE battle_id=?`, target).Scan(&kmCount, &startedAt, &endedAt); err != nil {
		return out, err
	}
	sys, sysOK := ic.systems[domSystem]
	sysName := fmt.Sprintf("#%d", domSystem)
	constellation, band := "", ""
	security := 0.0
	if sysOK {
		sysName = cleanString(sys.Name, 200)
		constellation = cleanString(sys.Constellation, 200)
		band = cleanString(sys.SecurityBand, 32)
		security = sys.Security
	} else if domSystem > 0 && domSystem != kms[0].Input.SystemID {
		one, err := loadSolarSystemsQR(ctx, qr, []int{domSystem})
		if err != nil {
			return out, err
		}
		if s2, ok := one[domSystem]; ok {
			sys = s2
			sysOK = true
			sysName = cleanString(s2.Name, 200)
			constellation = cleanString(s2.Constellation, 200)
			band = cleanString(s2.SecurityBand, 32)
			security = s2.Security
		}
	} else if domSystem == kms[0].Input.SystemID {
		sysName = kms[0].SystemName
		constellation = kms[0].Constellation
		band = kms[0].SecurityBand
		security = kms[0].Security
	}
	regionName := ic.regionNames[domRegion]
	if regionName == "" && domRegion > 0 {
		rn, err := loadRegionNamesQR(ctx, qr, []int{domRegion})
		if err != nil {
			return out, err
		}
		regionName = rn[domRegion]
	}
	if regionName == "" && domRegion > 0 {
		regionName = fmt.Sprintf("#%d", domRegion)
	}
	meta, err := loadBattleMetaQR(ctx, qr, target)
	if err != nil {
		return out, err
	}
	if meta.Source == "" {
		meta.Source = ic.req.Source
	}
	if meta.SourceID == "" {
		meta.SourceID = ic.req.SourceID
	}
	if meta.SourceURL == "" {
		meta.SourceURL = ic.req.SourceURL
	}
	scope := meta.Scope
	if scope == "" {
		scope = grp.Scope
	}
	if scope == "" {
		scope = ic.req.Scope
	}
	if scope == "" {
		scope = "system"
	}
	groupingMethod := meta.GroupingMethod
	groupingConfidence := meta.GroupingConfidence
	if grp.Method != "" && (groupingMethod == "" || grp.Confidence > groupingConfidence) {
		groupingMethod = grp.Method
		if grp.Confidence > groupingConfidence {
			groupingConfidence = grp.Confidence
		}
	}
	if groupingConfidence == 0 && grp.Confidence > 0 {
		groupingConfidence = grp.Confidence
	}
	if ic.req.ExplicitBattle && 100 > groupingConfidence {
		groupingMethod = "explicit"
		groupingConfidence = 100
	}
	if groupingMethod == "" {
		groupingMethod = grp.Method
		groupingConfidence = grp.Confidence
	}
	title := meta.Title
	if title == "" {
		if ic.req.Title != "" {
			title = ic.req.Title
		} else {
			title = defaultBattleTitle(sysName, kmCount, valuation.DestroyedISK)
		}
	}
	isSkirmish := kmCount < c.minKills() || valuation.DestroyedISK < c.minDestroyedISK()
	warnings := append([]string{}, valuation.Breakdown.Warnings...)
	provenance := mergeProvenance(meta.ProvenanceJSON, len(existingIDs) > 0, ic.req, grp, scope, target, audits, addedIDs, warnings, meta.ImportedAt, now, ic)
	_, err = qr.exec(ctx, `UPDATE battles SET source=?, source_id=?, source_url=?, title=?, started_at=?, ended_at=?,
		region_id=?, region_name=?, system_id=?, system_name=?, constellation=?, security=?, security_band=?,
		scope=?, grouping_method=?, grouping_confidence=?, is_skirmish=?, killmail_count=?,
		methodology_version=?, provenance_json=?, updated_at=? WHERE id=?`,
		meta.Source, meta.SourceID, meta.SourceURL, cleanString(title, 200), startedAt, endedAt,
		domRegion, cleanString(regionName, 200), domSystem, cleanString(sysName, 200), constellation,
		security, band, scope, groupingMethod, groupingConfidence, b2i(isSkirmish), kmCount,
		CombatMethodologyVersion, provenance, now, target)
	if err != nil {
		return out, err
	}
	if err := recomputeParticipantsQR(ctx, qr, target); err != nil {
		return out, err
	}
	agg := &BattleAggregate{
		ID:                   target,
		RegionID:             domRegion,
		RegionName:           regionName,
		SystemID:             domSystem,
		StartedAt:            startedAt,
		EndedAt:              endedAt,
		DestroyedISK:         valuation.DestroyedISK,
		DroppedISK:           valuation.DroppedISK,
		GrossLossISK:         valuation.GrossLossISK,
		InsuranceEstISK:      valuation.InsuranceExpectedISK,
		NetLossISK:           valuation.NetLossISK,
		ReplacementDemandISK: valuation.ReplacementDemandISK,
		KillmailCount:        kmCount,
		Confidence:           valuation.Confidence,
		IsSkirmish:           isSkirmish,
	}
	if _, err := computeBattleImpactQR(ctx, c.Market, qr, agg, &valuation); err != nil {
		return out, err
	}
	if err := tx.Commit(); err != nil {
		return out, err
	}
	out.BattleID = target
	out.Valuation = valuation
	out.NewKillmails = newCount
	out.Warnings = warnings
	return out, nil
}

func defaultBattleTitle(systemName string, kills int, destroyed float64) string {
	if strings.TrimSpace(systemName) == "" {
		systemName = "Unknown system"
	}
	return fmt.Sprintf("%s — %d ships destroyed, %s ISK", systemName, kills, formatISKShort(destroyed))
}

func formatISKShort(v float64) string {
	switch {
	case v >= 1e12:
		return fmt.Sprintf("%.2fT", v/1e12)
	case v >= 1e9:
		return fmt.Sprintf("%.2fB", v/1e9)
	case v >= 1e6:
		return fmt.Sprintf("%.1fM", v/1e6)
	case v >= 1e3:
		return fmt.Sprintf("%.1fK", v/1e3)
	default:
		return fmt.Sprintf("%.0f", v)
	}
}

func mergeProvenance(existingJSON string, existed bool, req ImportRequest, grp BattleGroup, scope string, targetID int, audits []any, added []int64, warnings []string, existingImportedAt, now string, ic *importContext) string {
	prov := map[string]any{}
	if strings.TrimSpace(existingJSON) != "" {
		_ = json.Unmarshal([]byte(existingJSON), &prov)
	}
	str := func(k string) string {
		if v, ok := prov[k].(string); ok {
			return v
		}
		return ""
	}
	if str("source") == "" {
		prov["source"] = req.Source
	}
	if str("source_id") == "" {
		prov["source_id"] = req.SourceID
	}
	if str("source_url") == "" {
		prov["source_url"] = req.SourceURL
	}
	prov["grouping"] = map[string]any{
		"method":         grp.Method,
		"confidence":     grp.Confidence,
		"scope":          scope,
		"killmail_count": len(grp.Killmails),
	}
	if existed && existingImportedAt != "" {
		prov["imported_at"] = existingImportedAt
	} else {
		prov["imported_at"] = now
	}
	sources := toStrings(prov["sources"])
	if req.Source != "" && !combatContainsString(sources, req.Source) {
		sources = append(sources, req.Source)
	}
	prov["sources"] = sources

	auditList := toAnySlice(prov["merge_audit"])
	if len(audits) > 0 {
		auditList = append(auditList, audits...)
	}
	if existed && targetID > 0 && len(added) > 0 {
		// Record newly added killmails only when the battle already existed.
		ids := make([]any, len(added))
		for i, id := range added {
			ids[i] = id
		}
		auditList = append(auditList, map[string]any{
			"at":               now,
			"action":           "add_killmails",
			"target_battle_id": targetID,
			"added_killmails":  ids,
			"reason":           "overlapping import",
		})
	}
	if len(auditList) > 0 {
		prov["merge_audit"] = auditList
	}
	existingWarnings := toStrings(prov["warnings"])
	for _, w := range warnings {
		if w != "" && !combatContainsString(existingWarnings, w) {
			existingWarnings = append(existingWarnings, w)
		}
	}
	if len(existingWarnings) > 0 {
		prov["warnings"] = existingWarnings
	}
	for k, v := range req.Provenance {
		switch k {
		case "source", "source_id", "source_url", "grouping", "imported_at", "sources", "merge_audit", "warnings":
			continue
		}
		prov[k] = v
	}
	// Sources recorded on individual killmails.
	kmSources := map[string]bool{}
	for _, p := range ic.prepared {
		if p.Input.Source != "" {
			kmSources[p.Input.Source] = true
		}
	}
	for s := range kmSources {
		if !combatContainsString(sources, s) {
			sources = append(sources, s)
		}
	}
	prov["sources"] = sources
	b, err := json.Marshal(prov)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func toStrings(v any) []string {
	out := []string{}
	switch x := v.(type) {
	case []string:
		out = append(out, x...)
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func toAnySlice(v any) []any {
	switch x := v.(type) {
	case []any:
		return append([]any{}, x...)
	case []map[string]any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = x[i]
		}
		return out
	}
	return []any{}
}

func combatContainsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Participant aggregation

type participantAgg struct {
	entityType   string
	entityID     int64
	name         string
	role         string
	kills        int
	losses       int
	iskDestroyed float64
	iskLost      float64
	ships        map[int]*shipAgg
	firstSeen    string
	lastSeen     string
}

type shipAgg struct {
	name  string
	count int
}

func recomputeParticipantsQR(ctx context.Context, qr queryRunner, battleID int) error {
	type partKey struct {
		entityType string
		entityID   int64
		role       string
	}
	parts := map[partKey]*participantAgg{}
	order := []partKey{}
	get := func(typ string, id int64, role, name string) *participantAgg {
		if id <= 0 {
			return nil
		}
		k := partKey{typ, id, role}
		p := parts[k]
		if p == nil {
			p = &participantAgg{entityType: typ, entityID: id, role: role, ships: map[int]*shipAgg{}, name: cleanString(name, 200)}
			parts[k] = p
			order = append(order, k)
		}
		if p.name == "" && name != "" {
			p.name = cleanString(name, 200)
		}
		return p
	}
	rows, err := qr.query(ctx, `SELECT occurred_at, victim_character_id, victim_character_name, victim_corporation_id,
		victim_corporation_name, victim_alliance_id, victim_alliance_name, victim_ship_type_id, victim_ship_name,
		victim_ship_class, attackers_json, destroyed_isk, gross_loss_isk FROM battle_killmails
		WHERE battle_id=? ORDER BY occurred_at, killmail_id`, battleID)
	if err != nil {
		return err
	}
	type kmData struct {
		occurred                       string
		vChar, vCorp, vAll             int64
		vCharName, vCorpName, vAllName string
		vShipID                        int
		vShipName, vShipClass          string
		attackers                      []AttackerInput
		destroyed, gross               float64
	}
	var kills []kmData
	typeIDs := map[int]bool{}
	missingNameIDs := []int64{}
	for rows.Next() {
		var k kmData
		var attackersJSON string
		if err := rows.Scan(&k.occurred, &k.vChar, &k.vCharName, &k.vCorp, &k.vCorpName, &k.vAll, &k.vAllName,
			&k.vShipID, &k.vShipName, &k.vShipClass, &attackersJSON, &k.destroyed, &k.gross); err != nil {
			rows.Close()
			return err
		}
		if attackersJSON != "" {
			_ = json.Unmarshal([]byte(attackersJSON), &k.attackers)
		}
		if k.vShipID > 0 {
			typeIDs[k.vShipID] = true
		}
		for _, a := range k.attackers {
			if a.ShipTypeID > 0 {
				typeIDs[a.ShipTypeID] = true
			}
			if a.CharacterID > 0 && a.CharacterName == "" {
				missingNameIDs = append(missingNameIDs, a.CharacterID)
			}
			if a.CorporationID > 0 && a.CorporationName == "" {
				missingNameIDs = append(missingNameIDs, a.CorporationID)
			}
			if a.AllianceID > 0 && a.AllianceName == "" {
				missingNameIDs = append(missingNameIDs, a.AllianceID)
			}
		}
		kills = append(kills, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// Resolve missing attacker names and ship names in batches.
	names := map[int64]string{}
	if len(missingNameIDs) > 0 {
		resolved, err := resolveCombatNames(ctx, qr, missingNameIDs, nil)
		if err != nil {
			return err
		}
		names = resolved
	}
	ids := make([]int, 0, len(typeIDs))
	for id := range typeIDs {
		ids = append(ids, id)
	}
	meta, err := loadTypeMeta(ctx, qr, ids)
	if err != nil {
		return err
	}
	shipName := func(id int, stored string) string {
		if s := cleanString(stored, 200); s != "" {
			return s
		}
		return combatTypeName(meta, id)
	}
	addShip := func(p *participantAgg, shipID int, name string) {
		if p == nil || shipID <= 0 {
			return
		}
		s := p.ships[shipID]
		if s == nil {
			s = &shipAgg{name: shipName(shipID, name)}
			p.ships[shipID] = s
		} else if s.name == "" {
			s.name = shipName(shipID, name)
		}
		s.count++
	}
	touch := func(p *participantAgg, occurred string) {
		if p == nil {
			return
		}
		if p.firstSeen == "" || occurred < p.firstSeen {
			p.firstSeen = occurred
		}
		if p.lastSeen == "" || occurred > p.lastSeen {
			p.lastSeen = occurred
		}
	}
	for _, k := range kills {
		// Victim entities: loss claims and lost ISK.
		if p := get("character", k.vChar, "victim", k.vCharName); p != nil {
			p.losses++
			p.iskLost += k.gross
			addShip(p, k.vShipID, k.vShipName)
			touch(p, k.occurred)
		}
		if p := get("corporation", k.vCorp, "victim", k.vCorpName); p != nil {
			p.losses++
			p.iskLost += k.gross
			addShip(p, k.vShipID, k.vShipName)
			touch(p, k.occurred)
		}
		if p := get("alliance", k.vAll, "victim", k.vAllName); p != nil {
			p.losses++
			p.iskLost += k.gross
			addShip(p, k.vShipID, k.vShipName)
			touch(p, k.occurred)
		}
		// Attacker entities: shared kill credit (full destroyed ISK per entity
		// per killmail, deduplicated within the killmail).
		seen := map[partKey]bool{}
		for _, a := range k.attackers {
			addAttacker := func(typ string, id int64, name string) {
				if id <= 0 {
					return
				}
				key := partKey{typ, id, "attacker"}
				if seen[key] {
					return
				}
				seen[key] = true
				if name == "" {
					name = names[id]
				}
				p := get(typ, id, "attacker", name)
				if p == nil {
					return
				}
				p.kills++
				p.iskDestroyed += k.destroyed
				addShip(p, a.ShipTypeID, a.ShipName)
				touch(p, k.occurred)
			}
			addAttacker("character", a.CharacterID, a.CharacterName)
			addAttacker("corporation", a.CorporationID, a.CorporationName)
			addAttacker("alliance", a.AllianceID, a.AllianceName)
		}
	}
	if _, err := qr.exec(ctx, `DELETE FROM battle_participants WHERE battle_id=?`, battleID); err != nil {
		return err
	}
	// Deterministic output order.
	sort.SliceStable(order, func(i, j int) bool {
		a, b := parts[order[i]], parts[order[j]]
		ai, bi := a.kills+a.losses, b.kills+b.losses
		if ai != bi {
			return ai > bi
		}
		if a.iskDestroyed != b.iskDestroyed {
			return a.iskDestroyed > b.iskDestroyed
		}
		if a.entityType != b.entityType {
			return a.entityType < b.entityType
		}
		return a.entityID < b.entityID
	})
	for _, k := range order {
		p := parts[k]
		ships := make([]ParticipantShip, 0, len(p.ships))
		for id, s := range p.ships {
			ships = append(ships, ParticipantShip{TypeID: id, Name: s.name, Count: s.count})
		}
		sort.Slice(ships, func(i, j int) bool {
			if ships[i].Count != ships[j].Count {
				return ships[i].Count > ships[j].Count
			}
			return ships[i].TypeID < ships[j].TypeID
		})
		if len(ships) > 10 {
			ships = ships[:10]
		}
		shipsJSON, _ := json.Marshal(ships)
		if _, err := qr.exec(ctx, `INSERT INTO battle_participants (battle_id, entity_type, entity_id, entity_name,
			role, kills, losses, isk_destroyed, isk_lost, ships_json, first_seen, last_seen)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			battleID, p.entityType, p.entityID, cleanString(p.name, 200), p.role, p.kills, p.losses,
			p.iskDestroyed, p.iskLost, string(shipsJSON), p.firstSeen, p.lastSeen); err != nil {
			return err
		}
	}
	return nil
}
