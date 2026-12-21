"use client"

import { useEffect } from "react"

/**
 * The last resort, for an error in the app's own frame (sign-in, the menu),
 * which error.tsx sits inside and can't catch. It replaces the root layout, so
 * it brings its own page and leans on nothing that may be what broke.
 */
export default function GlobalError({ error }: { error: Error & { digest?: string } }) {
  useEffect(() => {
    console.error("app error", error)
  }, [error])

  return (
    <html lang="en">
      <body style={{ margin: 0, fontFamily: "system-ui, sans-serif" }}>
        <main role="alert" style={{ minHeight: "100vh", display: "grid", placeContent: "center", gap: 16, padding: 24, textAlign: "center" }}>
          <h1 style={{ fontSize: 20, margin: 0 }}>SFLuv couldn&apos;t load</h1>
          <p style={{ margin: 0 }}>Reload the page to try again.</p>
          <button
            type="button"
            onClick={() => window.location.reload()}
            style={{ justifySelf: "center", padding: "10px 20px", borderRadius: 8, border: 0, background: "#eb6c6c", color: "#fff", fontSize: 16 }}
          >
            Reload
          </button>
        </main>
      </body>
    </html>
  )
}
