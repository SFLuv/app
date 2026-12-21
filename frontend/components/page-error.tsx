"use client"

import { useEffect } from "react"
import { AlertTriangle, RotateCw } from "lucide-react"

import { Button } from "@/components/ui/button"

/**
 * What a page shows when it breaks while drawing. Next.js swaps in the nearest
 * error.tsx, and with none it replaces the whole app, menu included, with a
 * blank message; this keeps the frame around it working, so the person can try
 * again or go somewhere else.
 */
export function PageError({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  useEffect(() => {
    console.error("page error", error)
  }, [error])

  return (
    <div role="alert" className="flex min-h-[50vh] flex-col items-center justify-center gap-4 p-6 text-center">
      <AlertTriangle className="h-10 w-10 text-muted-foreground" aria-hidden />
      <div className="max-w-md space-y-1">
        <h2 className="text-lg font-semibold">Something went wrong on this page</h2>
        <p className="text-sm text-muted-foreground">
          The rest of the app still works. Try again, or reload if it keeps happening.
        </p>
      </div>
      <div className="flex flex-wrap justify-center gap-2">
        <Button onClick={reset}>
          <RotateCw className="mr-2 h-4 w-4" /> Try again
        </Button>
        <Button variant="outline" onClick={() => window.location.reload()}>
          Reload
        </Button>
      </div>
    </div>
  )
}
