"use client"

import { useEffect, useState } from "react"
import { CalendarDays, ClipboardList, Newspaper, Shapes, Stamp, Store, type LucideIcon } from "lucide-react"

import { useApp } from "@/context/AppProvider"
import type { GalleryPerson, GalleryPhoto, GallerySource } from "@/types/photo-gallery"

export const GALLERY_SOURCES: GallerySource[] = ["workflow", "event", "merchant", "bulletin", "logo", "rendering"]

export const SOURCE_META: Record<GallerySource, { label: string; plural: string; icon: LucideIcon }> = {
  workflow: { label: "Workflow", plural: "Workflows", icon: ClipboardList },
  event: { label: "Event", plural: "Events", icon: CalendarDays },
  merchant: { label: "Merchant", plural: "Merchants", icon: Store },
  bulletin: { label: "Bulletin", plural: "Bulletin", icon: Newspaper },
  logo: { label: "Logo", plural: "Logos", icon: Stamp },
  rendering: { label: "Rendering", plural: "Renderings", icon: Shapes },
}

/** Logos and renderings are shown whole, not cropped to fill a square. */
export function showsWhole(photo: GalleryPhoto) {
  return photo.source === "logo" || photo.source === "rendering"
}

export const ROLE_LABELS: Record<GalleryPerson["role"], string> = {
  uploader: "Uploaded by",
  assigned: "Assigned",
  organizer: "Organizer",
  owner: "Owner",
}

/** What a photo is called when its source gave it no name. */
export function photoTitle(photo: GalleryPhoto) {
  return photo.label.trim() || `Untitled ${SOURCE_META[photo.source].label.toLowerCase()}`
}

export function personName(person: GalleryPerson) {
  return person.name.trim() || person.email?.trim() || "Unnamed account"
}

const dateFormat = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", year: "numeric" })
const dateTimeFormat = new Intl.DateTimeFormat("en-US", {
  month: "short",
  day: "numeric",
  year: "numeric",
  hour: "numeric",
  minute: "2-digit",
})
const monthFormat = new Intl.DateTimeFormat("en-US", { month: "long", year: "numeric" })

export const formatDate = (unix: number) => dateFormat.format(new Date(unix * 1000))
export const formatDateTime = (unix: number) => dateTimeFormat.format(new Date(unix * 1000))
export const formatMonth = (unix: number) => monthFormat.format(new Date(unix * 1000))

export type GalleryImageSize = "thumb" | "large" | "original"

export function galleryImagePath(photo: GalleryPhoto, size: GalleryImageSize) {
  // v changes when a storefront is replaced in place, so no cache shows the old one.
  return `/photo-gallery/photos/${photo.store}/${encodeURIComponent(photo.store_id)}?size=${size}&v=${photo.taken_at}`
}

export type GalleryImageState =
  | { status: "idle" | "loading" }
  | { status: "ready"; url: string }
  | { status: "unsupported" | "error" }

// Thumbnails stay loaded for the visit, so changing a filter and changing it
// back doesn't flash every tile. Bounded; the oldest goes first.
const thumbCache = new Map<string, string>()
const THUMB_CACHE_LIMIT = 800

function rememberThumb(path: string, url: string) {
  thumbCache.set(path, url)
  while (thumbCache.size > THUMB_CACHE_LIMIT) {
    const oldest = thumbCache.keys().next().value
    if (oldest === undefined) break
    URL.revokeObjectURL(thumbCache.get(oldest) as string)
    thumbCache.delete(oldest)
  }
}

/**
 * A gallery photo as an object URL. The images sit behind the gallery
 * permission, so they're fetched with the session's token rather than linked.
 * Nothing loads until `enabled`, which the grid sets as a tile scrolls near.
 */
export function useGalleryImage(photo: GalleryPhoto | null, size: "thumb" | "large", enabled = true): GalleryImageState {
  const { authFetch } = useApp()
  const path = photo ? galleryImagePath(photo, size) : null
  const cached = path && size === "thumb" ? thumbCache.get(path) : undefined
  const [state, setState] = useState<GalleryImageState>(cached ? { status: "ready", url: cached } : { status: "idle" })

  useEffect(() => {
    if (!path || !enabled) return
    const hit = size === "thumb" ? thumbCache.get(path) : undefined
    if (hit) {
      setState({ status: "ready", url: hit })
      return
    }
    let cancelled = false
    let ownedUrl: string | null = null
    setState({ status: "loading" })
    authFetch(path)
      .then(async (res) => {
        if (res.status === 415) {
          if (!cancelled) setState({ status: "unsupported" })
          return
        }
        if (!res.ok) throw new Error(String(res.status))
        const blob = await res.blob()
        // An SVG is a document that can run script. As a blob URL it would run
        // on this site's origin if anyone opened it; as a data URL it runs
        // nowhere, and an <img> runs none either way.
        const url = blob.type.startsWith("image/svg+xml") ? await toDataURL(blob) : URL.createObjectURL(blob)
        if (url.startsWith("data:")) {
          if (!cancelled) setState({ status: "ready", url })
          return
        }
        if (size === "thumb") {
          rememberThumb(path, url)
        } else {
          ownedUrl = url
        }
        if (!cancelled) setState({ status: "ready", url })
      })
      .catch(() => {
        if (!cancelled) setState({ status: "error" })
      })
    return () => {
      cancelled = true
      // A large image belongs to the viewer that asked for it; thumbnails stay in the cache.
      if (ownedUrl) URL.revokeObjectURL(ownedUrl)
    }
    // authFetch changes identity on every render of the provider; the path is what matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [path, size, enabled])

  return state
}

function toDataURL(blob: Blob) {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(blob)
  })
}

const EXTENSIONS: Record<string, string> = {
  "image/jpeg": "jpg",
  "image/png": "png",
  "image/webp": "webp",
  "image/gif": "gif",
  "image/heic": "heic",
  "image/heif": "heif",
  "image/svg+xml": "svg",
}

/** A file name for a download: the photo's label and date, and its own extension. */
export function downloadName(photo: GalleryPhoto) {
  const base = photoTitle(photo)
    .replace(/[^\w\s-]+/g, "")
    .trim()
    .replace(/\s+/g, "-")
    .slice(0, 60)
  const day = new Date(photo.taken_at * 1000).toISOString().slice(0, 10)
  const extension = EXTENSIONS[photo.content_type.toLowerCase()] ?? "jpg"
  return `${base || "photo"}-${day}.${extension}`
}
