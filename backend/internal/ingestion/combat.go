package ingestion

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"eden-index/internal/service"
)

const (
	combatDefaultRefreshDays      = 45
	combatDefaultRefreshLimit     = 50
	combatDefaultRawRetentionDays = 30
	combatDefaultMaxKillmails     = 2000
	combatMaxZkillResolutionReqs  = 250
	combatMaxNameResolutionIDs    = 5000
	combatNameBatchSize           = 1000
	combatFetchWorkers            = 6
	combatRawPayloadLimit         = 8 << 20
	combatJobTimeout              = 5 * time.Minute
	combatMaxErrorLength          = 500

	combatSourceESI          = "esi"
	combatSourceZkill        = "zkill"
	combatSourceZkillRelated = "zkill-related"
	combatSourceBare         = "bare"
)

var numericRefPattern = regexp.MustCompile(`^\d+$`)
var zkillTimestampPattern = regexp.MustCompile(`^\d{12}$`)

type CombatOptions struct {
	MaxKillmails     int
	RefreshDays      int
	RefreshLimit     int
	RawRetentionDays int
	NameBatchLimit   int
}

type CombatImporter struct {
	DB     *service.Database
	ESI    *ESIClient
	Zkill  *ZkillClient
	Combat *service.Combat
	Opt    CombatOptions
}

func NewCombatImporter(db *service.Database, esi *ESIClient, zk *ZkillClient, opt CombatOptions) *CombatImporter {
	return newCombatImporter(service.SingleStore(db), esi, zk, opt)
}

func NewCombatImporterWithStores(stores *service.Stores, esi *ESIClient, zk *ZkillClient, opt CombatOptions) *CombatImporter {
	return newCombatImporter(stores, esi, zk, opt)
}

func newCombatImporter(stores *service.Stores, esi *ESIClient, zk *ZkillClient, opt CombatOptions) *CombatImporter {
	if stores == nil {
		stores = &service.Stores{}
	}
	ci := &CombatImporter{DB: stores.Combat, ESI: esi, Zkill: zk, Opt: opt}
	if stores.Combat != nil || stores.Market != nil {
		ci.Combat = service.NewCombatWithStores(stores)
	}
	if ci.Combat != nil && opt.MaxKillmails > 0 {
		ci.Combat.MaxKillmailsPerJob = opt.MaxKillmails
	}
	return ci
}

func (ci *CombatImporter) maxKillmails() int {
	if ci != nil && ci.Opt.MaxKillmails > 0 {
		return ci.Opt.MaxKillmails
	}
	if ci != nil && ci.Combat != nil && ci.Combat.MaxKillmailsPerJob > 0 {
		return ci.Combat.MaxKillmailsPerJob
	}
	return combatDefaultMaxKillmails
}

func (ci *CombatImporter) refreshDays() int {
	if ci != nil && ci.Opt.RefreshDays > 0 {
		return ci.Opt.RefreshDays
	}
	return combatDefaultRefreshDays
}

func (ci *CombatImporter) refreshLimit() int {
	if ci != nil && ci.Opt.RefreshLimit > 0 {
		return ci.Opt.RefreshLimit
	}
	return combatDefaultRefreshLimit
}

func (ci *CombatImporter) rawRetentionDays() int {
	if ci != nil && ci.Opt.RawRetentionDays > 0 {
		return ci.Opt.RawRetentionDays
	}
	return combatDefaultRawRetentionDays
}

type zkillKillRef struct {
	KillmailID int64
	Hash       string
}

type zkillEntry struct {
	KillmailID   int64  `json:"killmail_id"`
	KillID       int64  `json:"killID"`
	Hash         string `json:"hash"`
	KillmailHash string `json:"killmail_hash"`
	Zkb          struct {
		Hash string `json:"hash"`
	} `json:"zkb"`
}

func (e zkillEntry) ref() zkillKillRef {
	h := strings.TrimSpace(e.Zkb.Hash)
	if h == "" {
		h = strings.TrimSpace(e.Hash)
	}
	if h == "" {
		h = strings.TrimSpace(e.KillmailHash)
	}
	id := e.KillmailID
	if id == 0 {
		id = e.KillID
	}
	return zkillKillRef{KillmailID: id, Hash: h}
}

func parseZkillKillmailRefs(body []byte, wantID int64) ([]zkillKillRef, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	refs := []zkillKillRef{}
	var walk func(raw json.RawMessage) error
	walk = func(raw json.RawMessage) error {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			return nil
		}
		switch raw[0] {
		case '[':
			var items []json.RawMessage
			if err := json.Unmarshal(raw, &items); err != nil {
				return err
			}
			for _, item := range items {
				if err := walk(item); err != nil {
					return err
				}
			}
			return nil
		case '{':
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(raw, &obj); err != nil {
				return err
			}
			for _, key := range []string{"killmails", "killmail"} {
				if nested, ok := obj[key]; ok {
					if err := walk(nested); err != nil {
						return err
					}
				}
			}
			var entry zkillEntry
			if err := json.Unmarshal(raw, &entry); err == nil {
				r := entry.ref()
				if r.KillmailID != 0 || r.Hash != "" {
					refs = append(refs, r)
				}
			}
			return nil
		default:
			return errors.New("unexpected response")
		}
	}
	if err := walk(trimmed); err != nil {
		return nil, errors.New("invalid JSON response")
	}
	if wantID > 0 {
		matching := make([]zkillKillRef, 0, 1)
		for _, r := range refs {
			if r.KillmailID == wantID {
				matching = append(matching, r)
			}
		}
		if len(matching) == 0 {
			if len(refs) == 1 && refs[0].KillmailID == 0 && refs[0].Hash != "" {
				r := refs[0]
				r.KillmailID = wantID
				return []zkillKillRef{r}, nil
			}
			if len(refs) > 0 {
				return nil, errors.New("killmail_id mismatch")
			}
			return nil, errors.New("no killmail data")
		}
		return matching, nil
	}
	return refs, nil
}

