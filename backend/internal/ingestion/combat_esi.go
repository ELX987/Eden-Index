package ingestion

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"eden-index/internal/service"
)

var killmailHashPattern = regexp.MustCompile(`^[0-9a-fA-F]{8,128}$`)

func validKillmailHash(h string) bool {
	return killmailHashPattern.MatchString(strings.TrimSpace(h))
}

type ESIKillmail struct {
	KillmailID    int64                 `json:"killmail_id"`
	KillmailHash  string                `json:"killmail_hash,omitempty"`
	Hash          string                `json:"hash,omitempty"`
	KillmailTime  string                `json:"killmail_time"`
	SolarSystemID int                   `json:"solar_system_id"`
	Victim        ESIKillmailVictim     `json:"victim"`
	Attackers     []ESIKillmailAttacker `json:"attackers"`
}

type ESIKillmailVictim struct {
	CharacterID   int64             `json:"character_id"`
	CorporationID int64             `json:"corporation_id"`
	AllianceID    int64             `json:"alliance_id"`
	ShipTypeID    int               `json:"ship_type_id"`
	Items         []ESIKillmailItem `json:"items"`
	DamageTaken   int64             `json:"damage_taken"`
}

type ESIKillmailItem struct {
	ItemTypeID        int `json:"item_type_id"`
	QuantityDestroyed int `json:"quantity_destroyed"`
	QuantityDropped   int `json:"quantity_dropped"`
	Flag              int `json:"flag"`
	Singleton         int `json:"singleton"`
}

type ESIKillmailAttacker struct {
	CharacterID    int64   `json:"character_id"`
	CorporationID  int64   `json:"corporation_id"`
	AllianceID     int64   `json:"alliance_id"`
	ShipTypeID     int     `json:"ship_type_id"`
	WeaponTypeID   int     `json:"weapon_type_id"`
	DamageDone     int64   `json:"damage_done"`
	FinalBlow      bool    `json:"final_blow"`
	SecurityStatus float64 `json:"security_status"`
}

func (c *ESIClient) Killmail(ctx context.Context, id int64, hash string) (*ESIKillmail, []byte, error) {
	if id <= 0 {
		return nil, nil, fmt.Errorf("esi killmail: invalid killmail id %d", id)
	}
	hash = strings.TrimSpace(hash)
	if !validKillmailHash(hash) {
		return nil, nil, fmt.Errorf("esi killmail %d: missing or invalid hash", id)
	}
	path := fmt.Sprintf("/killmails/%d/%s/", id, hash)
	var raw json.RawMessage
	if _, err := c.Get(ctx, path, &raw); err != nil {
		return nil, nil, err
	}
	body := append([]byte(nil), raw...)
	var km ESIKillmail
	if err := json.Unmarshal(body, &km); err != nil {
		return nil, nil, fmt.Errorf("esi killmail %d: decode payload: %w", id, err)
	}
	if km.KillmailID == 0 {
		km.KillmailID = id
	}
	if km.KillmailID != id {
		return nil, nil, fmt.Errorf("esi killmail %d: payload killmail_id %d does not match", id, km.KillmailID)
	}
	if strings.TrimSpace(km.KillmailHash) == "" {
		if strings.TrimSpace(km.Hash) != "" {
			km.KillmailHash = strings.TrimSpace(km.Hash)
		} else {
			km.KillmailHash = hash
		}
	}
	return &km, body, nil
}

func (c *ESIClient) InsurancePrices(ctx context.Context) ([]service.InsurancePrice, error) {
	var raw []struct {
		TypeID int `json:"type_id"`
		Levels []struct {
			Name   string  `json:"name"`
			Cost   float64 `json:"cost"`
			Payout float64 `json:"payout"`
		} `json:"levels"`
	}
	if _, err := c.Get(ctx, "/insurance/prices/", &raw); err != nil {
		return nil, err
	}
	out := make([]service.InsurancePrice, 0, len(raw)*6)
	for _, item := range raw {
		if item.TypeID <= 0 {
			continue
		}
		for _, lvl := range item.Levels {
			name := strings.ToLower(strings.TrimSpace(lvl.Name))
			if name == "" || len(name) > 32 {
				continue
			}
			if math.IsNaN(lvl.Cost) || math.IsInf(lvl.Cost, 0) || math.IsNaN(lvl.Payout) || math.IsInf(lvl.Payout, 0) {
				continue
			}
			if lvl.Cost < 0 || lvl.Payout < 0 {
				continue
			}
			out = append(out, service.InsurancePrice{
				TypeID: item.TypeID,
				Level:  name,
				Cost:   lvl.Cost,
				Payout: lvl.Payout,
			})
		}
	}
	return out, nil
}

func (c *ESIClient) ResolveNames(ctx context.Context, ids []int64, batchSize int) (map[int]string, []ESIName, error) {
	if batchSize <= 0 || batchSize > combatNameBatchSize {
		batchSize = combatNameBatchSize
	}
	seen := map[int64]bool{}
	uniq := make([]int64, 0, min(len(ids), combatMaxNameResolutionIDs))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		if int64(int(id)) != id {
			continue
		}
		seen[id] = true
		uniq = append(uniq, id)
		if len(uniq) >= combatMaxNameResolutionIDs {
			break
		}
	}
	sort.Slice(uniq, func(i, j int) bool { return uniq[i] < uniq[j] })
	names := map[int]string{}
	resolved := make([]ESIName, 0, len(uniq))
	var firstErr error
	for start := 0; start < len(uniq); start += batchSize {
		if err := ctx.Err(); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		end := min(start+batchSize, len(uniq))
		req := make([]int, 0, end-start)
		for _, id := range uniq[start:end] {
			req = append(req, int(id))
		}
		got, err := c.Names(ctx, req)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, n := range got {
			name := strings.TrimSpace(n.Name)
			if n.ID <= 0 || name == "" {
				continue
			}
			names[n.ID] = name
			resolved = append(resolved, ESIName{ID: n.ID, Name: name, Category: n.Category})
		}
	}
	return names, resolved, firstErr
}
