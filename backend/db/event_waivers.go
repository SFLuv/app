package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Event waivers: which forms an event requires (bot database) and who has
// signed them (app database). The two databases share no foreign keys, so the
// handlers stitch them together. See docs/features/event-waivers.md.

// ── Bot database: what an event requires ─────────────────────────────────────

// GetEventWaiverFormIds returns each event's attached form ids, in the order
// the organizer put them. Events with none are absent from the map.
func (s *BotDB) GetEventWaiverFormIds(ctx context.Context, eventIds []string) (map[string][]string, error) {
	out := map[string][]string{}
	if len(eventIds) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT event_id, form_id FROM event_waivers
		WHERE event_id = ANY($1)
		ORDER BY event_id, position, form_id;
	`, eventIds)
	if err != nil {
		return nil, fmt.Errorf("error loading event waivers: %s", err)
	}
	defer rows.Close()
	for rows.Next() {
		var eventId, formId string
		if err := rows.Scan(&eventId, &formId); err != nil {
			return nil, err
		}
		out[eventId] = append(out[eventId], formId)
	}
	return out, rows.Err()
}

// SeriesEventIdsFrom returns the event and every later occurrence of its series
// that has not ended. Attaching waivers to an occurrence applies to the rest of
// the series too, the way the series generator copies everything forward.
func (s *BotDB) SeriesEventIdsFrom(ctx context.Context, eventId string) ([]string, error) {
	rows, err := s.db.Query(ctx, `
		SELECT later.id
		FROM events this
		JOIN events later ON later.id = this.id OR (
			this.series_id IS NOT NULL
			AND later.series_id = this.series_id
			AND later.series_index > this.series_index
			AND later.cancelled_at IS NULL
			AND (later.expiration = 0 OR later.expiration > $2)
		)
		WHERE this.id = $1;
	`, eventId, time.Now().Unix())
	if err != nil {
		return nil, fmt.Errorf("error loading series events: %s", err)
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// SetEventWaivers replaces the attached waivers on each of the given events.
func (s *BotDB) SetEventWaivers(ctx context.Context, eventIds []string, formIds []string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())

	for _, eventId := range eventIds {
		if _, err := tx.Exec(ctx, `DELETE FROM event_waivers WHERE event_id = $1;`, eventId); err != nil {
			return fmt.Errorf("error clearing event waivers: %s", err)
		}
		for position, formId := range formIds {
			if _, err := tx.Exec(ctx, `
				INSERT INTO event_waivers (event_id, form_id, position) VALUES ($1, $2, $3)
				ON CONFLICT (event_id, form_id) DO NOTHING;
			`, eventId, formId, position); err != nil {
				return fmt.Errorf("error attaching event waiver: %s", err)
			}
		}
	}
	return tx.Commit(ctx)
}

// GetUpcomingEventsUsingForm lists events that have not ended or been
// cancelled and still require the form. Past events are left out: closing the
// form changes nothing for them.
func (s *BotDB) GetUpcomingEventsUsingForm(ctx context.Context, formId string) ([]structs.SiteFormEventUse, error) {
	rows, err := s.db.Query(ctx, `
		SELECT e.id, COALESCE(e.title, ''), e.start_at
		FROM event_waivers w
		JOIN events e ON e.id = w.event_id
		WHERE w.form_id = $1
			AND e.cancelled_at IS NULL
			AND e.review_status <> 'rejected'
			AND (e.expiration = 0 OR e.expiration > $2)
		ORDER BY e.start_at, e.id
		LIMIT 200;
	`, formId, time.Now().Unix())
	if err != nil {
		return nil, fmt.Errorf("error loading events using a form: %s", err)
	}
	defer rows.Close()
	events := []structs.SiteFormEventUse{}
	for rows.Next() {
		var e structs.SiteFormEventUse
		if err := rows.Scan(&e.Id, &e.Title, &e.StartAt); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

// DeleteVolunteerSignup removes a signup outright. Used only to undo a signup
// whose waiver signatures could not be stored, so no half-done signup is left.
func (s *BotDB) DeleteVolunteerSignup(ctx context.Context, signupId string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM event_signups WHERE id = $1;`, signupId)
	return err
}

