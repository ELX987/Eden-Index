package ingestion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ESI compatibility date sent with every request (see ESI docs on versioning).
const compatibilityDate = "2025-08-26"

// ErrNotFound is returned for 404 responses (e.g. a type with no history).
var ErrNotFound = errors.New("esi: not found")

// HTTPError is a non-retryable ESI error response.
type HTTPError struct {
	Status int
	Path   string
	Body   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("esi: %s returned %d: %s", e.Path, e.Status, e.Body)
}

// ESIStats are counters exposed on the status page.
type ESIStats struct {
	Requests       int64      `json:"requests"`
	Errors         int64      `json:"errors"`
	Retries        int64      `json:"retries"`
	ErrorLimit     int64      `json:"error_limit_remain"`
	RateLimitGroup string     `json:"rate_limit_group,omitempty"`
	RateLimitLeft  string     `json:"rate_limit_remaining,omitempty"`
	PausedUntil    *time.Time `json:"paused_until,omitempty"`
}

// ESIClient is a polite client for EVE's public ESI API: it rate limits,
// honours the error limit and rate limit headers, and retries transient errors.
type ESIClient struct {
	base    string
	ua      string
	http    *http.Client
	limiter *RateLimiter
	sem     chan struct{}

	requests, errs, retries, errorLimit atomic.Int64
	rlMu                                sync.Mutex
	rlGroup, rlLeft                     string
}

// NewESIClient builds a client. rps limits request rate, concurrency limits
// in-flight requests.
func NewESIClient(base, userAgent string, rps float64, concurrency int) *ESIClient {
	if concurrency < 1 {
		concurrency = 1
	}
	c := &ESIClient{
		base:    base,
		ua:      userAgent,
		http:    &http.Client{Timeout: 60 * time.Second},
		limiter: NewRateLimiter(rps),
		sem:     make(chan struct{}, concurrency),
	}
	c.errorLimit.Store(100)
	return c
}

// Stats returns a snapshot of client counters.
func (c *ESIClient) Stats() ESIStats {
	c.rlMu.Lock()
	defer c.rlMu.Unlock()
	st := ESIStats{
		Requests:       c.requests.Load(),
		Errors:         c.errs.Load(),
		Retries:        c.retries.Load(),
		ErrorLimit:     c.errorLimit.Load(),
		RateLimitGroup: c.rlGroup,
		RateLimitLeft:  c.rlLeft,
	}
	if t := c.limiter.PausedUntil(); !t.IsZero() {
		st.PausedUntil = &t
	}
	return st
}

// response carries what callers need from an ESI response.
type response struct {
	Pages   int
	Expires time.Time
}

// Get performs a GET and decodes the JSON body into out.
func (c *ESIClient) Get(ctx context.Context, path string, out any) (*response, error) {
	return c.do(ctx, http.MethodGet, path, nil, out)
}

// Post performs a POST with a JSON body.
func (c *ESIClient) Post(ctx context.Context, path string, body any, out any) (*response, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return c.do(ctx, http.MethodPost, path, b, out)
}

func (c *ESIClient) do(ctx context.Context, method, path string, body []byte, out any) (*response, error) {
	const maxAttempts = 5
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			c.retries.Add(1)
			backoff := time.Duration(1<<attempt) * time.Second
			if err := sleepCtx(ctx, backoff); err != nil {
				return nil, err
			}
		}
		resp, retry, err := c.once(ctx, method, path, body, out)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !retry || ctx.Err() != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

