package ingestion

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"eden-index/internal/service"
)

const defaultZkillBase = "https://zkillboard.com/api"

// ZkillClient is a polite client for the public Zkillboard API. Requests are
// spaced by Rate (default 1/s) and never run at package init.
type ZkillClient struct {
	BaseURL string
	UA      string
	Rate    float64
	HTTP    *http.Client

	mu   sync.Mutex
	last time.Time
}

// NewZkillClient builds a client with a 20s timeout and a descriptive UA.
func NewZkillClient(baseURL, userAgent string, rps float64) *ZkillClient {
	if baseURL == "" {
		baseURL = defaultZkillBase
	}
	if userAgent == "" {
		userAgent = "EdenIndex/1.0 (system threat monitor; public Zkillboard statistics)"
	}
	if rps <= 0 {
		rps = 1
	}
	return &ZkillClient{
		BaseURL: strings.TrimRight(baseURL, "/"),
		UA:      userAgent,
		Rate:    rps,
		HTTP:    &http.Client{Timeout: 20 * time.Second},
	}
}

// SystemStats fetches the 30-day activity of one solar system. A 404 or an
// empty response is treated as "no activity" and returns zeroed stats.
func (c *ZkillClient) SystemStats(ctx context.Context, systemID, days int) (*service.ZkillStats, error) {
	if days <= 0 {
		days = 30
	}
	base := c.BaseURL
	if base == "" {
		base = defaultZkillBase
	}
	base = strings.TrimRight(base, "/")
	ua := c.UA
	if ua == "" {
		ua = "EdenIndex/1.0 (system threat monitor; public Zkillboard statistics)"
	}
	if err := c.wait(ctx); err != nil {
		return nil, err
	}
	url := fmt.Sprintf("%s/stats/solarSystemID/%d/", base, systemID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/json")

	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	now := time.Now().UTC().Format(time.RFC3339)
	if res.StatusCode == http.StatusNotFound {
		return &service.ZkillStats{SystemID: systemID, ComputedAt: now, Source: "zkillboard"}, nil
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return nil, fmt.Errorf("zkillboard: %s returned %d: %s", url, res.StatusCode, strings.TrimSpace(string(msg)))
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	z, err := parseZkillStats(systemID, body)
	if err != nil {
		return nil, err
	}
	z.ComputedAt = now
	z.Source = "zkillboard"
	return z, nil
}

// rattingShipTypeIDs are the only hulls counted as ratting ships: Ishtar,
// Gila and Thunderchild.
var rattingShipTypeIDs = []int{12005, 17715, 54733}

type zkillKillmailRef struct {
	KillmailID   int64  `json:"killmail_id"`
	KillmailTime string `json:"killmail_time"`
	Victim       struct {
		ShipTypeID int `json:"ship_type_id"`
	} `json:"victim"`
}

// RattingShips30 counts destroyed Ishtar, Gila and Thunderchild hulls in one
// solar system over the last 30 days. Zkill's stats endpoint only reports
// ship groups, so the exact hulls are counted from the public killmail feed.
func (c *ZkillClient) RattingShips30(ctx context.Context, systemID int, now time.Time) (int, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	cutoff := now.Add(-30 * 24 * time.Hour)
	months := zkillWindowMonths(cutoff, now)
	allowed := make(map[int]bool, len(rattingShipTypeIDs))
	for _, id := range rattingShipTypeIDs {
		allowed[id] = true
	}
	seen := map[int64]bool{}
	count := 0
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = defaultZkillBase
	}
	for _, shipType := range rattingShipTypeIDs {
		for _, ym := range months {
			for page := 1; page <= 20; page++ {
				url := fmt.Sprintf("%s/solarSystemID/%d/shipTypeID/%d/year/%d/month/%d/page/%d/",
					base, systemID, shipType, ym[0], ym[1], page)
				status, body, err := c.fetchZkill(ctx, url)
				if err != nil {
					return 0, err
				}
				if status == http.StatusNotFound {
					break
				}
				if status != http.StatusOK {
					return 0, fmt.Errorf("zkillboard: %s returned %d", url, status)
				}
				trimmed := bytes.TrimSpace(body)
				if len(trimmed) == 0 || trimmed[0] != '[' {
					break
				}
				var items []zkillKillmailRef
				if err := json.Unmarshal(trimmed, &items); err != nil {
					return 0, fmt.Errorf("zkillboard: decode killmails: %w", err)
				}
				for _, k := range items {
					if !allowed[k.Victim.ShipTypeID] {
						continue
					}
					if k.KillmailTime != "" {
						if t, err := time.Parse(time.RFC3339, k.KillmailTime); err == nil {
							if t.Before(cutoff) || t.After(now.Add(5*time.Minute)) {
								continue
							}
						}
					}
					if k.KillmailID != 0 {
						if seen[k.KillmailID] {
							continue
						}
						seen[k.KillmailID] = true
					}
					count++
				}
				if len(items) < 200 {
					break
				}
			}
		}
	}
	return count, nil
}

func zkillWindowMonths(cutoff, now time.Time) [][2]int {
	start := time.Date(cutoff.UTC().Year(), cutoff.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	out := make([][2]int, 0, 2)
	for m := start; !m.After(end); m = m.AddDate(0, 1, 0) {
		out = append(out, [2]int{m.Year(), int(m.Month())})
	}
	return out
}

const zkillMaxBodyBytes = 64 << 20

func (c *ZkillClient) fetchZkill(ctx context.Context, url string) (int, []byte, error) {
	if err := c.wait(ctx); err != nil {
		return 0, nil, err
	}
	ua := c.UA
	if ua == "" {
		ua = "EdenIndex/1.0 (system threat monitor; public Zkillboard statistics)"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/json")
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, zkillMaxBodyBytes+1))
	if err != nil {
		return res.StatusCode, nil, err
	}
	if len(body) > zkillMaxBodyBytes {
		return res.StatusCode, nil, fmt.Errorf("response exceeds %d bytes", zkillMaxBodyBytes)
	}
	return res.StatusCode, body, nil
}

// wait enforces the shared minimum interval between requests. The mutex is
// only held while checking/reserving a slot, never while sleeping, so a
// canceled request returns promptly and cannot block other callers.
func (c *ZkillClient) wait(ctx context.Context) error {
	rate := c.Rate
	if rate <= 0 {
		rate = 1
	}
	interval := time.Duration(float64(time.Second) / rate)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.mu.Lock()
		now := time.Now()
		if c.last.IsZero() || !now.Before(c.last.Add(interval)) {
			if err := ctx.Err(); err != nil {
				c.mu.Unlock()
				return err
			}
			c.last = now
			c.mu.Unlock()
			return nil
		}
		wait := time.Until(c.last.Add(interval))
		c.mu.Unlock()
		if wait <= 0 {
			continue
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// flexFloat decodes a JSON number that may also be a numeric string.
type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*f = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return err
		}
		*f = flexFloat(v)
		return nil
	}
	var v float64
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*f = flexFloat(v)
	return nil
}

