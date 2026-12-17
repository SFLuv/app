package db

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5"
)

// The photo gallery's reads. Each source is listed by its own query, without
// its bytes; the handler merges them, because event cover photos live in the
// bot database and everything else here. See structs/photo_gallery.go for what
// is in the gallery and what is deliberately not.

// ErrGalleryPhotoNotFound is a photo that isn't in the gallery: missing, or
// in a store the gallery doesn't read.
var ErrGalleryPhotoNotFound = errors.New("photo not found")

// galleryKey is a photo's key across the whole gallery.
func galleryKey(store string, id string) string {
	return store + ":" + id
}

// ListGalleryWorkflowPhotos lists every proof-of-work photo on a submitted
// step, with the people assigned to its workflow. Photos still being uploaded
// (workflow_step_photo_uploads) are drafts and not listed; a deleted
// workflow's photos are not listed either.
func (a *AppDB) ListGalleryWorkflowPhotos(ctx context.Context) ([]structs.GalleryPhoto, error) {
	rows, err := a.db.Query(ctx, `
		SELECT
			p.id,
			p.workflow_id,
			p.created_at,
			p.content_type,
			COALESCE(NULLIF(TRIM(st.title), ''), COALESCE(NULLIF(TRIM(s.title), ''), '')),
			COALESCE(TRIM(ws.title), ''),
			COALESCE(TRIM(wsi.title), ''),
			COALESCE(sub.improver_id, ''),
			w.start_at
		FROM workflow_submission_photos p
		JOIN workflows w ON w.id = p.workflow_id
		LEFT JOIN workflow_states st ON st.id = w.workflow_state_id
		LEFT JOIN workflow_series s ON s.id = w.series_id
		LEFT JOIN workflow_steps ws ON ws.id = p.step_id
		LEFT JOIN workflow_step_items wsi ON wsi.id = p.item_id
		LEFT JOIN workflow_step_submissions sub ON sub.id = p.submission_id
		WHERE w.status <> 'deleted';
	`)
	if err != nil {
		return nil, fmt.Errorf("error listing workflow photos: %w", err)
	}
	defer rows.Close()

	photos := []structs.GalleryPhoto{}
	byWorkflow := map[string][]int{}
	for rows.Next() {
		var (
			id, workflowId, contentType, title, step, item, uploader string
			createdAt, startAt                                       int64
		)
		if err := rows.Scan(&id, &workflowId, &createdAt, &contentType, &title, &step, &item, &uploader, &startAt); err != nil {
			return nil, fmt.Errorf("error reading workflow photo: %w", err)
		}
		// The step, then the checklist item the photo answers.
		parts := []string{}
		if step != "" {
			parts = append(parts, step)
		}
		if item != "" && item != step {
			parts = append(parts, item)
		}
		detail := strings.Join(parts, " · ")
		photo := structs.GalleryPhoto{
			Key:         galleryKey(structs.GalleryStoreWorkflow, id),
			Store:       structs.GalleryStoreWorkflow,
			StoreId:     id,
			Source:      structs.GallerySourceWorkflow,
			Label:       title,
			Detail:      detail,
			TakenAt:     createdAt,
			EventAt:     startAt,
			ContentType: contentType,
		}
		if uploader != "" {
			photo.PersonIds = append(photo.PersonIds, structs.GalleryPersonRef{Id: uploader, Role: structs.GalleryRoleUploader})
		}
		byWorkflow[workflowId] = append(byWorkflow[workflowId], len(photos))
		photos = append(photos, photo)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error listing workflow photos: %w", err)
	}
	if len(byWorkflow) == 0 {
		return photos, nil
	}

	// Everyone assigned to each workflow: the improver on each step, and its
	// manager.
	workflowIds := make([]string, 0, len(byWorkflow))
	for id := range byWorkflow {
		workflowIds = append(workflowIds, id)
	}
	assigned, err := a.db.Query(ctx, `
		SELECT workflow_id, assigned_improver_id
		FROM workflow_steps
		WHERE assigned_improver_id IS NOT NULL AND workflow_id = ANY($1)
		UNION
		SELECT id, manager_improver_id
		FROM workflows
		WHERE manager_improver_id IS NOT NULL AND id = ANY($1);
	`, workflowIds)
	if err != nil {
		return nil, fmt.Errorf("error listing workflow assignees: %w", err)
	}
	defer assigned.Close()
	for assigned.Next() {
		var workflowId, userId string
		if err := assigned.Scan(&workflowId, &userId); err != nil {
			return nil, fmt.Errorf("error reading workflow assignee: %w", err)
		}
		for _, index := range byWorkflow[workflowId] {
			photos[index].PersonIds = append(photos[index].PersonIds, structs.GalleryPersonRef{Id: userId, Role: structs.GalleryRoleAssigned})
		}
	}
	return photos, assigned.Err()
}

