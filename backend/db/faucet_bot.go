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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type BotDB struct {
	db *pgxpool.Pool
}

func Bot(db *pgxpool.Pool) *BotDB {
	return &BotDB{db}
}

func (s *BotDB) CreateTables(defaultOwner string) error {

	//	Event Table
	_, err := s.db.Exec(context.Background(), `
			CREATE TABLE IF NOT EXISTS events(
				id TEXT PRIMARY KEY NOT NULL,
				title TEXT,
				description TEXT,
				start_at INTEGER NOT NULL DEFAULT 0,
				expiration INTEGER,
				amount INTEGER NOT NULL,
				owner TEXT
			);
		`)
	if err != nil {
		err = fmt.Errorf("error creating events table: %s", err)
		return err
	}

	_, err = s.db.Exec(context.Background(), `
			ALTER TABLE events
			ADD COLUMN IF NOT EXISTS owner TEXT;

			ALTER TABLE events
			ADD COLUMN IF NOT EXISTS start_at INTEGER NOT NULL DEFAULT 0;

			CREATE INDEX IF NOT EXISTS events_owner_idx ON events(owner);
		`)
	if err != nil {
		err = fmt.Errorf("error altering events table for owner column: %s", err)
		return err
	}

	if defaultOwner != "" {
		escapedOwner := strings.ReplaceAll(defaultOwner, "'", "''")
		defaultQuery := fmt.Sprintf(
			"ALTER TABLE events ALTER COLUMN owner SET DEFAULT '%s';",
			escapedOwner,
		)
		_, err = s.db.Exec(context.Background(), defaultQuery)
		if err != nil {
			err = fmt.Errorf("error setting default event owner: %s", err)
			return err
		}

		_, err = s.db.Exec(context.Background(), `
			UPDATE events
			SET owner = $1
			WHERE owner IS NULL OR owner = '';
		`, defaultOwner)
		if err != nil {
			err = fmt.Errorf("error backfilling event owners: %s", err)
			return err
		}
	}

	// Codes Table
	_, err = s.db.Exec(context.Background(), `
		CREATE TABLE IF NOT EXISTS codes(
			id TEXT PRIMARY KEY NOT NULL,
			redeemed BOOLEAN DEFAULT FALSE,
			event TEXT,
			FOREIGN KEY (event) REFERENCES events(id)
		);
	`)
	if err != nil {
		err = fmt.Errorf("error creating codes table: %s", err)
		return err
	}

	// Redemptions Table (accounts - events join table)
	_, err = s.db.Exec(context.Background(), `
				CREATE TABLE IF NOT EXISTS redemptions(
					id SERIAL PRIMARY KEY,
					address TEXT,
					code TEXT,
					chain_id BIGINT,
					FOREIGN KEY (code) REFERENCES codes(id)
				);

			CREATE INDEX IF NOT EXISTS redemption_address ON redemptions(address);
		`)
	if err != nil {
		err = fmt.Errorf("error creating redemptions table: %s", err)
		return err
	}

	_, err = s.db.Exec(context.Background(), `
			ALTER TABLE redemptions
			ADD COLUMN IF NOT EXISTS event TEXT;

			ALTER TABLE redemptions
			ADD COLUMN IF NOT EXISTS chain_id BIGINT;

			UPDATE redemptions r
		SET event = c.event
		FROM codes c
		WHERE r.code = c.id
		AND (r.event IS NULL OR r.event = '');

		UPDATE redemptions
		SET address = LOWER(TRIM(address))
		WHERE address IS NOT NULL;

		DELETE FROM redemptions
		WHERE address IS NULL
		OR address = ''
		OR code IS NULL
		OR code = ''
		OR event IS NULL
		OR event = '';

		DELETE FROM redemptions r
		USING redemptions dup
		WHERE r.code = dup.code
		AND r.id > dup.id;

		DELETE FROM redemptions r
		USING redemptions dup
		WHERE r.id > dup.id
		AND r.address = dup.address
		AND r.event = dup.event;

		ALTER TABLE redemptions
		ALTER COLUMN address SET NOT NULL;

		ALTER TABLE redemptions
		ALTER COLUMN code SET NOT NULL;

		ALTER TABLE redemptions
		ALTER COLUMN event SET NOT NULL;

			CREATE INDEX IF NOT EXISTS redemption_event_idx ON redemptions(event);
			CREATE INDEX IF NOT EXISTS redemptions_chain_idx ON redemptions(chain_id);
			CREATE INDEX IF NOT EXISTS redemption_address_event_idx ON redemptions(address, event);
		CREATE UNIQUE INDEX IF NOT EXISTS redemptions_code_unique_idx ON redemptions(code);
		CREATE UNIQUE INDEX IF NOT EXISTS redemptions_address_event_unique_idx ON redemptions(address, event);
	`)
	if err != nil {
		err = fmt.Errorf("error migrating redemptions table constraints: %s", err)
		return err
	}

	_, err = s.db.Exec(context.Background(), `
		ALTER TABLE codes
		ALTER COLUMN redeemed DROP DEFAULT;

		ALTER TABLE codes
		ALTER COLUMN redeemed TYPE BOOLEAN
		USING CASE
			WHEN redeemed IS NULL THEN FALSE
			WHEN redeemed::text ~ '^-?[0-9]+$' THEN (redeemed::text)::bigint <> 0
			WHEN LOWER(redeemed::text) IN ('t', 'true', 'y', 'yes', 'on') THEN TRUE
			ELSE FALSE
		END;

		ALTER TABLE codes
		ALTER COLUMN redeemed SET DEFAULT FALSE;
	`)
	if err != nil {
		err = fmt.Errorf("error normalizing codes.redeemed column type: %s", err)
		return err
	}

	return nil
}