type zkillEngagement struct {
	ShipsDestroyed flexFloat `json:"shipsDestroyed"`
	ShipsLost      flexFloat `json:"shipsLost"`
}

type zkillResponseGroup struct {
	GroupID        int       `json:"groupID"`
	GroupName      string    `json:"groupName"`
	Name           string    `json:"name"`
	ShipsDestroyed flexFloat `json:"shipsDestroyed"`
	ShipsLost      flexFloat `json:"shipsLost"`
	ISKDestroyed   flexFloat `json:"iskDestroyed"`
	ISKLost        flexFloat `json:"iskLost"`
}

type zkillMonth struct {
	Year           int       `json:"year"`
	Month          int       `json:"month"`
	ShipsDestroyed flexFloat `json:"shipsDestroyed"`
	ISKDestroyed   flexFloat `json:"iskDestroyed"`
}

type zkillResponse struct {
	Error          string                `json:"error"`
	ShipsDestroyed flexFloat             `json:"shipsDestroyed"`
	ShipsLost      flexFloat             `json:"shipsLost"`
	ISKDestroyed   flexFloat             `json:"iskDestroyed"`
	ISKLost        flexFloat             `json:"iskLost"`
	ActivePilots   flexFloat             `json:"activePilots"`
	Groups         json.RawMessage       `json:"groups"`
	Months         map[string]zkillMonth `json:"months"`
	ActivePVP      struct {
		Characters struct {
			Count flexFloat `json:"count"`
		} `json:"characters"`
	} `json:"activepvp"`
	Capital *zkillEngagement `json:"capital"`
	Super   *zkillEngagement `json:"super"`
	Titan   *zkillEngagement `json:"titan"`
	Subcap  *zkillEngagement `json:"subcap"`
}