// ListGallerySitePhotos lists the photos in the website's event galleries:
// each past event's gallery and its tile's cover, and the galleries attached
// to live events. Only uploads; photos that predate editing are hosted by the
// website itself, not stored here. A gallery taken off the site is not listed.
func (a *AppDB) ListGallerySitePhotos(ctx context.Context) ([]structs.GalleryPhoto, error) {
	rows, err := a.db.Query(ctx, `
		SELECT f.id, p.created_at, f.content_type, f.width, f.height, e.title,
			EXTRACT(EPOCH FROM ((e.event_date + TIME '12:00') AT TIME ZONE 'America/Los_Angeles'))::BIGINT,
			COALESCE(f.uploaded_by, ''), p.caption, 'Website gallery'
		FROM site_past_event_photos p
		JOIN site_past_events e ON e.id = p.event_id
		JOIN site_files f ON f.id = p.file_id
		WHERE e.removed_at IS NULL AND f.content_type LIKE 'image/%'
		UNION ALL
		SELECT f.id, f.created_at, f.content_type, f.width, f.height, e.title,
			EXTRACT(EPOCH FROM ((e.event_date + TIME '12:00') AT TIME ZONE 'America/Los_Angeles'))::BIGINT,
			COALESCE(f.uploaded_by, ''), '', 'Website cover photo'
		FROM site_past_events e
		JOIN site_files f ON f.id = e.cover_file_id
		WHERE e.removed_at IS NULL AND f.content_type LIKE 'image/%';
	`)
	if err != nil {
		return nil, fmt.Errorf("error listing website gallery photos: %w", err)
	}
	defer rows.Close()

	photos := []structs.GalleryPhoto{}
	seen := map[string]bool{}
	for rows.Next() {
		var (
			id, contentType, title, uploader, caption, detail string
			createdAt, eventAt                                int64
			width, height                                     int
		)
		if err := rows.Scan(&id, &createdAt, &contentType, &width, &height, &title, &eventAt, &uploader, &caption, &detail); err != nil {
			return nil, fmt.Errorf("error reading website gallery photo: %w", err)
		}
		// A file used as both a cover and a gallery photo is one photo.
		if seen[id] {
			continue
		}
		seen[id] = true
		photo := structs.GalleryPhoto{
			Key:         galleryKey(structs.GalleryStoreSite, id),
			Store:       structs.GalleryStoreSite,
			StoreId:     id,
			Source:      structs.GallerySourceEvent,
			Label:       title,
			Detail:      detail,
			Caption:     caption,
			TakenAt:     createdAt,
			EventAt:     eventAt,
			ContentType: contentType,
			Width:       width,
			Height:      height,
		}
		if uploader != "" {
			photo.PersonIds = append(photo.PersonIds, structs.GalleryPersonRef{Id: uploader, Role: structs.GalleryRoleUploader})
		}
		photos = append(photos, photo)
	}
	return photos, rows.Err()
}

