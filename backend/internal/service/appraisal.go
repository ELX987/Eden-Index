package service

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------------------
// Appraisal: value a pasted list of items (inventory window, contract, EFT
// fitting, multibuy or plain "qty name" lines) at a trade hub or region.

// AppraisalLine is one parsed input line before name resolution.
type AppraisalLine struct {
	Name string
	Qty  int64
	Raw  string // the whole line, tried when Name doesn't resolve ("3 Example Item" is a name, not 3x)
}

const maxAppraisalLines = 1000

var (
	// "1,000 Tritanium" / "1000x Tritanium" / "Tritanium x1000" / "Tritanium 1000"
	qtyPrefix = regexp.MustCompile(`^(\d[\d,.' ]*)\s*x?\s+(.+)$`)
	qtySuffix = regexp.MustCompile(`^(.+?)\s+x?\s*(\d[\d,.' ]*)$`)
)

// parseQty reads EVE-formatted quantities ("1,000", "1.000", "1 000", "1'000").
func parseQty(s string) (int64, bool) {
	s = strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		if r == ',' || r == '.' || r == ' ' || r == '\'' || r == ' ' {
			return -1
		}
		return '!'
	}, strings.TrimSpace(s))
	if s == "" || strings.Contains(s, "!") {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0
}

// ParseAppraisal turns pasted text into item names and quantities. Duplicate
// names are merged case-insensitively. Names are resolved by Appraise.
func ParseAppraisal(text string) []AppraisalLine {
	var out []AppraisalLine
	idx := map[string]int{}
	add := func(name, raw string, qty int64) {
		name = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), "*"))
		if name == "" || qty <= 0 {
			return
		}
		k := strings.ToLower(name)
		if i, ok := idx[k]; ok {
			out[i].Qty += qty
			return
		}
		if len(out) >= maxAppraisalLines {
			return
		}
		idx[k] = len(out)
		out = append(out, AppraisalLine{Name: name, Qty: qty, Raw: raw})
	}
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		// EFT header "[Rifter, My fit]" names the hull; "[Empty High slot]" is filler.
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inner := line[1 : len(line)-1]
			if !strings.HasPrefix(strings.ToLower(inner), "empty ") {
				hull, _, _ := strings.Cut(inner, ",")
				add(hull, "", 1)
			}
			continue
		}
		// Tab-separated inventory / contract windows: name, then quantity
		// (blank for unstackable items).
		if strings.Contains(line, "\t") {
			cols := strings.Split(line, "\t")
			qty := int64(1)
			if len(cols) > 1 {
				if n, ok := parseQty(cols[1]); ok {
					qty = n
				}
			}
			add(cols[0], "", qty)
			continue
		}
		if m := qtyPrefix.FindStringSubmatch(line); m != nil {
			if n, ok := parseQty(m[1]); ok {
				add(m[2], line, n)
				continue
			}
		}
		if m := qtySuffix.FindStringSubmatch(line); m != nil {
			if n, ok := parseQty(m[2]); ok {
				add(m[1], line, n)
				continue
			}
		}
		add(line, "", 1)
	}
	return out
}

// AppraisalItem is one priced line.
type AppraisalItem struct {
	TypeID    int      `json:"type_id"`
	Name      string   `json:"name"`
	Qty       int64    `json:"qty"`
	Volume    *float64 `json:"packaged_volume,omitempty"`
	SellP5    *float64 `json:"sell_p5"`
	SellMin   *float64 `json:"sell_min"`
	BuyMax    *float64 `json:"buy_max"`
	SellStock int64    `json:"sell_stock"`
	BuyDepth  int64    `json:"buy_depth"`
	// Best hub to sell into buy orders, by buy_max.
	BestBuyHub   int      `json:"best_buy_hub,omitempty"`
	BestBuyPrice *float64 `json:"best_buy_price,omitempty"`
}

// AppraisalTotals sums a location's prices over all priced items.
type AppraisalTotals struct {
	LocationID int     `json:"location_id"`
	Sell       float64 `json:"sell"`    // qty x sell_p5
	Buy        float64 `json:"buy"`     // qty x buy_max
	Missing    int     `json:"missing"` // items without a sell price here
}

type Appraisal struct {
	LocationID int               `json:"location_id"`
	Items      []AppraisalItem   `json:"items"`
	Unknown    []string          `json:"unknown"`
	Totals     AppraisalTotals   `json:"totals"`
	Hubs       []AppraisalTotals `json:"hubs"`
	VolumeM3   float64           `json:"volume_m3"`
}