type zkillRankedGroup struct {
	group service.ZkillGroup
	rank  float64
}

func parseZkillStats(systemID int, body []byte) (*service.ZkillStats, error) {
	z := &service.ZkillStats{SystemID: systemID}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return z, nil
	}
	var obj []byte
	switch trimmed[0] {
	case '[':
		var arr []json.RawMessage
		if err := json.Unmarshal(trimmed, &arr); err != nil {
			return nil, fmt.Errorf("zkillboard: decode array: %w", err)
		}
		if len(arr) == 0 {
			return z, nil
		}
		obj = arr[0]
	case '{':
		obj = trimmed
	default:
		return nil, fmt.Errorf("zkillboard: unexpected response body")
	}
	var raw zkillResponse
	if err := json.Unmarshal(obj, &raw); err != nil {
		return nil, fmt.Errorf("zkillboard: decode stats: %w", err)
	}
	if strings.TrimSpace(raw.Error) != "" {
		return nil, fmt.Errorf("zkillboard: %s", strings.TrimSpace(raw.Error))
	}

	groups := zkillGroupsFromRaw(raw.Groups)
	groupKills, groupISK := 0.0, 0.0
	for _, g := range groups {
		groupKills += float64(g.ShipsDestroyed)
		groupISK += float64(g.ISKDestroyed)
	}
	allTimeKills := float64(raw.ShipsDestroyed)
	allTimeISK := float64(raw.ISKDestroyed)
	if allTimeKills == 0 {
		allTimeKills = groupKills
	}
	if allTimeISK == 0 {
		allTimeISK = groupISK
	}
	// Zkill's stats endpoint is all-time, but publishes monthly totals. Build
	// an estimated rolling 30-day figure from the latest month plus the tail of
	// the previous month; fall back to all-time when the response has no months
	// (also keeps older fixtures and spare endpoints working).
	kills30, isk30 := zkillRolling30(raw.Months, time.Now().UTC(), allTimeKills, allTimeISK)
	z.Kills = kills30
	z.ISKDestroyed = isk30
	z.ActivePilots = float64(raw.ActivePVP.Characters.Count)
	if z.ActivePilots == 0 {
		z.ActivePilots = float64(raw.ActivePilots)
	}
	scale := 1.0
	if allTimeKills > 0 && kills30 > 0 && kills30 < allTimeKills {
		scale = kills30 / allTimeKills
	}
	z.ISKLost = float64(raw.ISKLost) * scale

	var ranked []zkillRankedGroup
	for _, g := range groups {
		name := strings.TrimSpace(g.GroupName)
		if name == "" {
			name = strings.TrimSpace(g.Name)
		}
		if name == "" {
			name = zkillGroupName(g.GroupID)
		}
		if name == "" {
			name = fmt.Sprintf("Group %d", g.GroupID)
		}
		lower := strings.ToLower(name)
		destroyed := float64(g.ShipsDestroyed)
		lost := float64(g.ShipsLost)
		// All-time group counts are scaled by the system's share of all-time
		// kills to estimate 30-day activity, without re-fetching killmails.
		engagement := int(math.Round((destroyed + lost) * scale))

		switch {
		case isZkillSuper(lower):
			z.SuperEngagements += engagement
		case isZkillCapital(lower):
			z.CapitalEngagements += engagement
		}
		if isZkillBlackOps(lower) {
			z.BlackOpsEngagements += engagement
		}
		if isZkillMining(lower) {
			z.MiningShips += engagement
		}

		isk := float64(g.ISKDestroyed)
		if destroyed > 0 || isk > 0 {
			ranked = append(ranked, zkillRankedGroup{
				group: service.ZkillGroup{Name: name, Kills: destroyed * scale, ISKDestroyed: isk * scale},
				rank:  (isk + destroyed) * scale,
			})
		}
	}

	// Prefer the per-group breakdown when present; the top-level capital/super
	// objects are only a fallback so the two sources are not double counted.
	if len(groups) == 0 {
		z.CapitalEngagements += int(math.Round(float64(zkillEngagementTotal(raw.Capital)) * scale))
		z.SuperEngagements += int(math.Round(float64(zkillEngagementTotal(raw.Super)) * scale))
		z.SuperEngagements += int(math.Round(float64(zkillEngagementTotal(raw.Titan)) * scale))
	}

	sort.Slice(ranked, func(i, j int) bool { return ranked[i].rank > ranked[j].rank })
	if len(ranked) > 8 {
		ranked = ranked[:8]
	}
	for _, r := range ranked {
		z.TopGroups = append(z.TopGroups, r.group)
	}
	return z, nil
}

