package ingestion

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"eden-index/internal/service"
)

// SDEImporter downloads and imports a versioned EVE static data export JSONL
// archive (or a local ZIP/extracted directory) into the recipe graph.
type SDEImporter struct {
	DB        *service.Database
	Source    string // URL, local .zip path, or extracted directory
	CachePath string // where downloaded archives are cached locally
	UserAgent string
	Client    *http.Client
}

func NewSDEImporter(db *service.Database, source, cachePath, userAgent string) *SDEImporter {
	return &SDEImporter{DB: db, Source: source, CachePath: cachePath, UserAgent: userAgent,
		Client: &http.Client{Timeout: 10 * time.Minute}}
}

// Run performs one SDE import. If the source is a URL and the cached archive
// is already the current source (matching ETag/Last-Modified) and the graph is
// already loaded, it skips the download and re-import.
func (im *SDEImporter) Run(ctx context.Context, rep JobReporter) error {
	if im.Source == "" {
		return errors.New("no SDE source configured")
	}
	local := im.Source
	version := ""
	sourceName := im.Source
	checksum := ""
	if isHTTPURL(im.Source) {
		v, sha, path, unchanged, err := im.fetchURL(ctx, rep)
		if err != nil {
			return err
		}
		local, version, checksum, sourceName = path, v, sha, im.Source
		if unchanged {
			if g, err := im.DB.SDEImportStatus(ctx); err == nil && g != nil && g.Build == version {
				rep.Progress("SDE already up to date (" + version + ")")
				return nil
			}
		}
	}
	var parsed *ParsedSDE
	var err error
	st, statErr := os.Stat(local)
	if statErr == nil && st.IsDir() {
		if version == "" {
			version = directoryVersion(local)
		}
		parsed, err = ParseSDEDirectory(local, version)
		sourceName = "dir:" + local
	} else {
		if version == "" {
			version = fileVersion(local)
		}
		parsed, err = ParseSDEZip(local, version)
		if checksum == "" && err == nil {
			checksum = fileSHA256(local)
		}
	}
	if err != nil {
		return err
	}
	parsed.Import.Source = sourceName
	parsed.Import.Build = version
	if parsed.Import.Build == "" {
		parsed.Import.Build = time.Now().UTC().Format("20060102T150405Z")
	}
	parsed.Import.Checksum = checksum
	parsed.Import.ImportedAt = time.Now().UTC().Format(time.RFC3339)
	parsed.Import.BlueprintCount = parsed.BlueprintCount
	parsed.Import.RecipeCount = len(parsed.Recipes)
	parsed.Import.TypeCount = len(parsed.Types)
	rep.Progress(fmt.Sprintf("importing SDE %s: %d types, %d recipes from %d blueprints",
		parsed.Import.Build, len(parsed.Types), len(parsed.Recipes), parsed.BlueprintCount))
	if err := im.DB.ReplaceSDE(ctx, parsed.Import, parsed.Types, parsed.Recipes); err != nil {
		return err
	}
	rep.AddItems(len(parsed.Recipes))
	if len(parsed.SolarSystems) > 0 {
		if err := im.DB.UpsertSolarSystems(ctx, parsed.SolarSystems); err != nil {
			rep.Error("SDE solar systems", err)
		} else {
			rep.Progress(fmt.Sprintf("updated %d solar systems with exact security and constellation data", len(parsed.SolarSystems)))
		}
	}
	if parsed.Import.Notes != "" {
		rep.Progress(parsed.Import.Notes)
	}
	return nil
}

