package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

func scanWalletRow(row interface {
	Scan(...any) error
}) (*structs.Wallet, error) {
	var wallet structs.Wallet
	var smartAddress sql.NullString
	var smartIndex sql.NullInt64
	var lastUnwrapAt sql.NullTime
	var mergedWallets []string

	if err := row.Scan(
		&wallet.Id,
		&wallet.Owner,
		&wallet.Name,
		&wallet.IsEoa,
		&wallet.IsHidden,
		&wallet.IsRedeemer,
		&wallet.IsMinter,
		&wallet.EoaAddress,
		&smartAddress,
		&smartIndex,
		&mergedWallets,
		&lastUnwrapAt,
	); err != nil {
		return nil, err
	}

	if smartAddress.Valid {
		addr := smartAddress.String
		wallet.SmartAddress = &addr
	}
	if smartIndex.Valid {
		idx := int(smartIndex.Int64)
		wallet.SmartIndex = &idx
	}
	if len(mergedWallets) > 0 {
		wallet.MergedWallets = mergedWallets
	}
	if lastUnwrapAt.Valid {
		unwrapAt := lastUnwrapAt.Time
		wallet.LastUnwrapAt = &unwrapAt
	}

	return &wallet, nil
}

func (a *AppDB) AddWallet(ctx context.Context, wallet *structs.Wallet) (int, error) {
	row := a.db.QueryRow(ctx, `
		INSERT INTO wallets (
			owner,
			name,
			is_eoa,
			is_hidden,
			eoa_address,
			smart_address,
			smart_index
		) VALUES (
			$1,
			$2,
			$3,
			$4,
			$5,
			$6,
			$7
		)
		ON CONFLICT (owner, is_eoa, eoa_address, smart_index) WHERE active = TRUE
		DO UPDATE
		SET
			name = wallets.name
		RETURNING id;
	`,
		wallet.Owner,
		wallet.Name,
		wallet.IsEoa,
		wallet.IsHidden,
		wallet.EoaAddress,
		wallet.SmartAddress,
		wallet.SmartIndex,
	)

	var id int
	err := row.Scan(&id)
	if err != nil {
		return 0, err
	}

	return id, nil
}

// FindActiveWallet is the id of the same wallet already on this account.
func (a *AppDB) FindActiveWallet(ctx context.Context, wallet *structs.Wallet) (int, bool, error) {
	var id int
	err := a.db.QueryRow(ctx, `
		SELECT id FROM wallets
		WHERE owner = $1 AND active = TRUE AND is_eoa = $2
		AND LOWER(eoa_address) = LOWER($3)
		AND smart_index IS NOT DISTINCT FROM $4
		ORDER BY id ASC
		LIMIT 1;
	`, wallet.Owner, wallet.IsEoa, wallet.EoaAddress, wallet.SmartIndex).Scan(&id)
	if err == pgx.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("error looking for an existing wallet: %w", err)
	}
	return id, true, nil
}

// walletHeldByOthersClause matches active wallets of anyone but $1 that carry
// any of the lowercase addresses in $2, in either column.
const walletHeldByOthersClause = `
		active = TRUE AND owner <> $1
		AND (LOWER(eoa_address) = ANY($2) OR LOWER(COALESCE(smart_address, '')) = ANY($2))`

func lowerAddresses(addresses []string) []string {
	out := make([]string, 0, len(addresses))
	for _, address := range addresses {
		if address = strings.ToLower(strings.TrimSpace(address)); address != "" {
			out = append(out, address)
		}
	}
	return out
}

