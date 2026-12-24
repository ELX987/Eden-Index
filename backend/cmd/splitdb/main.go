// Command splitdb migrates a monolithic Eden Index SQLite database into the
// four-domain layout: the market database stays at the source path and the
// contracts, industry and combat tables move to sibling SQLite files.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"eden-index/internal/service"
)

// SplitOptions controls a SplitSQLite run.
type SplitOptions struct {
	Force      bool
	Vacuum     bool
	VerifyOnly bool
}

// TableCount is the row count of one table.
type TableCount struct {
	Table string `json:"table"`
	Rows  int64  `json:"rows"`
}

// DomainSummary describes one created split database file.
type DomainSummary struct {
	Domain          string       `json:"domain"`
	Path            string       `json:"path"`
	SizeBeforeBytes int64        `json:"size_before_bytes"`
	SizeAfterBytes  int64        `json:"size_after_bytes"`
	Tables          []TableCount `json:"tables"`
}

// SplitResult is the machine-readable summary printed by the CLI.
type SplitResult struct {
	Mode                  string          `json:"mode"`
	Source                string          `json:"source"`
	OutDir                string          `json:"out_dir"`
	SourceSizeBeforeBytes int64           `json:"source_size_before_bytes"`
	SourceSizeAfterBytes  int64           `json:"source_size_after_bytes"`
	SourceModified        bool            `json:"source_modified"`
	Vacuumed              bool            `json:"vacuumed"`
	Verified              bool            `json:"verified"`
	ReferenceTables       []TableCount    `json:"reference_tables"`
	MarketTables          []TableCount    `json:"market_tables"`
	RemovedTables         []string        `json:"removed_tables"`
	Domains               []DomainSummary `json:"domains"`
	Warnings              []string        `json:"warnings,omitempty"`
}

type targetSpec struct {
	Domain string
	Alias  string
	Path   string
}

type splitCounts struct {
	RefRows    map[string]int64
	DomainRows map[string]map[string]int64
	Warnings   []string
}

type queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func main() {
	source := flag.String("source", "eden-index.db", "path to the existing monolithic SQLite database")
	outDir := flag.String("out-dir", "", "directory for the new contracts/industry/combat files (default: source directory)")
	force := flag.Bool("force", false, "overwrite existing split target files")
	vacuum := flag.Bool("vacuum", true, "run VACUUM on the source market database after dropping moved tables")
	verifyOnly := flag.Bool("verify-only", false, "verify existing split files against the source without modifying anything")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	res, err := SplitSQLite(ctx, *source, *outDir, SplitOptions{
		Force:      *force,
		Vacuum:     *vacuum,
		VerifyOnly: *verifyOnly,
	})
	if res != nil {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if encErr := enc.Encode(res); encErr != nil && err == nil {
			err = encErr
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "splitdb:", err)
		os.Exit(1)
	}
}