func (s *BotDB) NewEvent(ctx context.Context, e *structs.Event) (string, error) {
	id := uuid.NewString()

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO events
			(id, title, description, amount, start_at, expiration, owner, organization_id)
		VALUES
		 ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, 0));
	`, id, e.Title, e.Description, e.Amount, e.StartAt, e.Expiration, e.Owner, e.OrganizationId)
	if err != nil {
		tx.Rollback(ctx)
		err = fmt.Errorf("error inserting event object: %s", err)
		return "", err
	}

	for range e.Codes {
		codeId := uuid.NewString()

		_, err = tx.Exec(ctx, `
				INSERT INTO codes
					(id, event, code_number)
				VALUES
					($1, $2, (SELECT COALESCE(MAX(code_number), 0) + 1 FROM codes WHERE event = $2));
			`, codeId, id)
		if err != nil {
			err = fmt.Errorf("error inserting event codes: %s", err)
			tx.Rollback(ctx)
			return "", err
		}
	}

	err = tx.Commit(ctx)
	if err != nil {
		err = fmt.Errorf("error committing db transaction: %s", err)
		tx.Rollback(ctx)
		return "", err
	}

	return id, nil
}

func (s *BotDB) GetEvents(ctx context.Context, e *structs.EventsRequest) ([]*structs.Event, error) {
	if e.Count <= 0 {
		e.Count = 10
	}
	if e.Count > 100 {
		e.Count = 100
	}
	if e.Page < 0 {
		e.Page = 0
	}
	offset := e.Page * e.Count
	likeSearch := "%" + strings.TrimSpace(e.Search) + "%"

	rows, err := s.db.Query(ctx, `
		SELECT
			e.id,
			e.title,
			e.description,
			e.amount,
			e.start_at,
			e.expiration,
			e.owner,
			COUNT(c.id)
		FROM
			events e
		LEFT JOIN
			codes c
		ON
			e.id = c.event

		WHERE
			CASE
				WHEN ($1 AND e.expiration != 0) THEN e.expiration > EXTRACT(EPOCH from NOW())
				ELSE TRUE
			END
		AND
			(
				COALESCE(e.title, '') ILIKE $2
				OR
				COALESCE(e.description, '') ILIKE $2
			)
		GROUP BY
			e.id,
			e.owner
		ORDER BY
			e.expiration ASC,
			e.id ASC
		LIMIT $3
		OFFSET $4;
	`, !e.Expired, likeSearch, e.Count, offset)
	if err != nil {
		return nil, fmt.Errorf("error querying for events: %s", err)
	}

	events := []*structs.Event{}
	for rows.Next() {
		event := structs.Event{}
		err = rows.Scan(
			&event.Id,
			&event.Title,
			&event.Description,
			&event.Amount,
			&event.StartAt,
			&event.Expiration,
			&event.Owner,
			&event.Codes,
		)
		if err != nil {
			return nil, fmt.Errorf("error scanning event row: %s", err)
		}

		events = append(events, &event)
	}

	return events, nil
}

func (s *BotDB) GetEventsByOwner(ctx context.Context, e *structs.EventsRequest, owner string) ([]*structs.Event, error) {
	if e.Count <= 0 {
		e.Count = 10
	}
	if e.Count > 100 {
		e.Count = 100
	}
	if e.Page < 0 {
		e.Page = 0
	}
	offset := e.Page * e.Count
	likeSearch := "%" + strings.TrimSpace(e.Search) + "%"

	rows, err := s.db.Query(ctx, `
		SELECT
			e.id,
			e.title,
			e.description,
			e.amount,
			e.start_at,
			e.expiration,
			e.owner,
			COUNT(c.id)
		FROM
			events e
		LEFT JOIN
			codes c
		ON
			e.id = c.event
		WHERE
			e.owner = $1
		AND
			CASE
				WHEN ($2 AND e.expiration != 0) THEN e.expiration > EXTRACT(EPOCH from NOW())
				ELSE TRUE
			END
		AND
			(
				COALESCE(e.title, '') ILIKE $3
				OR
				COALESCE(e.description, '') ILIKE $3
			)
		GROUP BY
			e.id,
			e.owner
		ORDER BY
			e.expiration ASC,
			e.id ASC
		LIMIT $4
		OFFSET $5;
	`, owner, !e.Expired, likeSearch, e.Count, offset)
	if err != nil {
		return nil, fmt.Errorf("error querying for events: %s", err)
	}
	defer rows.Close()

	events := []*structs.Event{}
	for rows.Next() {
		event := structs.Event{}
		err = rows.Scan(
			&event.Id,
			&event.Title,
			&event.Description,
			&event.Amount,
			&event.StartAt,
			&event.Expiration,
			&event.Owner,
			&event.Codes,
		)
		if err != nil {
			return nil, fmt.Errorf("error scanning event row: %s", err)
		}

		events = append(events, &event)
	}

	return events, nil
}

// GetEventsByOrganization mirrors GetEventsByOwner but scopes to the caller's
// organization so every member sees/manages the org's events.
func (s *BotDB) GetEventsByOrganization(ctx context.Context, e *structs.EventsRequest, orgId int64) ([]*structs.Event, error) {
	if e.Count <= 0 {
		e.Count = 10
	}
	if e.Count > 100 {
		e.Count = 100
	}
	if e.Page < 0 {
		e.Page = 0
	}
	offset := e.Page * e.Count
	likeSearch := "%" + strings.TrimSpace(e.Search) + "%"

	rows, err := s.db.Query(ctx, `
		SELECT
			e.id,
			e.title,
			e.description,
			e.amount,
			e.start_at,
			e.expiration,
			e.owner,
			COALESCE(e.organization_id, 0),
			COUNT(c.id)
		FROM
			events e
		LEFT JOIN
			codes c
		ON
			e.id = c.event
		WHERE
			e.organization_id = $1
		AND
			CASE
				WHEN ($2 AND e.expiration != 0) THEN e.expiration > EXTRACT(EPOCH from NOW())
				ELSE TRUE
			END
		AND
			(
				COALESCE(e.title, '') ILIKE $3
				OR
				COALESCE(e.description, '') ILIKE $3
			)
		GROUP BY
			e.id,
			e.owner
		ORDER BY
			e.expiration ASC,
			e.id ASC
		LIMIT $4
		OFFSET $5;
	`, orgId, !e.Expired, likeSearch, e.Count, offset)
	if err != nil {
		return nil, fmt.Errorf("error querying for organization events: %s", err)
	}
	defer rows.Close()

	events := []*structs.Event{}
	for rows.Next() {
		event := structs.Event{}
		err = rows.Scan(
			&event.Id,
			&event.Title,
			&event.Description,
			&event.Amount,
			&event.StartAt,
			&event.Expiration,
			&event.Owner,
			&event.OrganizationId,
			&event.Codes,
		)
		if err != nil {
			return nil, fmt.Errorf("error scanning organization event row: %s", err)
		}

		events = append(events, &event)
	}

	return events, nil
}

// GetEventOrganization returns the org id an event belongs to (0 when untagged).
func (s *BotDB) GetEventOrganization(ctx context.Context, id string) (int64, error) {
	var orgId int64
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(organization_id, 0) FROM events WHERE id = $1;
	`, id).Scan(&orgId)
	if err != nil {
		return 0, err
	}
	return orgId, nil
}

