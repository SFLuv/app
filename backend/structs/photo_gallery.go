package structs

// The photo gallery: every photo the platform holds, in one place, for the
// house organization's members granted admin.photos.view.
//
// A photo's source is the feature it came from, which is what people filter
// by. Where its bytes live is a separate thing, its store, because one source
// can keep photos in more than one table: an event's cover photos are in the
// bot database, its website gallery in site_files.
//
// Beside photos, it holds the platform's images of itself: uploaded logos
// (partners', organizations', affiliates') as Logos, and app assets (merchant
// map icons, the website's own images) as Renderings.
//
// Deliberately absent: anything sent through messaging (chat attachments, the
// images in event blasts and CRM email, the images in push notifications),
// chat avatars and group icons, CRM contact avatars, unsubmitted drafts, and
// waiver signatures. docs/DB_FILE_STORAGE.md lists every file the platform
// keeps.

// Gallery sources, as people filter by them.
const (
	GallerySourceWorkflow = "workflow"
	GallerySourceEvent    = "event"
	GallerySourceMerchant = "merchant"
	GallerySourceBulletin = "bulletin"
	// Uploaded logos.
	GallerySourceLogo = "logo"
	// App assets: map icons and the website's own images.
	GallerySourceRendering = "rendering"
)

// GallerySources is every source, in the order the gallery groups them.
var GallerySources = []string{
	GallerySourceWorkflow, GallerySourceEvent, GallerySourceMerchant, GallerySourceBulletin,
	GallerySourceLogo, GallerySourceRendering,
}

// Gallery stores: where a photo's bytes are read from.
const (
	// workflow_submission_photos, app database.
	GalleryStoreWorkflow = "workflow"
	// event_photos (cover photos), bot database.
	GalleryStoreEvent = "event"
	// site_files: a website event gallery's photos, and the website's own
	// images. App database.
	GalleryStoreSite = "site"
	// location_photos, keyed by location id, app database.
	GalleryStoreMerchant = "merchant"
	// bulletin_post_photos, app database.
	GalleryStoreBulletin = "bulletin"
	// location_icons, keyed by location id, app database.
	GalleryStoreMapIcon = "map-icon"
	// partners.logo_data, app database.
	GalleryStorePartnerLogo = "partner-logo"
	// organizations.logo, a data URL, keyed by organization id. App database.
	GalleryStoreOrganizationLogo = "org-logo"
	// affiliates.affiliate_logo, a data URL, keyed by user id. App database.
	GalleryStoreAffiliateLogo = "affiliate-logo"
)

// How a person is connected to a photo.
const (
	GalleryRoleUploader  = "uploader"
	GalleryRoleAssigned  = "assigned"
	GalleryRoleOrganizer = "organizer"
	GalleryRoleOwner     = "owner"
)

// GalleryPerson is somebody connected to a photo.
type GalleryPerson struct {
	Id    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
	// Role is uploader | assigned | organizer | owner.
	Role string `json:"role"`
}

// GalleryPhoto is one photo's metadata. Its bytes are fetched separately, by
// Store and StoreId.
type GalleryPhoto struct {
	// Key is "<store>:<id>", unique across the gallery.
	Key     string `json:"key"`
	Store   string `json:"store"`
	StoreId string `json:"store_id"`
	Source  string `json:"source"`
	// Label names what the photo belongs to: the workflow's title, the
	// event's, the merchant's, the Bulletin post's.
	Label string `json:"label"`
	// Detail places it inside that: the step and checklist item, "Cover
	// photo", "Website gallery", the post's category.
	Detail string `json:"detail,omitempty"`
	// Caption is the website gallery's caption, where it has one.
	Caption string `json:"caption,omitempty"`
	// TakenAt is when it was uploaded, in unix seconds: the one date every
	// source records.
	TakenAt int64 `json:"taken_at"`
	// EventAt is the date of the event or workflow it belongs to, when it has
	// one, in unix seconds.
	EventAt     int64           `json:"event_at,omitempty"`
	ContentType string          `json:"content_type"`
	Width       int             `json:"width,omitempty"`
	Height      int             `json:"height,omitempty"`
	People      []GalleryPerson `json:"people"`

	// SearchText is more that search matches but the photo doesn't show: the
	// other titles and organizations of the events sharing a cover photo. Not
	// sent.
	SearchText []string `json:"-"`
	// PersonIds are the people before their names are read; not sent.
	PersonIds []GalleryPersonRef `json:"-"`
}

// GalleryPersonRef is a person by id, before their name is read.
type GalleryPersonRef struct {
	Id   string
	Role string
}

// GalleryImage is one photo's bytes.
type GalleryImage struct {
	ContentType string
	FileName    string
	Data        []byte
}

// PhotoGalleryResponse is one page of the gallery.
type PhotoGalleryResponse struct {
	Photos  []GalleryPhoto `json:"photos"`
	Total   int            `json:"total"`
	Page    int            `json:"page"`
	HasMore bool           `json:"has_more"`
	// Counts is how many photos each source has under the date and search
	// filters, before the source filter, so each source's toggle can say what
	// turning it on would show.
	Counts map[string]int `json:"counts"`
}