// SplitSQLite splits a monolithic SQLite database into the market file at
// source plus contracts/industry/combat files in outDir (or next to source).
// Source domain tables are only dropped after every target copy has been
// committed, detached, checkpointed and verified.
func SplitSQLite(ctx context.Context, source, outDir string, opts SplitOptions) (*SplitResult, error) {
	absSource, err := filepath.Abs(source)
	if err != nil {
		return nil, fmt.Errorf("resolve source path: %w", err)
	}
	if err := validateSQLiteSource(absSource); err != nil {
		return nil, err
	}

	resolvedOutDir, specs, err := splitTargets(absSource, outDir)
	if err != nil {
		return nil, err
	}
	if opts.VerifyOnly {
		return verifySplit(ctx, absSource, resolvedOutDir, specs)
	}
	if strings.TrimSpace(outDir) != "" {
		if err := os.MkdirAll(resolvedOutDir, 0o755); err != nil {
			return nil, fmt.Errorf("create out-dir %q: %w", resolvedOutDir, err)
		}
	}

	// Refuse before touching the source or targets if a target already exists,
	// mirroring the default no-overwrite CLI behaviour.
	sizesBefore := make(map[string]int64, len(specs))
	for _, spec := range specs {
		sizesBefore[spec.Domain] = sqliteDiskSize(spec.Path)
		if _, statErr := os.Stat(spec.Path); statErr == nil {
			if !opts.Force {
				return nil, fmt.Errorf("target database %q already exists (use -force to overwrite)", spec.Path)
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return nil, fmt.Errorf("stat target database %q: %w", spec.Path, statErr)
		}
		if info, statErr := os.Stat(spec.Path); statErr == nil && info.IsDir() {
			return nil, fmt.Errorf("target database path %q is a directory", spec.Path)
		}
	}

	sourceSizeBefore := sqliteDiskSize(absSource)
	warnings := []string{}

	// Run full monolithic migrations so older databases gain any missing
	// tables/columns, then release every handle before creating the targets.
	sourceDB, err := service.NewDatabase("sqlite", absSource)
	if err != nil {
		return nil, fmt.Errorf("open and migrate source database: %w", err)
	}
	if err := sourceDB.Close(); err != nil {
		return nil, fmt.Errorf("close source database after migration: %w", err)
	}

	if opts.Force {
		for _, spec := range specs {
			if err := removeSQLiteFiles(spec.Path); err != nil {
				return nil, fmt.Errorf("remove existing target %q: %w", spec.Path, err)
			}
		}
	}

	cleanupTargets := func() {
		for _, spec := range specs {
			_ = removeSQLiteFiles(spec.Path)
		}
	}

	// Create the three target databases with only their domain schemas.
	dsns := service.StoreDSNs{
		Market:    absSource,
		Contracts: specs[0].Path,
		Industry:  specs[1].Path,
		Combat:    specs[2].Path,
	}
	stores, err := service.OpenStores("sqlite", dsns)
	if err != nil {
		cleanupTargets()
		return nil, fmt.Errorf("create split target databases: %w", err)
	}
	if err := stores.Close(); err != nil {
		cleanupTargets()
		return nil, fmt.Errorf("close split target databases: %w", err)
	}

	counts, err := copySplitData(ctx, absSource, specs)
	if err != nil {
		cleanupTargets()
		return nil, err
	}
	warnings = append(warnings, counts.Warnings...)

	// Flush WAL data to the target files and verify every target table matches
	// the still-monolithic source before performing any destructive step.
	for _, spec := range specs {
		if err := checkpointSQLite(ctx, spec.Path); err != nil {
			cleanupTargets()
			return nil, fmt.Errorf("checkpoint target %q: %w", spec.Path, err)
		}
	}
	verifiedCounts, err := verifyTargetsAgainstSource(ctx, absSource, specs, false)
	if err != nil {
		cleanupTargets()
		return nil, fmt.Errorf("verify split targets: %w", err)
	}
	warnings = append(warnings, verifiedCounts.Warnings...)

	removed, err := dropMovedTables(ctx, absSource)
	if err != nil {
		cleanupTargets()
		return nil, err
	}

	sourceModified := true
	result := buildSplitResult("split", absSource, resolvedOutDir, specs, sizesBefore, sourceSizeBefore,
		sqliteDiskSize(absSource), sourceModified, false, true, removed, counts, warnings)

	marketTables, err := countTables(ctx, absSource, service.TablesForDomain(service.DomainMarket))
	if err != nil {
		return result, fmt.Errorf("count remaining market tables: %w", err)
	}
	result.MarketTables = marketTables

	vacuumed, err := finalizeSource(ctx, absSource, opts.Vacuum)
	result.Vacuumed = vacuumed
	result.SourceSizeAfterBytes = sqliteDiskSize(absSource)
	if err != nil {
		if opts.Vacuum {
			return result, fmt.Errorf("split completed but source VACUUM/checkpoint failed: %w", err)
		}
		return result, fmt.Errorf("split completed but source checkpoint failed: %w", err)
	}
	return result, nil
}

func verifySplit(ctx context.Context, absSource, resolvedOutDir string, specs []targetSpec) (*SplitResult, error) {
	sizes := make(map[string]int64, len(specs))
	for _, spec := range specs {
		if err := validateSQLiteTarget(spec.Path); err != nil {
			return nil, err
		}
		sizes[spec.Domain] = sqliteDiskSize(spec.Path)
	}
	counts, err := verifyTargetsAgainstSource(ctx, absSource, specs, true)
	if err != nil {
		return nil, fmt.Errorf("verify split targets: %w", err)
	}
	warnings := append([]string{}, counts.Warnings...)

	marketTables, err := countTables(ctx, absSource, service.TablesForDomain(service.DomainMarket))
	if err != nil {
		return nil, fmt.Errorf("count source market tables: %w", err)
	}
	size := sqliteDiskSize(absSource)
	res := buildSplitResult("verify", absSource, resolvedOutDir, specs, sizes, size, size, false, false, true, nil, counts, warnings)
	res.MarketTables = marketTables
	return res, nil
}

func buildSplitResult(mode, absSource, outDir string, specs []targetSpec, sizesBefore map[string]int64,
	sourceBefore, sourceAfter int64, modified, vacuumed, verified bool, removed []string,
	counts *splitCounts, warnings []string) *SplitResult {
	res := &SplitResult{
		Mode:                  mode,
		Source:                absSource,
		OutDir:                outDir,
		SourceSizeBeforeBytes: sourceBefore,
		SourceSizeAfterBytes:  sourceAfter,
		SourceModified:        modified,
		Vacuumed:              vacuumed,
		Verified:              verified,
		RemovedTables:         removed,
		Warnings:              warnings,
	}
	for _, table := range service.ReferenceTableNames {
		res.ReferenceTables = append(res.ReferenceTables, TableCount{Table: table, Rows: counts.RefRows[table]})
	}
	for _, spec := range specs {
		summary := DomainSummary{
			Domain:          spec.Domain,
			Path:            spec.Path,
			SizeBeforeBytes: sizesBefore[spec.Domain],
			SizeAfterBytes:  sqliteDiskSize(spec.Path),
		}
		for _, table := range service.TablesForDomain(spec.Domain) {
			summary.Tables = append(summary.Tables, TableCount{Table: table, Rows: counts.DomainRows[spec.Domain][table]})
		}
		res.Domains = append(res.Domains, summary)
	}
	return res
}

func validateSQLiteSource(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("source database %q does not exist", path)
		}
		return fmt.Errorf("stat source database %q: %w", path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("source %q is a directory, not a SQLite database file", path)
	}
	if err := checkSQLiteHeader(path); err != nil {
		return fmt.Errorf("%w; this tool only splits SQLite files (PostgreSQL deployments use four separate EDEN_CONTRACTS_DSN/EDEN_INDUSTRY_DSN/EDEN_COMBAT_DSN databases)", err)
	}
	return nil
}

