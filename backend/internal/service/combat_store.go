package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Combat is the Combat and Battle Intelligence service. All methods are safe
// for concurrent use; heavy imports should be serialized by the caller (the
// ingestion worker and the manual import job loop are sequential).
type Combat struct {
	DB                 *Database
	Market             *Database
	MaxKillmailsPerJob int
	MinKills           int
	MinDestroyedISK    float64
	Gap                time.Duration
	MaxDuration        time.Duration
}

// NewCombat creates the combat service over db with documented defaults.
func NewCombat(db *Database) *Combat {
	return NewCombatWithStores(SingleStore(db))
}

// NewCombatWithStores creates the combat service over the split stores.
func NewCombatWithStores(s *Stores) *Combat {
	if s == nil {
		s = &Stores{}
	}
	return &Combat{
		DB:                 s.Combat,
		Market:             s.Market,
		MaxKillmailsPerJob: combatMaxKillmailsJob,
		MinKills:           combatMinKills,
		MinDestroyedISK:    combatMinDestroyedISK,
		Gap:                combatDefaultGap,
		MaxDuration:        combatMaxGroupDuration,
	}
}

func (c *Combat) maxKillmails() int {
	if c.MaxKillmailsPerJob > 0 {
		return c.MaxKillmailsPerJob
	}
	return combatMaxKillmailsJob
}

func (c *Combat) minKills() int {
	if c.MinKills > 0 {
		return c.MinKills
	}
	return combatMinKills
}

func (c *Combat) minDestroyedISK() float64 {
	if c.MinDestroyedISK > 0 {
		return c.MinDestroyedISK
	}
	return combatMinDestroyedISK
}

func (c *Combat) gap() time.Duration {
	if c.Gap > 0 {
		return c.Gap
	}
	return combatDefaultGap
}

func (c *Combat) maxDuration() time.Duration {
	if c.MaxDuration > 0 {
		return c.MaxDuration
	}
	return combatMaxGroupDuration
}

// queryRunner is implemented by Database and by txRunner so the valuation,
// impact and persistence helpers can run inside a transaction (required for
// SQLite's single writer) or directly.
type queryRunner interface {
	exec(ctx context.Context, q string, args ...any) (sql.Result, error)
	query(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	queryRow(ctx context.Context, q string, args ...any) *sql.Row
}

type txRunner struct {
	tx *sql.Tx
	d  *Database
}

func (t *txRunner) exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return t.tx.ExecContext(ctx, t.d.rebind(q), args...)
}

func (t *txRunner) query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return t.tx.QueryContext(ctx, t.d.rebind(q), args...)
}

func (t *txRunner) queryRow(ctx context.Context, q string, args ...any) *sql.Row {
	return t.tx.QueryRowContext(ctx, t.d.rebind(q), args...)
}

// ---------------------------------------------------------------------------
// Import jobs

const importJobCols = `job_id, source, reference, status, progress, warnings_json, result_battle_id, error,
	killmail_count, request_json, requested_at, started_at, finished_at`

func scanImportJob(sc interface{ Scan(...any) error }) (ImportJob, error) {
	var j ImportJob
	var warningsJSON, requestJSON string
	if err := sc.Scan(&j.JobID, &j.Source, &j.Reference, &j.Status, &j.Progress, &warningsJSON,
		&j.ResultBattleID, &j.Error, &j.KillmailCount, &requestJSON, &j.RequestedAt, &j.StartedAt, &j.FinishedAt); err != nil {
		return j, err
	}
	j.Warnings = parseStringSliceJSON(warningsJSON)
	_ = json.Unmarshal([]byte(requestJSON), &j.Request)
	return j, nil
}