// RosterSignup is one live signup, as the organizer's roster shows it.
type RosterSignup struct {
	Id          string
	EventId     string
	UserId      *string
	Email       string
	FirstName   string
	LastName    string
	Source      string
	CreatedAt   int64
	ConfirmedAt *int64
}

const rosterSignupColumns = `id, event_id, user_id, email, first_name, last_name, source, created_at, confirmed_at`

func scanRosterSignup(row pgx.Row) (*RosterSignup, error) {
	r := &RosterSignup{}
	if err := row.Scan(&r.Id, &r.EventId, &r.UserId, &r.Email, &r.FirstName, &r.LastName, &r.Source, &r.CreatedAt, &r.ConfirmedAt); err != nil {
		return nil, err
	}
	return r, nil
}

// GetEventRoster returns the event's live (not cancelled) signups, oldest first.
func (s *BotDB) GetEventRoster(ctx context.Context, eventId string) ([]*RosterSignup, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+rosterSignupColumns+`
		FROM event_signups
		WHERE event_id = $1 AND cancelled_at IS NULL
		ORDER BY created_at, id;
	`, eventId)
	if err != nil {
		return nil, fmt.Errorf("error loading event roster: %s", err)
	}
	defer rows.Close()
	roster := []*RosterSignup{}
	for rows.Next() {
		r, err := scanRosterSignup(rows)
		if err != nil {
			return nil, err
		}
		roster = append(roster, r)
	}
	return roster, rows.Err()
}

// EnsureSignupWaiverToken returns the signup's reminder token, making one the
// first time it is asked for.
func (s *BotDB) EnsureSignupWaiverToken(ctx context.Context, signupId string) (string, error) {
	var token string
	err := s.db.QueryRow(ctx, `
		UPDATE event_signups
		SET waiver_token = CASE WHEN waiver_token = '' THEN $2 ELSE waiver_token END
		WHERE id = $1
		RETURNING waiver_token;
	`, signupId, uuid.NewString()).Scan(&token)
	return token, err
}

// ErrWaiverTokenNotFound means a reminder link no longer leads anywhere: the
// token is wrong, or the signup was cancelled.
var ErrWaiverTokenNotFound = errors.New("waiver link not found")

// GetSignupByWaiverToken resolves a reminder link to its live signup.
func (s *BotDB) GetSignupByWaiverToken(ctx context.Context, token string) (*RosterSignup, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrWaiverTokenNotFound
	}
	r, err := scanRosterSignup(s.db.QueryRow(ctx, `
		SELECT `+rosterSignupColumns+`
		FROM event_signups
		WHERE waiver_token = $1 AND cancelled_at IS NULL;
	`, token))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrWaiverTokenNotFound
	}
	return r, err
}

// ── App database: the forms and who signed them ──────────────────────────────

// minSignableVersionSQL is the oldest version of form f.id whose signature
// still counts: the latest version an editor marked as a material change, or 1.
const minSignableVersionSQL = `COALESCE((
	SELECT MAX(mv.version) FROM site_form_versions mv
	WHERE mv.form_id = f.id AND mv.requires_resign
), 1)`