// zkillGroupsFromRaw accepts both the current object keyed by group id and the
// older array form used by some endpoints/fixtures.
func zkillGroupsFromRaw(raw json.RawMessage) []zkillResponseGroup {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	switch raw[0] {
	case '[':
		var arr []zkillResponseGroup
		if err := json.Unmarshal(raw, &arr); err != nil {
			return nil
		}
		return arr
	case '{':
		var m map[string]zkillResponseGroup
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil
		}
		out := make([]zkillResponseGroup, 0, len(m))
		for key, g := range m {
			if g.GroupID == 0 {
				g.GroupID, _ = strconv.Atoi(key)
			}
			out = append(out, g)
		}
		return out
	default:
		return nil
	}
}

// zkillRolling30 estimates a rolling 30-day total from Zkill's monthly
// buckets. The latest month may be partial; the rest is filled from the tail of
// the previous month. When there are no months, the all-time totals are
// returned so callers still have a usable number.
func zkillRolling30(months map[string]zkillMonth, now time.Time, allTimeKills, allTimeISK float64) (float64, float64) {
	if len(months) == 0 {
		return allTimeKills, allTimeISK
	}
	type entry struct {
		y, m int
		data zkillMonth
	}
	list := make([]entry, 0, len(months))
	for key, data := range months {
		y, m := data.Year, data.Month
		if y == 0 || m == 0 {
			if _, err := fmt.Sscanf(key, "%4d%2d", &y, &m); err != nil {
				continue
			}
		}
		list = append(list, entry{y: y, m: m, data: data})
	}
	if len(list) == 0 {
		return allTimeKills, allTimeISK
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].y != list[j].y {
			return list[i].y < list[j].y
		}
		return list[i].m < list[j].m
	})
	latest := list[len(list)-1]
	latestDays := time.Date(latest.y, time.Month(latest.m)+1, 0, 0, 0, 0, 0, time.UTC).Day()
	elapsed := latestDays
	if latest.y == now.Year() && latest.m == int(now.Month()) {
		elapsed = now.Day()
	}
	kills := float64(latest.data.ShipsDestroyed)
	isk := float64(latest.data.ISKDestroyed)
	if elapsed < 30 && len(list) > 1 {
		prev := list[len(list)-2]
		prevDays := time.Date(prev.y, time.Month(prev.m)+1, 0, 0, 0, 0, 0, time.UTC).Day()
		weight := math.Min(1, float64(30-elapsed)/float64(prevDays))
		kills += float64(prev.data.ShipsDestroyed) * weight
		isk += float64(prev.data.ISKDestroyed) * weight
	} else if elapsed > 30 {
		factor := 30 / float64(elapsed)
		kills *= factor
		isk *= factor
	}
	return kills, isk
}

// zkillGroupName maps the ship group ids used by Zkill's stats response to
// their EVE names, so the UI can show and classify capital, black-ops, mining
// and ratting activity without another lookup.
func zkillGroupName(id int) string {
	return zkillGroupNames[id]
}