func validateSQLiteTarget(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("target split database %q does not exist", path)
		}
		return fmt.Errorf("stat target database %q: %w", path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("target %q is a directory, not a SQLite database file", path)
	}
	if err := checkSQLiteHeader(path); err != nil {
		return err
	}
	return nil
}

func checkSQLiteHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()
	var hdr [16]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return fmt.Errorf("%q is not a SQLite database (missing SQLite header)", path)
	}
	if string(hdr[:]) != "SQLite format 3\x00" {
		return fmt.Errorf("%q is not a SQLite database (bad header)", path)
	}
	return nil
}

func splitTargets(absSource, outDir string) (string, []targetSpec, error) {
	resolvedOutDir := outDir
	if strings.TrimSpace(resolvedOutDir) == "" {
		resolvedOutDir = filepath.Dir(absSource)
	} else {
		absOut, err := filepath.Abs(resolvedOutDir)
		if err != nil {
			return "", nil, fmt.Errorf("resolve out-dir: %w", err)
		}
		resolvedOutDir = absOut
	}
	specs := []targetSpec{
		{Domain: service.DomainContracts, Alias: "c", Path: deriveSplitPath(absSource, resolvedOutDir, "-contracts")},
		{Domain: service.DomainIndustry, Alias: "i", Path: deriveSplitPath(absSource, resolvedOutDir, "-industry")},
		{Domain: service.DomainCombat, Alias: "x", Path: deriveSplitPath(absSource, resolvedOutDir, "-combat")},
	}
	seen := map[string]string{strings.ToLower(filepath.Clean(absSource)): "source"}
	for _, spec := range specs {
		key := strings.ToLower(filepath.Clean(spec.Path))
		if prev, ok := seen[key]; ok {
			return "", nil, fmt.Errorf("target %s path %q collides with %s path", spec.Domain, spec.Path, prev)
		}
		seen[key] = spec.Domain
	}
	return resolvedOutDir, specs, nil
}

