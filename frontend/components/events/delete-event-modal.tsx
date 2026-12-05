"use client"

import { useEffect, useState } from "react"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Button } from "@/components/ui/button"
import { AlertTriangle } from "lucide-react"
import { Event } from "@/types/event"

interface AddEventModalProps {
  open: boolean
  onOpenChange: () => void
  event: Event | undefined
  handleDeleteEvent: (id: string) => Promise<void>
  deleteEventError: unknown
}

export function DeleteEventModal({ open, onOpenChange, event, handleDeleteEvent, deleteEventError }: AddEventModalProps) {
  const [deleteError, setDeleteError]= useState<string | null>()
  const [isSubmitting, setIsSubmitting] = useState<boolean>(false)

  useEffect(() => {
    setDeleteError(null)
    setIsSubmitting(false)
  }, [open])

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {

    e.preventDefault()
    if (!event) return
    setIsSubmitting(true)

    await handleDeleteEvent(event.id)
    if(!deleteEventError) {
      onOpenChange()
    } else {
      setDeleteError("Encountered a server error while deleting event. Please try again later.")
    }

    setIsSubmitting(false)
  }

  // After the hooks, never before them: an early return ahead of a hook
  // changes how many hooks run once the event arrives, which React refuses.
  if (!event) return null

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="w-[95vw] max-w-md mx-auto max-h-[90vh] rounded-lg overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="text-lg sm:text-xl">Delete Event</DialogTitle>
          <DialogDescription className="text-sm">
            Are you sure you want to delete {event.title}?
          </DialogDescription>
        </DialogHeader>
        {isSubmitting ?
          <div className="flex items-center justify-center py-10" role="status" aria-label="Deleting event">
            <div className="animate-spin rounded-full h-10 w-10 border-t-2 border-b-2 border-[#eb6c6c]"></div>
          </div>
        :
          <form
          className="space-y-4 sm:space-y-6"
          onSubmit={handleSubmit}
          >

            {/* Details */}
            <div className="space-y-2">

              {/* Submit Button */}
              <div className="pt-2 text-center">
                <Button type="submit">
                  Delete
                </Button>
              </div>

              {deleteError && (
                <div className="flex items-center gap-2 text-red-600 text-sm p-3 bg-red-50 dark:bg-red-900/20 rounded-lg">
                  <AlertTriangle className="h-4 w-4 flex-shrink-0" />
                  <span>{deleteError}</span>
                </div>
              )}

            </div>
          </form>
        }
      </DialogContent>
    </Dialog>
  )
}