var zkillGroupNames = map[int]string{
	25:   "Frigate",
	26:   "Cruiser",
	27:   "Battleship",
	28:   "Hauler",
	29:   "Capsule",
	30:   "Titan",
	31:   "Shuttle",
	237:  "Corvette",
	324:  "Assault Frigate",
	358:  "Heavy Assault Cruiser",
	380:  "Deep Space Transport",
	419:  "Combat Battlecruiser",
	420:  "Destroyer",
	463:  "Mining Barge",
	485:  "Dreadnought",
	513:  "Freighter",
	540:  "Command Ship",
	541:  "Interdictor",
	543:  "Exhumer",
	547:  "Carrier",
	659:  "Supercarrier",
	830:  "Covert Ops",
	831:  "Interceptor",
	832:  "Logistics",
	833:  "Force Recon Ship",
	834:  "Stealth Bomber",
	883:  "Capital Industrial Ship",
	893:  "Electronic Attack Ship",
	894:  "Heavy Interdiction Cruiser",
	898:  "Black Ops",
	900:  "Marauder",
	902:  "Jump Freighter",
	906:  "Combat Recon Ship",
	941:  "Industrial Command Ship",
	963:  "Strategic Cruiser",
	1022: "Prototype Exploration Ship",
	1201: "Attack Battlecruiser",
	1202: "Blockade Runner",
	1246: "Mobile Depot",
	1250: "Mobile Tractor Unit",
	1275: "Mobile Scan Inhibitor",
	1276: "Mobile Micro Jump Unit",
	1283: "Expedition Frigate",
	1305: "Tactical Destroyer",
	1527: "Logistics Frigate",
	1534: "Command Destroyer",
	1538: "Force Auxiliary",
	1972: "Flag Cruiser",
	4902: "Expedition Command Ship",
	5087: "Special Edition Yachts",
}

func zkillEngagementTotal(e *zkillEngagement) int {
	if e == nil {
		return 0
	}
	return int(math.Round(float64(e.ShipsDestroyed + e.ShipsLost)))
}

func isZkillSuper(name string) bool {
	return strings.Contains(name, "supercarrier") || strings.Contains(name, "titan")
}

func isZkillCapital(name string) bool {
	if isZkillSuper(name) || strings.Contains(name, "industrial") {
		return false
	}
	for _, k := range []string{"capital", "dreadnought", "carrier", "force auxiliary", "lancer", "command carrier"} {
		if strings.Contains(name, k) {
			return true
		}
	}
	return false
}

func isZkillBlackOps(name string) bool {
	return strings.Contains(name, "black ops")
}

func isZkillMining(name string) bool {
	for _, k := range []string{"mining barge", "exhumer", "industrial command", "capital industrial"} {
		if strings.Contains(name, k) {
			return true
		}
	}
	return false
}

// runZkillJob refreshes Zkillboard stats for the highest-scoring systems. On
// a fresh database where vulnerability scores have not been stored yet it
// falls back to the solar-system catalog so the zkill table still fills on the
// first run. It reports progress every 25 systems and caps recorded errors.
func (w *Worker) runZkillJob(ctx context.Context, rep JobReporter) error {
	if w == nil || w.DB == nil {
		return fmt.Errorf("worker database is nil")
	}
	if w.zkill == nil {
		return nil
	}
	limit := w.zkillLimit
	if limit <= 0 {
		limit = 300
	}
	if limit > 1000 {
		limit = 1000
	}
	ids, err := w.DB.ZkillRefreshSystems(ctx, limit)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		all, err := w.DB.AllSolarSystems(ctx)
		if err != nil {
			return err
		}
		for id := range all {
			if id > 0 {
				ids = append(ids, id)
			}
		}
		sort.Ints(ids)
		if len(ids) > limit {
			ids = ids[:limit]
		}
		if len(ids) > 0 {
			rep.Progress(fmt.Sprintf("no scored systems yet; refreshing %d solar systems from Zkillboard", len(ids)))
		}
	}
	if len(ids) == 0 {
		// On a fresh install the MER/static job may still be loading solar
		// systems; failing makes the scheduler retry sooner than 24h instead
		// of leaving the zkill table empty for a full day.
		if _, hasMER := w.jobs[JobMER]; hasMER {
			return fmt.Errorf("no solar systems loaded yet for Zkillboard refresh")
		}
		rep.Progress("no solar systems to refresh from Zkillboard")
		return nil
	}

	processed, reported := 0, 0
	updated := make([]int, 0, len(ids))
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		z, err := w.fetchZkillLive(ctx, id)
		if err != nil {
			if reported < 25 {
				rep.Error(fmt.Sprintf("zkill system %d", id), err)
				reported++
			}
			continue
		}
		if err := w.DB.UpsertZkillStats(ctx, *z); err != nil {
			if reported < 25 {
				rep.Error(fmt.Sprintf("zkill system %d", id), err)
				reported++
			}
			continue
		}
		updated = append(updated, id)
		processed++
		rep.AddItems(1)
		if processed%25 == 0 {
			rep.Progress(fmt.Sprintf("%d/%d systems refreshed from Zkillboard", processed, len(ids)))
		}
	}
	// Fold the fresh external activity into the stored vulnerability score in
	// one batch pass, so the leaderboard matches what the detail page computes.
	if len(updated) > 0 {
		scores, err := service.NewAnalysisWithStores(w.storeSet()).ComputeSystemVulnerabilities(ctx, updated)
		if err != nil {
			rep.Error("zkill rescore", err)
		} else {
			if err := w.DB.UpsertSystemVulnerabilities(ctx, scores); err != nil {
				rep.Error("zkill rescore", err)
			}
			rep.Progress(fmt.Sprintf("%d vulnerability scores updated with Zkillboard activity", len(scores)))
		}
	}
	rep.Progress(fmt.Sprintf("%d/%d systems refreshed from Zkillboard", processed, len(ids)))
	return nil
}