// once performs a single attempt. It reports whether the error is retryable.
func (c *ESIClient) once(ctx context.Context, method, path string, body []byte, out any) (*response, bool, error) {
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, false, err
	}
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	defer func() { <-c.sem }()

	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rdr)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Compatibility-Date", compatibilityDate)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	c.requests.Add(1)
	res, err := c.http.Do(req)
	if err != nil {
		c.errs.Add(1)
		return nil, true, err
	}
	defer res.Body.Close()
	c.observeHeaders(res)

	if res.StatusCode >= 200 && res.StatusCode < 300 {
		r := &response{Pages: 1}
		if p, err := strconv.Atoi(res.Header.Get("X-Pages")); err == nil && p > 0 {
			r.Pages = p
		}
		if t, err := http.ParseTime(res.Header.Get("Expires")); err == nil {
			r.Expires = t
		}
		// 204 (e.g. a public contract without items) has no body to decode.
		if out != nil && res.StatusCode != http.StatusNoContent {
			if err := json.NewDecoder(res.Body).Decode(out); err != nil {
				c.errs.Add(1)
				return nil, true, fmt.Errorf("esi: decode %s: %w", path, err)
			}
		}
		return r, false, nil
	}

	c.errs.Add(1)
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
	httpErr := &HTTPError{Status: res.StatusCode, Path: path, Body: strings.TrimSpace(string(msg))}
	switch {
	case res.StatusCode == http.StatusNotFound:
		return nil, false, ErrNotFound
	case res.StatusCode == 420 || res.StatusCode == http.StatusTooManyRequests:
		wait := retryAfter(res, 60*time.Second)
		c.limiter.PauseFor(wait)
		return nil, true, httpErr
	case res.StatusCode >= 500:
		return nil, true, httpErr
	default:
		return nil, false, httpErr
	}
}

// observeHeaders reacts to ESI's error-limit and rate-limit headers by pausing
// all traffic before we get banned.
func (c *ESIClient) observeHeaders(res *http.Response) {
	if remain, err := strconv.Atoi(res.Header.Get("X-Esi-Error-Limit-Remain")); err == nil {
		c.errorLimit.Store(int64(remain))
		if remain < 20 {
			reset, _ := strconv.Atoi(res.Header.Get("X-Esi-Error-Limit-Reset"))
			c.limiter.PauseFor(time.Duration(reset+1) * time.Second)
		}
	}
	if group := res.Header.Get("X-Ratelimit-Group"); group != "" {
		left := res.Header.Get("X-Ratelimit-Remaining")
		c.rlMu.Lock()
		c.rlGroup, c.rlLeft = group, left
		c.rlMu.Unlock()
		// Back off when a rate limit bucket is almost empty.
		if n, err := strconv.Atoi(left); err == nil && n < 50 {
			c.limiter.PauseFor(15 * time.Second)
		}
	}
}

func retryAfter(res *http.Response, def time.Duration) time.Duration {
	if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	if s, err := strconv.Atoi(res.Header.Get("X-Esi-Error-Limit-Reset")); err == nil && s > 0 {
		return time.Duration(s+1) * time.Second
	}
	return def
}

// ---- Typed endpoints ----

// ESIRegion is /universe/regions/{id}.
type ESIRegion struct {
	RegionID       int    `json:"region_id"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	Constellations []int  `json:"constellations"`
}

// ESIMarketGroup is /markets/groups/{id}.
type ESIMarketGroup struct {
	MarketGroupID int    `json:"market_group_id"`
	ParentGroupID *int   `json:"parent_group_id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Types         []int  `json:"types"`
}

// ESIName is an entry from POST /universe/names.
type ESIName struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
}

// ESIType is /universe/types/{id} (subset).
type ESIType struct {
	TypeID         int     `json:"type_id"`
	Name           string  `json:"name"`
	Description    string  `json:"description"`
	GroupID        int     `json:"group_id"`
	MarketGroupID  int     `json:"market_group_id"`
	Volume         float64 `json:"volume"`
	PackagedVolume float64 `json:"packaged_volume"`
	Published      bool    `json:"published"`
}