// GetEventWaiverForms loads the given forms as event waivers, in the order
// given. Only waivers that are open on the public Forms page come back: a
// closed or archived form is no longer required by any event.
func (a *AppDB) GetEventWaiverForms(ctx context.Context, formIds []string) ([]*structs.EventWaiver, error) {
	if len(formIds) == 0 {
		return []*structs.EventWaiver{}, nil
	}
	now := time.Now().Unix()
	rows, err := a.db.Query(ctx, `
		SELECT f.id, f.slug, f.current_version, `+minSignableVersionSQL+`,
			v.title, v.summary, v.body, v.config
		FROM site_forms f
		JOIN site_form_versions v ON v.form_id = f.id AND v.version = f.current_version
		WHERE f.id = ANY($1)
			AND f.kind = 'waiver'
			AND f.archived_at IS NULL
			AND f.is_open AND (f.closes_at IS NULL OR f.closes_at > $2);
	`, formIds, now)
	if err != nil {
		return nil, fmt.Errorf("error loading event waiver forms: %s", err)
	}
	defer rows.Close()

	byId := map[string]*structs.EventWaiver{}
	for rows.Next() {
		w := &structs.EventWaiver{}
		var config []byte
		if err := rows.Scan(&w.FormId, &w.Slug, &w.Version, &w.MinVersion, &w.Title, &w.Summary, &w.Body, &config); err != nil {
			return nil, err
		}
		w.Config = parseSiteFormConfig(config)
		byId[w.FormId] = w
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	ordered := make([]*structs.EventWaiver, 0, len(byId))
	for _, id := range formIds {
		if w, ok := byId[id]; ok {
			ordered = append(ordered, w)
			delete(byId, id)
		}
	}
	return ordered, nil
}

// GetUserSignedWaivers returns which of the forms the user has a signature on
// that still counts: not withdrawn, and no older than the form's last material
// change.
func (a *AppDB) GetUserSignedWaivers(ctx context.Context, userId string, formIds []string) (map[string]bool, error) {
	signed := map[string]bool{}
	if strings.TrimSpace(userId) == "" || len(formIds) == 0 {
		return signed, nil
	}
	rows, err := a.db.Query(ctx, `
		SELECT DISTINCT s.form_id
		FROM site_form_signatures s
		JOIN site_forms f ON f.id = s.form_id
		WHERE s.form_id = ANY($1)
			AND s.user_id = $2
			AND s.withdrawn_at IS NULL
			AND s.version >= `+minSignableVersionSQL+`;
	`, formIds, userId)
	if err != nil {
		return nil, fmt.Errorf("error checking signed waivers: %s", err)
	}
	defer rows.Close()
	for rows.Next() {
		var formId string
		if err := rows.Scan(&formId); err != nil {
			return nil, err
		}
		signed[formId] = true
	}
	return signed, rows.Err()
}

// WaiverSignatureMatch is a signature that still counts, with what it can be
// matched to on a roster.
type WaiverSignatureMatch struct {
	Id         string
	FormId     string
	SignupId   *string
	UserId     *string
	SignerName string
	SignedAt   int64
}

// GetWaiverSignaturesFor returns the counting signatures on the given forms
// that were made for one of the signups, or by one of the users.
func (a *AppDB) GetWaiverSignaturesFor(ctx context.Context, formIds []string, signupIds []string, userIds []string) ([]WaiverSignatureMatch, error) {
	if len(formIds) == 0 || (len(signupIds) == 0 && len(userIds) == 0) {
		return []WaiverSignatureMatch{}, nil
	}
	rows, err := a.db.Query(ctx, `
		SELECT s.id, s.form_id, s.signup_id, s.user_id, s.signer_name, s.signed_at
		FROM site_form_signatures s
		JOIN site_forms f ON f.id = s.form_id
		WHERE s.form_id = ANY($1)
			AND (s.signup_id = ANY($2) OR s.user_id = ANY($3))
			AND s.withdrawn_at IS NULL
			AND s.version >= `+minSignableVersionSQL+`
		ORDER BY s.signed_at DESC;
	`, formIds, signupIds, userIds)
	if err != nil {
		return nil, fmt.Errorf("error loading roster signatures: %s", err)
	}
	defer rows.Close()
	matches := []WaiverSignatureMatch{}
	for rows.Next() {
		var m WaiverSignatureMatch
		if err := rows.Scan(&m.Id, &m.FormId, &m.SignupId, &m.UserId, &m.SignerName, &m.SignedAt); err != nil {
			return nil, err
		}
		matches = append(matches, m)
	}
	return matches, rows.Err()
}

// GetAttachableWaiverIds reports which forms can be attached to an event: a
// waiver, not archived, and open on the public Forms page.
func (a *AppDB) GetAttachableWaiverIds(ctx context.Context, formIds []string) (map[string]bool, error) {
	ok := map[string]bool{}
	forms, err := a.GetEventWaiverForms(ctx, formIds)
	if err != nil {
		return nil, err
	}
	for _, f := range forms {
		ok[f.FormId] = true
	}
	return ok, nil
}
