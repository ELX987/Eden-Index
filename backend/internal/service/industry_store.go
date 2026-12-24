package service

import (
	"context"
	"database/sql"
	"sort"
	"time"
)

const sdeTypeUpsertSQL = `INSERT INTO sde_types
	(type_id, name, group_id, group_name, category_id, category_name, volume, packaged_volume, time_bonus_per_level, portion_size, published,
	 base_price, tech_level, meta_group_id, meta_level, market_group_id, special_edition)
	VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT (type_id) DO UPDATE SET name=excluded.name, group_id=excluded.group_id, group_name=excluded.group_name,
	category_id=excluded.category_id, category_name=excluded.category_name, volume=excluded.volume,
	packaged_volume=excluded.packaged_volume, time_bonus_per_level=excluded.time_bonus_per_level, portion_size=excluded.portion_size, published=excluded.published,
	base_price=excluded.base_price, tech_level=excluded.tech_level, meta_group_id=excluded.meta_group_id,
	meta_level=excluded.meta_level, market_group_id=excluded.market_group_id, special_edition=excluded.special_edition`

const sdePublishedTypeInsertSQL = `INSERT INTO types (type_id, name, volume, packaged_volume) VALUES (?,?,?,?)
	ON CONFLICT (type_id) DO NOTHING`

// ReplaceSDE atomically replaces the recipe graph with a new SDE import.
// Existing market tables are untouched; type names are inserted when absent so
// blueprints/products that ESI does not name are still searchable.
func (d *Database) ReplaceSDE(ctx context.Context, imp SDEImport, types []SDEType, recipes []RecipeRecord) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"industry_recipe_input", "industry_recipe_skill", "industry_recipe", "sde_types"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return err
		}
	}
	now := imp.ImportedAt
	if now == "" {
		now = time.Now().UTC().Format(time.RFC3339)
	}
	for _, t := range types {
		_, err := tx.ExecContext(ctx, d.rebind(sdeTypeUpsertSQL),
			t.TypeID, t.Name, t.GroupID, t.GroupName, t.CategoryID, t.CategoryName, t.Volume, t.PackagedVolume, t.TimeBonusPerLevel, t.PortionSize,
			boolInt(t.Published), t.BasePrice, t.TechLevel, t.MetaGroupID, t.MetaLevel, t.MarketGroupID, boolInt(t.SpecialEdition))
		if err != nil {
			return err
		}
		if t.Published && t.Name != "" {
			_, err = tx.ExecContext(ctx, d.rebind(sdePublishedTypeInsertSQL), t.TypeID, t.Name, t.Volume, t.PackagedVolume)
			if err != nil {
				return err
			}
		}
	}
	for _, r := range recipes {
		var id int
		err := tx.QueryRowContext(ctx, d.rebind(`INSERT INTO industry_recipe
			(blueprint_type_id, activity, output_type_id, output_quantity, probability, base_time_seconds, max_runs, sde_version)
			VALUES (?,?,?,?,?,?,?,?) RETURNING recipe_id`),
			r.BlueprintTypeID, r.Activity, r.OutputTypeID, max(r.OutputQuantity, 1), r.Probability, r.BaseTimeSeconds, r.MaxRuns, r.SDEVersion).Scan(&id)
		if err != nil {
			return err
		}
		for _, in := range r.Inputs {
			cls := in.ConsumptionClass
			if cls == "" {
				cls = "material"
			}
			if _, err := tx.ExecContext(ctx, d.rebind(`INSERT INTO industry_recipe_input
				(recipe_id, material_type_id, base_quantity, is_optional, consumption_class) VALUES (?,?,?,0,?)
				ON CONFLICT (recipe_id, material_type_id, consumption_class) DO UPDATE SET base_quantity=excluded.base_quantity`),
				id, in.MaterialTypeID, in.BaseQuantity, cls); err != nil {
				return err
			}
		}
		for _, sk := range r.Skills {
			if _, err := tx.ExecContext(ctx, d.rebind(`INSERT INTO industry_recipe_skill
				(recipe_id, skill_type_id, level) VALUES (?,?,?)
				ON CONFLICT (recipe_id, skill_type_id) DO UPDATE SET level=excluded.level`), id, sk.SkillTypeID, sk.Level); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, d.rebind(`INSERT INTO sde_imports
		(build, source, checksum, imported_at, blueprint_count, recipe_count, type_count, notes)
		VALUES (?,?,?,?,?,?,?,?)`), imp.Build, imp.Source, imp.Checksum, now, imp.BlueprintCount, imp.RecipeCount, imp.TypeCount, imp.Notes); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return d.syncToRefPeers(ctx, "sde_types", func(peer *Database) error {
		return peer.replaceSDERefLocal(ctx, types)
	})
}