func parseStringSliceJSON(raw string) []string {
	out := []string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func cleanString(s string, max int) string {
	s = strings.TrimSpace(s)
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(TruncateUTF8(s, max))
}

func validCombatScope(scope string) (string, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	switch scope {
	case "":
		return "", nil
	case "system", "constellation", "region":
		return scope, nil
	default:
		return "", fmt.Errorf("%w: scope must be system, constellation or region", ErrInvalidInput)
	}
}

func validateImportJobRequest(req *ImportJobRequest, maxKMs int) error {
	req.Source = cleanString(req.Source, 64)
	req.Reference = cleanString(req.Reference, 500)
	req.Title = cleanString(req.Title, 200)
	req.SourceURL = cleanString(req.SourceURL, 500)
	scope, err := validCombatScope(req.Scope)
	if err != nil {
		return err
	}
	req.Scope = scope
	req.IdempotencyKey = cleanString(req.IdempotencyKey, 200)
	req.StartedAt = cleanString(req.StartedAt, 40)
	req.EndedAt = cleanString(req.EndedAt, 40)

	if len(req.KillmailIDs)+len(req.KillmailHashes)+len(req.References)+len(req.KillmailPayloads) > maxKMs {
		return fmt.Errorf("%w: import exceeds maximum of %d killmails", ErrInvalidInput, maxKMs)
	}
	for i, id := range req.KillmailIDs {
		if id <= 0 || id > 1e15 {
			return fmt.Errorf("%w: killmail_ids[%d] is invalid", ErrInvalidInput, i)
		}
	}
	for i, h := range req.KillmailHashes {
		h = cleanString(h, 128)
		if h == "" || len(h) > 128 {
			return fmt.Errorf("%w: killmail_hashes[%d] is invalid", ErrInvalidInput, i)
		}
		req.KillmailHashes[i] = h
	}
	for i, r := range req.References {
		r = cleanString(r, 500)
		if r == "" {
			return fmt.Errorf("%w: references[%d] is empty", ErrInvalidInput, i)
		}
		req.References[i] = r
	}
	// Never accept an arbitrary URL as a fetch target; source_url is only
	// provenance text, and reference text is parsed by allowlisted workers.
	if req.KillmailPayloads != nil {
		for i := range req.KillmailPayloads {
			if len(req.KillmailPayloads[i]) == 0 {
				return fmt.Errorf("%w: killmail_payloads[%d] is empty", ErrInvalidInput, i+1)
			}
		}
	}
	if len(req.CSV) > 320<<10 {
		return fmt.Errorf("%w: csv exceeds size limit", ErrInvalidInput)
	}
	if req.Source == "" && req.Reference == "" && len(req.KillmailIDs) == 0 && len(req.KillmailHashes) == 0 &&
		len(req.References) == 0 && len(req.KillmailPayloads) == 0 && strings.TrimSpace(req.CSV) == "" {
		return fmt.Errorf("%w: import requires a source, reference, killmail ids or payloads/csv", ErrInvalidInput)
	}
	return nil
}

// CreateImportJob validates and enqueues an asynchronous import request.
func (c *Combat) CreateImportJob(ctx context.Context, req ImportJobRequest) (ImportJob, error) {
	if err := validateImportJobRequest(&req, c.maxKillmails()); err != nil {
		return ImportJob{}, err
	}
	if req.Source == "" {
		if len(req.KillmailPayloads) > 0 || strings.TrimSpace(req.CSV) != "" {
			req.Source = "manual"
		} else {
			req.Source = "reference"
		}
	}
	if req.IdempotencyKey != "" {
		sum := sha256.Sum256([]byte(req.IdempotencyKey))
		key := "combat_import_idem_" + hex.EncodeToString(sum[:])
		if existingID, err := c.DB.GetKV(ctx, key); err == nil && existingID != "" {
			if job, err := c.GetImportJob(ctx, existingID); err == nil {
				return job, nil
			}
		}
	}
	requestJSON, err := json.Marshal(req)
	if err != nil {
		return ImportJob{}, err
	}
	if len(requestJSON) > 460<<10 {
		return ImportJob{}, fmt.Errorf("%w: import request is too large", ErrInvalidInput)
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return ImportJob{}, fmt.Errorf("generate job id: %w", err)
	}
	jobID := hex.EncodeToString(raw)
	now := nowStr()
	job := ImportJob{
		JobID:       jobID,
		Source:      req.Source,
		Reference:   req.Reference,
		Status:      "queued",
		Progress:    "queued",
		Warnings:    []string{},
		RequestedAt: now,
		Request:     req,
	}
	_, err = c.DB.exec(ctx, `INSERT INTO combat_import_jobs (job_id, source, reference, status, progress, warnings_json,
		result_battle_id, error, killmail_count, request_json, requester_hash, requested_at, started_at, finished_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		job.JobID, job.Source, job.Reference, job.Status, job.Progress, "[]", 0, "", 0, string(requestJSON), "", now, "", "")
	if err != nil {
		return ImportJob{}, err
	}
	if req.IdempotencyKey != "" {
		sum := sha256.Sum256([]byte(req.IdempotencyKey))
		_ = c.DB.SetKV(ctx, "combat_import_idem_"+hex.EncodeToString(sum[:]), jobID)
	}
	return job, nil
}

// GetImportJob returns one import job or ErrNotFound.
func (c *Combat) GetImportJob(ctx context.Context, jobID string) (ImportJob, error) {
	return getImportJobQR(ctx, c.DB, jobID)
}

func getImportJobQR(ctx context.Context, qr queryRunner, jobID string) (ImportJob, error) {
	job, err := scanImportJob(qr.queryRow(ctx, `SELECT `+importJobCols+` FROM combat_import_jobs WHERE job_id=?`, jobID))
	if errors.Is(err, sql.ErrNoRows) {
		return ImportJob{}, ErrNotFound
	}
	return job, err
}

func listImportJobsQR(ctx context.Context, qr queryRunner, where string, args []any, limit int) ([]ImportJob, error) {
	q := `SELECT ` + importJobCols + ` FROM combat_import_jobs` + where + ` ORDER BY requested_at ASC LIMIT ?`
	a := append(append([]any{}, args...), limit)
	rows, err := qr.query(ctx, q, a...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ImportJob{}
	for rows.Next() {
		j, err := scanImportJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ListPendingImportJobs returns queued jobs oldest first, including parsed
// request JSON for workers.
func (c *Combat) ListPendingImportJobs(ctx context.Context, limit int) ([]ImportJob, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	return listImportJobsQR(ctx, c.DB, ` WHERE status='queued'`, nil, limit)
}

// recentImportJobs returns the most recent jobs newest first.
func (c *Combat) recentImportJobs(ctx context.Context, limit int) ([]ImportJob, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := c.DB.query(ctx, `SELECT `+importJobCols+` FROM combat_import_jobs ORDER BY requested_at DESC, job_id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ImportJob{}
	for rows.Next() {
		j, err := scanImportJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// UpdateImportJob updates a job's staged status, warnings, result and error.
func (c *Combat) UpdateImportJob(ctx context.Context, jobID, status, progress string, warnings []string, resultBattleID int, errMsg string) error {
	return updateImportJobQR(ctx, c.DB, jobID, status, progress, warnings, resultBattleID, errMsg, 0, false)
}

func updateImportJobQR(ctx context.Context, qr queryRunner, jobID, status, progress string, warnings []string, resultBattleID int, errMsg string, killmailCount int, setCount bool) error {
	status = cleanString(status, 32)
	if status == "" {
		return fmt.Errorf("%w: status is required", ErrInvalidInput)
	}
	progress = cleanString(progress, 200)
	if warnings == nil {
		warnings = []string{}
	}
	for i, w := range warnings {
		warnings[i] = cleanString(w, 500)
	}
	warningsJSON, err := json.Marshal(warnings)
	if err != nil {
		return err
	}
	errMsg = cleanString(errMsg, 1000)
	now := nowStr()
	var res sql.Result
	if setCount {
		res, err = qr.exec(ctx, `UPDATE combat_import_jobs SET status=?, progress=?, warnings_json=?, result_battle_id=?, error=?,
			killmail_count=?,
			started_at=CASE WHEN started_at='' AND ? <> 'queued' THEN ? ELSE started_at END,
			finished_at=CASE WHEN ? IN ('completed','failed') THEN ? ELSE finished_at END
			WHERE job_id=?`,
			status, progress, string(warningsJSON), resultBattleID, errMsg, killmailCount,
			status, now, status, now, jobID)
	} else {
		res, err = qr.exec(ctx, `UPDATE combat_import_jobs SET status=?, progress=?, warnings_json=?, result_battle_id=?, error=?,
			started_at=CASE WHEN started_at='' AND ? <> 'queued' THEN ? ELSE started_at END,
			finished_at=CASE WHEN ? IN ('completed','failed') THEN ? ELSE finished_at END
			WHERE job_id=?`,
			status, progress, string(warningsJSON), resultBattleID, errMsg,
			status, now, status, now, jobID)
	}
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetImportJobSource records the resolved import source on a queued job.
func (c *Combat) SetImportJobSource(ctx context.Context, jobID, source string) error {
	source = cleanString(source, 64)
	if source == "" {
		return nil
	}
	res, err := c.DB.exec(ctx, `UPDATE combat_import_jobs SET source=? WHERE job_id=?`, source, jobID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ProcessManualImportJob validates and imports a job whose input is manual
// killmail payloads and/or CSV. Jobs that need ESI or zKillboard fetching fail
// with a descriptive error; the ingestion worker handles those.
func (c *Combat) ProcessManualImportJob(ctx context.Context, jobID string) error {
	job, err := c.GetImportJob(ctx, jobID)
	if err != nil {
		return err
	}
	if job.Status == "completed" {
		return nil
	}
	req := job.Request
	if err := c.UpdateImportJob(ctx, jobID, "parsing", "parsing manual killmails", job.Warnings, 0, ""); err != nil {
		return err
	}
	var kms []KillmailInput
	var warnings []string
	if len(req.KillmailPayloads) > 0 {
		parsed, w, err := parseESIKillmailPayloads(req.KillmailPayloads, c.maxKillmails())
		if err != nil {
			_ = c.UpdateImportJob(ctx, jobID, "failed", "parsing failed", w, 0, err.Error())
			return err
		}
		kms = append(kms, parsed...)
		warnings = append(warnings, w...)
	}
	if strings.TrimSpace(req.CSV) != "" {
		parsed, w, err := parseKillmailCSV(req.CSV, c.maxKillmails()-len(kms))
		if err != nil {
			_ = c.UpdateImportJob(ctx, jobID, "failed", "parsing failed", append(warnings, w...), 0, err.Error())
			return err
		}
		kms = append(kms, parsed...)
		warnings = append(warnings, w...)
	}
	if len(kms) == 0 {
		msg := "no manual killmail payloads or csv provided"
		if req.Source != "" || req.Reference != "" || len(req.References) > 0 || len(req.KillmailIDs) > 0 || len(req.KillmailHashes) > 0 {
			msg = "reference imports require the ingestion worker; provide killmail_payloads or csv for manual import"
		}
		err := fmt.Errorf("%w: %s", ErrInvalidInput, msg)
		_ = c.UpdateImportJob(ctx, jobID, "failed", "unsupported manual input", warnings, 0, msg)
		return err
	}
	if len(req.KillmailIDs) > 0 || len(req.KillmailHashes) > 0 || len(req.References) > 0 {
		warnings = append(warnings, "reference ids in a manual import require the ingestion worker and were ignored")
	}
	if err := c.UpdateImportJob(ctx, jobID, "valuing", fmt.Sprintf("valuing %d killmails", len(kms)), warnings, 0, ""); err != nil {
		return err
	}
	source := cleanString(req.Source, 64)
	if source == "" {
		source = "manual"
	}
	title := cleanString(req.Title, 200)
	scope, _ := validCombatScope(req.Scope)
	prov := map[string]any{
		"job_id":    jobID,
		"reference": cleanString(req.Reference, 500),
	}
	if len(req.References) > 0 {
		refs := make([]string, 0, len(req.References))
		for _, r := range req.References {
			refs = append(refs, cleanString(r, 500))
		}
		prov["references"] = refs
	}
	if req.StartedAt != "" {
		prov["requested_started_at"] = cleanString(req.StartedAt, 40)
	}
	if req.EndedAt != "" {
		prov["requested_ended_at"] = cleanString(req.EndedAt, 40)
	}
	res, err := c.ImportKillmails(ctx, ImportRequest{
		Source:         source,
		SourceID:       cleanString(req.Reference, 500),
		SourceURL:      cleanString(req.SourceURL, 500),
		Title:          title,
		Scope:          scope,
		ExplicitBattle: req.Group,
		Killmails:      kms,
		Provenance:     prov,
		RawRef:         jobID,
	})
	if err != nil {
		warnings = append(warnings, err.Error())
		_ = updateImportJobQR(ctx, c.DB, jobID, "failed", "import failed", warnings, 0, err.Error(), 0, true)
		return err
	}
	warnings = append(warnings, res.Warnings...)
	battleID := 0
	if len(res.BattleIDs) > 0 {
		battleID = res.BattleIDs[0]
	}
	progress := fmt.Sprintf("completed: %d killmails, %d new, %d battle(s)", res.KillmailCount, res.NewKillmails, len(res.BattleIDs))
	return updateImportJobQR(ctx, c.DB, jobID, "completed", progress, warnings, battleID, "", res.KillmailCount, true)
}

// SaveRawPayload stores a gzip+base64 compressed raw provider payload with an
// expiry for later audit/debugging.
func (c *Combat) SaveRawPayload(ctx context.Context, source, ref, sha string, body []byte, expiresAt time.Time) error {
	if len(body) > 8<<20 {
		return fmt.Errorf("%w: raw payload exceeds 8 MiB", ErrInvalidInput)
	}
	source = cleanString(source, 64)
	if source == "" {
		source = "manual"
	}
	ref = cleanString(ref, 500)
	sum := strings.ToLower(strings.TrimSpace(sha))
	if sum == "" {
		h := sha256.Sum256(body)
		sum = hex.EncodeToString(h[:])
	}
	sum = TruncateUTF8(sum, 64)
	now := time.Now().UTC()
	if expiresAt.IsZero() {
		expiresAt = now.AddDate(0, 0, 90)
	}
	expiresAt = expiresAt.UTC()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(body); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	b64 := base64.StdEncoding.EncodeToString(buf.Bytes())
	_, err := c.DB.exec(ctx, `INSERT INTO combat_raw_payloads (source, ref, sha256, size_bytes, body_b64, created_at, expires_at)
		VALUES (?,?,?,?,?,?,?)`,
		source, ref, sum, len(body), b64, now.Format(time.RFC3339), expiresAt.Format(time.RFC3339))
	return err
}

// PruneCombatRawPayloads removes expired raw payloads and finished import jobs
// older than seven days.
func (c *Combat) PruneCombatRawPayloads(ctx context.Context, now time.Time) error {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	if _, err := c.DB.exec(ctx, `DELETE FROM combat_raw_payloads WHERE expires_at <= ?`, now.Format(time.RFC3339)); err != nil {
		return err
	}
	cutoff := now.AddDate(0, 0, -7).Format(time.RFC3339)
	_, err := c.DB.exec(ctx, `DELETE FROM combat_import_jobs WHERE status IN ('completed','failed') AND finished_at <> '' AND finished_at < ?`, cutoff)
	return err
}

// ---------------------------------------------------------------------------
// Manual payload / CSV parsing

type esiKillmail struct {
	KillmailID    int64         `json:"killmail_id"`
	KillmailHash  string        `json:"killmail_hash"`
	Hash          string        `json:"hash"`
	KillmailTime  string        `json:"killmail_time"`
	SolarSystemID int           `json:"solar_system_id"`
	Victim        esiVictim     `json:"victim"`
	Attackers     []esiAttacker `json:"attackers"`
}

type esiVictim struct {
	CharacterID   int64     `json:"character_id"`
	CorporationID int64     `json:"corporation_id"`
	AllianceID    int64     `json:"alliance_id"`
	ShipTypeID    int       `json:"ship_type_id"`
	Items         []esiItem `json:"items"`
	DamageTaken   int64     `json:"damage_taken"`
}

type esiItem struct {
	ItemTypeID        int `json:"item_type_id"`
	QuantityDestroyed int `json:"quantity_destroyed"`
	QuantityDropped   int `json:"quantity_dropped"`
	Flag              int `json:"flag"`
	Singleton         int `json:"singleton"`
}

type esiAttacker struct {
	CharacterID    int64   `json:"character_id"`
	CorporationID  int64   `json:"corporation_id"`
	AllianceID     int64   `json:"alliance_id"`
	ShipTypeID     int     `json:"ship_type_id"`
	WeaponTypeID   int     `json:"weapon_type_id"`
	DamageDone     int64   `json:"damage_done"`
	FinalBlow      bool    `json:"final_blow"`
	SecurityStatus float64 `json:"security_status"`
}

func parseCombatTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("missing time")
	}
	layouts := []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05"}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid time %q", TruncateUTF8(s, 40))
}

func parseESIKillmailPayloads(payloads []json.RawMessage, max int) ([]KillmailInput, []string, error) {
	if len(payloads) > max {
		return nil, nil, fmt.Errorf("%w: import exceeds maximum of %d killmails", ErrInvalidInput, max)
	}
	warnings := []string{}
	seen := map[int64]bool{}
	out := make([]KillmailInput, 0, len(payloads))
	for i, raw := range payloads {
		if len(raw) == 0 {
			return nil, warnings, fmt.Errorf("%w: killmail payload %d is empty", ErrInvalidInput, i+1)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		var k esiKillmail
		if err := dec.Decode(&k); err != nil {
			return nil, warnings, fmt.Errorf("%w: killmail payload %d: invalid JSON: %v", ErrInvalidInput, i+1, err)
		}
		if err := dec.Decode(&struct{}{}); err != io.EOF {
			return nil, warnings, fmt.Errorf("%w: killmail payload %d: trailing data", ErrInvalidInput, i+1)
		}
		if k.KillmailID <= 0 {
			return nil, warnings, fmt.Errorf("%w: killmail payload %d: missing or invalid killmail_id", ErrInvalidInput, i+1)
		}
		if seen[k.KillmailID] {
			warnings = append(warnings, fmt.Sprintf("duplicate killmail_id %d ignored", k.KillmailID))
			continue
		}
		seen[k.KillmailID] = true
		t, err := parseCombatTime(k.KillmailTime)
		if err != nil {
			return nil, warnings, fmt.Errorf("%w: killmail %d: %v", ErrInvalidInput, k.KillmailID, err)
		}
		if k.SolarSystemID <= 0 {
			return nil, warnings, fmt.Errorf("%w: killmail %d: missing solar_system_id", ErrInvalidInput, k.KillmailID)
		}
		if k.Victim.ShipTypeID <= 0 {
			return nil, warnings, fmt.Errorf("%w: killmail %d: missing victim ship_type_id", ErrInvalidInput, k.KillmailID)
		}
		hash := strings.TrimSpace(k.KillmailHash)
		if hash == "" {
			hash = strings.TrimSpace(k.Hash)
		}
		attackers := k.Attackers
		if len(attackers) > combatMaxAttackersPerKill {
			warnings = append(warnings, fmt.Sprintf("killmail %d: attacker list truncated to %d", k.KillmailID, combatMaxAttackersPerKill))
			attackers = attackers[:combatMaxAttackersPerKill]
		}
		attackersOut := make([]AttackerInput, 0, len(attackers))
		for _, a := range attackers {
			attackersOut = append(attackersOut, AttackerInput{
				CharacterID:    a.CharacterID,
				CorporationID:  a.CorporationID,
				AllianceID:     a.AllianceID,
				ShipTypeID:     a.ShipTypeID,
				WeaponTypeID:   a.WeaponTypeID,
				DamageDone:     a.DamageDone,
				FinalBlow:      a.FinalBlow,
				SecurityStatus: a.SecurityStatus,
			})
		}
		items := k.Victim.Items
		if len(items) > combatMaxItemsPerKill {
			warnings = append(warnings, fmt.Sprintf("killmail %d: item list truncated to %d", k.KillmailID, combatMaxItemsPerKill))
			items = items[:combatMaxItemsPerKill]
		}
		itemsOut := make([]ItemInput, 0, len(items))
		for _, it := range items {
			if it.ItemTypeID <= 0 {
				continue
			}
			itD, itDrop := it.QuantityDestroyed, it.QuantityDropped
			if itD < 0 {
				itD = 0
			}
			if itDrop < 0 {
				itDrop = 0
			}
			itemsOut = append(itemsOut, ItemInput{
				ItemTypeID:        it.ItemTypeID,
				QuantityDestroyed: itD,
				QuantityDropped:   itDrop,
				Flag:              it.Flag,
				Singleton:         it.Singleton != 0,
			})
		}
		out = append(out, KillmailInput{
			KillmailID:          k.KillmailID,
			Hash:                TruncateUTF8(hash, 128),
			OccurredAt:          t,
			SystemID:            k.SolarSystemID,
			VictimCharacterID:   k.Victim.CharacterID,
			VictimCorporationID: k.Victim.CorporationID,
			VictimAllianceID:    k.Victim.AllianceID,
			VictimShipTypeID:    k.Victim.ShipTypeID,
			Attackers:           attackersOut,
			Items:               itemsOut,
			Source:              "manual-payload",
		})
	}
	return out, warnings, nil
}

func parseKillmailCSV(text string, max int) ([]KillmailInput, []string, error) {
	warnings := []string{}
	if max <= 0 {
		return nil, warnings, fmt.Errorf("%w: import exceeds maximum killmails", ErrInvalidInput)
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, "\ufeff")))
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	header, err := r.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, warnings, nil
		}
		return nil, warnings, fmt.Errorf("%w: invalid csv: %v", ErrInvalidInput, err)
	}
	cols := map[string]int{}
	for i, h := range header {
		cols[strings.ToLower(strings.TrimSpace(h))] = i
	}
	col := func(name string) int {
		if i, ok := cols[name]; ok {
			return i
		}
		return -1
	}
	firstCol := func(names ...string) int {
		for _, n := range names {
			if i := col(n); i >= 0 {
				return i
			}
		}
		return -1
	}
	at := func(rec []string, i int) string {
		if i < 0 || i >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[i])
	}
	idCol := col("killmail_id")
	timeCol := firstCol("occurred_at", "killmail_time", "time")
	sysCol := firstCol("system_id", "solar_system_id")
	shipCol := col("victim_ship_type_id")
	if idCol < 0 || timeCol < 0 || sysCol < 0 || shipCol < 0 {
		return nil, warnings, fmt.Errorf("%w: csv requires killmail_id, occurred_at, system_id and victim_ship_type_id columns", ErrInvalidInput)
	}
	hashCol := firstCol("killmail_hash", "hash")
	regionCol := col("region_id")
	vCharCol := col("victim_character_id")
	vCorpCol := col("victim_corporation_id")
	vAllCol := col("victim_alliance_id")
	itemsCol := col("items_json")
	attackersCol := col("attackers_json")
	out := []KillmailInput{}
	seen := map[int64]bool{}
	line := 1
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		line++
		if err != nil {
			return nil, warnings, fmt.Errorf("%w: csv line %d: %v", ErrInvalidInput, line, err)
		}
		if len(rec) == 0 || strings.TrimSpace(strings.Join(rec, "")) == "" {
			continue
		}
		id, err := strconv.ParseInt(at(rec, idCol), 10, 64)
		if err != nil || id <= 0 {
			return nil, warnings, fmt.Errorf("%w: csv line %d: invalid killmail_id", ErrInvalidInput, line)
		}
		if seen[id] {
			warnings = append(warnings, fmt.Sprintf("duplicate killmail_id %d ignored", id))
			continue
		}
		if len(out) >= max {
			return nil, warnings, fmt.Errorf("%w: csv exceeds maximum of %d killmails", ErrInvalidInput, max)
		}
		seen[id] = true
		t, err := parseCombatTime(at(rec, timeCol))
		if err != nil {
			return nil, warnings, fmt.Errorf("%w: csv line %d: %v", ErrInvalidInput, line, err)
		}
		sysID, err := strconv.Atoi(at(rec, sysCol))
		if err != nil || sysID <= 0 {
			return nil, warnings, fmt.Errorf("%w: csv line %d: invalid system_id", ErrInvalidInput, line)
		}
		shipID, err := strconv.Atoi(at(rec, shipCol))
		if err != nil || shipID <= 0 {
			return nil, warnings, fmt.Errorf("%w: csv line %d: invalid victim_ship_type_id", ErrInvalidInput, line)
		}
		parseOptInt := func(i int, name string) (int64, error) {
			raw := at(rec, i)
			if raw == "" {
				return 0, nil
			}
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 {
				return 0, fmt.Errorf("%w: csv line %d: invalid %s", ErrInvalidInput, line, name)
			}
			return v, nil
		}
		regionID, err := parseOptInt(regionCol, "region_id")
		if err != nil {
			return nil, warnings, err
		}
		vChar, err := parseOptInt(vCharCol, "victim_character_id")
		if err != nil {
			return nil, warnings, err
		}
		vCorp, err := parseOptInt(vCorpCol, "victim_corporation_id")
		if err != nil {
			return nil, warnings, err
		}
		vAll, err := parseOptInt(vAllCol, "victim_alliance_id")
		if err != nil {
			return nil, warnings, err
		}
		km := KillmailInput{
			KillmailID:          id,
			Hash:                TruncateUTF8(at(rec, hashCol), 128),
			OccurredAt:          t,
			SystemID:            sysID,
			RegionID:            int(regionID),
			VictimCharacterID:   vChar,
			VictimCorporationID: vCorp,
			VictimAllianceID:    vAll,
			VictimShipTypeID:    shipID,
			Source:              "manual-csv",
		}
		if raw := at(rec, itemsCol); raw != "" {
			if err := json.Unmarshal([]byte(raw), &km.Items); err != nil {
				return nil, warnings, fmt.Errorf("%w: csv line %d: invalid items_json: %v", ErrInvalidInput, line, err)
			}
		}
		if raw := at(rec, attackersCol); raw != "" {
			if err := json.Unmarshal([]byte(raw), &km.Attackers); err != nil {
				return nil, warnings, fmt.Errorf("%w: csv line %d: invalid attackers_json: %v", ErrInvalidInput, line, err)
			}
		}
		out = append(out, km)
	}
	return out, warnings, nil
}

