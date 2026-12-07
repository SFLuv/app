package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// event_signups_report answers "who signed up for what, and when". It covers
// sign-ups made through SFLuv's own form (events with signup_mode 'internal').
// Events whose sign-up is an outside link (Mobilize, SignUpGenius, a partner's
// site) hold their lists elsewhere, so they have no rows here; the per-event
// summary says which mode each event uses so an empty list is not mistaken for
// nobody coming.
func (a *reportCore) registerEventSignupTools(s *server.MCPServer) {
	a.addTool(s, mcp.NewTool("event_signups_report",
		mcp.WithDescription("Volunteer event sign-ups made through SFLuv's own sign-up form: who (name, email, account id), which event, when they signed up, whether they confirmed their email, and whether they cancelled. Filter by event, event title, or a sign-up time window (e.g. \"who signed up yesterday afternoon\"). Events using an outside sign-up link (Mobilize, SignUpGenius, a partner's page) have no rows here: their lists live on that site. The events summary gives each matched event's sign-up mode and live count."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithString("event_id", mcp.Description("Optional exact event id.")),
		mcp.WithString("search", mcp.Description("Optional case-insensitive search over event title.")),
		mcp.WithString("since", mcp.Description("Optional RFC3339 time: only sign-ups made at or after it, e.g. 2026-12-06T13:00:00-08:00.")),
		mcp.WithString("until", mcp.Description("Optional RFC3339 time: only sign-ups made before it.")),
		mcp.WithBoolean("upcoming_only", mcp.Description("Only events that have not started yet. Defaults to false.")),
		mcp.WithBoolean("include_cancelled", mcp.Description("Also list sign-ups that were cancelled. Defaults to false.")),
		mcp.WithNumber("page", mcp.Description("Zero-based page number.")),
		mcp.WithNumber("count", mcp.Description("Rows per page, capped at 500.")),
	), a.eventSignupsReport)
}

type eventSignupRow struct {
	SignupID     string  `json:"signup_id"`
	EventID      string  `json:"event_id"`
	EventTitle   string  `json:"event_title"`
	EventStartAt *string `json:"event_start_at,omitempty"`
	FirstName    string  `json:"first_name"`
	LastName     string  `json:"last_name"`
	Email        string  `json:"email"`
	UserID       *string `json:"user_id,omitempty"`
	Source       string  `json:"source"`
	SignedUpAt   *string `json:"signed_up_at"`
	Confirmed    bool    `json:"confirmed"`
	ConfirmedAt  *string `json:"confirmed_at,omitempty"`
	CancelledAt  *string `json:"cancelled_at,omitempty"`
}

type eventSignupSummary struct {
	EventID         string  `json:"event_id"`
	EventTitle      string  `json:"event_title"`
	EventStartAt    *string `json:"event_start_at,omitempty"`
	SignupMode      string  `json:"signup_mode"`
	MaxParticipants int     `json:"max_participants"`
	LiveSignups     int     `json:"live_signups"`
	Confirmed       int     `json:"confirmed"`
	HostedBySFLuv   bool    `json:"hosted_by_sfluv"`
}

func unixToRFC3339(v *int64) *string {
	if v == nil || *v <= 0 {
		return nil
	}
	s := time.Unix(*v, 0).UTC().Format(time.RFC3339)
	return &s
}

func optionalRFC3339(request mcp.CallToolRequest, name string) (int64, error) {
	raw := strings.TrimSpace(request.GetString(name, ""))
	if raw == "" {
		return 0, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return 0, errors.New(name + " must be an RFC3339 time, e.g. 2026-12-06T13:00:00-08:00")
	}
	return t.Unix(), nil
}

func (a *reportCore) eventSignupsReport(ctx context.Context, request mcp.CallToolRequest) (any, error) {
	eventID := strings.TrimSpace(request.GetString("event_id", ""))
	search := strings.TrimSpace(request.GetString("search", ""))
	searchPattern := ""
	if search != "" {
		searchPattern = "%" + search + "%"
	}
	since, err := optionalRFC3339(request, "since")
	if err != nil {
		return nil, err
	}
	until, err := optionalRFC3339(request, "until")
	if err != nil {
		return nil, err
	}
	upcomingOnly := request.GetBool("upcoming_only", false)
	includeCancelled := request.GetBool("include_cancelled", false)
	page := max(0, request.GetInt("page", 0))
	limit := safeLimit(request.GetInt("count", defaultLimit))
	offset := page * limit
	now := time.Now().Unix()

	signups := []eventSignupRow{}
	events := []eventSignupSummary{}
	err = withReadOnlyTx(ctx, a.botDB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT s.id, e.id, e.title, e.start_at,
				s.first_name, s.last_name, s.email, s.user_id, s.source,
				s.created_at, s.confirmed_at, s.cancelled_at
			FROM event_signups s
			JOIN events e ON e.id = s.event_id
			WHERE ($1 = '' OR e.id = $1)
			AND ($2 = '' OR e.title ILIKE $2)
			AND ($3 = 0 OR s.created_at >= $3)
			AND ($4 = 0 OR s.created_at < $4)
			AND (NOT $5 OR e.start_at > $6)
			AND ($7 OR s.cancelled_at IS NULL)
			ORDER BY s.created_at DESC, s.id
			LIMIT $8 OFFSET $9;
		`, eventID, searchPattern, since, until, upcomingOnly, now, includeCancelled, limit, offset)
		if err != nil {
			return err
		}
		for rows.Next() {
			var row eventSignupRow
			var startAt, createdAt, confirmedAt, cancelledAt *int64
			if err := rows.Scan(&row.SignupID, &row.EventID, &row.EventTitle, &startAt,
				&row.FirstName, &row.LastName, &row.Email, &row.UserID, &row.Source,
				&createdAt, &confirmedAt, &cancelledAt); err != nil {
				rows.Close()
				return err
			}
			row.EventStartAt = unixToRFC3339(startAt)
			row.SignedUpAt = unixToRFC3339(createdAt)
			row.Confirmed = confirmedAt != nil
			row.ConfirmedAt = unixToRFC3339(confirmedAt)
			row.CancelledAt = unixToRFC3339(cancelledAt)
			signups = append(signups, row)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		// The matched events, whatever their sign-up mode, so an event with an
		// outside sign-up link shows up as such instead of as an empty list.
		// Only when the caller named events: a bare time window is about
		// sign-ups, not every event ever.
		if eventID == "" && searchPattern == "" && !upcomingOnly {
			return nil
		}
		erows, err := tx.Query(ctx, `
			SELECT e.id, e.title, e.start_at, e.signup_mode, COALESCE(e.max_participants, 0),
				(e.organization_id IS NULL OR e.organization_id = 0),
				COUNT(s.id) FILTER (WHERE s.cancelled_at IS NULL)::int,
				COUNT(s.id) FILTER (WHERE s.cancelled_at IS NULL AND s.confirmed_at IS NOT NULL)::int
			FROM events e
			LEFT JOIN event_signups s ON s.event_id = e.id
			WHERE ($1 = '' OR e.id = $1)
			AND ($2 = '' OR e.title ILIKE $2)
			AND (NOT $3 OR e.start_at > $4)
			GROUP BY e.id
			ORDER BY e.start_at ASC
			LIMIT 200;
		`, eventID, searchPattern, upcomingOnly, now)
		if err != nil {
			return err
		}
		defer erows.Close()
		for erows.Next() {
			var ev eventSignupSummary
			var startAt *int64
			if err := erows.Scan(&ev.EventID, &ev.EventTitle, &startAt, &ev.SignupMode, &ev.MaxParticipants,
				&ev.HostedBySFLuv, &ev.LiveSignups, &ev.Confirmed); err != nil {
				return err
			}
			ev.EventStartAt = unixToRFC3339(startAt)
			events = append(events, ev)
		}
		return erows.Err()
	})
	if err != nil {
		return nil, err
	}

	out := map[string]any{
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"page":         page,
		"count":        limit,
		"note":         "Times are UTC. Only sign-ups through SFLuv's own form are recorded; signup_mode 'external' events keep their lists on the outside site, and 'none' events take no sign-ups. confirmed=false means a website sign-up whose email link was not clicked yet.",
		"signups":      signups,
	}
	if len(events) > 0 {
		out["events"] = events
	}
	return out, nil
}