// fetchURL checks the remote headers and downloads the archive when changed.
// It returns (version, sha256, local path, unchanged, error).
func (im *SDEImporter) fetchURL(ctx context.Context, rep JobReporter) (string, string, string, bool, error) {
	cache := im.CachePath
	if cache == "" {
		cache = filepath.Join(os.TempDir(), "eden-index-sde-latest.jsonl.zip")
	}
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		return "", "", "", false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, im.Source, nil)
	if err != nil {
		return "", "", "", false, err
	}
	req.Header.Set("User-Agent", im.UserAgent)
	res, err := im.Client.Do(req)
	version := ""
	etag := ""
	if err == nil {
		res.Body.Close()
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			version = res.Header.Get("Last-Modified")
			etag = res.Header.Get("ETag")
		}
	}
	if version == "" {
		version = time.Now().UTC().Format("20060102T150405Z")
	}
	if st, err := os.Stat(cache); err == nil && st.Size() > 1_000_000 && etag != "" {
		if old, _ := im.DB.GetKV(ctx, "sde_source_etag"); old == etag {
			return version, fileSHA256(cache), cache, true, nil
		}
	}
	rep.Progress("downloading SDE from " + im.Source)
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, im.Source, nil)
	if err != nil {
		return "", "", "", false, err
	}
	req.Header.Set("User-Agent", im.UserAgent)
	res, err = im.Client.Do(req)
	if err != nil {
		return "", "", "", false, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", "", "", false, fmt.Errorf("SDE download returned %d", res.StatusCode)
	}
	tmp := cache + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return "", "", "", false, err
	}
	h := sha256.New()
	// Cap decompressed archive download at 512 MB to avoid unbounded disk use.
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(res.Body, 512<<20))
	closeErr := f.Close()
	if copyErr != nil {
		os.Remove(tmp)
		return "", "", "", false, copyErr
	}
	if closeErr != nil {
		os.Remove(tmp)
		return "", "", "", false, closeErr
	}
	if n >= 512<<20 {
		os.Remove(tmp)
		return "", "", "", false, errors.New("SDE archive exceeds 512 MB download cap")
	}
	if err := os.Rename(tmp, cache); err != nil {
		os.Remove(tmp)
		return "", "", "", false, err
	}
	if etag != "" {
		_ = im.DB.SetKV(ctx, "sde_source_etag", etag)
	}
	return version, hex.EncodeToString(h.Sum(nil)), cache, false, nil
}

func isHTTPURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func fileVersion(path string) string {
	if st, err := os.Stat(path); err == nil {
		return st.ModTime().UTC().Format(time.RFC3339)
	}
	return ""
}

func directoryVersion(dir string) string {
	for _, name := range []string{"blueprints.jsonl", "types.jsonl"} {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return st.ModTime().UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func fileSHA256(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ParsedSDE is the intermediate result of one static-data parse.
type ParsedSDE struct {
	Import         service.SDEImport
	Types          []service.SDEType
	Recipes        []service.RecipeRecord
	SolarSystems   []service.SolarSystem
	BlueprintCount int
}

type sdeBlueprint struct {
	Key                int                    `json:"_key"`
	Activities         map[string]sdeActivity `json:"activities"`
	MaxProductionLimit int                    `json:"maxProductionLimit"`
}

type sdeActivity struct {
	Time      int           `json:"time"`
	Materials []sdeMaterial `json:"materials"`
	Products  []sdeProduct  `json:"products"`
	Skills    []sdeSkill    `json:"skills"`
}

type sdeMaterial struct {
	Quantity float64 `json:"quantity"`
	TypeID   int     `json:"typeID"`
}

type sdeProduct struct {
	Probability float64 `json:"probability"`
	Quantity    int     `json:"quantity"`
	TypeID      int     `json:"typeID"`
}

type sdeSkill struct {
	Level  int `json:"level"`
	TypeID int `json:"typeID"`
}

type sdeTypeRow struct {
	Key            int             `json:"_key"`
	Name           json.RawMessage `json:"name"`
	GroupID        int             `json:"groupID"`
	MarketGroupID  int             `json:"marketGroupID"`
	Volume         float64         `json:"volume"`
	PackagedVolume float64         `json:"packagedVolume"`
	PortionSize    int             `json:"portionSize"`
	Published      bool            `json:"published"`
	BasePrice      float64         `json:"basePrice"`
	TechLevel      int             `json:"techLevel"`
	MetaGroupID    int             `json:"metaGroupID"`
	MetaLevel      int             `json:"metaLevel"`
}

type sdeGroupRow struct {
	Key        int             `json:"_key"`
	Name       json.RawMessage `json:"name"`
	CategoryID int             `json:"categoryID"`
}

type sdeCategoryRow struct {
	Key  int             `json:"_key"`
	Name json.RawMessage `json:"name"`
}

type sdeMarketGroupRow struct {
	Key           int             `json:"_key"`
	Name          json.RawMessage `json:"name"`
	ParentGroupID int             `json:"parentGroupID"`
}

type sdeGroup struct {
	name       string
	categoryID int
}

func localName(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err == nil {
		return m["en"]
	}
	return ""
}

// ParseSDEZip reads the JSONL tables from a CCP/EVE Ref SDE ZIP archive.
func ParseSDEZip(path, version string) (*ParsedSDE, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("open SDE zip: %w", err)
	}
	defer zr.Close()
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		base := strings.ToLower(filepath.Base(f.Name))
		files[base] = f
	}
	open := func(name string) (io.ReadCloser, error) {
		f := files[strings.ToLower(name)]
		if f == nil {
			return nil, fmt.Errorf("SDE archive missing %s", name)
		}
		return f.Open()
	}
	return parseSDEReaders(open, version, "zip:"+path)
}

// ParseSDEDirectory reads the JSONL tables from an extracted SDE directory.
func ParseSDEDirectory(dir, version string) (*ParsedSDE, error) {
	open := func(name string) (io.ReadCloser, error) {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("SDE directory missing %s: %w", name, err)
		}
		return f, nil
	}
	return parseSDEReaders(open, version, "dir:"+dir)
}