func (c *ZkillClient) killmailHash(ctx context.Context, id int64) (string, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = defaultZkillBase
	}
	endpoint := fmt.Sprintf("%s/killID/%d/", base, id)
	status, body, err := c.fetchZkill(ctx, endpoint)
	if err != nil {
		return "", fmt.Errorf("zkillboard kill %d: %w", id, err)
	}
	if status == http.StatusNotFound {
		return "", fmt.Errorf("zkillboard kill %d: not found", id)
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("zkillboard kill %d: returned %d", id, status)
	}
	refs, err := parseZkillKillmailRefs(body, id)
	if err != nil {
		return "", fmt.Errorf("zkillboard kill %d: %v", id, err)
	}
	if len(refs) == 0 || strings.TrimSpace(refs[0].Hash) == "" {
		return "", fmt.Errorf("zkillboard kill %d: no hash returned", id)
	}
	hash := strings.TrimSpace(refs[0].Hash)
	if !validKillmailHash(hash) {
		return "", fmt.Errorf("zkillboard kill %d: invalid hash returned", id)
	}
	return hash, nil
}

// parseZkillRelatedRefs extracts killmail ids and hashes from a zKillboard
// related response. The live related endpoint returns a nested summary object
// (summary.teamA.kills / summary.teamB.kills) whose entries use killID plus
// zkb.hash, while older/simplified responses use flat arrays of
// {killmail_id, zkb.hash} objects. Both shapes are accepted.
func parseZkillRelatedRefs(body []byte) ([]zkillKillRef, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if !json.Valid(trimmed) {
		return nil, errors.New("invalid JSON response")
	}
	found := map[int64]string{}
	add := func(id int64, hash string) {
		hash = strings.TrimSpace(hash)
		if id <= 0 || !validKillmailHash(hash) {
			return
		}
		if cur, ok := found[id]; !ok || hash < cur {
			found[id] = hash
		}
	}
	type relatedTeam struct {
		Kills map[string]zkillEntry `json:"kills"`
	}
	var structured struct {
		Summary *struct {
			TeamA    relatedTeam     `json:"teamA"`
			TeamB    relatedTeam     `json:"teamB"`
			Excluded json.RawMessage `json:"excluded"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(trimmed, &structured); err == nil && structured.Summary != nil {
		for _, team := range []relatedTeam{structured.Summary.TeamA, structured.Summary.TeamB} {
			for key, entry := range team.Kills {
				r := entry.ref()
				id := r.KillmailID
				if id == 0 {
					if n, err := strconv.ParseInt(strings.TrimSpace(key), 10, 64); err == nil {
						id = n
					}
				}
				add(id, r.Hash)
			}
		}
		if ex := bytes.TrimSpace(structured.Summary.Excluded); len(ex) > 0 && !bytes.Equal(ex, []byte("null")) && !bytes.Equal(ex, []byte("[]")) {
			if err := collectZkillRefsGeneric(ex, 0, add); err != nil {
				return nil, errors.New("invalid JSON response")
			}
		}
	}
	if len(found) == 0 {
		if err := collectZkillRefsGeneric(trimmed, 0, add); err != nil {
			return nil, errors.New("invalid JSON response")
		}
	}
	ids := make([]int64, 0, len(found))
	for id := range found {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]zkillKillRef, 0, len(ids))
	for _, id := range ids {
		out = append(out, zkillKillRef{KillmailID: id, Hash: found[id]})
	}
	return out, nil
}

func collectZkillRefsGeneric(raw json.RawMessage, hintID int64, add func(int64, string)) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	switch raw[0] {
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return err
		}
		for _, item := range items {
			if err := collectZkillRefsGeneric(item, 0, add); err != nil {
				return err
			}
		}
		return nil
	case '{':
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return err
		}
		var entry zkillEntry
		if err := json.Unmarshal(raw, &entry); err == nil {
			r := entry.ref()
			id := r.KillmailID
			if id == 0 {
				id = hintID
			}
			add(id, r.Hash)
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			childHint := int64(0)
			if n, err := strconv.ParseInt(strings.TrimSpace(k), 10, 64); err == nil && n > 0 {
				childHint = n
			}
			if err := collectZkillRefsGeneric(obj[k], childHint, add); err != nil {
				return err
			}
		}
		return nil
	default:
		return nil
	}
}

func zkillRelatedIncomplete(body []byte) bool {
	var envelope struct {
		Complete *bool `json:"complete"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return false
	}
	return envelope.Complete != nil && !*envelope.Complete
}

func (c *ZkillClient) relatedRefs(ctx context.Context, systemID int, timestamp string) ([]zkillKillRef, []byte, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = defaultZkillBase
	}
	endpoint := fmt.Sprintf("%s/related/%d/%s/", base, systemID, timestamp)
	var status int
	var body []byte
	var err error
	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		url := endpoint
		if attempt > 0 {
			sep := "?"
			if strings.Contains(endpoint, "?") {
				sep = "&"
			}
			url = fmt.Sprintf("%s%snocache=%d", endpoint, sep, time.Now().UnixNano())
		}
		status, body, err = c.fetchZkill(ctx, url)
		if err != nil {
			return nil, nil, fmt.Errorf("zkillboard related %d/%s: %w", systemID, timestamp, err)
		}
		if status == http.StatusNotFound {
			return nil, nil, fmt.Errorf("zkillboard related %d/%s: not found", systemID, timestamp)
		}
		if status != http.StatusOK {
			return nil, nil, fmt.Errorf("zkillboard related %d/%s: returned %d", systemID, timestamp, status)
		}
		if !zkillRelatedIncomplete(body) {
			break
		}
		if attempt == maxAttempts-1 {
			return nil, nil, fmt.Errorf("zkillboard related %d/%s: report incomplete on zkillboard (complete=false); try again shortly", systemID, timestamp)
		}
	}
	refs, err := parseZkillRelatedRefs(body)
	if err != nil {
		return nil, nil, fmt.Errorf("zkillboard related %d/%s: %v", systemID, timestamp, err)
	}
	out := make([]zkillKillRef, 0, len(refs))
	for _, r := range refs {
		hash := strings.TrimSpace(r.Hash)
		if r.KillmailID <= 0 || !validKillmailHash(hash) {
			continue
		}
		out = append(out, zkillKillRef{KillmailID: r.KillmailID, Hash: hash})
	}
	return out, body, nil
}