func (s *BotDB) GetActiveEvents(ctx context.Context) ([]*structs.Event, error) {
	rows, err := s.db.Query(ctx, `
		SELECT
			id,
			expiration,
			owner
		FROM
			events
		WHERE
			expiration > EXTRACT(EPOCH from NOW());
	`)
	if err != nil {
		return nil, fmt.Errorf("error querying for active events: %s", err)
	}
	defer rows.Close()

	events := []*structs.Event{}
	for rows.Next() {
		event := structs.Event{}
		err = rows.Scan(
			&event.Id,
			&event.Expiration,
			&event.Owner,
		)
		if err != nil {
			return nil, fmt.Errorf("error scanning active event row: %s", err)
		}

		events = append(events, &event)
	}

	return events, nil
}

func (s *BotDB) GetEventOwner(ctx context.Context, id string) (string, error) {
	row := s.db.QueryRow(ctx, `
		SELECT
			owner
		FROM
			events
		WHERE
			id = $1;
	`, id)
	var owner string
	err := row.Scan(&owner)
	if err != nil {
		return "", err
	}
	return owner, nil
}

func (s *BotDB) EventUnredeemedValue(ctx context.Context, id string) (uint64, error) {
	row := s.db.QueryRow(ctx, `
		SELECT COALESCE(
			(
				(
					SELECT
						COUNT(*)
					FROM
						codes
					WHERE
						event = $1
				) - (
					SELECT
						COUNT(*)
					FROM
						redemptions r
					JOIN
						codes c
					ON
						r.code = c.id
					WHERE
						c.event = $1
				)
			) * COALESCE((
				SELECT
					amount
				FROM
					events
				WHERE
					id = $1
			), 0),
			0
		);
	`, id)
	var value uint64
	err := row.Scan(&value)
	if err != nil {
		return 0, err
	}
	return value, nil
}