// ParseSDEStreams parses blueprint and type JSONL streams. Used by tests and by
// callers that already have the tables in memory.
func ParseSDEStreams(blueprints, types io.Reader, version string) (*ParsedSDE, error) {
	return ParseSDEStreamsWithDogma(blueprints, types, nil, version)
}

// ParseSDEStreamsWithDogma parses blueprint, type and optional typeDogma JSONL
// streams. A nil typeDogma reader is treated as an empty table.
func ParseSDEStreamsWithDogma(blueprints, types, typeDogma io.Reader, version string) (*ParsedSDE, error) {
	open := func(name string) (io.ReadCloser, error) {
		switch name {
		case "blueprints.jsonl":
			return io.NopCloser(blueprints), nil
		case "types.jsonl":
			return io.NopCloser(types), nil
		case "typeDogma.jsonl":
			if typeDogma == nil {
				return io.NopCloser(strings.NewReader("")), nil
			}
			return io.NopCloser(typeDogma), nil
		case "groups.jsonl", "categories.jsonl", "marketGroups.jsonl":
			return io.NopCloser(strings.NewReader("")), nil
		default:
			return nil, fmt.Errorf("unexpected file %s", name)
		}
	}
	return parseSDEReaders(open, version, "stream")
}

type sdeDogmaAttribute struct {
	AttributeID int     `json:"attributeID"`
	Value       float64 `json:"value"`
}

type sdeTypeDogmaRow struct {
	Key             int                 `json:"_key"`
	DogmaAttributes []sdeDogmaAttribute `json:"dogmaAttributes"`
}

const dogmaManufactureTimePerLevel = 1982

// applyTypeDogma reads the optional typeDogma.jsonl table and records
// manufactureTimePerLevel (attribute 1982) on referenced types.
func applyTypeDogma(open func(string) (io.ReadCloser, error), parsed *ParsedSDE, needed map[int]bool) {
	rc, err := open("typeDogma.jsonl")
	if err != nil {
		return
	}
	defer rc.Close()
	bonuses := map[int]float64{}
	sc := newJSONLScanner(rc)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var row sdeTypeDogmaRow
		if err := json.Unmarshal(line, &row); err != nil || row.Key == 0 {
			continue
		}
		if !needed[row.Key] {
			continue
		}
		for _, a := range row.DogmaAttributes {
			if a.AttributeID == dogmaManufactureTimePerLevel {
				bonuses[row.Key] = a.Value
				break
			}
		}
	}
	for i := range parsed.Types {
		if v, ok := bonuses[parsed.Types[i].TypeID]; ok {
			parsed.Types[i].TimeBonusPerLevel = v
		}
	}
}

