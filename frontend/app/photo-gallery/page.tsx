"use client"

import { Loader2 } from "lucide-react"

import { PhotoGallery } from "@/components/photo-gallery/photo-gallery"
import { useApp } from "@/context/AppProvider"

/**
 * The photo gallery: every photo on the platform, for the house
 * organization's members granted it and for platform admins. The server
 * checks every request; the menu only links here for people it would let in.
 */
export default function PhotoGalleryPage() {
  const { status } = useApp()

  if (status === "loading") {
    return (
      <div className="flex min-h-[70vh] items-center justify-center">
        <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
      </div>
    )
  }

  if (status !== "authenticated") {
    return <p className="container mx-auto text-sm text-muted-foreground">Sign in to use the photo gallery.</p>
  }

  return <PhotoGallery />
}
