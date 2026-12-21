package handlers

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/sync/errgroup"
)

// The photo gallery: every photo on the platform in one place, for the house
// organization's members holding admin.photos.view (and platform admins). The
// routes are guarded by that capability; nothing here re-checks it.
//
// Every source is listed without its bytes and merged here, because event
// cover photos are in the bot database and everything else is in the app
// database. Filtering, sorting and paging happen on the merged list. That is
// the right trade while the platform holds thousands of photos, not millions:
// it is a few queries over metadata, cached for a few seconds so scrolling and
// changing filters don't repeat them.

const (
	photoGalleryDefaultCount = 60
	photoGalleryMaxCount     = 200
	// How long the merged list is reused. A photo added or removed shows up
	// within this long.
	photoGalleryListTTL = 20 * time.Second

	// The longest side of each size, in pixels. A thumbnail fills a grid cell
	// at twice its CSS size; a large one fills the viewer.
	photoGalleryThumbSide = 480
	photoGalleryLargeSide = 1600
	// Larger than this is refused rather than decoded: a 10,000 x 10,000 image
	// is 400 MB in memory, and nothing the platform takes is that big.
	photoGalleryMaxPixels = 50_000_000
	// Thumbnails kept in memory, at roughly 30 KB each.
	photoGalleryThumbCacheSize = 600
)