// ErrEventHasRedemptions is returned when an event cannot be deleted because
// volunteers have already redeemed codes against it.
var ErrEventHasRedemptions = errors.New("event has redemptions")

// DeleteEvent removes an event and its unredeemed codes.
//
// Deletion is REFUSED once any code has been redeemed. redemptions.code is a
// foreign key onto codes with no ON DELETE action, so the delete would fail on
// the constraint regardless — but more importantly those rows are the record of
// who was actually paid, and the unique (address, event) index built on them is
// what stops the same wallet redeeming twice. Destroying that to tidy up an
// event is not a trade worth making; cancel the event instead.
func (s *BotDB) DeleteEvent(ctx context.Context, id string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("error beginning delete event transaction: %s", err)
	}
	defer tx.Rollback(ctx)

	// Checked inside the transaction so a redemption landing concurrently
	// cannot slip in between the check and the delete.
	var redemptionCount int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM redemptions r
		JOIN codes c ON c.id = r.code
		WHERE c.event = $1;
	`, id).Scan(&redemptionCount); err != nil {
		return fmt.Errorf("error counting redemptions for event %s: %s", id, err)
	}
	if redemptionCount > 0 {
		return ErrEventHasRedemptions
	}

	_, err = tx.Exec(ctx, `
		DELETE FROM
			codes
		USING
			events
		WHERE
			codes.event = events.id
		AND
			events.id = $1;
	`, id)
	if err != nil {
		return fmt.Errorf("error deleting event %s codes: %s", id, err)
	}

	_, err = tx.Exec(ctx, `
		DELETE FROM
			events
		WHERE
			id = $1;
	`, id)
	if err != nil {
		return fmt.Errorf("error deleting event %s: %s", id, err)
	}

	err = tx.Commit(ctx)
	if err != nil {
		return fmt.Errorf("error committing delete event %s transaction: %s", id, err)
	}

	return nil
}

func (s *BotDB) NewCode(ctx context.Context, code *structs.Code) (string, error) {
	id := uuid.NewString()

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO codes
			(id, redeemed, event, code_number)
		VALUES
		 ($1, $2, $3, (SELECT COALESCE(MAX(code_number), 0) + 1 FROM codes WHERE event = $3));
	`, id, code.Redeemed, code.Event)
	if err != nil {
		tx.Rollback(ctx)
		err = fmt.Errorf("error inserting event object: %s", err)
		return "", err
	}

	err = tx.Commit(ctx)
	if err != nil {
		err = fmt.Errorf("error committing db transaction: %s", err)
		tx.Rollback(ctx)
		return "", err
	}

	return id, nil
}