type refSpec struct {
	ID        int64
	Hash      string
	Kind      string
	SourceURL string
}

type relatedReportSpec struct {
	SystemID     int
	Timestamp    string
	CanonicalURL string
}

type resolvedRef struct {
	ID        int64
	Hash      string
	Label     string
	SourceURL string
}

type parsedReference struct {
	Ref     *refSpec
	Related *relatedReportSpec
}

func splitReferenceText(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func splitPathSegments(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	raw := strings.Split(p, "/")
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func canonicalESIKillmailURL(id int64, hash string) string {
	return fmt.Sprintf("https://esi.evetech.net/latest/killmails/%d/%s/", id, hash)
}

func canonicalZkillKillURL(id int64) string {
	return fmt.Sprintf("https://zkillboard.com/kill/%d/", id)
}

func (ci *CombatImporter) esiHostAllowed(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	if host == "esi.evetech.net" {
		return true
	}
	if ci == nil || ci.ESI == nil {
		return false
	}
	u, err := url.Parse(ci.ESI.base)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, host)
}

func parsePositiveID(s string) (int64, error) {
	if !numericRefPattern.MatchString(s) {
		return 0, errors.New("invalid numeric id")
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid numeric id")
	}
	return id, nil
}

func (ci *CombatImporter) parseReferenceToken(token string) (parsedReference, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return parsedReference{}, errors.New("empty reference")
	}
	if strings.Contains(token, "://") {
		return ci.parseReferenceURL(token)
	}
	if strings.Count(token, ":") == 1 {
		parts := strings.SplitN(token, ":", 2)
		if numericRefPattern.MatchString(parts[0]) {
			id, err := parsePositiveID(parts[0])
			if err != nil {
				return parsedReference{}, errors.New("invalid killmail id")
			}
			hash := strings.TrimSpace(parts[1])
			if !validKillmailHash(hash) {
				return parsedReference{}, errors.New("invalid killmail hash")
			}
			return parsedReference{Ref: &refSpec{
				ID: id, Hash: hash, Kind: combatSourceESI, SourceURL: canonicalESIKillmailURL(id, hash),
			}}, nil
		}
	}
	if numericRefPattern.MatchString(token) {
		id, err := parsePositiveID(token)
		if err != nil {
			return parsedReference{}, errors.New("invalid killmail id")
		}
		return parsedReference{Ref: &refSpec{ID: id, Kind: combatSourceBare}}, nil
	}
	return parsedReference{}, errors.New("unsupported reference format")
}

func (ci *CombatImporter) parseReferenceURL(raw string) (parsedReference, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return parsedReference{}, errors.New("invalid reference URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return parsedReference{}, fmt.Errorf("unsupported reference URL scheme %q", scheme)
	}
	host := strings.ToLower(u.Host)
	if host == "zkillboard.com" || host == "www.zkillboard.com" {
		return parseZkillURL(u)
	}
	if ci.esiHostAllowed(host) {
		return parseESIURL(u)
	}
	return parsedReference{}, fmt.Errorf("unsupported reference host %q", host)
}

func parseESIURL(u *url.URL) (parsedReference, error) {
	segments := splitPathSegments(u.Path)
	if len(segments) > 0 {
		first := strings.ToLower(segments[0])
		if first == "latest" || first == "v1" {
			segments = segments[1:]
		}
	}
	if len(segments) != 3 || strings.ToLower(segments[0]) != "killmails" {
		return parsedReference{}, errors.New("unsupported ESI URL path")
	}
	id, err := parsePositiveID(segments[1])
	if err != nil {
		return parsedReference{}, errors.New("invalid killmail id in ESI URL")
	}
	hash := strings.TrimSpace(segments[2])
	if !validKillmailHash(hash) {
		return parsedReference{}, errors.New("invalid killmail hash in ESI URL")
	}
	return parsedReference{Ref: &refSpec{
		ID: id, Hash: hash, Kind: combatSourceESI, SourceURL: canonicalESIKillmailURL(id, hash),
	}}, nil
}

func parseZkillURL(u *url.URL) (parsedReference, error) {
	segments := splitPathSegments(u.Path)
	if len(segments) == 0 {
		return parsedReference{}, errors.New("unsupported zkillboard URL path")
	}
	switch strings.ToLower(segments[0]) {
	case "kill":
		if len(segments) != 2 {
			return parsedReference{}, errors.New("unsupported zkillboard kill URL path")
		}
		id, err := parsePositiveID(segments[1])
		if err != nil {
			return parsedReference{}, errors.New("invalid killmail id in zkillboard URL")
		}
		return parsedReference{Ref: &refSpec{
			ID: id, Kind: combatSourceZkill, SourceURL: canonicalZkillKillURL(id),
		}}, nil
	case "battle":
		return parsedReference{}, errors.New("zkillboard /battle/ URLs are not supported; paste the related report URL (https://zkillboard.com/related/<system_id>/<YYYYMMDDHHMM>/)")
	case "related":
		if len(segments) < 3 {
			return parsedReference{}, errors.New("zkillboard related URL requires system and timestamp")
		}
		sysID, err := strconv.Atoi(segments[1])
		if err != nil || sysID <= 0 {
			return parsedReference{}, errors.New("invalid solar system in zkillboard related URL")
		}
		ts := segments[2]
		if !zkillTimestampPattern.MatchString(ts) {
			return parsedReference{}, errors.New("invalid timestamp in zkillboard related URL")
		}
		if _, err := time.Parse("200601021504", ts); err != nil {
			return parsedReference{}, errors.New("invalid timestamp in zkillboard related URL")
		}
		for _, extra := range segments[3:] {
			lower := strings.ToLower(extra)
			if lower == "page" || lower == "battle" || numericRefPattern.MatchString(lower) {
				continue
			}
			return parsedReference{}, errors.New("unsupported suffix in zkillboard related URL")
		}
		return parsedReference{Related: &relatedReportSpec{
			SystemID:     sysID,
			Timestamp:    ts,
			CanonicalURL: fmt.Sprintf("https://zkillboard.com/related/%d/%s/", sysID, ts),
		}}, nil
	default:
		return parsedReference{}, errors.New("unsupported zkillboard URL path")
	}
}