// WalletAddressesHeldByOthers reports whether another account has any of these
// addresses.
func (a *AppDB) WalletAddressesHeldByOthers(ctx context.Context, owner string, addresses []string) (bool, error) {
	var held bool
	if err := a.db.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM wallets WHERE`+walletHeldByOthersClause+`);`,
		owner, lowerAddresses(addresses)).Scan(&held); err != nil {
		return false, fmt.Errorf("error checking who holds a wallet address: %w", err)
	}
	return held, nil
}

// ReleasedWallet is a wallet retired because its address is somebody else's.
type ReleasedWallet struct {
	ID    int
	Owner string
}

// ReleaseWalletAddresses retires every other account's wallet carrying one of
// these addresses, once they are known to be owner's. Retired like any other,
// so the row and the reason stay.
func (a *AppDB) ReleaseWalletAddresses(ctx context.Context, owner string, addresses []string) ([]ReleasedWallet, error) {
	rows, err := a.db.Query(ctx,
		`UPDATE wallets
		 SET active = FALSE, delete_date = $3, delete_reason = $4
		 WHERE`+walletHeldByOthersClause+`
		 RETURNING id, owner;`,
		owner, lowerAddresses(addresses), time.Now().UTC().Add(accountDeletionGracePeriod), deleteReasonWalletOwnership)
	if err != nil {
		return nil, fmt.Errorf("error retiring wallets held by another account: %w", err)
	}
	defer rows.Close()

	released := []ReleasedWallet{}
	for rows.Next() {
		var row ReleasedWallet
		if err := rows.Scan(&row.ID, &row.Owner); err != nil {
			return nil, fmt.Errorf("error scanning a retired wallet: %w", err)
		}
		released = append(released, row)
	}
	return released, rows.Err()
}

func (a *AppDB) GetWalletsByUser(ctx context.Context, userId string) ([]*structs.Wallet, error) {
	rows, err := a.db.Query(ctx, `
	SELECT
		wallets.id, wallets.owner, wallets.name, wallets.is_eoa, wallets.is_hidden, wallets.is_redeemer, wallets.is_minter, wallets.eoa_address, wallets.smart_address, wallets.smart_index, COALESCE(wallets.merged_wallets, ARRAY[]::TEXT[]), wallets.last_unwrap_at
	FROM
		wallets
	WHERE
		wallets.owner = $1
	AND
		wallets.active = TRUE
	ORDER BY
		wallets.id ASC;
	`, userId)
	if err != nil {
		return nil, fmt.Errorf("error querying user wallets: %s", err)
	}
	defer rows.Close()

	wallets := []*structs.Wallet{}
	for rows.Next() {
		wallet, err := scanWalletRow(rows)
		if err != nil {
			continue
		}

		wallets = append(wallets, wallet)
	}

	return wallets, nil
}

func (a *AppDB) GetWalletByUserAndAddress(ctx context.Context, userId string, address string) (*structs.Wallet, error) {
	row := a.db.QueryRow(ctx, `
		SELECT
			id,
			owner,
			name,
			is_eoa,
			is_hidden,
			is_redeemer,
			is_minter,
			eoa_address,
			smart_address,
			smart_index,
			COALESCE(merged_wallets, ARRAY[]::TEXT[]),
			last_unwrap_at
		FROM
			wallets
		WHERE
			owner = $1
		AND
			active = TRUE
		AND (
			LOWER(smart_address) = LOWER($2)
			OR (
				LOWER(eoa_address) = LOWER($3)
				AND
				smart_address IS NULL
			)
		);
	`, userId, address, address)

	wallet, err := scanWalletRow(row)
	if err != nil {
		return nil, err
	}
	return wallet, nil
}

func (a *AppDB) GetWalletAddressOwnerLookup(ctx context.Context, address string) (*structs.WalletAddressOwnerLookup, error) {
	locationLookup, err := a.getLocationAddressOwnerLookup(ctx, address)
	if err != nil {
		return nil, err
	}
	if locationLookup != nil {
		return locationLookup, nil
	}

	return a.getWalletAddressOwnerLookup(ctx, address)
}

func (a *AppDB) getLocationAddressOwnerLookup(ctx context.Context, address string) (*structs.WalletAddressOwnerLookup, error) {
	row := a.db.QueryRow(ctx, `
		SELECT
			u.id AS user_id,
			TRUE AS is_merchant,
			COALESCE(
				NULLIF(TRIM(l.name), ''),
				NULLIF(TRIM(u.contact_name), ''),
				'Merchant'
			) AS merchant_name,
			COALESCE(NULLIF(TRIM(matching_wallet.name), ''), '') AS wallet_name,
			$1 AS matched_address,
			TRUE AS matched_payment_wallet,
			`+locationPayToAddressExpr+` AS pay_to_address,
			COALESCE(
				NULLIF(TRIM(l.tipping_wallet_address), ''),
				''
			) AS tip_to_address
		FROM
			locations l
		JOIN
			users u
		ON
			u.id = l.owner_id
		AND
			u.active = TRUE
		LEFT JOIN LATERAL (
			SELECT
				w.name
			FROM
				wallets w
			WHERE
				w.owner = u.id
			AND
				w.active = TRUE
			AND (
				LOWER(COALESCE(w.smart_address, '')) = LOWER($1)
				OR LOWER(COALESCE(w.eoa_address, '')) = LOWER($1)
			)
			ORDER BY
				CASE
					WHEN LOWER(COALESCE(w.smart_address, '')) = LOWER($1) THEN 0
					WHEN w.is_eoa = TRUE AND LOWER(COALESCE(w.eoa_address, '')) = LOWER($1) THEN 1
					ELSE 2
				END,
				w.id ASC
			LIMIT 1
		) matching_wallet
		ON TRUE
		WHERE
			l.approval = TRUE
		AND
			l.active = TRUE
		AND EXISTS (
			SELECT 1
			FROM location_payment_wallets lpw
			WHERE lpw.location_id = l.id
			AND lpw.active = TRUE
			AND LOWER(lpw.wallet_address) = LOWER($1)
		)
		ORDER BY
			l.approved_at ASC NULLS LAST,
			l.id ASC
		LIMIT 1;
	`, address)

	var lookup structs.WalletAddressOwnerLookup
	err := row.Scan(
		&lookup.UserID,
		&lookup.IsMerchant,
		&lookup.MerchantName,
		&lookup.WalletName,
		&lookup.MatchedAddress,
		&lookup.MatchedPaymentWallet,
		&lookup.PayToAddress,
		&lookup.TipToAddress,
	)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	lookup.MatchedPrimaryWallet = lookup.MatchedPaymentWallet
	return &lookup, nil
}

func (a *AppDB) getWalletAddressOwnerLookup(ctx context.Context, address string) (*structs.WalletAddressOwnerLookup, error) {
	row := a.db.QueryRow(ctx, `
		SELECT
			u.id AS user_id,
			u.is_merchant,
			COALESCE(
				NULLIF(TRIM(first_approved_location.name), ''),
				NULLIF(TRIM(u.contact_name), ''),
				NULLIF(TRIM(w.name), ''),
				''
			) AS merchant_name,
			w.name AS wallet_name,
			CASE
				WHEN LOWER(COALESCE(w.smart_address, '')) = LOWER($1) THEN COALESCE(w.smart_address, '')
				ELSE w.eoa_address
			END AS matched_address
		FROM
			wallets w
		JOIN
			users u
		ON
			u.id = w.owner
		AND
			u.active = TRUE
		LEFT JOIN LATERAL (
			SELECT
				l.name
			FROM
				locations l
			WHERE
				l.owner_id = u.id
			AND
				l.active = TRUE
			AND
				l.approval = TRUE
			ORDER BY
				l.approved_at ASC NULLS LAST,
				l.id ASC
			LIMIT 1
		) first_approved_location
		ON TRUE
		WHERE
			w.active = TRUE
		AND (
			LOWER(COALESCE(w.smart_address, '')) = LOWER($1)
		OR
			LOWER(COALESCE(w.eoa_address, '')) = LOWER($1)
		)
		ORDER BY
			CASE
				WHEN LOWER(COALESCE(w.smart_address, '')) = LOWER($1) THEN 0
				WHEN w.is_eoa = TRUE AND LOWER(COALESCE(w.eoa_address, '')) = LOWER($1) THEN 1
				ELSE 2
			END,
			w.id ASC
		LIMIT 1;
	`, address)

	var lookup structs.WalletAddressOwnerLookup
	err := row.Scan(
		&lookup.UserID,
		&lookup.IsMerchant,
		&lookup.MerchantName,
		&lookup.WalletName,
		&lookup.MatchedAddress,
	)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return &lookup, nil
}

func (a *AppDB) GetOwnedWalletAddressSet(ctx context.Context, userID string) (map[string]struct{}, error) {
	rows, err := a.db.Query(ctx, `
		SELECT
			LOWER(eoa_address),
			LOWER(smart_address)
		FROM
			wallets
		WHERE
			owner = $1
		AND
			active = TRUE;
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("error querying wallet addresses for user %s: %w", userID, err)
	}
	defer rows.Close()

	addressSet := map[string]struct{}{}
	for rows.Next() {
		var eoa string
		var smart sql.NullString
		if err := rows.Scan(&eoa, &smart); err != nil {
			return nil, fmt.Errorf("error scanning wallet addresses for user %s: %w", userID, err)
		}
		eoa = strings.TrimSpace(strings.ToLower(eoa))
		if eoa != "" {
			addressSet[eoa] = struct{}{}
		}
		if smart.Valid {
			smartAddress := strings.TrimSpace(strings.ToLower(smart.String))
			if smartAddress != "" {
				addressSet[smartAddress] = struct{}{}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating wallet addresses for user %s: %w", userID, err)
	}

	return addressSet, nil
}

func (a *AppDB) UserOwnsAnyWalletAddress(ctx context.Context, userID string, addresses []string) (bool, error) {
	normalized := make([]string, 0, len(addresses))
	seen := map[string]struct{}{}
	for _, address := range addresses {
		addr := strings.TrimSpace(strings.ToLower(address))
		if addr == "" {
			continue
		}
		if _, ok := seen[addr]; ok {
			continue
		}
		seen[addr] = struct{}{}
		normalized = append(normalized, addr)
	}

	if len(normalized) == 0 {
		return false, nil
	}

	row := a.db.QueryRow(ctx, `
		SELECT
			EXISTS (
				SELECT 1
				FROM wallets
				WHERE owner = $1
				AND active = TRUE
				AND (
					LOWER(eoa_address) = ANY($2)
					OR
					LOWER(COALESCE(smart_address, '')) = ANY($2)
				)
			);
	`, userID, normalized)

	var ownsAny bool
	if err := row.Scan(&ownsAny); err != nil {
		return false, fmt.Errorf("error checking wallet address ownership for user %s: %w", userID, err)
	}

	return ownsAny, nil
}

func (a *AppDB) UpdateWallet(ctx context.Context, wallet *structs.Wallet) error {
	if wallet.Id == nil {
		return fmt.Errorf("wallet id is required")
	}

	_, err := a.db.Exec(ctx, `
		UPDATE
			wallets
		SET
			name = $1,
			is_hidden = $2
		WHERE
			(id = $3 AND owner = $4 AND active = TRUE);
	`, wallet.Name, wallet.IsHidden, *wallet.Id, wallet.Owner)
	if err != nil {
		return err
	}

	return nil
}

func (a *AppDB) UserHasRedeemerWallet(ctx context.Context, userId string) (bool, error) {
	row := a.db.QueryRow(ctx, `
		SELECT
			EXISTS (
				SELECT 1
				FROM wallets
				WHERE owner = $1
				AND active = TRUE
				AND is_redeemer = TRUE
			);
	`, userId)

	var hasRedeemer bool
	if err := row.Scan(&hasRedeemer); err != nil {
		return false, err
	}

	return hasRedeemer, nil
}

func (a *AppDB) GetSmartWalletByOwnerIndex(ctx context.Context, owner string, index int) (*structs.Wallet, error) {
	row := a.db.QueryRow(ctx, `
		SELECT
			id,
			owner,
			name,
			is_eoa,
			is_hidden,
			is_redeemer,
			is_minter,
			eoa_address,
			smart_address,
			smart_index,
			COALESCE(merged_wallets, ARRAY[]::TEXT[]),
			last_unwrap_at
		FROM
			wallets
		WHERE
			owner = $1
		AND
			active = TRUE
		AND
			is_eoa = FALSE
		AND
			smart_index = $2
		ORDER BY id
		LIMIT 1;
	`, owner, index)

	wallet, err := scanWalletRow(row)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return wallet, nil
}

func (a *AppDB) SetWalletRedeemerStatus(ctx context.Context, walletId int, isRedeemer bool) error {
	_, err := a.db.Exec(ctx, `
		UPDATE
			wallets
		SET
			is_redeemer = $1
		WHERE
			id = $2
		AND
			active = TRUE;
	`, isRedeemer, walletId)
	return err
}

func (a *AppDB) SetWalletMinterStatus(ctx context.Context, walletId int, isMinter bool) error {
	_, err := a.db.Exec(ctx, `
		UPDATE
			wallets
		SET
			is_minter = $1
		WHERE
			id = $2
		AND
			active = TRUE;
	`, isMinter, walletId)
	return err
}

func (a *AppDB) SetWalletLastUnwrapAt(ctx context.Context, walletId int, lastUnwrapAt time.Time) error {
	_, err := a.db.Exec(ctx, `
		UPDATE
			wallets
		SET
			last_unwrap_at = $1
		WHERE
			id = $2
		AND
			active = TRUE;
	`, lastUnwrapAt.UTC(), walletId)
	return err
}

func (a *AppDB) GetAllWallets(ctx context.Context) ([]*structs.Wallet, error) {
	rows, err := a.db.Query(ctx, `
		SELECT
			id,
			owner,
			name,
			is_eoa,
			is_hidden,
			is_redeemer,
			is_minter,
			eoa_address,
			smart_address,
			smart_index,
			COALESCE(merged_wallets, ARRAY[]::TEXT[]),
			last_unwrap_at
		FROM
			wallets
		WHERE
			active = TRUE
		ORDER BY id;
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	wallets := make([]*structs.Wallet, 0)
	for rows.Next() {
		wallet, err := scanWalletRow(rows)
		if err != nil {
			return nil, err
		}

		wallets = append(wallets, wallet)
	}

	return wallets, nil
}