// deriveSplitPath inserts suffix before the extension of the source file name,
// matching the config package's SQLite sibling DSN derivation.
func deriveSplitPath(source, outDir, suffix string) string {
	dir := filepath.Dir(source)
	if strings.TrimSpace(outDir) != "" {
		dir = outDir
	}
	name := filepath.Base(source)
	ext := ""
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		ext = name[dot:]
		name = name[:dot]
	}
	return filepath.Join(dir, name+suffix+ext)
}

func copySplitData(ctx context.Context, sourcePath string, specs []targetSpec) (*splitCounts, error) {
	db, err := openRawSQLite(sourcePath, "busy_timeout(10000)", "synchronous(NORMAL)")
	if err != nil {
		return nil, fmt.Errorf("open source for copy: %w", err)
	}
	defer db.Close()

	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("reserve source connection: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA busy_timeout=10000`); err != nil {
		return nil, fmt.Errorf("set busy_timeout: %w", err)
	}

	detachAll := func() {
		bg := context.Background()
		for i := len(specs) - 1; i >= 0; i-- {
			_, _ = conn.ExecContext(bg, "DETACH DATABASE "+specs[i].Alias)
		}
	}

	for _, spec := range specs {
		stmt := "ATTACH DATABASE " + quoteLiteral(filepath.ToSlash(spec.Path)) + " AS " + spec.Alias
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			detachAll()
			return nil, fmt.Errorf("attach target %q as %s: %w", spec.Path, spec.Alias, err)
		}
	}
	defer detachAll()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin copy transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	counts := &splitCounts{
		RefRows:    map[string]int64{},
		DomainRows: map[string]map[string]int64{},
	}

	// Shared reference tables are copied into all three targets first.
	for _, table := range service.ReferenceTableNames {
		exists, err := tableExists(ctx, tx, "main", table)
		if err != nil {
			return nil, fmt.Errorf("check source table %s: %w", table, err)
		}
		if !exists {
			counts.Warnings = append(counts.Warnings, fmt.Sprintf("source table %s is missing; skipping reference copy", table))
			counts.RefRows[table] = 0
			continue
		}
		var rows int64
		for idx, spec := range specs {
			ok, err := tableExists(ctx, tx, spec.Alias, table)
			if err != nil {
				return nil, fmt.Errorf("check target %s table %s: %w", spec.Domain, table, err)
			}
			if !ok {
				return nil, fmt.Errorf("target %s database %q is missing reference table %s", spec.Domain, spec.Path, table)
			}
			n, err := copyTable(ctx, tx, "main", spec.Alias, table)
			if err != nil {
				return nil, fmt.Errorf("copy reference table %s to %s: %w", table, spec.Domain, err)
			}
			if idx == 0 {
				rows = n
			} else if n != rows {
				return nil, fmt.Errorf("reference table %s copied %d rows to %s, expected %d", table, n, spec.Domain, rows)
			}
		}
		counts.RefRows[table] = rows
	}

	// Domain tables, copied from the monolithic source before anything is dropped.
	for _, spec := range specs {
		counts.DomainRows[spec.Domain] = map[string]int64{}
		for _, table := range service.TablesForDomain(spec.Domain) {
			exists, err := tableExists(ctx, tx, "main", table)
			if err != nil {
				return nil, fmt.Errorf("check source table %s: %w", table, err)
			}
			if !exists {
				counts.Warnings = append(counts.Warnings, fmt.Sprintf("source table %s is missing; target table will be empty", table))
				counts.DomainRows[spec.Domain][table] = 0
				continue
			}
			ok, err := tableExists(ctx, tx, spec.Alias, table)
			if err != nil {
				return nil, fmt.Errorf("check target %s table %s: %w", spec.Domain, table, err)
			}
			if !ok {
				return nil, fmt.Errorf("target %s database %q is missing table %s", spec.Domain, spec.Path, table)
			}
			n, err := copyTable(ctx, tx, "main", spec.Alias, table)
			if err != nil {
				return nil, fmt.Errorf("copy table %s to %s: %w", table, spec.Domain, err)
			}
			counts.DomainRows[spec.Domain][table] = n
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit copy transaction: %w", err)
	}
	committed = true
	return counts, nil
}