// ESIOrder is a market order from /markets/{region}/orders.
type ESIOrder struct {
	OrderID      int64   `json:"order_id"`
	TypeID       int     `json:"type_id"`
	IsBuyOrder   bool    `json:"is_buy_order"`
	Price        float64 `json:"price"`
	VolumeRemain int64   `json:"volume_remain"`
	LocationID   int64   `json:"location_id"`
	SystemID     int     `json:"system_id"`
}

// ESIHistory is a daily row from /markets/{region}/history.
type ESIHistory struct {
	Date       string  `json:"date"`
	Average    float64 `json:"average"`
	Highest    float64 `json:"highest"`
	Lowest     float64 `json:"lowest"`
	Volume     int64   `json:"volume"`
	OrderCount int64   `json:"order_count"`
}

// ESIPrice is an entry from /markets/prices.
type ESIPrice struct {
	TypeID        int     `json:"type_id"`
	AveragePrice  float64 `json:"average_price"`
	AdjustedPrice float64 `json:"adjusted_price"`
}

// ESIServerStatus is /status.
type ESIServerStatus struct {
	Players       int    `json:"players"`
	ServerVersion string `json:"server_version"`
	StartTime     string `json:"start_time"`
	VIP           bool   `json:"vip"`
}

func (c *ESIClient) RegionIDs(ctx context.Context) ([]int, error) {
	var ids []int
	_, err := c.Get(ctx, "/universe/regions/", &ids)
	return ids, err
}

func (c *ESIClient) Region(ctx context.Context, id int) (*ESIRegion, error) {
	var r ESIRegion
	_, err := c.Get(ctx, fmt.Sprintf("/universe/regions/%d/", id), &r)
	return &r, err
}

func (c *ESIClient) MarketGroupIDs(ctx context.Context) ([]int, error) {
	var ids []int
	_, err := c.Get(ctx, "/markets/groups/", &ids)
	return ids, err
}

func (c *ESIClient) MarketGroup(ctx context.Context, id int) (*ESIMarketGroup, error) {
	var g ESIMarketGroup
	_, err := c.Get(ctx, fmt.Sprintf("/markets/groups/%d/", id), &g)
	return &g, err
}

func (c *ESIClient) Type(ctx context.Context, id int) (*ESIType, error) {
	var t ESIType
	_, err := c.Get(ctx, fmt.Sprintf("/universe/types/%d/", id), &t)
	return &t, err
}

// Names resolves up to 1000 IDs per call.
func (c *ESIClient) Names(ctx context.Context, ids []int) ([]ESIName, error) {
	var out []ESIName
	_, err := c.Post(ctx, "/universe/names/", ids, &out)
	return out, err
}

// OrdersPage fetches one page of all orders in a region.
func (c *ESIClient) OrdersPage(ctx context.Context, regionID, page int) ([]ESIOrder, *response, error) {
	var out []ESIOrder
	r, err := c.Get(ctx, fmt.Sprintf("/markets/%d/orders/?order_type=all&page=%d", regionID, page), &out)
	return out, r, err
}

func (c *ESIClient) History(ctx context.Context, regionID, typeID int) ([]ESIHistory, error) {
	var out []ESIHistory
	_, err := c.Get(ctx, fmt.Sprintf("/markets/%d/history/?type_id=%d", regionID, typeID), &out)
	return out, err
}

// Route returns the systems on a route; flag is "shortest", "secure" or "insecure".
func (c *ESIClient) Route(ctx context.Context, origin, dest int, flag string) ([]int, error) {
	var out []int
	_, err := c.Get(ctx, fmt.Sprintf("/route/%d/%d/?flag=%s", origin, dest, flag), &out)
	return out, err
}

func (c *ESIClient) Prices(ctx context.Context) ([]ESIPrice, error) {
	var out []ESIPrice
	_, err := c.Get(ctx, "/markets/prices/", &out)
	return out, err
}

func (c *ESIClient) ServerStatus(ctx context.Context) (*ESIServerStatus, error) {
	var s ESIServerStatus
	_, err := c.Get(ctx, "/status/", &s)
	return &s, err
}
