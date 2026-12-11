"use client"

import { useEffect, useRef, useState } from "react"
import { ImageOff } from "lucide-react"

import { Skeleton } from "@/components/ui/skeleton"
import { cn } from "@/lib/utils"
import type { GalleryPhoto } from "@/types/photo-gallery"
import { SOURCE_META, formatDate, photoTitle, showsWhole, useGalleryImage } from "./gallery-shared"

/**
 * One square in the grid: the photo cropped to fill it (a logo or rendering
 * shown whole instead), and its source's icon in the corner so a mixed grid
 * can be read at a glance. It loads when it scrolls near the screen.
 */
export function PhotoTile({ photo, onOpen }: { photo: GalleryPhoto; onOpen: () => void }) {
  const ref = useRef<HTMLButtonElement>(null)
  const [near, setNear] = useState(false)

  useEffect(() => {
    const element = ref.current
    if (!element || near) return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setNear(true)
          observer.disconnect()
        }
      },
      { rootMargin: "400px 0px" },
    )
    observer.observe(element)
    return () => observer.disconnect()
  }, [near])

  const image = useGalleryImage(photo, "thumb", near)
  const meta = SOURCE_META[photo.source]
  const Icon = meta.icon
  const name = [photoTitle(photo), photo.detail, formatDate(photo.taken_at)].filter(Boolean).join(", ")

  return (
    <button
      ref={ref}
      type="button"
      onClick={onOpen}
      aria-label={`${meta.label} photo: ${name}`}
      title={name}
      className="group relative aspect-square overflow-hidden rounded-md bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background"
    >
      {image.status === "ready" ? (
        // eslint-disable-next-line @next/next/no-img-element -- an object URL, which next/image can't optimise
        <img
          src={image.url}
          alt=""
          className={cn(
            "h-full w-full motion-safe:transition-transform motion-safe:duration-200 motion-safe:group-hover:scale-105",
            // A logo cropped is a broken logo: shown whole, on the white its thumbnail is flattened onto.
            showsWhole(photo) ? "bg-white object-contain p-3" : "object-cover",
          )}
        />
      ) : image.status === "unsupported" || image.status === "error" ? (
        <span className="flex h-full w-full flex-col items-center justify-center gap-1 text-muted-foreground">
          <ImageOff className="h-5 w-5" aria-hidden />
          <span className="text-xs">{image.status === "unsupported" ? "No preview" : "Couldn't load"}</span>
        </span>
      ) : (
        <Skeleton className="h-full w-full rounded-none" />
      )}
      <span
        aria-hidden
        className={cn(
          "absolute left-1.5 top-1.5 flex h-6 w-6 items-center justify-center rounded-md bg-background/85 text-foreground",
          image.status !== "ready" && "opacity-0",
        )}
      >
        <Icon className="h-3.5 w-3.5" />
      </span>
    </button>
  )
}