func copyTable(ctx context.Context, tx *sql.Tx, srcAlias, dstAlias, table string) (int64, error) {
	srcCols, err := tableColumns(ctx, tx, srcAlias, table)
	if err != nil {
		return 0, err
	}
	dstCols, err := tableColumns(ctx, tx, dstAlias, table)
	if err != nil {
		return 0, err
	}
	dstSet := make(map[string]bool, len(dstCols))
	for _, c := range dstCols {
		dstSet[c] = true
	}
	cols := make([]string, 0, len(srcCols))
	for _, c := range srcCols {
		if dstSet[c] {
			cols = append(cols, quoteIdent(c))
		}
	}
	if len(cols) == 0 {
		return 0, fmt.Errorf("no common columns for %s", table)
	}
	colList := strings.Join(cols, ", ")
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s.%s", dstAlias, quoteIdent(table))); err != nil {
		return 0, err
	}
	stmt := fmt.Sprintf("INSERT INTO %s.%s (%s) SELECT %s FROM %s.%s",
		dstAlias, quoteIdent(table), colList, colList, srcAlias, quoteIdent(table))
	if _, err := tx.ExecContext(ctx, stmt); err != nil {
		return 0, err
	}
	var srcCount, dstCount int64
	if err := tx.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s.%s", srcAlias, quoteIdent(table))).Scan(&srcCount); err != nil {
		return 0, err
	}
	if err := tx.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s.%s", dstAlias, quoteIdent(table))).Scan(&dstCount); err != nil {
		return 0, err
	}
	if srcCount != dstCount {
		return 0, fmt.Errorf("row count mismatch: source %d, target %d", srcCount, dstCount)
	}
	return srcCount, nil
}

