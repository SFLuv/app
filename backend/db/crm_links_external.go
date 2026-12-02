package db

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// SFLUV items that live outside the app database: volunteer events (bot
// database) and transactions (the indexer's database, read only).

func scanEventItems(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
	Close()
}) ([]CRMItem, error) {
	defer rows.Close()
	out := []CRMItem{}
	for rows.Next() {
		var it CRMItem
		var start int64
		var review string
		var cancelled *int64
		if err := rows.Scan(&it.Ref, &it.Title, &start, &review, &cancelled); err != nil {
			return nil, err
		}
		it.Type = "event"
		if start > 0 {
			it.Subtitle = time.Unix(start, 0).In(crmPacific()).Format("Mon Jan 2, 2006")
		}
		it.Status = review
		if cancelled != nil && *cancelled > 0 {
			it.Status = "cancelled"
		}
		it.Path = "/admin?tab=events"
		out = append(out, it)
	}
	return out, rows.Err()
}

const crmEventSelect = `SELECT id, COALESCE(NULLIF(title, ''), 'Volunteer event'), COALESCE(start_at, 0)::bigint, COALESCE(review_status, ''), cancelled_at FROM events`

// CRMSearchEvents finds volunteer events by title.
func (s *BotDB) CRMSearchEvents(ctx context.Context, q string, limit int) ([]CRMItem, error) {
	rows, err := s.db.Query(ctx, crmEventSelect+` WHERE title ILIKE $1 ORDER BY start_at DESC LIMIT $2;`, likeOf(q), limit)
	if err != nil {
		return nil, fmt.Errorf("error searching events: %w", err)
	}
	return scanEventItems(rows)
}

// CRMResolveEvents reads volunteer events by id.
func (s *BotDB) CRMResolveEvents(ctx context.Context, ids []string) (map[string]CRMItem, error) {
	out := map[string]CRMItem{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, crmEventSelect+` WHERE id = ANY($1);`, ids)
	if err != nil {
		return nil, fmt.Errorf("error reading events: %w", err)
	}
	items, err := scanEventItems(rows)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		out[it.Ref] = it
	}
	return out, nil
}

func shortAddress(a string) string {
	if len(a) < 12 {
		return a
	}
	return a[:6] + "…" + a[len(a)-4:]
}

// CRMTransfersByHash reads SFLUV transfers by transaction hash. Amounts are
// in base units (6 decimals).
func (p *PonderDB) CRMTransfersByHash(ctx context.Context, hashes []string) (map[string]CRMItem, error) {
	out := map[string]CRMItem{}
	if p == nil || len(hashes) == 0 {
		return out, nil
	}
	lower := make([]string, 0, len(hashes))
	for _, h := range hashes {
		lower = append(lower, strings.ToLower(h))
	}
	rows, err := p.db.Query(ctx, `
		SELECT LOWER(t.hash), t.amount::text, t.timestamp::bigint, t.from, t.to
		FROM transfer_event t WHERE LOWER(t.hash) = ANY($1)
		ORDER BY t.timestamp;
	`, lower)
	if err != nil {
		return nil, fmt.Errorf("error reading transfers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var hash, amount, from, to string
		var ts int64
		if err := rows.Scan(&hash, &amount, &ts, &from, &to); err != nil {
			return nil, err
		}
		whole := amount
		if n, ok := new(big.Float).SetString(amount); ok {
			whole = new(big.Float).Quo(n, big.NewFloat(1e6)).Text('f', 2)
		}
		it := CRMItem{
			Type:     "transaction",
			Ref:      hash,
			Title:    whole + " SFLUV",
			Subtitle: shortAddress(from) + " → " + shortAddress(to),
			Status:   time.Unix(ts, 0).In(crmPacific()).Format("Jan 2, 2006 3:04 PM"),
			Details:  map[string]string{"From": from, "To": to},
		}
		// A transaction with several transfers shows the first.
		if _, seen := out[hash]; !seen {
			out[hash] = it
		}
	}
	return out, rows.Err()
}