func parseSDEReaders(open func(string) (io.ReadCloser, error), version, source string) (*ParsedSDE, error) {
	if version == "" {
		version = time.Now().UTC().Format("20060102T150405Z")
	}
	parsed := &ParsedSDE{Import: service.SDEImport{Build: version, Source: source}}
	// 1. Blueprints first: they are small and tell us which types to keep.
	rc, err := open("blueprints.jsonl")
	if err != nil {
		return nil, err
	}
	needed := map[int]bool{}
	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 0, 1<<20), 4<<20)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var bp sdeBlueprint
		if err := json.Unmarshal(line, &bp); err != nil {
			rc.Close()
			return nil, fmt.Errorf("blueprints.jsonl line %d: %w", lineNo, err)
		}
		if bp.Key == 0 {
			continue
		}
		parsed.BlueprintCount++
		needed[bp.Key] = true
		activities := make([]string, 0, len(bp.Activities))
		for a := range bp.Activities {
			activities = append(activities, a)
		}
		sort.Strings(activities)
		for _, actName := range activities {
			act := bp.Activities[actName]
			products := act.Products
			if len(products) == 0 {
				products = []sdeProduct{{Quantity: 1, Probability: 1, TypeID: 0}}
			}
			for _, p := range products {
				prob := p.Probability
				if actName != "invention" || prob <= 0 {
					prob = 1
				}
				if prob > 1 {
					prob = 1
				}
				rec := service.RecipeRecord{
					BlueprintTypeID: bp.Key, Activity: actName, OutputTypeID: p.TypeID,
					OutputQuantity: max(p.Quantity, 1), Probability: prob,
					BaseTimeSeconds: act.Time, MaxRuns: bp.MaxProductionLimit, SDEVersion: version,
				}
				if p.TypeID > 0 {
					needed[p.TypeID] = true
				}
				for _, m := range act.Materials {
					cls := "material"
					if actName == "invention" {
						cls = "invention_material"
					}
					rec.Inputs = append(rec.Inputs, service.RecipeInputRecord{
						MaterialTypeID: m.TypeID, BaseQuantity: m.Quantity, ConsumptionClass: cls,
					})
					needed[m.TypeID] = true
				}
				for _, sk := range act.Skills {
					rec.Skills = append(rec.Skills, service.RecipeSkillRecord{SkillTypeID: sk.TypeID, Level: sk.Level})
					needed[sk.TypeID] = true
				}
				dedupeRecipe(&rec)
				parsed.Recipes = append(parsed.Recipes, rec)
			}
		}
	}
	if err := sc.Err(); err != nil {
		rc.Close()
		return nil, fmt.Errorf("read blueprints.jsonl: %w", err)
	}
	if err := rc.Close(); err != nil {
		return nil, err
	}
	if parsed.BlueprintCount == 0 {
		return nil, errors.New("SDE blueprints table was empty")
	}

	// 2. Groups/categories/market groups (optional; tolerated if absent).
	groupMap := map[int]sdeGroup{}
	if rc, err := open("groups.jsonl"); err == nil {
		sc := newJSONLScanner(rc)
		for sc.Scan() {
			var g sdeGroupRow
			if json.Unmarshal(sc.Bytes(), &g) == nil && g.Key != 0 {
				groupMap[g.Key] = sdeGroup{name: localName(g.Name), categoryID: g.CategoryID}
			}
		}
		_ = rc.Close()
	}
	categoryNames := map[int]string{}
	if rc, err := open("categories.jsonl"); err == nil {
		sc := newJSONLScanner(rc)
		for sc.Scan() {
			var c sdeCategoryRow
			if json.Unmarshal(sc.Bytes(), &c) == nil && c.Key != 0 {
				categoryNames[c.Key] = localName(c.Name)
			}
		}
		_ = rc.Close()
	}
	marketGroups := map[int]sdeMarketGroupRow{}
	if rc, err := open("marketGroups.jsonl"); err == nil {
		sc := newJSONLScanner(rc)
		for sc.Scan() {
			var mg sdeMarketGroupRow
			if json.Unmarshal(sc.Bytes(), &mg) == nil && mg.Key != 0 {
				marketGroups[mg.Key] = mg
			}
		}
		_ = rc.Close()
	}

	// 3. Types: stream the large table and retain only referenced types.
	rc, err = open("types.jsonl")
	if err != nil {
		return nil, err
	}
	found := 0
	sc = newJSONLScanner(rc)
	lineNo = 0
	for sc.Scan() {
		lineNo++
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		// Cheap prefilter: parse only records whose _key is referenced.
		if !maybeNeededType(line, needed) {
			continue
		}
		var tr sdeTypeRow
		if err := json.Unmarshal(line, &tr); err != nil {
			rc.Close()
			return nil, fmt.Errorf("types.jsonl line %d: %w", lineNo, err)
		}
		if !needed[tr.Key] {
			continue
		}
		found++
		grp := groupMap[tr.GroupID]
		parsed.Types = append(parsed.Types, service.SDEType{
			TypeID: tr.Key, Name: localName(tr.Name), GroupID: tr.GroupID, GroupName: grp.name,
			CategoryID: grp.categoryID, CategoryName: categoryNames[grp.categoryID],
			Volume: tr.Volume, PackagedVolume: tr.PackagedVolume, PortionSize: max(tr.PortionSize, 1),
			Published: tr.Published, BasePrice: tr.BasePrice, TechLevel: tr.TechLevel, MetaGroupID: tr.MetaGroupID,
			MetaLevel: tr.MetaLevel, MarketGroupID: tr.MarketGroupID,
			SpecialEdition: isSpecialMarketGroup(tr.MarketGroupID, marketGroups),
		})
	}
	if err := sc.Err(); err != nil {
		rc.Close()
		return nil, fmt.Errorf("read types.jsonl: %w", err)
	}
	if err := rc.Close(); err != nil {
		return nil, err
	}
	sort.Slice(parsed.Types, func(i, j int) bool { return parsed.Types[i].TypeID < parsed.Types[j].TypeID })
	// Add placeholders for referenced types missing from the export so the
	// graph still has a stable, named node.
	seen := map[int]bool{}
	for _, t := range parsed.Types {
		seen[t.TypeID] = true
	}
	var missing []int
	for id := range needed {
		if id > 0 && !seen[id] {
			missing = append(missing, id)
		}
	}
	sort.Ints(missing)
	for _, id := range missing {
		parsed.Types = append(parsed.Types, service.SDEType{TypeID: id, Name: fmt.Sprintf("#%d", id), PortionSize: 1})
	}
	parsed.Import.Notes = fmt.Sprintf("parsed %d blueprints, %d recipes, %d referenced types (%d missing names)",
		parsed.BlueprintCount, len(parsed.Recipes), len(parsed.Types), len(missing))
	// 4. Optional dogma attributes (e.g. manufacturing-time skill bonuses).
	applyTypeDogma(open, parsed, needed)
	// 5. Optional map tables: exact solar-system security/geometry and names.
	applySDESolarSystems(open, parsed)
	return parsed, nil
}