// ---------------------------------------------------------------------------
// Type metadata, classification, names and insurance

type combatTypeMeta struct {
	TypeID        int
	Name          string
	GroupName     string
	CategoryName  string
	CategoryID    int
	BasePrice     float64
	AveragePrice  float64
	AdjustedPrice float64
}

func loadTypeMeta(ctx context.Context, qr queryRunner, ids []int) (map[int]combatTypeMeta, error) {
	out := map[int]combatTypeMeta{}
	uniq := map[int]bool{}
	list := make([]int, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !uniq[id] {
			uniq[id] = true
			list = append(list, id)
		}
	}
	sort.Ints(list)
	for start := 0; start < len(list); start += 500 {
		chunk := list[start:min(start+500, len(list))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := qr.query(ctx, `SELECT type_id, name, COALESCE(group_name,''), COALESCE(category_name,''), COALESCE(category_id,0),
			COALESCE(base_price,0) FROM sde_types WHERE type_id IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var m combatTypeMeta
			if err := rows.Scan(&m.TypeID, &m.Name, &m.GroupName, &m.CategoryName, &m.CategoryID, &m.BasePrice); err != nil {
				rows.Close()
				return nil, err
			}
			m.Name = cleanString(m.Name, 200)
			out[m.TypeID] = m
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		rows, err = qr.query(ctx, `SELECT type_id, name, COALESCE(average_price,0), COALESCE(adjusted_price,0)
			FROM types WHERE type_id IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int
			var name string
			var avg, adj float64
			if err := rows.Scan(&id, &name, &avg, &adj); err != nil {
				rows.Close()
				return nil, err
			}
			m := out[id]
			m.TypeID = id
			if m.Name == "" {
				m.Name = cleanString(name, 200)
			}
			m.AveragePrice = avg
			m.AdjustedPrice = adj
			out[id] = m
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ClassifyShipClass maps SDE category/group metadata to a combat hull class.
func ClassifyShipClass(categoryID int, categoryName, groupName string) string {
	cat := strings.ToLower(strings.TrimSpace(categoryName))
	grp := strings.ToLower(strings.TrimSpace(groupName))
	switch categoryID {
	case 65, 66, 40, 46:
		return "structure"
	}
	if strings.Contains(cat, "structure") || strings.Contains(cat, "deployable") || strings.Contains(cat, "sovereignty") ||
		strings.Contains(grp, "structure") || strings.Contains(grp, "deployable") || strings.Contains(grp, "sovereignty") {
		return "structure"
	}
	switch grp {
	case "titan", "supercarrier":
		return "supercapital"
	case "dreadnought", "lancer dreadnought", "carrier", "command carrier", "force auxiliary", "capital industrial ship":
		return "capital"
	case "freighter", "jump freighter":
		return "freighter"
	case "hauler", "exhumer", "mining barge", "industrial command ship", "deep space transport", "blockade runner":
		return "industrial"
	case "battleship":
		return "battleship"
	case "battlecruiser":
		return "battlecruiser"
	case "cruiser":
		return "cruiser"
	case "destroyer":
		return "destroyer"
	case "frigate":
		return "frigate"
	}
	return "other"
}

// combatTypeName returns the display name for a type, falling back to #id.
func combatTypeName(meta map[int]combatTypeMeta, id int) string {
	if m, ok := meta[id]; ok && m.Name != "" {
		return m.Name
	}
	if id <= 0 {
		return ""
	}
	return fmt.Sprintf("#%d", id)
}

// combatShipClass returns the hull class for a victim ship type.
func combatShipClass(meta map[int]combatTypeMeta, id int) string {
	if m, ok := meta[id]; ok {
		return ClassifyShipClass(m.CategoryID, m.CategoryName, m.GroupName)
	}
	return "other"
}

func resolveCombatNames(ctx context.Context, qr queryRunner, ids []int64, extra map[int]string) (map[int64]string, error) {
	out := map[int64]string{}
	uniq := map[int64]bool{}
	list := make([]int64, 0, len(ids)+len(extra))
	add := func(id int64) {
		if id > 0 && !uniq[id] {
			uniq[id] = true
			list = append(list, id)
		}
	}
	for _, id := range ids {
		add(id)
	}
	for id := range extra {
		if id > 0 {
			add(int64(id))
		}
	}
	for id := range extra {
		if id > 0 {
			if n := cleanString(extra[id], 200); n != "" {
				out[int64(id)] = n
			}
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i] < list[j] })
	for start := 0; start < len(list); start += 500 {
		chunk := list[start:min(start+500, len(list))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := qr.query(ctx, `SELECT id, name FROM eve_names WHERE id IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return nil, err
			}
			if out[id] == "" {
				out[id] = cleanString(name, 200)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func loadSolarSystemsQR(ctx context.Context, qr queryRunner, ids []int) (map[int]SolarSystem, error) {
	out := map[int]SolarSystem{}
	uniq := map[int]bool{}
	list := make([]int, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !uniq[id] {
			uniq[id] = true
			list = append(list, id)
		}
	}
	sort.Ints(list)
	for start := 0; start < len(list); start += 500 {
		chunk := list[start:min(start+500, len(list))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := qr.query(ctx, `SELECT system_id, name, region_id, security, security_band, COALESCE(constellation,'')
			FROM solar_systems WHERE system_id IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var s SolarSystem
			if err := rows.Scan(&s.SystemID, &s.Name, &s.RegionID, &s.Security, &s.SecurityBand, &s.Constellation); err != nil {
				rows.Close()
				return nil, err
			}
			out[s.SystemID] = s
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func loadRegionNamesQR(ctx context.Context, qr queryRunner, ids []int) (map[int]string, error) {
	out := map[int]string{}
	uniq := map[int]bool{}
	list := make([]int, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !uniq[id] {
			uniq[id] = true
			list = append(list, id)
		}
	}
	for start := 0; start < len(list); start += 500 {
		chunk := list[start:min(start+500, len(list))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := qr.query(ctx, `SELECT region_id, name FROM regions WHERE region_id IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = cleanString(name, 200)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func regionIDByName(ctx context.Context, qr queryRunner) (map[string]int, error) {
	rows, err := qr.query(ctx, `SELECT region_id, name FROM regions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[strings.TrimSpace(name)] = id
	}
	return out, rows.Err()
}

// UpsertInsurancePrices stores ESI /insurance/prices/ rows. Levels are stored
// lowercase (basic, standard, bronze, silver, gold, platinum).
func (c *Combat) UpsertInsurancePrices(ctx context.Context, prices []InsurancePrice, fetchedAt time.Time) error {
	if fetchedAt.IsZero() {
		fetchedAt = time.Now().UTC()
	}
	stamp := fetchedAt.UTC().Format(time.RFC3339)
	tx, err := c.DB.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, c.DB.rebind(`INSERT INTO insurance_prices (type_id, level, cost, payout, fetched_at)
		VALUES (?,?,?,?,?)
		ON CONFLICT (type_id, level) DO UPDATE SET cost=excluded.cost, payout=excluded.payout, fetched_at=excluded.fetched_at`))
	if err != nil {
		return err
	}
	defer stmt.Close()
	n := 0
	for _, p := range prices {
		level := strings.ToLower(strings.TrimSpace(p.Level))
		if p.TypeID <= 0 || level == "" || len(level) > 32 {
			continue
		}
		if p.Cost < 0 {
			p.Cost = 0
		}
		if p.Payout < 0 {
			p.Payout = 0
		}
		if _, err := stmt.ExecContext(ctx, p.TypeID, level, p.Cost, p.Payout, stamp); err != nil {
			return err
		}
		n++
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_ = n
	return nil
}

func insuranceStatusQR(ctx context.Context, qr queryRunner) (int, string, error) {
	var types int
	var fetched string
	err := qr.queryRow(ctx, `SELECT COUNT(DISTINCT type_id), COALESCE(MAX(fetched_at),'') FROM insurance_prices`).Scan(&types, &fetched)
	return types, fetched, err
}