func (s *BotDB) GetCodes(ctx context.Context, r *structs.CodesPageRequest) ([]*structs.Code, error) {
	if r.Count == 0 {
		r.Count = 100
	}
	if r.Count > 200 {
		r.Count = 200
	}
	offset := r.Page * r.Count

	rows, err := s.db.Query(ctx, `
			SELECT
				id,
				CASE
					WHEN redeemed IS NULL THEN false
					WHEN redeemed::text ~ '^-?[0-9]+$' THEN (redeemed::text)::bigint <> 0
					WHEN LOWER(redeemed::text) IN ('t', 'true', 'y', 'yes', 'on') THEN true
					ELSE false
				END AS redeemed,
				event,
				COALESCE(code_number, 0)
		FROM codes
		WHERE event = $1
		-- Printed order follows the stable label, so a reprint lays the sheet
		-- out exactly as the original batch.
		ORDER BY code_number ASC NULLS LAST, id ASC
		LIMIT $2
		OFFSET $3;
	`, r.Event, r.Count, offset)
	if err != nil {
		err = fmt.Errorf("error querying for event codes: %s", err)
		return nil, err
	}
	defer rows.Close()

	codes := []*structs.Code{}

	for rows.Next() {
		code := structs.Code{}

		err = rows.Scan(&code.Id, &code.Redeemed, &code.Event, &code.Number)
		if err != nil {
			err = fmt.Errorf("error unpacking event codes: %s", err)
			return nil, err
		}

		codes = append(codes, &code)
	}

	return codes, nil
}