func hasExternalReferences(req service.ImportJobRequest) bool {
	if len(req.KillmailIDs) > 0 || len(req.KillmailHashes) > 0 {
		return true
	}
	if len(splitReferenceText(req.Reference)) > 0 {
		return true
	}
	for _, r := range req.References {
		if len(splitReferenceText(r)) > 0 {
			return true
		}
	}
	return false
}

func addRefSpec(list *[]refSpec, index map[int64]int, spec refSpec, warnings *[]string) {
	if i, ok := index[spec.ID]; ok {
		existing := &(*list)[i]
		hash := strings.TrimSpace(spec.Hash)
		if hash != "" {
			if existing.Hash == "" {
				existing.Hash = hash
			} else if !strings.EqualFold(existing.Hash, hash) {
				*warnings = append(*warnings, fmt.Sprintf("killmail %d: conflicting hash ignored, keeping first", spec.ID))
			}
		}
		if existing.SourceURL == "" {
			existing.SourceURL = spec.SourceURL
		}
		return
	}
	index[spec.ID] = len(*list)
	*list = append(*list, spec)
}

func (ci *CombatImporter) parseJobReferences(req service.ImportJobRequest) ([]refSpec, *relatedReportSpec, []string, error) {
	warnings := []string{}
	maxKMs := ci.maxKillmails()
	if len(req.KillmailHashes) > 0 && len(req.KillmailIDs) == 0 {
		return nil, nil, warnings, errors.New("killmail_hashes require aligned killmail_ids")
	}
	if len(req.KillmailHashes) > len(req.KillmailIDs) {
		warnings = append(warnings, "extra killmail_hashes without a matching killmail_id were ignored")
	}
	refs := []refSpec{}
	index := map[int64]int{}
	for i, id := range req.KillmailIDs {
		if id <= 0 {
			return nil, nil, warnings, fmt.Errorf("killmail_ids[%d] is invalid", i)
		}
		hash := ""
		if i < len(req.KillmailHashes) {
			hash = strings.TrimSpace(req.KillmailHashes[i])
			if hash != "" && !validKillmailHash(hash) {
				return nil, nil, warnings, fmt.Errorf("killmail %d has an invalid hash", id)
			}
		}
		spec := refSpec{ID: id, Hash: hash, Kind: combatSourceBare}
		if hash != "" {
			spec.Kind = combatSourceESI
			spec.SourceURL = canonicalESIKillmailURL(id, hash)
		}
		addRefSpec(&refs, index, spec, &warnings)
		if len(refs) > maxKMs {
			return nil, nil, warnings, fmt.Errorf("import references exceed maximum of %d killmails", maxKMs)
		}
	}
	tokens := splitReferenceText(req.Reference)
	for _, r := range req.References {
		tokens = append(tokens, splitReferenceText(r)...)
	}
	var related *relatedReportSpec
	for _, token := range tokens {
		parsed, err := ci.parseReferenceToken(token)
		if err != nil {
			return nil, nil, warnings, fmt.Errorf("invalid reference %q: %v", truncateRunes(token, 120), err)
		}
		if parsed.Related != nil {
			if related != nil {
				if related.SystemID != parsed.Related.SystemID || related.Timestamp != parsed.Related.Timestamp {
					return nil, nil, warnings, errors.New("multiple distinct zkillboard related reports are not supported in one import")
				}
				continue
			}
			related = parsed.Related
			continue
		}
		if parsed.Ref == nil {
			continue
		}
		if parsed.Ref.ID <= 0 {
			return nil, nil, warnings, fmt.Errorf("invalid reference %q: invalid killmail id", truncateRunes(token, 120))
		}
		addRefSpec(&refs, index, *parsed.Ref, &warnings)
		if len(refs) > maxKMs {
			return nil, nil, warnings, fmt.Errorf("import references exceed maximum of %d killmails", maxKMs)
		}
	}
	return refs, related, warnings, nil
}

func dedupeResolvedRefs(refs []resolvedRef, warnings *[]string) []resolvedRef {
	out := make([]resolvedRef, 0, len(refs))
	index := map[int64]int{}
	for _, r := range refs {
		if r.ID <= 0 {
			continue
		}
		if i, ok := index[r.ID]; ok {
			existing := &out[i]
			hash := strings.TrimSpace(r.Hash)
			if hash != "" {
				if existing.Hash == "" {
					existing.Hash = hash
				} else if !strings.EqualFold(existing.Hash, hash) {
					*warnings = append(*warnings, fmt.Sprintf("killmail %d: conflicting hash ignored, keeping first", r.ID))
				}
			}
			if existing.SourceURL == "" {
				existing.SourceURL = r.SourceURL
			}
			continue
		}
		index[r.ID] = len(out)
		out = append(out, r)
	}
	return out
}