func verifyTargetsAgainstSource(ctx context.Context, sourcePath string, specs []targetSpec, reportMovedInSource bool) (*splitCounts, error) {
	sourceDB, err := openRawSQLite(sourcePath, "busy_timeout(10000)")
	if err != nil {
		return nil, fmt.Errorf("open source for verification: %w", err)
	}
	defer sourceDB.Close()

	counts := &splitCounts{
		RefRows:    map[string]int64{},
		DomainRows: map[string]map[string]int64{},
	}
	sourceTables, err := listTables(ctx, sourceDB, "main")
	if err != nil {
		return nil, fmt.Errorf("list source tables: %w", err)
	}
	sourceSet := toSet(sourceTables)

	movedInSource := []string{}
	for _, domain := range []string{service.DomainContracts, service.DomainIndustry, service.DomainCombat} {
		for _, table := range service.TablesForDomain(domain) {
			if sourceSet[table] {
				movedInSource = append(movedInSource, table)
			}
		}
	}
	if reportMovedInSource && len(movedInSource) > 0 {
		counts.Warnings = append(counts.Warnings, fmt.Sprintf("source still contains moved domain tables (%s); split drop has not been applied", strings.Join(movedInSource, ", ")))
	}

	sourceRefCounts := map[string]int64{}
	sourceDomainCounts := map[string]int64{}
	for _, table := range service.ReferenceTableNames {
		if !sourceSet[table] {
			return nil, fmt.Errorf("source database is missing reference table %s", table)
		}
		n, err := tableRowCount(ctx, sourceDB, "main", table)
		if err != nil {
			return nil, fmt.Errorf("count source table %s: %w", table, err)
		}
		sourceRefCounts[table] = n
	}
	for _, domain := range []string{service.DomainContracts, service.DomainIndustry, service.DomainCombat} {
		for _, table := range service.TablesForDomain(domain) {
			if !sourceSet[table] {
				continue
			}
			n, err := tableRowCount(ctx, sourceDB, "main", table)
			if err != nil {
				return nil, fmt.Errorf("count source table %s: %w", table, err)
			}
			sourceDomainCounts[table] = n
		}
	}

	for _, spec := range specs {
		targetDB, err := openRawSQLite(spec.Path, "busy_timeout(10000)")
		if err != nil {
			return nil, fmt.Errorf("open target %s for verification: %w", spec.Domain, err)
		}
		tables, listErr := listTables(ctx, targetDB, "main")
		if listErr != nil {
			_ = targetDB.Close()
			return nil, fmt.Errorf("list target %s tables: %w", spec.Domain, listErr)
		}
		targetSet := toSet(tables)
		ownTables := map[string]bool{}
		for _, table := range service.TablesForDomain(spec.Domain) {
			ownTables[table] = true
			if !targetSet[table] {
				_ = targetDB.Close()
				return nil, fmt.Errorf("target %s database %q is missing table %s", spec.Domain, spec.Path, table)
			}
		}
		counts.DomainRows[spec.Domain] = map[string]int64{}
		for _, table := range service.TablesForDomain(spec.Domain) {
			n, err := tableRowCount(ctx, targetDB, "main", table)
			if err != nil {
				_ = targetDB.Close()
				return nil, fmt.Errorf("count target %s table %s: %w", spec.Domain, table, err)
			}
			counts.DomainRows[spec.Domain][table] = n
			if want, ok := sourceDomainCounts[table]; ok && want != n {
				_ = targetDB.Close()
				return nil, fmt.Errorf("row count mismatch for %s table %s: source %d, target %d", spec.Domain, table, want, n)
			}
		}
		for _, table := range service.ReferenceTableNames {
			if !targetSet[table] {
				_ = targetDB.Close()
				return nil, fmt.Errorf("target %s database %q is missing reference table %s", spec.Domain, spec.Path, table)
			}
			n, err := tableRowCount(ctx, targetDB, "main", table)
			if err != nil {
				_ = targetDB.Close()
				return nil, fmt.Errorf("count target %s reference table %s: %w", spec.Domain, table, err)
			}
			if want := sourceRefCounts[table]; n != want {
				_ = targetDB.Close()
				return nil, fmt.Errorf("row count mismatch for reference table %s in %s: source %d, target %d", table, spec.Domain, want, n)
			}
			if _, ok := counts.RefRows[table]; !ok {
				counts.RefRows[table] = n
			}
		}
		// A target must not contain tables owned by another domain.
		for _, other := range []string{service.DomainMarket, service.DomainContracts, service.DomainIndustry, service.DomainCombat} {
			if other == spec.Domain {
				continue
			}
			for _, table := range service.TablesForDomain(other) {
				if targetSet[table] {
					_ = targetDB.Close()
					return nil, fmt.Errorf("target %s database unexpectedly contains %s table %s", spec.Domain, other, table)
				}
			}
		}
		if err := targetDB.Close(); err != nil {
			return nil, fmt.Errorf("close target %s verification connection: %w", spec.Domain, err)
		}
	}
	return counts, nil
}

func dropMovedTables(ctx context.Context, sourcePath string) ([]string, error) {
	db, err := openRawSQLite(sourcePath, "busy_timeout(10000)")
	if err != nil {
		return nil, fmt.Errorf("open source for drop: %w", err)
	}
	defer db.Close()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin drop transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	tables, err := listTables(ctx, tx, "main")
	if err != nil {
		return nil, fmt.Errorf("list source tables: %w", err)
	}
	present := toSet(tables)
	var removed []string
	for _, domain := range []string{service.DomainContracts, service.DomainIndustry, service.DomainCombat} {
		for _, table := range service.TablesForDomain(domain) {
			if !present[table] {
				continue
			}
			if _, err := tx.ExecContext(ctx, "DROP TABLE main."+quoteIdent(table)); err != nil {
				return nil, fmt.Errorf("drop moved table %s: %w", table, err)
			}
			removed = append(removed, table)
		}
	}

	expected := map[string]bool{}
	for _, table := range service.ReferenceTableNames {
		expected[table] = true
	}
	for _, table := range service.TablesForDomain(service.DomainMarket) {
		expected[table] = true
	}
	remaining, err := listTables(ctx, tx, "main")
	if err != nil {
		return nil, fmt.Errorf("list remaining tables: %w", err)
	}
	remainingSet := toSet(remaining)
	var unexpected, missing []string
	for table := range remainingSet {
		if !expected[table] {
			unexpected = append(unexpected, table)
		}
	}
	for table := range expected {
		if !remainingSet[table] {
			missing = append(missing, table)
		}
	}
	if len(unexpected) > 0 || len(missing) > 0 {
		return nil, fmt.Errorf("post-drop table verification failed: unexpected tables [%s], missing tables [%s]",
			strings.Join(sortedStrings(unexpected), ", "), strings.Join(sortedStrings(missing), ", "))
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit drop transaction: %w", err)
	}
	committed = true
	return removed, nil
}