func (s *BotDB) NewCodes(ctx context.Context, r *structs.NewCodesRequest) ([]*structs.Code, error) {
	results := make([]*structs.Code, r.Count)

	tx, err := s.db.Begin(context.Background())
	if err != nil {
		return nil, err
	}

	for i := 0; i < int(r.Count); i++ {
		codeId := uuid.NewString()

		_, err = tx.Exec(context.Background(), `
			INSERT INTO codes
				(id, event, code_number)
			VALUES
				($1, $2, (SELECT COALESCE(MAX(code_number), 0) + 1 FROM codes WHERE event = $2));
		`, codeId, r.Event)
		if err != nil {
			err = fmt.Errorf("error inserting event codes: %s", err)
			tx.Rollback(context.Background())
			return nil, err
		}

		results[i] = &structs.Code{
			Id:       codeId,
			Redeemed: false,
			Event:    r.Event,
		}
	}

	err = tx.Commit(context.Background())
	if err != nil {
		err = fmt.Errorf("error committing db transaction: %s", err)
		tx.Rollback(context.Background())
		return nil, err
	}

	return results, nil
}

func (s *BotDB) Redeem(ctx context.Context, id string, account string, chainID int64) (uint64, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		err = fmt.Errorf("error creating db tx: %s", err)
		return 0, err
	}
	defer tx.Rollback(context.Background())

	// Redemption opens at qr_live_at when set, else at start_at, and closes at
	// qr_expires_at when set, else at the event end. Volunteer events default the
	// cutoff to 24h after the end so someone still in the queue when it wraps up
	// can still redeem; legacy events leave both NULL and behave as before. Volunteer
	// events set qr_live_at to start_at - 24h so their codes can be printed and
	// distributed ahead of time but only become spendable the day before the
	// event; legacy faucet events leave it NULL and keep gating on start_at
	// exactly as before.
	//
	// Cancelling an event closes its codes whatever those dates say. They may
	// already be printed or sent out, and the event will not pay.
	row := tx.QueryRow(ctx, `
		SELECT
			c.event,
			c.redeemed,
			e.amount,
			COALESCE(e.qr_live_at, e.start_at),
			COALESCE(e.qr_expires_at, e.expiration),
			e.cancelled_at IS NOT NULL
		FROM
			codes c
		JOIN
			events e
		ON
			e.id = c.event
		WHERE
			c.id = $1
		FOR UPDATE;
	`, id)

	var eventID string
	var codeRedeemed bool
	var amount uint64
	var redeemableAt int64
	var expiration int64
	var cancelled bool
	err = row.Scan(&eventID, &codeRedeemed, &amount, &redeemableAt, &expiration, &cancelled)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, fmt.Errorf("code redeemed")
		}
		return 0, fmt.Errorf("error loading redemption code: %w", err)
	}
	if codeRedeemed {
		return 0, fmt.Errorf("code redeemed")
	}

	// Answered as expired, which every version of both apps already explains.
	// Before the start check, so nobody is told to come back later.
	if cancelled {
		return 0, fmt.Errorf("code expired")
	}

	currentTime := time.Now().Unix()
	if redeemableAt > currentTime && redeemableAt != 0 {
		return 0, fmt.Errorf("code not started")
	}
	if expiration < currentTime && expiration != 0 {
		return 0, fmt.Errorf("code expired")
	}

	tag, err := tx.Exec(ctx, `
		UPDATE codes
		SET redeemed = true
		WHERE id = $1
		AND redeemed = false;
	`, id)
	if err != nil {
		return 0, fmt.Errorf("error updating code redemption status: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return 0, fmt.Errorf("code redeemed")
	}

	_, err = tx.Exec(ctx, `
			INSERT INTO redemptions(address, code, event, chain_id)
			VALUES ($1, $2, $3, $4);
		`, account, id, eventID, chainID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			switch pgErr.ConstraintName {
			case "redemptions_address_event_unique_idx":
				return 0, fmt.Errorf("user redeemed")
			case "redemptions_code_unique_idx":
				return 0, fmt.Errorf("code redeemed")
			}
		}
		return 0, fmt.Errorf("error inserting code redemption: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("error committing code redemption: %w", err)
	}

	return amount, nil
}

func (s *BotDB) GetCodeAmount(ctx context.Context, id string) (uint64, error) {
	row := s.db.QueryRow(ctx, `
		SELECT
			e.amount
		FROM
			codes c
		JOIN
			events e
		ON
			e.id = c.event
		WHERE
			c.id = $1
		AND
			c.redeemed = false;
	`, id)

	var amount uint64
	if err := row.Scan(&amount); err != nil {
		return 0, err
	}

	return amount, nil
}