// Appraise parses text and prices it at location (a region or hub station id).
func (a *Analysis) Appraise(ctx context.Context, text string, location int) (*Appraisal, error) {
	lines := ParseAppraisal(text)
	out := &Appraisal{LocationID: location, Items: []AppraisalItem{}, Unknown: []string{}}
	if len(lines) == 0 {
		out.Totals.LocationID = location
		return out, nil
	}
	// Resolve names: the parsed name, else the whole line (qty 1), else an
	// EFT "Module, Charge" pair as two items.
	var names []string
	for _, l := range lines {
		names = append(names, l.Name)
		if l.Raw != "" {
			names = append(names, l.Raw)
		}
		if a, b, ok := strings.Cut(l.Name, ","); ok {
			names = append(names, a, b)
		}
	}
	types, err := a.DB.TypesByNames(ctx, names)
	if err != nil {
		return nil, err
	}
	lookup := func(n string) (Type, bool) {
		t, ok := types[strings.ToLower(strings.TrimSpace(n))]
		return t, ok
	}
	qty := map[int]int64{}
	byID := map[int]Type{}
	var order []int
	take := func(t Type, q int64) {
		if _, seen := qty[t.TypeID]; !seen {
			order = append(order, t.TypeID)
			byID[t.TypeID] = t
		}
		qty[t.TypeID] += q
	}
	for _, l := range lines {
		if t, ok := lookup(l.Name); ok {
			take(t, l.Qty)
			continue
		}
		if t, ok := lookup(l.Raw); ok && l.Raw != "" {
			take(t, 1)
			continue
		}
		if a, b, ok := strings.Cut(l.Name, ","); ok {
			ta, okA := lookup(a)
			tb, okB := lookup(b)
			if okA {
				take(ta, l.Qty)
			}
			if okB {
				take(tb, l.Qty)
			}
			if okA || okB {
				continue
			}
		}
		out.Unknown = append(out.Unknown, l.Name)
	}
	if len(order) == 0 {
		out.Totals.LocationID = location
		return out, nil
	}
	locs := []int{location}
	for _, h := range Hubs {
		if h.StationID != location {
			locs = append(locs, h.StationID)
		}
	}
	snaps, err := a.DB.CurrentSnapshotsForTypes(ctx, order, locs)
	if err != nil {
		return nil, err
	}
	by := map[[2]int]*Snapshot{}
	for i := range snaps {
		by[[2]int{snaps[i].TypeID, snaps[i].RegionID}] = &snaps[i]
	}
	hubTotals := map[int]*AppraisalTotals{}
	for _, h := range Hubs {
		hubTotals[h.StationID] = &AppraisalTotals{LocationID: h.StationID}
	}
	out.Totals.LocationID = location
	for _, id := range order {
		t := byID[id]
		q := qty[id]
		it := AppraisalItem{TypeID: id, Name: t.Name, Qty: q, Volume: t.PackagedVolume}
		if t.PackagedVolume != nil {
			out.VolumeM3 += *t.PackagedVolume * float64(q)
		}
		if s := by[[2]int{id, location}]; s != nil {
			it.SellP5, it.SellMin, it.BuyMax = s.SellP5, s.SellMin, s.BuyMax
			it.SellStock, it.BuyDepth = s.SellVolume, s.BuyVolume
		}
		if it.SellP5 != nil {
			out.Totals.Sell += *it.SellP5 * float64(q)
		} else {
			out.Totals.Missing++
		}
		if it.BuyMax != nil {
			out.Totals.Buy += *it.BuyMax * float64(q)
		}
		for _, h := range Hubs {
			s := by[[2]int{id, h.StationID}]
			ht := hubTotals[h.StationID]
			if s == nil || s.SellP5 == nil {
				ht.Missing++
			} else {
				ht.Sell += *s.SellP5 * float64(q)
			}
			if s != nil && s.BuyMax != nil {
				ht.Buy += *s.BuyMax * float64(q)
				if it.BestBuyPrice == nil || *s.BuyMax > *it.BestBuyPrice {
					it.BestBuyHub, it.BestBuyPrice = h.StationID, ptr(*s.BuyMax)
				}
			}
		}
		out.Items = append(out.Items, it)
	}
	for _, h := range Hubs {
		out.Hubs = append(out.Hubs, *hubTotals[h.StationID])
	}
	sort.SliceStable(out.Items, func(i, j int) bool {
		return valueOr(out.Items[i].SellP5, 0)*float64(out.Items[i].Qty) > valueOr(out.Items[j].SellP5, 0)*float64(out.Items[j].Qty)
	})
	return out, nil
}
