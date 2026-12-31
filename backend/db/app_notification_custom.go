package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// Custom notifications: reminders a notification team sets for itself. See
// structs/notification_custom.go for the model. Every query here is scoped to
// an organization through the team, so an id from another organization reads
// as not found.

const customNotificationColumns = `c.id, c.team_id, c.label, c.description, c.schedule, c.paused,
	c.next_run_at, c.last_run_at, c.created_by, c.created_at, c.updated_at`

func scanCustomNotification(row pgx.Row) (structs.CustomNotification, error) {
	var c structs.CustomNotification
	var raw []byte
	if err := row.Scan(&c.Id, &c.TeamId, &c.Label, &c.Description, &raw, &c.Paused,
		&c.NextRunAt, &c.LastRunAt, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return c, err
	}
	if err := json.Unmarshal(raw, &c.Schedule); err != nil {
		return c, fmt.Errorf("error reading the schedule of custom notification %d: %w", c.Id, err)
	}
	c.Topic = structs.CustomNotificationTopicId(c.Id)
	c.Summary = c.Schedule.Summary()
	return c, nil
}

// ListCustomNotifications returns the custom notifications of some of an
// organization's teams, by team and then label.
func (a *AppDB) ListCustomNotifications(ctx context.Context, organizationId int64, teamIds []int64) ([]structs.CustomNotification, error) {
	rows, err := a.db.Query(ctx, `
		SELECT `+customNotificationColumns+`
		FROM notification_team_custom c
		JOIN notification_teams t ON t.id = c.team_id
		WHERE t.organization_id = $1 AND c.team_id = ANY($2::bigint[])
		ORDER BY c.team_id, LOWER(c.label), c.id;
	`, organizationId, teamIds)
	if err != nil {
		return nil, fmt.Errorf("error listing custom notifications: %w", err)
	}
	defer rows.Close()
	out := []structs.CustomNotification{}
	for rows.Next() {
		c, err := scanCustomNotification(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCustomNotification loads one, or nil when it is not in the organization.
func (a *AppDB) GetCustomNotification(ctx context.Context, organizationId int64, id int64) (*structs.CustomNotification, error) {
	c, err := scanCustomNotification(a.db.QueryRow(ctx, `
		SELECT `+customNotificationColumns+`
		FROM notification_team_custom c
		JOIN notification_teams t ON t.id = c.team_id
		WHERE t.organization_id = $1 AND c.id = $2;
	`, organizationId, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("error loading custom notification %d: %w", id, err)
	}
	return &c, nil
}

// CustomNotificationTopics is the topic definition of every custom
// notification in an organization, by topic id, for labels.
func (a *AppDB) CustomNotificationTopics(ctx context.Context, organizationId int64) (map[string]structs.NotificationTopicDefinition, error) {
	rows, err := a.db.Query(ctx, `
		SELECT `+customNotificationColumns+`
		FROM notification_team_custom c
		JOIN notification_teams t ON t.id = c.team_id
		WHERE t.organization_id = $1;
	`, organizationId)
	if err != nil {
		return nil, fmt.Errorf("error listing custom notification topics: %w", err)
	}
	defer rows.Close()
	out := map[string]structs.NotificationTopicDefinition{}
	for rows.Next() {
		c, err := scanCustomNotification(rows)
		if err != nil {
			return nil, err
		}
		def := c.TopicDefinition()
		out[def.Id] = def
	}
	return out, rows.Err()
}

// CreateCustomNotification adds a custom notification to a team, and the route
// that gives the team its topic. It returns the new id, or 0 when the team is
// not in the organization.
func (a *AppDB) CreateCustomNotification(
	ctx context.Context, organizationId int64, teamId int64, input structs.CustomNotificationInput,
	next *time.Time, actor string,
) (int64, error) {
	schedule, err := json.Marshal(input.Schedule)
	if err != nil {
		return 0, err
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("error starting custom notification create: %w", err)
	}
	defer tx.Rollback(ctx)

	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO notification_team_custom (team_id, label, description, schedule, paused, next_run_at, created_by)
		SELECT t.id, $3, $4, $5::jsonb, $6, $7, $8
		FROM notification_teams t
		WHERE t.organization_id = $1 AND t.id = $2
		RETURNING id;
	`, organizationId, teamId, input.Label, input.Description, string(schedule), input.Paused, next, actor).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("error creating custom notification: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO notification_routes (team_id, topic, created_by)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING;
	`, teamId, structs.CustomNotificationTopicId(id), actor); err != nil {
		return 0, fmt.Errorf("error routing custom notification %d: %w", id, err)
	}
	return id, tx.Commit(ctx)
}

// UpdateCustomNotification changes one's label, description, schedule and
// whether it is paused, and when it next goes out.
func (a *AppDB) UpdateCustomNotification(
	ctx context.Context, organizationId int64, id int64, input structs.CustomNotificationInput, next *time.Time,
) (bool, error) {
	schedule, err := json.Marshal(input.Schedule)
	if err != nil {
		return false, err
	}
	tag, err := a.db.Exec(ctx, `
		UPDATE notification_team_custom c
		SET label = $3, description = $4, schedule = $5::jsonb, paused = $6, next_run_at = $7, updated_at = NOW()
		FROM notification_teams t
		WHERE t.id = c.team_id AND t.organization_id = $1 AND c.id = $2;
	`, organizationId, id, input.Label, input.Description, string(schedule), input.Paused, next)
	if err != nil {
		return false, fmt.Errorf("error saving custom notification %d: %w", id, err)
	}
	return tag.RowsAffected() > 0, nil
}

// DeleteCustomNotification removes one, with its route and its rule. What it
// already sent stays in people's lists and history.
func (a *AppDB) DeleteCustomNotification(ctx context.Context, organizationId int64, id int64) (bool, error) {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("error starting custom notification delete: %w", err)
	}
	defer tx.Rollback(ctx)

	var teamId int64
	err = tx.QueryRow(ctx, `
		DELETE FROM notification_team_custom c
		USING notification_teams t
		WHERE t.id = c.team_id AND t.organization_id = $1 AND c.id = $2
		RETURNING c.team_id;
	`, organizationId, id).Scan(&teamId)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("error deleting custom notification %d: %w", id, err)
	}
	topic := structs.CustomNotificationTopicId(id)
	if _, err := tx.Exec(ctx, `DELETE FROM notification_routes WHERE topic = $1;`, topic); err != nil {
		return false, fmt.Errorf("error removing the route of custom notification %d: %w", id, err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM notification_team_topic_routes WHERE topic = $1;`, topic); err != nil {
		return false, fmt.Errorf("error removing the rule of custom notification %d: %w", id, err)
	}
	return true, tx.Commit(ctx)
}

// DueCustomNotification is one custom notification whose time has come.
type DueCustomNotification struct {
	structs.CustomNotification
	OrganizationId int64
	TeamName       string
}

// DueCustomNotifications returns the unpaused custom notifications due by a
// moment, soonest first.
func (a *AppDB) DueCustomNotifications(ctx context.Context, now time.Time, limit int) ([]DueCustomNotification, error) {
	rows, err := a.db.Query(ctx, `
		SELECT `+customNotificationColumns+`, t.organization_id, t.name
		FROM notification_team_custom c
		JOIN notification_teams t ON t.id = c.team_id
		WHERE NOT c.paused AND c.next_run_at IS NOT NULL AND c.next_run_at <= $1
		ORDER BY c.next_run_at, c.id
		LIMIT $2;
	`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("error listing due custom notifications: %w", err)
	}
	defer rows.Close()
	out := []DueCustomNotification{}
	for rows.Next() {
		var due DueCustomNotification
		var raw []byte
		c := &due.CustomNotification
		if err := rows.Scan(&c.Id, &c.TeamId, &c.Label, &c.Description, &raw, &c.Paused,
			&c.NextRunAt, &c.LastRunAt, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt,
			&due.OrganizationId, &due.TeamName); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &c.Schedule); err != nil {
			return nil, fmt.Errorf("error reading the schedule of custom notification %d: %w", c.Id, err)
		}
		c.Topic = structs.CustomNotificationTopicId(c.Id)
		c.Summary = c.Schedule.Summary()
		out = append(out, due)
	}
	return out, rows.Err()
}

// MarkCustomNotificationRun records that the run due at a moment went out and
// when the next one is. Only the first caller for that run wins, so two
// schedulers can never both move it on.
func (a *AppDB) MarkCustomNotificationRun(ctx context.Context, id int64, ran time.Time, next *time.Time) (bool, error) {
	tag, err := a.db.Exec(ctx, `
		UPDATE notification_team_custom
		SET last_run_at = $2, next_run_at = $3
		WHERE id = $1 AND next_run_at = $2;
	`, id, ran, next)
	if err != nil {
		return false, fmt.Errorf("error recording the run of custom notification %d: %w", id, err)
	}
	return tag.RowsAffected() > 0, nil
}

// SetCustomNotificationNextRun moves when one next goes out, for a schedule
// worked out again after the fiscal year end changed.
func (a *AppDB) SetCustomNotificationNextRun(ctx context.Context, id int64, next *time.Time) error {
	if _, err := a.db.Exec(ctx, `
		UPDATE notification_team_custom SET next_run_at = $2, updated_at = NOW() WHERE id = $1;
	`, id, next); err != nil {
		return fmt.Errorf("error moving the next run of custom notification %d: %w", id, err)
	}
	return nil
}

// ListOrganizationCustomNotifications returns every custom notification in an
// organization.
func (a *AppDB) ListOrganizationCustomNotifications(ctx context.Context, organizationId int64) ([]structs.CustomNotification, error) {
	rows, err := a.db.Query(ctx, `
		SELECT `+customNotificationColumns+`
		FROM notification_team_custom c
		JOIN notification_teams t ON t.id = c.team_id
		WHERE t.organization_id = $1
		ORDER BY c.id;
	`, organizationId)
	if err != nil {
		return nil, fmt.Errorf("error listing custom notifications: %w", err)
	}
	defer rows.Close()
	out := []structs.CustomNotification{}
	for rows.Next() {
		c, err := scanCustomNotification(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// NotificationTeamIdsOf is the teams in an organization one person is on.
func (a *AppDB) NotificationTeamIdsOf(ctx context.Context, organizationId int64, userId string) ([]int64, error) {
	rows, err := a.db.Query(ctx, `
		SELECT m.team_id
		FROM notification_team_members m
		JOIN notification_teams t ON t.id = m.team_id
		JOIN organization_members om ON om.user_id = m.user_id AND om.organization_id = t.organization_id
		WHERE t.organization_id = $1 AND m.user_id = $2
		ORDER BY LOWER(t.name), t.id;
	`, organizationId, userId)
	if err != nil {
		return nil, fmt.Errorf("error loading the teams of %s: %w", userId, err)
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