type sdeMapName struct {
	Key  int             `json:"_key"`
	Name json.RawMessage `json:"name"`
}

type sdeSolarSystemRow struct {
	Key             int             `json:"_key"`
	Name            json.RawMessage `json:"name"`
	ConstellationID int             `json:"constellationID"`
	RegionID        int             `json:"regionID"`
	SecurityStatus  float64         `json:"securityStatus"`
	Position        struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
		Z float64 `json:"z"`
	} `json:"position"`
}

// applySDESolarSystems reads optional mapConstellations.jsonl and
// mapSolarSystems.jsonl tables so solar_systems carries exact security and
// constellation names instead of only the MER metagroup approximation.
func applySDESolarSystems(open func(string) (io.ReadCloser, error), parsed *ParsedSDE) {
	constellationNames := map[int]string{}
	if rc, err := open("mapConstellations.jsonl"); err == nil {
		sc := newJSONLScanner(rc)
		for sc.Scan() {
			var c sdeMapName
			if json.Unmarshal(sc.Bytes(), &c) == nil && c.Key != 0 {
				constellationNames[c.Key] = localName(c.Name)
			}
		}
		_ = rc.Close()
	}
	rc, err := open("mapSolarSystems.jsonl")
	if err != nil {
		return
	}
	defer rc.Close()
	sc := newJSONLScanner(rc)
	out := make([]service.SolarSystem, 0, 8192)
	for sc.Scan() {
		var s sdeSolarSystemRow
		if json.Unmarshal(sc.Bytes(), &s) != nil || s.Key <= 0 {
			continue
		}
		name := strings.TrimSpace(localName(s.Name))
		if name == "" {
			continue
		}
		// Map-region ids from the SDE line up with ESI region ids; skip lines
		// without a plausible region so bogus rows cannot pollute joins.
		if s.RegionID <= 0 {
			continue
		}
		out = append(out, service.SolarSystem{
			SystemID:      s.Key,
			Name:          name,
			RegionID:      s.RegionID,
			Security:      s.SecurityStatus,
			SecurityBand:  service.SecurityBandFor(s.RegionID, s.SecurityStatus),
			Constellation: constellationNames[s.ConstellationID],
			X:             s.Position.X,
			Y:             s.Position.Y,
			Z:             s.Position.Z,
		})
	}
	if len(out) > 0 {
		sort.Slice(out, func(i, j int) bool { return out[i].SystemID < out[j].SystemID })
		parsed.SolarSystems = out
	}
}