func (s *BotDB) UndoRedeem(ctx context.Context, id string, account string, chainID int64) error {
	_, err := s.UndoRedeemIf(ctx, id, account, chainID, nil)
	return err
}

// UndoRedeemIf hands a code back only if mayRelease agrees, asked while the
// code's row is locked.
//
// The lock is what makes the answer hold. Redeem takes the same row lock before
// it can spend the code again, so nothing can redeem it — and start a payout
// that mayRelease would have had to see — between the question and the
// release. A nil mayRelease releases unconditionally, as UndoRedeem always has.
// Released is false when there was nothing to undo or mayRelease said no.
func (s *BotDB) UndoRedeemIf(ctx context.Context, id string, account string, chainID int64, mayRelease func(context.Context) (bool, error)) (released bool, err error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("error creating db tx for redeem undo: %w", err)
	}
	defer tx.Rollback(context.Background())

	row := tx.QueryRow(ctx, `
		SELECT
			redeemed
		FROM
			codes
		WHERE
			id = $1
		FOR UPDATE;
	`, id)

	var redeemed bool
	if err := row.Scan(&redeemed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("error locking code for redeem undo: %w", err)
	}
	if !redeemed {
		return false, nil
	}
	if mayRelease != nil {
		ok, err := mayRelease(ctx)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}

	tag, err := tx.Exec(ctx, `
		DELETE FROM
			redemptions
			WHERE
				code = $1
			AND
				address = $2
			AND
				(chain_id = $3 OR chain_id IS NULL);
		`, id, account, chainID)
	if err != nil {
		return false, fmt.Errorf("error deleting redemption during undo: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return false, fmt.Errorf("no matching redemption found to undo for code %s", id)
	}

	_, err = tx.Exec(ctx, `
		UPDATE
			codes
		SET
			redeemed = false
		WHERE
			id = $1
		AND
			NOT EXISTS (
				SELECT
					1
				FROM
					redemptions
				WHERE
					code = $1
			);
	`, id)
	if err != nil {
		return false, fmt.Errorf("error updating code status during redeem undo: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("error committing redeem undo: %w", err)
	}

	return true, nil
}

// CodeRedemption is who holds a spent code and since when. RedeemedAt is nil
// for a redemption made before it was recorded.
type CodeRedemption struct {
	Address    string
	RedeemedAt *time.Time
}

// GetCodeRedemption returns the redemption holding a code, or nil if none does.
func (s *BotDB) GetCodeRedemption(ctx context.Context, code string) (*CodeRedemption, error) {
	var out CodeRedemption
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(address, ''), redeemed_at
		FROM redemptions
		WHERE code = $1
		ORDER BY id DESC
		LIMIT 1;
	`, code).Scan(&out.Address, &out.RedeemedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("error loading the redemption of code %s: %w", code, err)
	}
	return &out, nil
}

func (s *BotDB) AllocatedBalance(ctx context.Context) (uint64, error) {
	row := s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(
			(
				(
					SELECT
						COUNT(id)
					FROM
						codes
					WHERE
						event = e.id
				) - (
					SELECT
						COUNT(r.id)
					FROM
						redemptions r
					JOIN
						codes c
					ON
						r.code = c.id
					WHERE
						c.event = e.id
				)
			) * (
			SELECT
				amount
			FROM
				events
			WHERE
				id = e.id
			)
		), 0)
		FROM
			events e
		WHERE
			e.expiration > EXTRACT(EPOCH from NOW())
		AND
			e.cancelled_at IS NULL;
	`)
	var allocated uint64
	err := row.Scan(&allocated)
	if err != nil {
		return 0, err
	}

	// Survey bonuses on affiliate events are reserved too, until they are paid
	// or the survey closes with the event's codes (decided 2026-12-03). SFLuv's
	// own events pay theirs from the faucet unreserved.
	var surveyBonuses uint64
	if err := s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(
			COALESCE(sv.bonus_sfluv, es.bonus_sfluv, 0) * GREATEST(
				(SELECT COUNT(*) FROM codes c WHERE c.event = e.id)
				- (SELECT COUNT(*) FROM event_survey_responses r
				   WHERE r.event_id = e.id AND r.payout_state IN ('paid', 'escrowed', 'unconfirmed', 'sending')),
				0)
		), 0)
		FROM event_surveys es
		JOIN events e ON e.id = es.event_id
		LEFT JOIN surveys sv ON sv.id = es.survey_id
		WHERE NULLIF(e.organization_id, 0) IS NOT NULL
			AND e.review_status = 'approved'
			AND e.cancelled_at IS NULL
			AND e.expiration > EXTRACT(EPOCH FROM NOW());
	`).Scan(&surveyBonuses); err != nil {
		return 0, fmt.Errorf("error totalling reserved survey bonuses: %w", err)
	}
	allocated += surveyBonuses

	// Unclaimed migration recovery balances are reserved against the faucet so
	// workflow payouts cannot spend tokens earmarked for recovery claims.
	recovery, err := s.recoveryAllocatedWholeUnits(ctx)
	if err != nil {
		return 0, err
	}

	return allocated + recovery, nil
}

func (s *BotDB) AllocatedBalanceByOwner(ctx context.Context, owner string) (uint64, error) {
	row := s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(
			(
				(
					SELECT
						COUNT(id)
					FROM
						codes
					WHERE
						event = e.id
				) - (
					SELECT
						COUNT(r.id)
					FROM
						redemptions r
					JOIN
						codes c
					ON
						r.code = c.id
					WHERE
						c.event = e.id
					)
				) * (
			SELECT
				amount
			FROM
				events
			WHERE
				id = e.id
			)
		), 0)
		FROM
			events e
		WHERE
			e.expiration > EXTRACT(EPOCH from NOW())
		AND
			e.cancelled_at IS NULL
		AND
			e.owner = $1;
	`, owner)
	var allocated uint64
	err := row.Scan(&allocated)
	if err != nil {
		return 0, err
	}

	return allocated, nil
}

