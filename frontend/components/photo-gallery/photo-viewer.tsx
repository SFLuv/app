"use client"

import { useEffect, useState } from "react"
import { ChevronLeft, ChevronRight, Download, ImageOff, Loader2 } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog"
import { useToast } from "@/hooks/use-toast"
import { useApp } from "@/context/AppProvider"
import type { GalleryPerson, GalleryPhoto } from "@/types/photo-gallery"
import {
  ROLE_LABELS,
  SOURCE_META,
  downloadName,
  formatDate,
  formatDateTime,
  galleryImagePath,
  personName,
  photoTitle,
  showsWhole,
  useGalleryImage,
} from "./gallery-shared"

/**
 * A photo opened from the grid: the photo as large as the screen allows, and
 * beside it (below it on a phone) what it belongs to, when, and who. The arrow
 * keys and the chevrons step through the grid in its current order.
 */
export function PhotoViewer({
  photos,
  index,
  total,
  onIndexChange,
  onClose,
}: {
  photos: GalleryPhoto[]
  index: number | null
  total: number
  onIndexChange: (index: number) => void
  onClose: () => void
}) {
  const photo = index === null ? null : (photos[index] ?? null)
  const hasPrevious = index !== null && index > 0
  // The next one may not be loaded yet; asking for it loads the next page.
  const hasNext = index !== null && index < total - 1
  const image = useGalleryImage(photo, "large")

  useEffect(() => {
    if (index === null) return
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "ArrowLeft" && hasPrevious) onIndexChange(index - 1)
      if (event.key === "ArrowRight" && hasNext) onIndexChange(index + 1)
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [index, hasPrevious, hasNext, onIndexChange])

  return (
    <Dialog open={index !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        aria-describedby={undefined}
        className={
          // On a phone the photo sits above its details and the whole dialog
          // scrolls; from lg the details are a column beside it. The close
          // button sits over the black photo on a phone, so it turns white there.
          "flex max-h-[92vh] w-[calc(100%-2rem)] max-w-6xl flex-col gap-0 overflow-y-auto p-0 sm:p-0 lg:h-[88vh] lg:flex-row lg:overflow-hidden " +
          "max-lg:[&>button:last-child]:text-white max-lg:[&>button:last-child]:opacity-90"
        }
      >
        {!photo ? (
          // Stepped past the photos loaded so far; the next page is on its way.
          <div className="flex min-h-64 w-full items-center justify-center bg-black">
            <DialogTitle className="sr-only">Loading the next photo</DialogTitle>
            <Loader2 className="h-8 w-8 animate-spin text-white/70" aria-hidden />
          </div>
        ) : (
          <>
            <div className="relative flex min-h-64 shrink-0 items-center justify-center bg-black lg:min-h-0 lg:flex-1 lg:shrink">
              {image.status === "ready" ? (
                // eslint-disable-next-line @next/next/no-img-element -- an object URL, which next/image can't optimise
                <img
                  src={image.url}
                  alt={photoTitle(photo)}
                  className={
                    // A logo or rendering may be transparent, and a dark mark vanishes on black: it gets a white mat.
                    showsWhole(photo)
                      ? "max-h-[55vh] max-w-full bg-white object-contain p-6 lg:max-h-[80%] lg:max-w-[80%]"
                      : "max-h-[55vh] w-full object-contain lg:h-full lg:max-h-none"
                  }
                />
              ) : image.status === "unsupported" || image.status === "error" ? (
                <div className="flex flex-col items-center gap-2 px-6 py-12 text-center text-white/80">
                  <ImageOff className="h-8 w-8" aria-hidden />
                  <p className="text-sm">
                    {image.status === "unsupported"
                      ? "This format can't be previewed here. Download the original to see it."
                      : "The photo couldn't be loaded."}
                  </p>
                </div>
              ) : (
                <Loader2 className="h-8 w-8 animate-spin text-white/70" aria-label="Loading the photo" />
              )}
              <ViewerArrow side="left" disabled={!hasPrevious} onClick={() => index !== null && onIndexChange(index - 1)} />
              <ViewerArrow side="right" disabled={!hasNext} onClick={() => index !== null && onIndexChange(index + 1)} />
            </div>
            <PhotoDetails photo={photo} position={(index ?? 0) + 1} total={total} />
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}

function ViewerArrow({ side, disabled, onClick }: { side: "left" | "right"; disabled: boolean; onClick: () => void }) {
  const Icon = side === "left" ? ChevronLeft : ChevronRight
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      aria-label={side === "left" ? "Previous photo" : "Next photo"}
      className={
        "absolute top-1/2 flex h-10 w-10 -translate-y-1/2 items-center justify-center rounded-full bg-black/50 text-white transition-opacity hover:bg-black/70 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white disabled:pointer-events-none disabled:opacity-0 " +
        (side === "left" ? "left-3" : "right-3")
      }
    >
      <Icon className="h-5 w-5" />
    </button>
  )
}

function PhotoDetails({ photo, position, total }: { photo: GalleryPhoto; position: number; total: number }) {
  const meta = SOURCE_META[photo.source]
  const Icon = meta.icon

  // People grouped by how they're connected, in a fixed order.
  const roles: GalleryPerson["role"][] = ["uploader", "assigned", "organizer", "owner"]
  const groups = roles
    .map((role) => ({ role, people: photo.people.filter((person) => person.role === role) }))
    .filter((group) => group.people.length > 0)

  return (
    <div className="flex w-full flex-col gap-6 p-5 sm:p-6 lg:w-80 lg:shrink-0 lg:overflow-y-auto">
      <div className="flex flex-col gap-2 pr-8">
        <span className="inline-flex items-center gap-1.5 text-sm font-medium text-muted-foreground">
          <Icon className="h-4 w-4" aria-hidden />
          {meta.label}
        </span>
        <DialogTitle className="text-lg leading-7">{photoTitle(photo)}</DialogTitle>
        {photo.detail ? <p className="text-sm">{photo.detail}</p> : null}
        {photo.caption ? <p className="text-sm italic">{photo.caption}</p> : null}
      </div>

      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
        <dt className="text-muted-foreground">Uploaded</dt>
        <dd>{formatDateTime(photo.taken_at)}</dd>
        {photo.event_at ? (
          <>
            <dt className="text-muted-foreground">{photo.source === "workflow" ? "Workflow start" : "Event date"}</dt>
            <dd>{formatDate(photo.event_at)}</dd>
          </>
        ) : null}
        {groups.map((group) => (
          <PeopleRow key={group.role} label={ROLE_LABELS[group.role]} people={group.people} />
        ))}
      </dl>

      <div className="mt-auto flex flex-wrap items-center justify-between gap-3">
        <span className="text-sm tabular-nums text-muted-foreground">
          {position} of {total}
        </span>
        <DownloadOriginal photo={photo} />
      </div>
    </div>
  )
}

function PeopleRow({ label, people }: { label: string; people: GalleryPerson[] }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd>
        <ul className="flex flex-col gap-1">
          {people.map((person) => (
            <li key={person.id} className="break-words">
              {personName(person)}
            </li>
          ))}
        </ul>
      </dd>
    </>
  )
}

function DownloadOriginal({ photo }: { photo: GalleryPhoto }) {
  const { authFetch } = useApp()
  const { toast } = useToast()
  const [busy, setBusy] = useState(false)

  const download = async () => {
    setBusy(true)
    try {
      const res = await authFetch(galleryImagePath(photo, "original"))
      if (!res.ok) throw new Error(String(res.status))
      const url = URL.createObjectURL(await res.blob())
      const link = document.createElement("a")
      link.href = url
      link.download = downloadName(photo)
      document.body.appendChild(link)
      link.click()
      link.remove()
      window.setTimeout(() => URL.revokeObjectURL(url), 10_000)
    } catch {
      toast({ title: "Couldn't download the photo", variant: "destructive" })
    } finally {
      setBusy(false)
    }
  }

  return (
    <Button variant="outline" size="sm" onClick={() => void download()} disabled={busy}>
      {busy ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Download className="mr-2 h-4 w-4" />}
      Download original
    </Button>
  )
}