// ListGalleryMerchantPhotos lists each merchant location's storefront photo.
func (a *AppDB) ListGalleryMerchantPhotos(ctx context.Context) ([]structs.GalleryPhoto, error) {
	rows, err := a.db.Query(ctx, `
		SELECT lp.location_id, EXTRACT(EPOCH FROM lp.updated_at)::BIGINT, lp.content_type,
			COALESCE(l.name, ''), COALESCE(l.owner_id, '')
		FROM location_photos lp
		JOIN locations l ON l.id = lp.location_id;
	`)
	if err != nil {
		return nil, fmt.Errorf("error listing merchant photos: %w", err)
	}
	defer rows.Close()

	photos := []structs.GalleryPhoto{}
	for rows.Next() {
		var (
			locationId        int64
			updatedAt         int64
			contentType, name string
			ownerId           string
		)
		if err := rows.Scan(&locationId, &updatedAt, &contentType, &name, &ownerId); err != nil {
			return nil, fmt.Errorf("error reading merchant photo: %w", err)
		}
		id := strconv.FormatInt(locationId, 10)
		photo := structs.GalleryPhoto{
			Key:         galleryKey(structs.GalleryStoreMerchant, id),
			Store:       structs.GalleryStoreMerchant,
			StoreId:     id,
			Source:      structs.GallerySourceMerchant,
			Label:       name,
			Detail:      "Storefront photo",
			TakenAt:     updatedAt,
			ContentType: contentType,
		}
		if ownerId != "" {
			photo.PersonIds = append(photo.PersonIds, structs.GalleryPersonRef{Id: ownerId, Role: structs.GalleryRoleOwner})
		}
		photos = append(photos, photo)
	}
	return photos, rows.Err()
}

// bulletinCategoryLabels names a post's category as the Bulletin shows it.
var bulletinCategoryLabels = map[string]string{
	"free":     "Free",
	"for_sale": "For sale",
	"notice":   "Notice",
}

// ListGalleryBulletinPhotos lists the photos on Bulletin posts. A post that
// moderation removed or hid takes its photos out of the gallery with it.
func (a *AppDB) ListGalleryBulletinPhotos(ctx context.Context) ([]structs.GalleryPhoto, error) {
	rows, err := a.db.Query(ctx, `
		SELECT bp.id, EXTRACT(EPOCH FROM bp.created_at)::BIGINT, bp.content_type,
			b.title, b.category, b.author_id
		FROM bulletin_post_photos bp
		JOIN bulletin_posts b ON b.id = bp.post_id
		WHERE b.status NOT IN ('removed', 'hidden');
	`)
	if err != nil {
		return nil, fmt.Errorf("error listing bulletin photos: %w", err)
	}
	defer rows.Close()

	photos := []structs.GalleryPhoto{}
	for rows.Next() {
		var (
			photoId, createdAt                   int64
			contentType, title, category, author string
		)
		if err := rows.Scan(&photoId, &createdAt, &contentType, &title, &category, &author); err != nil {
			return nil, fmt.Errorf("error reading bulletin photo: %w", err)
		}
		id := strconv.FormatInt(photoId, 10)
		photos = append(photos, structs.GalleryPhoto{
			Key:         galleryKey(structs.GalleryStoreBulletin, id),
			Store:       structs.GalleryStoreBulletin,
			StoreId:     id,
			Source:      structs.GallerySourceBulletin,
			Label:       title,
			Detail:      bulletinCategoryLabels[category],
			TakenAt:     createdAt,
			ContentType: contentType,
			PersonIds:   []structs.GalleryPersonRef{{Id: author, Role: structs.GalleryRoleUploader}},
		})
	}
	return photos, rows.Err()
}

// GalleryEventPhoto is an event cover photo as the bot database holds it,
// before its organizations' names are read from the app database.
type GalleryEventPhoto struct {
	Photo structs.GalleryPhoto
	// OrganizationIds are the organizations of every event using the photo,
	// the shown event's first.
	OrganizationIds []int64
}