// replaceSDERefLocal mirrors the SDE reference rows (sde_types and published
// type names) onto a peer database without touching peer recipes or imports.
func (d *Database) replaceSDERefLocal(ctx context.Context, types []SDEType) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM sde_types"); err != nil {
		return err
	}
	for _, t := range types {
		if _, err := tx.ExecContext(ctx, d.rebind(sdeTypeUpsertSQL),
			t.TypeID, t.Name, t.GroupID, t.GroupName, t.CategoryID, t.CategoryName, t.Volume, t.PackagedVolume, t.TimeBonusPerLevel, t.PortionSize,
			boolInt(t.Published), t.BasePrice, t.TechLevel, t.MetaGroupID, t.MetaLevel, t.MarketGroupID, boolInt(t.SpecialEdition)); err != nil {
			return err
		}
		if t.Published && t.Name != "" {
			if _, err := tx.ExecContext(ctx, d.rebind(sdePublishedTypeInsertSQL), t.TypeID, t.Name, t.Volume, t.PackagedVolume); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SDEImportStatus returns the most recent SDE import, if any.
func (d *Database) SDEImportStatus(ctx context.Context) (*SDEImport, error) {
	var imp SDEImport
	var notes sql.NullString
	err := d.queryRow(ctx, `SELECT id, build, source, checksum, imported_at, blueprint_count, recipe_count, type_count, COALESCE(notes,'')
		FROM sde_imports ORDER BY id DESC LIMIT 1`).
		Scan(&imp.ID, &imp.Build, &imp.Source, &imp.Checksum, &imp.ImportedAt, &imp.BlueprintCount, &imp.RecipeCount, &imp.TypeCount, &notes)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	imp.Notes = notes.String
	return &imp, nil
}

// LoadIndustryGraph reads the whole recipe graph, types and latest import.
func (d *Database) LoadIndustryGraph(ctx context.Context) (*IndustryGraph, error) {
	imp, err := d.SDEImportStatus(ctx)
	if err != nil {
		return nil, err
	}
	version := ""
	if imp != nil {
		version = imp.Build
	}
	types := map[int]SDEType{}
	rows, err := d.query(ctx, `SELECT type_id, name, group_id, group_name, category_id, category_name, volume, packaged_volume,
		time_bonus_per_level, portion_size, published, base_price, tech_level, meta_group_id, meta_level, market_group_id, special_edition FROM sde_types`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t SDEType
		var pub, special int
		if err := rows.Scan(&t.TypeID, &t.Name, &t.GroupID, &t.GroupName, &t.CategoryID, &t.CategoryName, &t.Volume, &t.PackagedVolume,
			&t.TimeBonusPerLevel, &t.PortionSize, &pub, &t.BasePrice, &t.TechLevel, &t.MetaGroupID, &t.MetaLevel, &t.MarketGroupID, &special); err != nil {
			rows.Close()
			return nil, err
		}
		t.Published = pub != 0
		t.SpecialEdition = special != 0
		types[t.TypeID] = t
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = d.query(ctx, `SELECT recipe_id, blueprint_type_id, activity, output_type_id, output_quantity, probability,
		base_time_seconds, max_runs, sde_version FROM industry_recipe ORDER BY recipe_id`)
	if err != nil {
		return nil, err
	}
	byID := map[int]int{}
	var recipes []RecipeRecord
	for rows.Next() {
		var r RecipeRecord
		if err := rows.Scan(&r.RecipeID, &r.BlueprintTypeID, &r.Activity, &r.OutputTypeID, &r.OutputQuantity,
			&r.Probability, &r.BaseTimeSeconds, &r.MaxRuns, &r.SDEVersion); err != nil {
			rows.Close()
			return nil, err
		}
		byID[r.RecipeID] = len(recipes)
		recipes = append(recipes, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = d.query(ctx, `SELECT recipe_id, material_type_id, base_quantity, consumption_class FROM industry_recipe_input ORDER BY recipe_id, material_type_id, consumption_class`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var rid int
		var in RecipeInputRecord
		if err := rows.Scan(&rid, &in.MaterialTypeID, &in.BaseQuantity, &in.ConsumptionClass); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := byID[rid]; ok {
			recipes[i].Inputs = append(recipes[i].Inputs, in)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = d.query(ctx, `SELECT recipe_id, skill_type_id, level FROM industry_recipe_skill ORDER BY recipe_id, skill_type_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var rid int
		var sk RecipeSkillRecord
		if err := rows.Scan(&rid, &sk.SkillTypeID, &sk.Level); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := byID[rid]; ok {
			recipes[i].Skills = append(recipes[i].Skills, sk)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return NewIndustryGraph(recipes, types, version, imp), nil
}

// ReplaceIndustrySystemIndex stores a batch of ESI system cost indices.
func (d *Database) ReplaceIndustrySystemIndex(ctx context.Context, entries []IndustrySystemIndex) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range entries {
		if _, err := tx.ExecContext(ctx, d.rebind(`INSERT INTO industry_system_index (system_id, activity, cost_index, fetched_at)
			VALUES (?,?,?,?) ON CONFLICT (system_id, activity) DO UPDATE SET cost_index=excluded.cost_index, fetched_at=excluded.fetched_at`),
			e.SystemID, e.Activity, e.CostIndex, e.FetchedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type IndustrySystemIndex struct {
	SystemID  int     `json:"system_id"`
	Activity  string  `json:"activity"`
	CostIndex float64 `json:"cost_index"`
	FetchedAt string  `json:"fetched_at"`
}

// IndustrySystemIndices returns the stored cost indices for one system.
func (d *Database) IndustrySystemIndices(ctx context.Context, systemID int) (map[string]float64, error) {
	var rows *sql.Rows
	var err error
	if systemID > 0 {
		rows, err = d.query(ctx, `SELECT activity, cost_index FROM industry_system_index WHERE system_id=?`, systemID)
	} else {
		rows, err = d.query(ctx, `SELECT activity, cost_index FROM industry_system_index WHERE system_id=30000142`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var a string
		var v float64
		if err := rows.Scan(&a, &v); err != nil {
			return nil, err
		}
		out[a] = v
	}
	return out, rows.Err()
}

// SystemCostIndexSummary returns the newest timestamp and row count for status.
func (d *Database) IndustryIndexStatus(ctx context.Context) (int, string, error) {
	var n int
	var at sql.NullString
	err := d.queryRow(ctx, `SELECT COUNT(*), MAX(fetched_at) FROM industry_system_index`).Scan(&n, &at)
	return n, at.String, err
}

// ReplaceIndustryOpportunities refreshes the precomputed ranking for a region/profile.
func (d *Database) ReplaceIndustryOpportunities(ctx context.Context, regionID int, profileID string, rows []IndustryOpportunity) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, d.rebind(`DELETE FROM industry_opportunities WHERE region_id=? AND profile_id=?`), regionID, profileID); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, r := range rows {
		if _, err := tx.ExecContext(ctx, d.rebind(`INSERT INTO industry_opportunities
			(region_id, profile_id, type_id, blueprint_type_id, activity, type_name, unit_cost, total_cost, sell_p5, buy_max, net_sell,
			 margin_pct, roi_pct, profit_per_job, capital, isk_per_hour, confidence, priced_inputs, total_inputs, computed_at,
			 sell_volume, buy_volume, liquidity_score)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT (region_id, profile_id, type_id, blueprint_type_id) DO UPDATE SET
			 activity=excluded.activity, type_name=excluded.type_name, unit_cost=excluded.unit_cost, total_cost=excluded.total_cost,
			 sell_p5=excluded.sell_p5, buy_max=excluded.buy_max, net_sell=excluded.net_sell, margin_pct=excluded.margin_pct,
			 roi_pct=excluded.roi_pct, profit_per_job=excluded.profit_per_job, capital=excluded.capital, isk_per_hour=excluded.isk_per_hour,
			 confidence=excluded.confidence, priced_inputs=excluded.priced_inputs, total_inputs=excluded.total_inputs, computed_at=excluded.computed_at,
			 sell_volume=excluded.sell_volume, buy_volume=excluded.buy_volume, liquidity_score=excluded.liquidity_score`),
			regionID, profileID, r.TypeID, r.BlueprintTypeID, r.Activity, r.TypeName, r.UnitCost, r.TotalCost, r.SellP5, r.BuyMax,
			r.NetSell, r.MarginPct, r.ROIPct, r.ProfitPerJob, r.Capital, r.ISKPerHour, r.Confidence, r.PricedInputs, r.TotalInputs, now,
			r.SellVolume, r.BuyVolume, r.LiquidityScore); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// IndustryOpportunity is one ranked buildable item for a region/profile.
type IndustryOpportunity struct {
	TypeID          int     `json:"type_id"`
	BlueprintTypeID int     `json:"blueprint_type_id"`
	Activity        string  `json:"activity"`
	TypeName        string  `json:"type_name"`
	CategoryID      int     `json:"category_id,omitempty"`
	CategoryName    string  `json:"category_name,omitempty"`
	GroupName       string  `json:"group_name,omitempty"`
	TechLevel       int     `json:"tech_level,omitempty"`
	UnitCost        float64 `json:"unit_cost"`
	TotalCost       float64 `json:"total_cost"`
	SellP5          float64 `json:"sell_p5"`
	BuyMax          float64 `json:"buy_max"`
	NetSell         float64 `json:"net_sell"`
	MarginPct       float64 `json:"margin_pct"`
	ROIPct          float64 `json:"roi_pct"`
	ProfitPerJob    float64 `json:"profit_per_job"`
	Capital         float64 `json:"capital"`
	ISKPerHour      float64 `json:"isk_per_hour"`
	Confidence      float64 `json:"confidence"`
	PricedInputs    int     `json:"priced_inputs"`
	TotalInputs     int     `json:"total_inputs"`
	SellVolume      int64   `json:"sell_volume"`
	BuyVolume       int64   `json:"buy_volume"`
	LiquidityScore  float64 `json:"liquidity_score"`
	ComputedAt      string  `json:"computed_at,omitempty"`
}

// ListIndustryOpportunities returns the stored ranking ordered by sort field.
func (d *Database) ListIndustryOpportunities(ctx context.Context, regionID int, profileID, sortBy, category string, limit int) ([]IndustryOpportunity, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	col := "margin_pct"
	switch sortBy {
	case "roi", "roi_pct":
		col = "roi_pct"
	case "profit", "profit_per_job":
		col = "profit_per_job"
	case "capital":
		col = "capital"
	case "isk_per_hour":
		col = "isk_per_hour"
	case "confidence":
		col = "confidence"
	case "liquidity", "liquidity_score":
		col = "liquidity_score"
	case "margin":
		col = "margin_pct"
	}
	q := `SELECT o.type_id, o.blueprint_type_id, o.activity, o.type_name, o.unit_cost, o.total_cost, o.sell_p5, o.buy_max, o.net_sell,
		o.margin_pct, o.roi_pct, o.profit_per_job, o.capital, o.isk_per_hour, o.confidence, o.priced_inputs, o.total_inputs, o.computed_at,
		o.sell_volume, o.buy_volume, o.liquidity_score,
		COALESCE(t.category_id,0), COALESCE(t.category_name,''), COALESCE(t.group_name,''), COALESCE(t.tech_level,0)
		FROM industry_opportunities o LEFT JOIN sde_types t ON t.type_id=o.type_id
		WHERE o.region_id=? AND o.profile_id=? AND (? = '' OR t.category_name = ?) ORDER BY o.` + col + ` DESC LIMIT ?`
	rows, err := d.query(ctx, q, regionID, profileID, category, category, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IndustryOpportunity{}
	for rows.Next() {
		var r IndustryOpportunity
		if err := rows.Scan(&r.TypeID, &r.BlueprintTypeID, &r.Activity, &r.TypeName, &r.UnitCost, &r.TotalCost,
			&r.SellP5, &r.BuyMax, &r.NetSell, &r.MarginPct, &r.ROIPct, &r.ProfitPerJob, &r.Capital, &r.ISKPerHour,
			&r.Confidence, &r.PricedInputs, &r.TotalInputs, &r.ComputedAt, &r.SellVolume, &r.BuyVolume, &r.LiquidityScore,
			&r.CategoryID, &r.CategoryName, &r.GroupName, &r.TechLevel); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListIndustryOpportunityCategories returns the regular categories present in
// a stored ranking for region/profile.
func (d *Database) ListIndustryOpportunityCategories(ctx context.Context, regionID int, profileID string) ([]string, error) {
	rows, err := d.query(ctx, `SELECT DISTINCT t.category_name FROM industry_opportunities o
		JOIN sde_types t ON t.type_id=o.type_id
		WHERE o.region_id=? AND o.profile_id=? AND t.category_name<>'' ORDER BY t.category_name`, regionID, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// RecipeMatches filters recipes for the API. Zero fields are wildcards.
type RecipeFilter struct {
	TypeID      int    // product type id
	BlueprintID int    // blueprint type id
	Activity    string // optional
}

// QueryRecipes returns recipes with names resolved from the SDE graph.
func (d *Database) QueryRecipes(ctx context.Context, g *IndustryGraph, f RecipeFilter) ([]RecipeRecord, error) {
	if g == nil {
		var err error
		g, err = d.LoadIndustryGraph(ctx)
		if err != nil {
			return nil, err
		}
	}
	var out []RecipeRecord
	for _, recs := range g.ByBlueprint {
		for _, r := range recs {
			if f.BlueprintID > 0 && r.BlueprintTypeID != f.BlueprintID {
				continue
			}
			if f.TypeID > 0 && r.OutputTypeID != f.TypeID && r.BlueprintTypeID != f.TypeID {
				continue
			}
			if f.Activity != "" && r.Activity != f.Activity {
				continue
			}
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].BlueprintTypeID != out[j].BlueprintTypeID {
			return out[i].BlueprintTypeID < out[j].BlueprintTypeID
		}
		if out[i].Activity != out[j].Activity {
			return out[i].Activity < out[j].Activity
		}
		return out[i].OutputTypeID < out[j].OutputTypeID
	})
	return out, nil
}