func (ci *CombatImporter) resolveReferences(ctx context.Context, refs []refSpec, related *relatedReportSpec, warnings *[]string) ([]resolvedRef, []byte, error) {
	resolved := []resolvedRef{}
	zkillCalls := 0
	checkZkillLimit := func() error {
		if zkillCalls >= combatMaxZkillResolutionReqs {
			return fmt.Errorf("zkillboard resolution limit of %d requests per import exceeded", combatMaxZkillResolutionReqs)
		}
		zkillCalls++
		return nil
	}
	var rawRelated []byte
	if related != nil {
		if ci.Zkill == nil {
			return nil, nil, errors.New("zkillboard related report resolution is disabled (EDEN_NO_ZKILL)")
		}
		if err := checkZkillLimit(); err != nil {
			return nil, nil, err
		}
		zrefs, raw, err := ci.Zkill.relatedRefs(ctx, related.SystemID, related.Timestamp)
		if err != nil {
			return nil, nil, err
		}
		if len(zrefs) == 0 {
			return nil, nil, errors.New("zkillboard related report contained no killmails")
		}
		rawRelated = raw
		for _, zr := range zrefs {
			resolved = append(resolved, resolvedRef{
				ID: zr.KillmailID, Hash: zr.Hash, Label: combatSourceZkillRelated, SourceURL: related.CanonicalURL,
			})
		}
	}
	for _, r := range refs {
		hash := strings.TrimSpace(r.Hash)
		label := combatSourceESI
		viaZkill := false
		switch r.Kind {
		case combatSourceZkill:
			label = combatSourceZkill
			if hash == "" {
				if ci.Zkill == nil {
					return nil, nil, fmt.Errorf("killmail %d requires zkillboard hash resolution, which is disabled (EDEN_NO_ZKILL)", r.ID)
				}
				if err := checkZkillLimit(); err != nil {
					return nil, nil, err
				}
				got, err := ci.Zkill.killmailHash(ctx, r.ID)
				if err != nil {
					return nil, nil, err
				}
				hash = got
				viaZkill = true
			}
		case combatSourceBare:
			if hash == "" {
				if ci.Zkill == nil {
					return nil, nil, fmt.Errorf("killmail %d has no hash and zkillboard resolution is disabled (EDEN_NO_ZKILL)", r.ID)
				}
				if err := checkZkillLimit(); err != nil {
					return nil, nil, err
				}
				got, err := ci.Zkill.killmailHash(ctx, r.ID)
				if err != nil {
					return nil, nil, err
				}
				hash = got
				label = combatSourceZkill
				viaZkill = true
			}
		}
		if !validKillmailHash(hash) {
			return nil, nil, fmt.Errorf("killmail %d has an invalid killmail hash", r.ID)
		}
		sourceURL := r.SourceURL
		if sourceURL == "" {
			if viaZkill || r.Kind == combatSourceZkill {
				sourceURL = canonicalZkillKillURL(r.ID)
			} else {
				sourceURL = canonicalESIKillmailURL(r.ID, hash)
			}
		}
		resolved = append(resolved, resolvedRef{ID: r.ID, Hash: hash, Label: label, SourceURL: sourceURL})
	}
	resolved = dedupeResolvedRefs(resolved, warnings)
	if len(resolved) == 0 {
		return nil, rawRelated, errors.New("no killmail references to import")
	}
	if maxKMs := ci.maxKillmails(); len(resolved) > maxKMs {
		return nil, rawRelated, fmt.Errorf("import contains %d killmails, exceeding maximum of %d", len(resolved), maxKMs)
	}
	return resolved, rawRelated, nil
}

type fetchedKillmail struct {
	ref resolvedRef
	km  *ESIKillmail
	raw []byte
	err error
}

func (ci *CombatImporter) fetchKillmails(ctx context.Context, refs []resolvedRef) []fetchedKillmail {
	results := make([]fetchedKillmail, len(refs))
	sem := make(chan struct{}, combatFetchWorkers)
	var wg sync.WaitGroup
	for i, ref := range refs {
		wg.Add(1)
		go func(i int, ref resolvedRef) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[i] = fetchedKillmail{ref: ref, err: ctx.Err()}
				return
			}
			km, raw, err := ci.ESI.Killmail(ctx, ref.ID, ref.Hash)
			results[i] = fetchedKillmail{ref: ref, km: km, raw: raw, err: err}
		}(i, ref)
	}
	wg.Wait()
	return results
}

func sanitizeErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if runes := []rune(s); len(runes) > combatMaxErrorLength {
		s = string(runes[:combatMaxErrorLength])
	}
	return strings.TrimSpace(s)
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}

func sanitizeFetchError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrNotFound) {
		return "not found or expired"
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return fmt.Sprintf("ESI returned %d", httpErr.Status)
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	return sanitizeErrorMessage(err)
}