// AllocatedBalanceByOrganization sums the unredeemed value of the org's active
// events — the amount of org balance currently reserved by outstanding codes.
func (s *BotDB) AllocatedBalanceByOrganization(ctx context.Context, orgId int64) (uint64, error) {
	row := s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(
			(
				(
					SELECT
						COUNT(id)
					FROM
						codes
					WHERE
						event = e.id
				) - (
					SELECT
						COUNT(r.id)
					FROM
						redemptions r
					JOIN
						codes c
					ON
						r.code = c.id
					WHERE
						c.event = e.id
					)
				) * (
			SELECT
				amount
			FROM
				events
			WHERE
				id = e.id
			)
		), 0)
		FROM
			events e
		WHERE
			e.expiration > EXTRACT(EPOCH from NOW())
		AND
			e.cancelled_at IS NULL
		AND
			e.organization_id = $1;
	`, orgId)
	var allocated uint64
	err := row.Scan(&allocated)
	if err != nil {
		return 0, err
	}

	return allocated, nil
}

// IsVolunteerEvent reports whether an event belongs to the volunteer portal.
//
// Volunteer events reserve faucet funds through event_allocations rather than
// the legacy per-cycle organization balance, so the legacy delete/refund path
// must not touch them — refunding one there would credit a ledger it never
// debited.
func (s *BotDB) IsVolunteerEvent(ctx context.Context, id string) (bool, error) {
	var isVolunteer bool
	if err := s.db.QueryRow(ctx, `
		SELECT COALESCE(is_volunteer, FALSE) FROM events WHERE id = $1;
	`, id).Scan(&isVolunteer); err != nil {
		return false, err
	}
	return isVolunteer, nil
}