// GetPhotoGalleryAccess answers 200 to someone who may open the gallery. The
// route's guard answers 403 to everyone else. The sidebar asks it.
func (s *BotService) GetPhotoGalleryAccess(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// GetPhotoGallery returns one page of the gallery.
//
// Query: source (comma-separated sources; none means all), from and to (unix
// seconds, from inclusive and to exclusive, on the upload date), q (every word
// must match the photo's label, detail, caption, or a connected person's name
// or email), sort (newest | oldest | source), page (0-based) and count.
func (s *BotService) GetPhotoGallery(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	sources := map[string]bool{}
	for _, raw := range strings.Split(query.Get("source"), ",") {
		if source := strings.TrimSpace(raw); source != "" {
			sources[source] = true
		}
	}
	from := parseGalleryInt(query.Get("from"), 0)
	to := parseGalleryInt(query.Get("to"), 0)
	terms := strings.Fields(strings.ToLower(query.Get("q")))
	sortBy := query.Get("sort")
	page := int(parseGalleryInt(query.Get("page"), 0))
	if page < 0 {
		page = 0
	}
	count := int(parseGalleryInt(query.Get("count"), photoGalleryDefaultCount))
	if count <= 0 || count > photoGalleryMaxCount {
		count = photoGalleryDefaultCount
	}

	all, err := s.photoGalleryList(r.Context())
	if err != nil {
		s.app.logger.Logf("error loading the photo gallery: %s", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	counts := map[string]int{}
	for _, source := range structs.GallerySources {
		counts[source] = 0
	}
	matched := []structs.GalleryPhoto{}
	for _, entry := range all {
		photo := entry.photo
		if from > 0 && photo.TakenAt < from {
			continue
		}
		if to > 0 && photo.TakenAt >= to {
			continue
		}
		if !entry.matches(terms) {
			continue
		}
		counts[photo.Source]++
		if len(sources) > 0 && !sources[photo.Source] {
			continue
		}
		matched = append(matched, photo)
	}

	sortGalleryPhotos(matched, sortBy)

	start := page * count
	if start > len(matched) {
		start = len(matched)
	}
	end := start + count
	if end > len(matched) {
		end = len(matched)
	}

	writeJSON(w, http.StatusOK, structs.PhotoGalleryResponse{
		Photos:  matched[start:end],
		Total:   len(matched),
		Page:    page,
		HasMore: end < len(matched),
		Counts:  counts,
	})
}

func parseGalleryInt(raw string, fallback int64) int64 {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return fallback
	}
	return value
}

// sortGalleryPhotos orders newest first unless asked otherwise. By source,
// the sources keep the gallery's order and each is newest first. Ties break
// on the key, so paging never shows a photo twice or skips one.
func sortGalleryPhotos(photos []structs.GalleryPhoto, by string) {
	sourceOrder := map[string]int{}
	for i, source := range structs.GallerySources {
		sourceOrder[source] = i
	}
	sort.SliceStable(photos, func(i, j int) bool {
		a, b := photos[i], photos[j]
		if by == "source" && a.Source != b.Source {
			return sourceOrder[a.Source] < sourceOrder[b.Source]
		}
		if a.TakenAt != b.TakenAt {
			if by == "oldest" {
				return a.TakenAt < b.TakenAt
			}
			return a.TakenAt > b.TakenAt
		}
		return a.Key < b.Key
	})
}

// ── The merged list ──────────────────────────────────────────────────────────

type photoGalleryEntry struct {
	photo structs.GalleryPhoto
	// haystack is everything search looks at, lower case.
	haystack string
}

func (e photoGalleryEntry) matches(terms []string) bool {
	for _, term := range terms {
		if !strings.Contains(e.haystack, term) {
			return false
		}
	}
	return true
}

var photoGalleryCache struct {
	sync.Mutex
	at      time.Time
	entries []photoGalleryEntry
}

// photoGalleryList is every photo in the gallery, with its people named.
func (s *BotService) photoGalleryList(ctx context.Context) ([]photoGalleryEntry, error) {
	photoGalleryCache.Lock()
	defer photoGalleryCache.Unlock()
	if photoGalleryCache.entries != nil && time.Since(photoGalleryCache.at) < photoGalleryListTTL {
		return photoGalleryCache.entries, nil
	}

	var (
		workflow, site, merchant, bulletin []structs.GalleryPhoto
		logos, renderings                  []structs.GalleryPhoto
		events                             []db.GalleryEventPhoto
	)
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() (err error) { workflow, err = s.appDb.ListGalleryWorkflowPhotos(groupCtx); return })
	group.Go(func() (err error) { site, err = s.appDb.ListGallerySitePhotos(groupCtx); return })
	group.Go(func() (err error) { merchant, err = s.appDb.ListGalleryMerchantPhotos(groupCtx); return })
	group.Go(func() (err error) { bulletin, err = s.appDb.ListGalleryBulletinPhotos(groupCtx); return })
	group.Go(func() (err error) { logos, err = s.appDb.ListGalleryLogos(groupCtx); return })
	group.Go(func() (err error) { renderings, err = s.appDb.ListGalleryRenderings(groupCtx); return })
	group.Go(func() (err error) { events, err = s.db.ListGalleryEventPhotos(groupCtx); return })
	if err := group.Wait(); err != nil {
		return nil, err
	}

	// Event cover photos name their organization, which lives in the app
	// database.
	orgIds := []int64{}
	seenOrg := map[int64]bool{}
	for _, event := range events {
		for _, id := range event.OrganizationIds {
			if !seenOrg[id] {
				seenOrg[id] = true
				orgIds = append(orgIds, id)
			}
		}
	}
	orgNames, err := s.appDb.GetGalleryOrganizationNames(ctx, orgIds)
	if err != nil {
		return nil, err
	}

	photos := make([]structs.GalleryPhoto, 0, len(workflow)+len(site)+len(merchant)+len(bulletin)+len(logos)+len(renderings)+len(events))
	photos = append(photos, workflow...)
	for _, event := range events {
		photo := event.Photo
		// The shown event's organization is in the detail line. A cover photo
		// shared by other organizations' events is found by their names too.
		for i, id := range event.OrganizationIds {
			name := strings.TrimSpace(orgNames[id])
			if name == "" {
				continue
			}
			if i == 0 {
				photo.Detail = photo.Detail + " · " + name
			} else {
				photo.SearchText = append(photo.SearchText, name)
			}
		}
		photos = append(photos, photo)
	}
	photos = append(photos, site...)
	photos = append(photos, merchant...)
	photos = append(photos, bulletin...)
	photos = append(photos, logos...)
	photos = append(photos, renderings...)

	// Name everyone at once.
	personIds := []string{}
	seenPerson := map[string]bool{}
	for _, photo := range photos {
		for _, ref := range photo.PersonIds {
			if !seenPerson[ref.Id] {
				seenPerson[ref.Id] = true
				personIds = append(personIds, ref.Id)
			}
		}
	}
	people, err := s.appDb.GetGalleryPeople(ctx, personIds)
	if err != nil {
		return nil, err
	}

	entries := make([]photoGalleryEntry, 0, len(photos))
	for _, photo := range photos {
		// One mention a person: the first, which is the uploader where there
		// is one, since the lists put them first.
		photo.People = []structs.GalleryPerson{}
		named := map[string]bool{}
		for _, ref := range photo.PersonIds {
			if named[ref.Id] {
				continue
			}
			named[ref.Id] = true
			person, ok := people[ref.Id]
			if !ok {
				continue
			}
			person.Role = ref.Role
			photo.People = append(photo.People, person)
		}
		photo.PersonIds = nil

		haystack := append([]string{photo.Label, photo.Detail, photo.Caption}, photo.SearchText...)
		photo.SearchText = nil
		for _, person := range photo.People {
			haystack = append(haystack, person.Name, person.Email)
		}
		entries = append(entries, photoGalleryEntry{photo: photo, haystack: strings.ToLower(strings.Join(haystack, "\n"))})
	}

	photoGalleryCache.entries = entries
	photoGalleryCache.at = time.Now()
	return entries, nil
}

// ── Images ───────────────────────────────────────────────────────────────────

// GetPhotoGalleryImage serves one photo: size=thumb (the default) or large,
// resized and re-encoded as JPEG the right way up, or size=original, the bytes
// as uploaded.
//
// A thumb or large that can't be decoded (HEIC, mostly, which Go can't read)
// answers 415, and the page offers the original instead.
func (s *BotService) GetPhotoGalleryImage(w http.ResponseWriter, r *http.Request) {
	store := strings.TrimSpace(r.PathValue("store"))
	id := strings.TrimSpace(r.PathValue("id"))
	size := r.URL.Query().Get("size")
	if size == "" {
		size = "thumb"
	}
	if id == "" || (size != "thumb" && size != "large" && size != "original") {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// v is the photo's taken_at, which the page sends so that a storefront
	// replaced in place is a new address rather than a stale thumbnail.
	cacheKey := store + ":" + id + "@" + r.URL.Query().Get("v")
	if size == "thumb" {
		if thumb, ok := photoGalleryThumbs.get(cacheKey); ok {
			writeGalleryImage(w, "image/jpeg", "", thumb, false)
			return
		}
	}

	stored, err := s.galleryImage(r.Context(), store, id)
	if errors.Is(err, db.ErrGalleryPhotoNotFound) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err != nil {
		s.app.logger.Logf("error reading gallery photo %s: %s", cacheKey, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	// An SVG is drawn at any size as it is, so there's nothing to resize.
	if size == "original" || isGallerySVG(stored.ContentType) {
		writeGalleryImage(w, stored.ContentType, stored.FileName, stored.Data, size == "original")
		return
	}

	maxSide := photoGalleryLargeSide
	if size == "thumb" {
		maxSide = photoGalleryThumbSide
	}
	resized, err := resizeGalleryImage(r.Context(), stored.Data, maxSide)
	if err != nil {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	if size == "thumb" {
		photoGalleryThumbs.put(cacheKey, resized)
	}
	writeGalleryImage(w, "image/jpeg", "", resized, false)
}

// galleryImage reads a photo's bytes from wherever its store keeps them.
func (s *BotService) galleryImage(ctx context.Context, store string, id string) (*structs.GalleryImage, error) {
	switch store {
	case structs.GalleryStoreEvent:
		return s.db.GetGalleryEventImage(ctx, id)
	case structs.GalleryStoreOrganizationLogo, structs.GalleryStoreAffiliateLogo:
		logo, err := s.appDb.GetGalleryLogoDataURL(ctx, store, id)
		if err != nil {
			return nil, err
		}
		data, contentType, ok := decodeDataURL(logo)
		if !ok {
			return nil, db.ErrGalleryPhotoNotFound
		}
		return &structs.GalleryImage{ContentType: contentType, Data: data}, nil
	default:
		return s.appDb.GetGalleryImage(ctx, store, id)
	}
}

func isGallerySVG(contentType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "image/svg+xml")
}

// galleryImageTypes are the types served as themselves; anything else goes
// out as application/octet-stream.
//
// An SVG is an active document. The page never shows one from a blob URL on
// its own origin, where its script would run: it turns an SVG into a data URL,
// which runs nowhere, and shows that in an <img>, which runs no script either.
// The sandbox policy covers anyone who opens this address directly.
var galleryImageTypes = map[string]bool{
	"image/jpeg": true, "image/png": true, "image/webp": true, "image/gif": true,
	"image/heic": true, "image/heif": true, "image/svg+xml": true,
}

func writeGalleryImage(w http.ResponseWriter, contentType string, fileName string, data []byte, original bool) {
	contentType, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(contentType)), ";")
	if !galleryImageTypes[contentType] {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	// Private: these are behind a permission. A day: a photo's bytes never
	// change under the same address, since a storefront replaced in place gets
	// a new v.
	w.Header().Set("Cache-Control", "private, max-age=86400")
	if original {
		name := strings.ReplaceAll(strings.TrimSpace(fileName), `"`, "")
		if name == "" {
			name = "photo"
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, name))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// photoGalleryDecodes bounds how many photos are decoded at once. A page of
// thumbnails asks for sixty together, and each full-size decode holds tens of
// megabytes.
var photoGalleryDecodes = make(chan struct{}, 4)

// resizeGalleryImage decodes a PNG, JPEG, WebP or GIF, turns it the right way
// up, and returns it as a JPEG whose longest side is at most maxSide, flattened
// onto white. It never enlarges.
func resizeGalleryImage(ctx context.Context, data []byte, maxSide int) ([]byte, error) {
	select {
	case photoGalleryDecodes <- struct{}{}:
		defer func() { <-photoGalleryDecodes }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > photoGalleryMaxPixels {
		return nil, fmt.Errorf("image is %dx%d", cfg.Width, cfg.Height)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if longest := max(width, height); longest > maxSide {
		width = max(1, width*maxSide/longest)
		height = max(1, height*maxSide/longest)
	}
	scaled := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(scaled, scaled.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.BiLinear.Scale(scaled, scaled.Bounds(), src, bounds, draw.Over, nil)

	upright := orientGalleryImage(scaled, jpegOrientation(data))

	var out bytes.Buffer
	if err := jpeg.Encode(&out, upright, &jpeg.Options{Quality: 82}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// jpegOrientation reads a JPEG's EXIF orientation, 1 to 8, or 1 when it has
// none. Phones store a photo as the sensor saw it and record which way is up
// here; browsers apply it, Go's decoder doesn't, so a resized copy has to.
func jpegOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		// Start of scan: the metadata is over.
		if marker == 0xDA || marker == 0xD9 {
			return 1
		}
		// Markers with no length.
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) || marker == 0xFF {
			i += 2
			continue
		}
		length := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
		if length < 2 || i+2+length > len(data) {
			return 1
		}
		segment := data[i+4 : i+2+length]
		if marker == 0xE1 && len(segment) >= 14 && string(segment[:6]) == "Exif\x00\x00" {
			return exifOrientation(segment[6:])
		}
		i += 2 + length
	}
	return 1
}

// exifOrientation reads the orientation tag (0x0112) from a TIFF header and
// its first directory.
func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	offset := int(order.Uint32(tiff[4:8]))
	if offset < 8 || offset+2 > len(tiff) {
		return 1
	}
	entries := int(order.Uint16(tiff[offset : offset+2]))
	for n := 0; n < entries; n++ {
		entry := offset + 2 + n*12
		if entry+12 > len(tiff) {
			return 1
		}
		if order.Uint16(tiff[entry:entry+2]) == 0x0112 {
			value := int(order.Uint16(tiff[entry+8 : entry+10]))
			if value >= 1 && value <= 8 {
				return value
			}
			return 1
		}
	}
	return 1
}

// orientGalleryImage turns an image the way its EXIF orientation says.
func orientGalleryImage(src *image.RGBA, orientation int) *image.RGBA {
	if orientation <= 1 || orientation > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			var sx, sy int
			switch orientation {
			case 2: // mirrored
				sx, sy = w-1-x, y
			case 3: // upside down
				sx, sy = w-1-x, h-1-y
			case 4: // mirrored, upside down
				sx, sy = x, h-1-y
			case 5: // mirrored, on its side
				sx, sy = y, x
			case 6: // needs a quarter turn clockwise
				sx, sy = y, h-1-x
			case 7: // mirrored, on its other side
				sx, sy = w-1-y, h-1-x
			case 8: // needs a quarter turn anticlockwise
				sx, sy = w-1-y, x
			}
			dst.SetRGBA(x, y, src.RGBAAt(sx, sy))
		}
	}
	return dst
}

// ── Thumbnail cache ──────────────────────────────────────────────────────────

// photoGalleryThumbs keeps recent thumbnails, so a gallery opened twice isn't
// decoded twice. Least recently used goes first.
var photoGalleryThumbs = newGalleryThumbCache(photoGalleryThumbCacheSize)

type galleryThumbCache struct {
	mu      sync.Mutex
	limit   int
	entries map[string][]byte
	// order is keys from least to most recently used.
	order []string
}

func newGalleryThumbCache(limit int) *galleryThumbCache {
	return &galleryThumbCache{limit: limit, entries: map[string][]byte{}}
}

func (c *galleryThumbCache) touch(key string) {
	for i, existing := range c.order {
		if existing == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
	c.order = append(c.order, key)
}

func (c *galleryThumbCache) get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, ok := c.entries[key]
	if ok {
		c.touch(key)
	}
	return data, ok
}

func (c *galleryThumbCache) put(key string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = data
	c.touch(key)
	for len(c.order) > c.limit {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
}