func finalizeSource(ctx context.Context, sourcePath string, vacuum bool) (bool, error) {
	db, err := openRawSQLite(sourcePath, "busy_timeout(10000)")
	if err != nil {
		return false, fmt.Errorf("open source for finalize: %w", err)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return false, fmt.Errorf("reserve source connection for finalize: %w", err)
	}
	defer conn.Close()

	vacuumed := false
	var vacuumErr error
	if vacuum {
		if _, err := conn.ExecContext(ctx, `VACUUM`); err != nil {
			vacuumErr = err
		} else {
			vacuumed = true
		}
	}
	checkpointErr := checkpointConn(ctx, conn)
	if vacuumErr != nil {
		return vacuumed, vacuumErr
	}
	return vacuumed, checkpointErr
}

func checkpointSQLite(ctx context.Context, path string) error {
	db, err := openRawSQLite(path, "busy_timeout(10000)")
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return checkpointConn(ctx, conn)
}

func checkpointConn(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var busy, logFrames, checkpointed int
		if err := rows.Scan(&busy, &logFrames, &checkpointed); err != nil {
			return err
		}
		if busy != 0 {
			return fmt.Errorf("wal_checkpoint busy (log frames %d, checkpointed %d)", logFrames, checkpointed)
		}
	}
	return rows.Err()
}

func openRawSQLite(path string, pragmas ...string) (*sql.DB, error) {
	dsn := path
	if len(pragmas) > 0 {
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		for _, p := range pragmas {
			dsn += sep + "_pragma=" + p
			sep = "&"
		}
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func tableColumns(ctx context.Context, q queryer, schema, table string) ([]string, error) {
	rows, err := q.QueryContext(ctx, fmt.Sprintf("PRAGMA %s.table_info(%s)", schema, quoteLiteral(table)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("table %s.%s has no columns or does not exist", schema, table)
	}
	return cols, nil
}

func tableExists(ctx context.Context, q queryer, schema, table string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx,
		fmt.Sprintf("SELECT COUNT(*) FROM %s.sqlite_master WHERE type='table' AND name=?", schema), table).Scan(&n)
	return n > 0, err
}

func listTables(ctx context.Context, q queryer, schema string) ([]string, error) {
	rows, err := q.QueryContext(ctx, fmt.Sprintf(
		"SELECT name FROM %s.sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%%' ORDER BY name", schema))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func tableRowCount(ctx context.Context, q queryer, schema, table string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s.%s", schema, quoteIdent(table))).Scan(&n)
	return n, err
}

func countTables(ctx context.Context, path string, tables []string) ([]TableCount, error) {
	db, err := openRawSQLite(path, "busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	out := make([]TableCount, 0, len(tables))
	for _, table := range tables {
		exists, err := tableExists(ctx, db, "main", table)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		n, err := tableRowCount(ctx, db, "main", table)
		if err != nil {
			return nil, err
		}
		out = append(out, TableCount{Table: table, Rows: n})
	}
	return out, nil
}

func removeSQLiteFiles(path string) error {
	var errs []error
	for _, suffix := range []string{"-wal", "-shm", "-journal", ""} {
		err := os.Remove(path + suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove %q: %w", path+suffix, err))
		}
	}
	return errors.Join(errs...)
}

func sqliteDiskSize(path string) int64 {
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if info, err := os.Stat(path + suffix); err == nil {
			total += info.Size()
		}
	}
	return total
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func quoteLiteral(s string) string {
	return `'` + strings.ReplaceAll(s, `'`, `''`) + `'`
}

func toSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		out[v] = true
	}
	return out
}

func sortedStrings(values []string) []string {
	out := append([]string(nil), values...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