func dedupeWarnings(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, w := range in {
		w = strings.TrimSpace(w)
		if w == "" || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return out
}

func (ci *CombatImporter) setKillmailCount(ctx context.Context, jobID string, count int) error {
	if ci.DB == nil || ci.DB.DB == nil {
		return errors.New("combat database is not configured")
	}
	q := `UPDATE combat_import_jobs SET killmail_count=? WHERE job_id=?`
	if strings.EqualFold(ci.DB.Driver(), "postgres") {
		q = `UPDATE combat_import_jobs SET killmail_count=$1 WHERE job_id=$2`
	}
	res, err := ci.DB.DB.ExecContext(ctx, q, count, jobID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return service.ErrNotFound
	}
	return nil
}

func (ci *CombatImporter) failJob(jobID string, warnings []string, count int, cause error) error {
	msg := sanitizeErrorMessage(cause)
	if msg == "" {
		msg = "combat import failed"
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if count > 0 {
		_ = ci.setKillmailCount(writeCtx, jobID, count)
	}
	if ci.Combat != nil {
		_ = ci.Combat.UpdateImportJob(writeCtx, jobID, "failed", "import failed", dedupeWarnings(warnings), 0, msg)
	}
	return errors.New(msg)
}

func (ci *CombatImporter) buildKillmailInput(ref resolvedRef, km *ESIKillmail) (service.KillmailInput, error) {
	if km == nil {
		return service.KillmailInput{}, errors.New("empty killmail payload")
	}
	if km.KillmailID <= 0 {
		return service.KillmailInput{}, errors.New("missing killmail_id")
	}
	if km.KillmailID != ref.ID {
		return service.KillmailInput{}, errors.New("killmail_id does not match request")
	}
	rawTime := strings.TrimSpace(km.KillmailTime)
	if rawTime == "" {
		return service.KillmailInput{}, errors.New("missing killmail_time")
	}
	occurred, err := time.Parse(time.RFC3339, rawTime)
	if err != nil {
		occurred, err = time.Parse(time.RFC3339Nano, rawTime)
	}
	if err != nil {
		return service.KillmailInput{}, errors.New("invalid killmail_time")
	}
	if km.SolarSystemID <= 0 {
		return service.KillmailInput{}, errors.New("missing solar_system_id")
	}
	if km.Victim.ShipTypeID <= 0 {
		return service.KillmailInput{}, errors.New("missing victim ship_type_id")
	}
	hash := strings.TrimSpace(ref.Hash)
	if hash == "" {
		hash = strings.TrimSpace(km.KillmailHash)
	}
	if hash == "" {
		hash = strings.TrimSpace(km.Hash)
	}
	attackers := make([]service.AttackerInput, 0, len(km.Attackers))
	for _, a := range km.Attackers {
		attackers = append(attackers, service.AttackerInput{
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
	items := make([]service.ItemInput, 0, len(km.Victim.Items))
	for _, it := range km.Victim.Items {
		if it.ItemTypeID <= 0 {
			continue
		}
		destroyed, dropped := it.QuantityDestroyed, it.QuantityDropped
		if destroyed < 0 {
			destroyed = 0
		}
		if dropped < 0 {
			dropped = 0
		}
		items = append(items, service.ItemInput{
			ItemTypeID:        it.ItemTypeID,
			QuantityDestroyed: destroyed,
			QuantityDropped:   dropped,
			Flag:              it.Flag,
			Singleton:         it.Singleton != 0,
		})
	}
	return service.KillmailInput{
		KillmailID:          ref.ID,
		Hash:                hash,
		OccurredAt:          occurred.UTC(),
		SystemID:            km.SolarSystemID,
		RegionID:            0,
		VictimCharacterID:   km.Victim.CharacterID,
		VictimCorporationID: km.Victim.CorporationID,
		VictimAllianceID:    km.Victim.AllianceID,
		VictimShipTypeID:    km.Victim.ShipTypeID,
		Attackers:           attackers,
		Items:               items,
		Source:              ref.Label,
	}, nil
}

func collectNameIDs(kms []service.KillmailInput) []int64 {
	seen := map[int64]bool{}
	ids := []int64{}
	add := func(id int64) {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, km := range kms {
		add(km.VictimCharacterID)
		add(km.VictimCorporationID)
		add(km.VictimAllianceID)
		for _, a := range km.Attackers {
			add(a.CharacterID)
			add(a.CorporationID)
			add(a.AllianceID)
		}
	}
	return ids
}

func (ci *CombatImporter) resolveNamesForKillmails(ctx context.Context, kms []service.KillmailInput, warnings *[]string) map[int]string {
	ids := collectNameIDs(kms)
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > combatMaxNameResolutionIDs {
		*warnings = append(*warnings, fmt.Sprintf("name resolution limited to the first %d of %d entity ids", combatMaxNameResolutionIDs, len(ids)))
		ids = ids[:combatMaxNameResolutionIDs]
	}
	names, resolved, err := ci.ESI.ResolveNames(ctx, ids, ci.Opt.NameBatchLimit)
	if err != nil {
		*warnings = append(*warnings, "name resolution: "+sanitizeErrorMessage(err))
	}
	if len(resolved) > 0 && ci.DB != nil {
		eveNames := make([]service.EveName, 0, len(resolved))
		for _, n := range resolved {
			eveNames = append(eveNames, service.EveName{ID: int64(n.ID), Name: n.Name, Category: n.Category})
		}
		if err := ci.DB.UpsertNames(ctx, eveNames); err != nil {
			*warnings = append(*warnings, "persist names: "+sanitizeErrorMessage(err))
		}
	}
	return names
}

func (ci *CombatImporter) saveRawPayloads(ctx context.Context, source, jobID string, fetchResults []fetchedKillmail, rawRelated []byte, warnings *[]string, now time.Time) {
	parts := make([][]byte, 0, len(fetchResults))
	total := 2
	truncated := false
	for _, r := range fetchResults {
		if r.err != nil || len(r.raw) == 0 {
			continue
		}
		add := len(r.raw)
		if len(parts) > 0 {
			add++
		}
		if total+add > combatRawPayloadLimit {
			truncated = true
			continue
		}
		parts = append(parts, r.raw)
		total += add
	}
	expires := now.UTC().AddDate(0, 0, ci.rawRetentionDays())
	if len(parts) > 0 {
		if truncated {
			*warnings = append(*warnings, "raw killmail payload audit truncated to fit 8 MiB limit")
		}
		var buf bytes.Buffer
		buf.WriteByte('[')
		for i, p := range parts {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.Write(p)
		}
		buf.WriteByte(']')
		body := buf.Bytes()
		if len(body) <= combatRawPayloadLimit {
			sum := sha256.Sum256(body)
			sha := hex.EncodeToString(sum[:])
			if err := ci.Combat.SaveRawPayload(ctx, source, jobID, sha, body, expires); err != nil {
				*warnings = append(*warnings, "save raw payload: "+sanitizeErrorMessage(err))
			}
		}
	}
	if len(rawRelated) > 0 && len(rawRelated) <= combatRawPayloadLimit {
		sum := sha256.Sum256(rawRelated)
		sha := hex.EncodeToString(sum[:])
		if err := ci.Combat.SaveRawPayload(ctx, combatSourceZkillRelated, jobID+":related", sha, rawRelated, expires); err != nil {
			*warnings = append(*warnings, "save related raw payload: "+sanitizeErrorMessage(err))
		}
	}
}

func relatedDefaultTitle(related *relatedReportSpec) string {
	when := related.Timestamp
	if t, err := time.Parse("200601021504", related.Timestamp); err == nil {
		when = t.UTC().Format("2006-01-02 15:04") + " UTC"
	}
	return fmt.Sprintf("ZKillboard related report — system %d — %s", related.SystemID, when)
}

func deriveJobSource(related *relatedReportSpec, resolved []resolvedRef) string {
	if related != nil {
		return combatSourceZkillRelated
	}
	if len(resolved) > 0 {
		allZkill := true
		for _, r := range resolved {
			if r.Label != combatSourceZkill {
				allZkill = false
				break
			}
		}
		if allZkill {
			return combatSourceZkill
		}
	}
	return combatSourceESI
}

func buildProvenance(jobID string, req service.ImportJobRequest, resolved []resolvedRef, related *relatedReportSpec, source, sourceURL string, now time.Time) map[string]any {
	refs := []string{}
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		refs = append(refs, truncateRunes(s, 500))
	}
	for _, t := range splitReferenceText(req.Reference) {
		add(t)
	}
	for _, r := range req.References {
		for _, t := range splitReferenceText(r) {
			add(t)
		}
	}
	if related != nil {
		add(related.CanonicalURL)
	}
	if len(refs) == 0 {
		for _, id := range req.KillmailIDs {
			add(strconv.FormatInt(id, 10))
		}
		for _, r := range resolved {
			if r.SourceURL != "" {
				add(r.SourceURL)
			}
		}
	}
	prov := map[string]any{
		"job_id":     jobID,
		"source":     source,
		"source_url": sourceURL,
		"references": refs,
		"fetched_at": now.UTC().Format(time.RFC3339),
	}
	if related != nil {
		prov["related"] = map[string]any{
			"system_id": related.SystemID,
			"timestamp": related.Timestamp,
			"url":       related.CanonicalURL,
		}
	}
	if req.StartedAt != "" {
		prov["requested_started_at"] = req.StartedAt
	}
	if req.EndedAt != "" {
		prov["requested_ended_at"] = req.EndedAt
	}
	return prov
}

func (ci *CombatImporter) ProcessJob(ctx context.Context, jobID string) error {
	if ci == nil {
		return errors.New("combat importer is not configured")
	}
	if ci.Combat == nil {
		return errors.New("combat service is not configured")
	}
	if ci.DB == nil && ci.Combat.DB != nil {
		ci.DB = ci.Combat.DB
	}
	if ci.DB == nil {
		return errors.New("combat database is not configured")
	}
	if ci.Opt.MaxKillmails > 0 && ci.Combat.MaxKillmailsPerJob != ci.Opt.MaxKillmails {
		ci.Combat.MaxKillmailsPerJob = ci.Opt.MaxKillmails
	}
	job, err := ci.Combat.GetImportJob(ctx, jobID)
	if err != nil {
		return err
	}
	if job.Status == "completed" {
		return nil
	}
	req := job.Request
	if !hasExternalReferences(req) {
		return ci.Combat.ProcessManualImportJob(ctx, jobID)
	}
	warnings := append([]string(nil), job.Warnings...)
	if ci.ESI == nil {
		return ci.failJob(jobID, warnings, 0, errors.New("ESI client is not configured for reference imports"))
	}
	if err := ci.Combat.UpdateImportJob(ctx, jobID, "validating", "validating import request", dedupeWarnings(warnings), job.ResultBattleID, ""); err != nil {
		return err
	}
	refs, related, parsedWarnings, err := ci.parseJobReferences(req)
	warnings = append(warnings, parsedWarnings...)
	if err != nil {
		return ci.failJob(jobID, warnings, 0, err)
	}
	if len(req.KillmailPayloads) > 0 || strings.TrimSpace(req.CSV) != "" {
		warnings = append(warnings, "manual payloads or csv were ignored because references were provided")
	}
	if err := ci.Combat.UpdateImportJob(ctx, jobID, "fetching", "resolving references", dedupeWarnings(warnings), job.ResultBattleID, ""); err != nil {
		return err
	}
	resolved, rawRelated, err := ci.resolveReferences(ctx, refs, related, &warnings)
	if err != nil {
		return ci.failJob(jobID, warnings, 0, err)
	}
	source := deriveJobSource(related, resolved)
	if err := ci.Combat.SetImportJobSource(ctx, jobID, source); err != nil {
		warnings = append(warnings, fmt.Sprintf("record import source: %s", sanitizeErrorMessage(err)))
	}
	sourceURL := strings.TrimSpace(req.SourceURL)
	if sourceURL == "" {
		if related != nil {
			sourceURL = related.CanonicalURL
		} else {
			for _, r := range resolved {
				if r.SourceURL != "" {
					sourceURL = r.SourceURL
					break
				}
			}
		}
	}
	if err := ci.Combat.UpdateImportJob(ctx, jobID, "fetching", fmt.Sprintf("fetching %d killmails", len(resolved)), dedupeWarnings(warnings), job.ResultBattleID, ""); err != nil {
		return err
	}
	fetchResults := ci.fetchKillmails(ctx, resolved)
	if ctx.Err() != nil {
		return ci.failJob(jobID, warnings, 0, ctx.Err())
	}
	now := time.Now().UTC()
	ci.saveRawPayloads(ctx, source, jobID, fetchResults, rawRelated, &warnings, now)
	if err := ci.Combat.UpdateImportJob(ctx, jobID, "parsing", "parsing killmails", dedupeWarnings(warnings), job.ResultBattleID, ""); err != nil {
		return err
	}
	kms := make([]service.KillmailInput, 0, len(fetchResults))
	var firstErr error
	for _, fr := range fetchResults {
		if fr.err != nil {
			if firstErr == nil {
				firstErr = fr.err
			}
			warnings = append(warnings, fmt.Sprintf("killmail %d: %s", fr.ref.ID, sanitizeFetchError(fr.err)))
			continue
		}
		km, err := ci.buildKillmailInput(fr.ref, fr.km)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			warnings = append(warnings, fmt.Sprintf("killmail %d: %s", fr.ref.ID, sanitizeErrorMessage(err)))
			continue
		}
		kms = append(kms, km)
	}
	if len(kms) == 0 {
		if firstErr == nil {
			firstErr = errors.New("no killmails could be fetched")
		} else {
			firstErr = fmt.Errorf("no killmails could be fetched: %s", sanitizeFetchError(firstErr))
		}
		return ci.failJob(jobID, warnings, 0, firstErr)
	}
	names := ci.resolveNamesForKillmails(ctx, kms, &warnings)
	if ctx.Err() != nil {
		return ci.failJob(jobID, warnings, 0, ctx.Err())
	}
	explicit := req.Group
	groupingMethod := ""
	groupingConfidence := 0.0
	scope := req.Scope
	title := strings.TrimSpace(req.Title)
	sourceID := strings.TrimSpace(req.Reference)
	if related != nil {
		explicit = true
		groupingMethod = "explicit"
		groupingConfidence = 100
		if strings.TrimSpace(scope) == "" {
			scope = "system"
		}
		if title == "" {
			title = relatedDefaultTitle(related)
		}
		sourceID = fmt.Sprintf("related/%d/%s", related.SystemID, related.Timestamp)
	} else {
		if explicit {
			groupingMethod = "explicit"
			groupingConfidence = 100
		}
		if sourceID == "" && len(resolved) == 1 {
			sourceID = resolved[0].SourceURL
		}
	}
	if err := ci.Combat.UpdateImportJob(ctx, jobID, "valuing", fmt.Sprintf("valuing %d killmails", len(kms)), dedupeWarnings(warnings), job.ResultBattleID, ""); err != nil {
		return err
	}
	prov := buildProvenance(jobID, req, resolved, related, source, sourceURL, now)
	res, err := ci.Combat.ImportKillmails(ctx, service.ImportRequest{
		Source:             source,
		SourceID:           sourceID,
		SourceURL:          sourceURL,
		Title:              title,
		Scope:              scope,
		GroupingMethod:     groupingMethod,
		GroupingConfidence: groupingConfidence,
		ExplicitBattle:     explicit,
		Killmails:          kms,
		Names:              names,
		Provenance:         prov,
		RawRef:             jobID,
	})
	if err != nil {
		return ci.failJob(jobID, warnings, len(kms), err)
	}
	warnings = append(warnings, res.Warnings...)
	warnings = dedupeWarnings(warnings)
	count := res.KillmailCount
	if count <= 0 {
		count = len(kms)
	}
	battleID := 0
	if len(res.BattleIDs) > 0 {
		battleID = res.BattleIDs[0]
	}
	progress := fmt.Sprintf("completed: %d killmails, %d new, %d battle(s)", count, res.NewKillmails, len(res.BattleIDs))
	writeCtx := ctx
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		writeCtx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}
	if err := ci.setKillmailCount(writeCtx, jobID, count); err != nil {
		warnings = append(warnings, "record killmail count: "+sanitizeErrorMessage(err))
	}
	if err := ci.Combat.UpdateImportJob(writeCtx, jobID, "completed", progress, warnings, battleID, ""); err != nil {
		return err
	}
	return nil
}

func (ci *CombatImporter) RunScheduled(ctx context.Context, rep JobReporter) error {
	if ci == nil || ci.Combat == nil {
		return errors.New("combat importer is not configured")
	}
	if ci.DB == nil && ci.Combat.DB != nil {
		ci.DB = ci.Combat.DB
	}
	if ci.DB == nil {
		return errors.New("combat database is not configured")
	}
	if rep == nil {
		rep = noopJobReporter{}
	}
	now := time.Now().UTC()
	insuranceRefreshed := false
	var latest string
	if err := ci.DB.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(fetched_at), '') FROM insurance_prices`).Scan(&latest); err != nil {
		rep.Error("insurance price freshness", err)
	} else {
		stale := true
		if strings.TrimSpace(latest) != "" {
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(latest)); err == nil {
				stale = now.Sub(t) >= 24*time.Hour
			}
		}
		if stale {
			if ci.ESI == nil {
				rep.Progress("insurance prices stale; ESI client is not configured")
			} else {
				rep.Progress("refreshing ESI insurance prices")
				prices, err := ci.ESI.InsurancePrices(ctx)
				if err != nil {
					rep.Error("insurance prices", err)
				} else if err := ci.Combat.UpsertInsurancePrices(ctx, prices, now); err != nil {
					rep.Error("insurance price store", err)
				} else {
					insuranceRefreshed = true
					rep.AddItems(len(prices))
					rep.Progress(fmt.Sprintf("insurance prices refreshed for %d entries", len(prices)))
				}
			}
		} else {
			rep.Progress("insurance prices are fresh")
		}
	}

	processedJobs := 0
	jobErrors := 0
	if jobs, err := ci.Combat.ListPendingImportJobs(ctx, 25); err != nil {
		rep.Error("pending combat imports", err)
	} else {
		for _, job := range jobs {
			if ctx.Err() != nil {
				break
			}
			rep.Progress(fmt.Sprintf("processing combat import %s", job.JobID))
			jobCtx, cancel := context.WithTimeout(ctx, combatJobTimeout)
			perr := ci.ProcessJob(jobCtx, job.JobID)
			cancel()
			processedJobs++
			rep.AddItems(1)
			if perr != nil {
				jobErrors++
				rep.Error(fmt.Sprintf("combat import %s", job.JobID), perr)
			}
			rep.Progress(fmt.Sprintf("%d/%d combat imports processed", processedJobs, len(jobs)))
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	var rollupErr error
	rollupRows := 0
	if res, err := ci.Combat.RunRollup(ctx); err != nil {
		rollupErr = err
		rep.Error("combat rollup", err)
	} else {
		rollupRows = res.Rows
		rep.Progress(fmt.Sprintf("combat rollup: %d rows, %d days, %d regions", res.Rows, res.Days, res.Regions))
	}
	if err := ci.Combat.RunBaselineRefresh(ctx); err != nil {
		rep.Error("combat baseline refresh", err)
	}
	if err := ci.Combat.RunValuationRefresh(ctx, ci.refreshDays(), ci.refreshLimit()); err != nil {
		rep.Error("combat valuation refresh", err)
	}
	if err := ci.Combat.PruneCombatRawPayloads(ctx, now); err != nil {
		rep.Error("combat prune", err)
	}
	rep.Progress(fmt.Sprintf("combat: insurance_refreshed=%t, %d import job(s) processed (%d failed), %d rollup rows",
		insuranceRefreshed, processedJobs, jobErrors, rollupRows))
	if rollupErr != nil {
		return rollupErr
	}
	return nil
}

type noopJobReporter struct{}

func (noopJobReporter) Progress(string)     {}
func (noopJobReporter) Error(string, error) {}
func (noopJobReporter) AddItems(int)        {}