const zkillFresh = 24 * time.Hour

// fetchZkillLive fetches the 30-day snapshot and, for systems with activity,
// counts only Ishtar/Gila/Thunderchild victims from the public killmail feed.
func (w *Worker) fetchZkillLive(ctx context.Context, systemID int) (*service.ZkillStats, error) {
	live, err := w.zkill.SystemStats(ctx, systemID, 30)
	if err != nil {
		return nil, err
	}
	if live.Kills > 0 {
		if count, err := w.zkill.RattingShips30(ctx, systemID, time.Now().UTC()); err == nil {
			live.RattingShips = count
		}
	}
	return live, nil
}

// ZkillEnabled reports whether live Zkillboard refreshes are configured.
func (w *Worker) ZkillEnabled() bool {
	return w != nil && w.zkill != nil
}

// RefreshZkillForSystem always fetches the live snapshot (used by the explicit
// POST refresh action) and stores it.
func (w *Worker) RefreshZkillForSystem(ctx context.Context, systemID int) (*service.ZkillStats, error) {
	if w == nil || w.DB == nil {
		return nil, fmt.Errorf("worker database is nil")
	}
	if w.zkill == nil {
		return nil, fmt.Errorf("zkillboard client is not configured")
	}
	live, err := w.fetchZkillLive(ctx, systemID)
	if err != nil {
		return nil, err
	}
	if err := w.DB.UpsertZkillStats(ctx, *live); err != nil {
		return nil, err
	}
	return live, nil
}

// ZkillForSystem returns stored stats when fresh, otherwise fetches live
// stats, stores them and returns the result. On fetch failure it falls back
// to any stored row. The API calls this with a short timeout.
func (w *Worker) ZkillForSystem(ctx context.Context, systemID int) (*service.ZkillStats, error) {
	if w == nil || w.DB == nil {
		return nil, fmt.Errorf("worker database is nil")
	}
	stored, err := w.DB.ZkillStats(ctx, systemID)
	if err != nil {
		return nil, err
	}
	if stored != nil {
		stale, err := w.DB.ZkillStatsStale(ctx, systemID, zkillFresh)
		if err == nil && !stale {
			return stored, nil
		}
	}
	if w.zkill == nil {
		if stored != nil {
			return stored, nil
		}
		return nil, fmt.Errorf("zkillboard client is not configured")
	}
	live, err := w.fetchZkillLive(ctx, systemID)
	if err != nil {
		if stored != nil {
			return stored, nil
		}
		return nil, err
	}
	if err := w.DB.UpsertZkillStats(ctx, *live); err != nil {
		if stored != nil {
			return stored, nil
		}
		return nil, err
	}
	if fresh, err := w.DB.ZkillStats(ctx, systemID); err == nil && fresh != nil {
		return fresh, nil
	}
	return live, nil
}