// dedupeRecipe removes repeated skill entries and combines repeated material
// rows from the same consumption class, keeping deterministic ordering.
func dedupeRecipe(rec *service.RecipeRecord) {
	if len(rec.Skills) > 1 {
		bySkill := map[int]int{}
		var skills []service.RecipeSkillRecord
		for _, sk := range rec.Skills {
			i, ok := bySkill[sk.SkillTypeID]
			if !ok {
				bySkill[sk.SkillTypeID] = len(skills)
				skills = append(skills, sk)
				continue
			}
			if sk.Level > skills[i].Level {
				skills[i].Level = sk.Level
			}
		}
		rec.Skills = skills
	}
	if len(rec.Inputs) > 1 {
		type key struct {
			id  int
			cls string
		}
		idx := map[key]int{}
		var inputs []service.RecipeInputRecord
		for _, in := range rec.Inputs {
			k := key{in.MaterialTypeID, in.ConsumptionClass}
			if i, ok := idx[k]; ok {
				inputs[i].BaseQuantity += in.BaseQuantity
				continue
			}
			idx[k] = len(inputs)
			inputs = append(inputs, in)
		}
		rec.Inputs = inputs
	}
}

// isSpecialMarketGroup walks the market group ancestry looking for special
// edition, limited rarity or event categories used to hide non-regular items.
func isSpecialMarketGroup(id int, groups map[int]sdeMarketGroupRow) bool {
	seen := map[int]bool{}
	for steps := 0; id != 0 && steps < 24 && !seen[id]; steps++ {
		seen[id] = true
		g, ok := groups[id]
		if !ok {
			return false
		}
		n := strings.ToLower(localName(g.Name))
		if strings.Contains(n, "special edition") || strings.HasPrefix(n, "special ") ||
			strings.Contains(n, "limited rarities") || strings.Contains(n, "event assets") {
			return true
		}
		if g.ParentGroupID == id {
			return false
		}
		id = g.ParentGroupID
	}
	return false
}

func newJSONLScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 8<<20)
	return sc
}

// maybeNeededType quickly extracts "_key" without allocating the huge
// description and name maps for unreferenced rows.
func maybeNeededType(line []byte, needed map[int]bool) bool {
	// SDE rows start with {"_key": N, ...}; scan a small prefix.
	prefixEnd := 32
	if len(line) < prefixEnd {
		prefixEnd = len(line)
	}
	idx := strings.Index(string(line[:prefixEnd]), `"_key"`)
	if idx < 0 {
		return true // fall back to full parse for unusual formatting
	}
	i := idx + len(`"_key"`)
	for i < len(line) && (line[i] == ' ' || line[i] == ':') {
		i++
	}
	start := i
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i == start {
		return true
	}
	n := 0
	for _, c := range line[start:i] {
		n = n*10 + int(c-'0')
		if n > 1_000_000_000 {
			return true
		}
	}
	return needed[n]
}