// ListGalleryEventPhotos lists every event's cover photos, each image once. A
// photo staged for an event that was never created has no event and is not
// listed.
//
// A recurring event's later instances get copies of its cover photos (rows
// with new ids and the same bytes), so a series held weekly would otherwise
// show the same picture once a week. Copies are one photo here: the earliest
// upload, labelled with its own event. Every title using it stays searchable,
// so a search for any instance still finds it.
//
// Only photos whose type, size and dimensions match another's are
// fingerprinted. A copy always matches its original on all four, and reading
// the bytes of every photo on each refresh of the list would be the slow part.
func (s *BotDB) ListGalleryEventPhotos(ctx context.Context) ([]GalleryEventPhoto, error) {
	rows, err := s.db.Query(ctx, `
		SELECT p.id, p.event_id, p.created_at, p.content_type, p.width, p.height,
			COALESCE(e.title, ''), COALESCE(e.start_at, 0)::BIGINT,
			COALESCE(e.owner, ''), COALESCE(e.requested_by, ''), e.organization_id,
			CASE
				WHEN COUNT(*) OVER (PARTITION BY p.content_type, p.size_bytes, p.width, p.height) > 1
				THEN md5(p.photo_data)
				ELSE p.id
			END
		FROM event_photos p
		JOIN events e ON e.id = p.event_id
		WHERE p.event_id IS NOT NULL
		ORDER BY p.created_at, p.id;
	`)
	if err != nil {
		return nil, fmt.Errorf("error listing event photos: %w", err)
	}
	defer rows.Close()

	photos := []GalleryEventPhoto{}
	// byImage maps an image's fingerprint to its entry in photos, and events
	// holds the events using it.
	byImage := map[string]int{}
	events := map[string]map[string]bool{}
	seenTitle := map[string]map[string]bool{}
	seenOrg := map[string]map[int64]bool{}
	for rows.Next() {
		var (
			id, eventId, contentType, title, owner, requestedBy, image string
			createdAt, startAt                                         int64
			width, height                                              int
			organizationId                                             *int64
		)
		if err := rows.Scan(&id, &eventId, &createdAt, &contentType, &width, &height, &title, &startAt, &owner, &requestedBy, &organizationId, &image); err != nil {
			return nil, fmt.Errorf("error reading event photo: %w", err)
		}

		index, copied := byImage[image]
		if !copied {
			index = len(photos)
			byImage[image] = index
			events[image] = map[string]bool{}
			seenTitle[image] = map[string]bool{}
			seenOrg[image] = map[int64]bool{}
			photos = append(photos, GalleryEventPhoto{Photo: structs.GalleryPhoto{
				Key:         galleryKey(structs.GalleryStoreEvent, id),
				Store:       structs.GalleryStoreEvent,
				StoreId:     id,
				Source:      structs.GallerySourceEvent,
				Label:       title,
				Detail:      "Cover photo",
				TakenAt:     createdAt,
				EventAt:     startAt,
				ContentType: contentType,
				Width:       width,
				Height:      height,
			}})
		}
		events[image][eventId] = true
		entry := &photos[index]

		if trimmed := strings.TrimSpace(title); trimmed != "" && !seenTitle[image][strings.ToLower(trimmed)] {
			seenTitle[image][strings.ToLower(trimmed)] = true
			if copied {
				entry.Photo.SearchText = append(entry.Photo.SearchText, trimmed)
			}
		}
		if organizationId != nil && !seenOrg[image][*organizationId] {
			seenOrg[image][*organizationId] = true
			entry.OrganizationIds = append(entry.OrganizationIds, *organizationId)
		}
		// The event's creator staged its photos, or an admin added them later;
		// which, the table doesn't record, so the creator is its organizer. A
		// shared photo names the organizers of every event using it.
		for _, organizer := range []string{owner, requestedBy} {
			if organizer = strings.TrimSpace(organizer); organizer != "" {
				entry.Photo.PersonIds = append(entry.Photo.PersonIds, structs.GalleryPersonRef{Id: organizer, Role: structs.GalleryRoleOrganizer})
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for image, index := range byImage {
		if n := len(events[image]); n > 1 {
			photos[index].Photo.Detail = fmt.Sprintf("Cover photo · %d events", n)
		}
	}
	return photos, nil
}

// GetGalleryOrganizationNames reads organizations' names by id.
func (a *AppDB) GetGalleryOrganizationNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	names := map[int64]string{}
	if len(ids) == 0 {
		return names, nil
	}
	rows, err := a.db.Query(ctx, `SELECT id, name FROM organizations WHERE id = ANY($1);`, ids)
	if err != nil {
		return nil, fmt.Errorf("error reading organization names: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("error reading organization name: %w", err)
		}
		names[id] = name
	}
	return names, rows.Err()
}

// GetGalleryPeople reads the people connected to photos: their name, or an
// improver's name where their account has none, and their email.
func (a *AppDB) GetGalleryPeople(ctx context.Context, ids []string) (map[string]structs.GalleryPerson, error) {
	people := map[string]structs.GalleryPerson{}
	if len(ids) == 0 {
		return people, nil
	}
	rows, err := a.db.Query(ctx, `
		SELECT u.id,
			COALESCE(NULLIF(TRIM(u.contact_name), ''), NULLIF(TRIM(CONCAT_WS(' ', i.first_name, i.last_name)), ''), ''),
			COALESCE(NULLIF(TRIM(u.contact_email), ''), NULLIF(TRIM(i.email), ''), '')
		FROM users u
		LEFT JOIN improvers i ON i.user_id = u.id
		WHERE u.id = ANY($1);
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("error reading gallery people: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var person structs.GalleryPerson
		if err := rows.Scan(&person.Id, &person.Name, &person.Email); err != nil {
			return nil, fmt.Errorf("error reading gallery person: %w", err)
		}
		people[person.Id] = person
	}
	return people, rows.Err()
}

// GetGalleryImage reads one photo's bytes from the app database. The rules
// match the lists above, so a photo the gallery doesn't list can't be read
// through it either.
func (a *AppDB) GetGalleryImage(ctx context.Context, store string, id string) (*structs.GalleryImage, error) {
	image := &structs.GalleryImage{}
	var row pgx.Row
	switch store {
	case structs.GalleryStoreWorkflow:
		row = a.db.QueryRow(ctx, `
			SELECT p.content_type, p.file_name, p.photo_data
			FROM workflow_submission_photos p
			JOIN workflows w ON w.id = p.workflow_id
			WHERE p.id = $1 AND w.status <> 'deleted';
		`, id)
	case structs.GalleryStoreSite:
		row = a.db.QueryRow(ctx, `
			SELECT f.content_type, f.filename, f.data
			FROM site_files f
			WHERE f.id = $1 AND f.content_type LIKE 'image/%' AND (
				EXISTS (
					SELECT 1 FROM site_past_events e
					LEFT JOIN site_past_event_photos p ON p.event_id = e.id
					WHERE e.removed_at IS NULL AND (p.file_id = f.id OR e.cover_file_id = f.id)
				) OR (`+siteRenderingCondition+`)
			);
		`, id)
	case structs.GalleryStoreMapIcon:
		locationId, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			return nil, ErrGalleryPhotoNotFound
		}
		row = a.db.QueryRow(ctx, `
			SELECT content_type, '', image_data FROM location_icons WHERE location_id = $1;
		`, locationId)
	case structs.GalleryStorePartnerLogo:
		row = a.db.QueryRow(ctx, `
			SELECT logo_content_type, '', logo_data FROM partners WHERE id = $1 AND logo_data IS NOT NULL;
		`, id)
	case structs.GalleryStoreMerchant:
		locationId, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			return nil, ErrGalleryPhotoNotFound
		}
		row = a.db.QueryRow(ctx, `
			SELECT content_type, '', image_data FROM location_photos WHERE location_id = $1;
		`, locationId)
	case structs.GalleryStoreBulletin:
		photoId, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			return nil, ErrGalleryPhotoNotFound
		}
		row = a.db.QueryRow(ctx, `
			SELECT bp.content_type, '', bp.image_data
			FROM bulletin_post_photos bp
			JOIN bulletin_posts b ON b.id = bp.post_id
			WHERE bp.id = $1 AND b.status NOT IN ('removed', 'hidden');
		`, photoId)
	default:
		return nil, ErrGalleryPhotoNotFound
	}
	if err := row.Scan(&image.ContentType, &image.FileName, &image.Data); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrGalleryPhotoNotFound
		}
		return nil, fmt.Errorf("error reading gallery photo: %w", err)
	}
	return image, nil
}

// siteRenderingCondition is a website file that is one of the website's own
// images rather than a gallery photo: one a financial document or any version
// of the site's content uses. The same rule keeps those files from being swept
// away (DeleteUnreferencedSiteFiles). Expects the file as f.
const siteRenderingCondition = `
	NOT EXISTS (SELECT 1 FROM site_past_event_photos gp WHERE gp.file_id = f.id)
	AND NOT EXISTS (SELECT 1 FROM site_past_events ge WHERE ge.cover_file_id = f.id)
	AND (
		EXISTS (SELECT 1 FROM financial_documents d WHERE d.file_id = f.id)
		OR EXISTS (SELECT 1 FROM site_content_versions v WHERE strpos(v.value::text, f.id) > 0)
	)`

// ListGalleryLogos lists every uploaded logo: partners' (the banner on the
// site), organizations' and affiliates'. An affiliate's logo that is the same
// image as an organization's is one logo, listed as the organization's.
func (a *AppDB) ListGalleryLogos(ctx context.Context) ([]structs.GalleryPhoto, error) {
	photos := []structs.GalleryPhoto{}

	partners, err := a.db.Query(ctx, `
		SELECT id, name, logo_content_type, logo_width, logo_height, COALESCE(logo_updated_at, updated_at), active
		FROM partners
		WHERE logo_data IS NOT NULL;
	`)
	if err != nil {
		return nil, fmt.Errorf("error listing partner logos: %w", err)
	}
	defer partners.Close()
	for partners.Next() {
		var (
			id, name, contentType string
			width, height         int
			updatedAt             int64
			active                bool
		)
		if err := partners.Scan(&id, &name, &contentType, &width, &height, &updatedAt, &active); err != nil {
			return nil, fmt.Errorf("error reading partner logo: %w", err)
		}
		detail := "Partner logo"
		if !active {
			detail = "Partner logo · not shown on the site"
		}
		photos = append(photos, structs.GalleryPhoto{
			Key:         galleryKey(structs.GalleryStorePartnerLogo, id),
			Store:       structs.GalleryStorePartnerLogo,
			StoreId:     id,
			Source:      structs.GallerySourceLogo,
			Label:       name,
			Detail:      detail,
			TakenAt:     updatedAt,
			ContentType: contentType,
			Width:       width,
			Height:      height,
		})
	}
	if err := partners.Err(); err != nil {
		return nil, fmt.Errorf("error listing partner logos: %w", err)
	}

	// The data URLs themselves can be megabytes, so only their type and a
	// hash are read here.
	logos, err := a.db.Query(ctx, `
		SELECT 'org', id::TEXT, name, split_part(substring(logo FROM 1 FOR 64), ';', 1), md5(logo),
			EXTRACT(EPOCH FROM updated_at)::BIGINT, ''
		FROM organizations
		WHERE logo LIKE 'data:image/%'
		UNION ALL
		SELECT 'affiliate', user_id, COALESCE(NULLIF(TRIM(nickname), ''), organization),
			split_part(substring(affiliate_logo FROM 1 FOR 64), ';', 1), md5(affiliate_logo),
			EXTRACT(EPOCH FROM updated_at)::BIGINT, user_id
		FROM affiliates
		WHERE affiliate_logo LIKE 'data:image/%'
		ORDER BY 1 DESC;
	`)
	if err != nil {
		return nil, fmt.Errorf("error listing organization logos: %w", err)
	}
	defer logos.Close()
	seen := map[string]bool{}
	for logos.Next() {
		var (
			kind, id, name, prefix, hash, owner string
			updatedAt                           int64
		)
		if err := logos.Scan(&kind, &id, &name, &prefix, &hash, &updatedAt, &owner); err != nil {
			return nil, fmt.Errorf("error reading organization logo: %w", err)
		}
		// Organizations sort first, so an affiliate's copy of one is skipped.
		if seen[hash] {
			continue
		}
		seen[hash] = true
		photo := structs.GalleryPhoto{
			Source:      structs.GallerySourceLogo,
			StoreId:     id,
			Label:       name,
			TakenAt:     updatedAt,
			ContentType: strings.TrimPrefix(prefix, "data:"),
		}
		if kind == "org" {
			photo.Store = structs.GalleryStoreOrganizationLogo
			photo.Detail = "Organization logo"
		} else {
			photo.Store = structs.GalleryStoreAffiliateLogo
			photo.Detail = "Affiliate logo"
			photo.PersonIds = []structs.GalleryPersonRef{{Id: owner, Role: structs.GalleryRoleOwner}}
		}
		photo.Key = galleryKey(photo.Store, id)
		photos = append(photos, photo)
	}
	return photos, logos.Err()
}

// ListGalleryRenderings lists the app's assets: each merchant location's map
// icon, and the website's own images (banner art, images in its pages and
// financial documents), apart from its event galleries, which are events.
func (a *AppDB) ListGalleryRenderings(ctx context.Context) ([]structs.GalleryPhoto, error) {
	photos := []structs.GalleryPhoto{}

	icons, err := a.db.Query(ctx, `
		SELECT li.location_id, EXTRACT(EPOCH FROM li.updated_at)::BIGINT, li.content_type,
			COALESCE(l.name, ''), COALESCE(l.owner_id, '')
		FROM location_icons li
		JOIN locations l ON l.id = li.location_id;
	`)
	if err != nil {
		return nil, fmt.Errorf("error listing map icons: %w", err)
	}
	defer icons.Close()
	for icons.Next() {
		var (
			locationId, updatedAt int64
			contentType, name     string
			ownerId               string
		)
		if err := icons.Scan(&locationId, &updatedAt, &contentType, &name, &ownerId); err != nil {
			return nil, fmt.Errorf("error reading map icon: %w", err)
		}
		id := strconv.FormatInt(locationId, 10)
		photo := structs.GalleryPhoto{
			Key:         galleryKey(structs.GalleryStoreMapIcon, id),
			Store:       structs.GalleryStoreMapIcon,
			StoreId:     id,
			Source:      structs.GallerySourceRendering,
			Label:       name,
			Detail:      "Map icon",
			TakenAt:     updatedAt,
			ContentType: contentType,
		}
		if ownerId != "" {
			photo.PersonIds = []structs.GalleryPersonRef{{Id: ownerId, Role: structs.GalleryRoleOwner}}
		}
		photos = append(photos, photo)
	}
	if err := icons.Err(); err != nil {
		return nil, fmt.Errorf("error listing map icons: %w", err)
	}

	files, err := a.db.Query(ctx, `
		SELECT f.id, f.created_at, f.content_type, f.width, f.height, f.filename, COALESCE(f.uploaded_by, '')
		FROM site_files f
		WHERE f.content_type LIKE 'image/%' AND `+siteRenderingCondition+`;
	`)
	if err != nil {
		return nil, fmt.Errorf("error listing website images: %w", err)
	}
	defer files.Close()
	for files.Next() {
		var (
			id, contentType, filename, uploader string
			createdAt                           int64
			width, height                       int
		)
		if err := files.Scan(&id, &createdAt, &contentType, &width, &height, &filename, &uploader); err != nil {
			return nil, fmt.Errorf("error reading website image: %w", err)
		}
		photo := structs.GalleryPhoto{
			Key:         galleryKey(structs.GalleryStoreSite, id),
			Store:       structs.GalleryStoreSite,
			StoreId:     id,
			Source:      structs.GallerySourceRendering,
			Label:       filename,
			Detail:      "Website image",
			TakenAt:     createdAt,
			ContentType: contentType,
			Width:       width,
			Height:      height,
		}
		if uploader != "" {
			photo.PersonIds = []structs.GalleryPersonRef{{Id: uploader, Role: structs.GalleryRoleUploader}}
		}
		photos = append(photos, photo)
	}
	return photos, files.Err()
}

// GetGalleryLogoDataURL reads an organization's or an affiliate's logo, which
// is stored as a data URL; the caller decodes it.
func (a *AppDB) GetGalleryLogoDataURL(ctx context.Context, store string, id string) (string, error) {
	var logo string
	var err error
	switch store {
	case structs.GalleryStoreOrganizationLogo:
		orgId, parseErr := strconv.ParseInt(id, 10, 64)
		if parseErr != nil {
			return "", ErrGalleryPhotoNotFound
		}
		err = a.db.QueryRow(ctx, `SELECT logo FROM organizations WHERE id = $1 AND logo LIKE 'data:image/%';`, orgId).Scan(&logo)
	case structs.GalleryStoreAffiliateLogo:
		err = a.db.QueryRow(ctx, `SELECT affiliate_logo FROM affiliates WHERE user_id = $1 AND affiliate_logo LIKE 'data:image/%';`, id).Scan(&logo)
	default:
		return "", ErrGalleryPhotoNotFound
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrGalleryPhotoNotFound
	}
	if err != nil {
		return "", fmt.Errorf("error reading logo: %w", err)
	}
	return logo, nil
}

// GetGalleryEventImage reads one event cover photo's bytes.
func (s *BotDB) GetGalleryEventImage(ctx context.Context, id string) (*structs.GalleryImage, error) {
	image := &structs.GalleryImage{}
	err := s.db.QueryRow(ctx, `
		SELECT content_type, file_name, photo_data FROM event_photos WHERE id = $1 AND event_id IS NOT NULL;
	`, id).Scan(&image.ContentType, &image.FileName, &image.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrGalleryPhotoNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("error reading event photo: %w", err)
	}
	return image, nil
}
