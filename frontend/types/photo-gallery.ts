// The photo gallery: every photo on the platform, for the house organization's
// members granted it. Mirrors backend/structs/photo_gallery.go.

// Logos are uploaded logos; renderings are app assets (map icons, the website's own images).
export type GallerySource = "workflow" | "event" | "merchant" | "bulletin" | "logo" | "rendering"

export type GallerySort = "newest" | "oldest" | "source"

/** Where a photo's bytes are read from; one source can use more than one. */
export type GalleryStore =
  | "workflow"
  | "event"
  | "site"
  | "merchant"
  | "bulletin"
  | "map-icon"
  | "partner-logo"
  | "org-logo"
  | "affiliate-logo"

export interface GalleryPerson {
  id: string
  name: string
  email?: string
  role: "uploader" | "assigned" | "organizer" | "owner"
}

export interface GalleryPhoto {
  /** "<store>:<id>", unique across the gallery. */
  key: string
  store: GalleryStore
  store_id: string
  source: GallerySource
  /** What it belongs to: the workflow's title, the event's, the merchant's, the post's. */
  label: string
  /** Where inside that: the step and checklist item, "Cover photo", the post's category. */
  detail?: string
  caption?: string
  /** When it was uploaded, unix seconds. */
  taken_at: number
  /** When the event or workflow it belongs to happened, unix seconds. */
  event_at?: number
  content_type: string
  width?: number
  height?: number
  people: GalleryPerson[]
}

export interface PhotoGalleryResponse {
  photos: GalleryPhoto[]
  total: number
  page: number
  has_more: boolean
  /** Each source's count under the date and search filters, before the source filter. */
  counts: Record<GallerySource, number>
}
