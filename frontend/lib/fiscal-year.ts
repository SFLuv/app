/**
 * Fiscal years and team reminder schedules, for showing them before they are
 * saved. The backend decides when anything actually goes out; these mirror
 * backend/structs/notification_custom.go so an editor can preview the same
 * words the server will use.
 */
import type { FiscalYearEnd } from "@/types/organization"
import type { CustomNotificationFrequency, CustomNotificationSchedule } from "@/types/notifications"

export const MONTHS = [
  "January",
  "February",
  "March",
  "April",
  "May",
  "June",
  "July",
  "August",
  "September",
  "October",
  "November",
  "December",
]

export const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"]

/** Days in a month (1 to 12) of a year. */
const daysIn = (year: number, month: number) => new Date(Date.UTC(year, month, 0)).getUTCDate()

/** The most days a fiscal year end can have in a month: February allows 29. */
export const maxFiscalDay = (month: number) => daysIn(2024, month)

/** Whether the year ends on its month's last day (February 28 counts). */
const monthEnd = (end: FiscalYearEnd) => end.day >= daysIn(2023, end.month)

/** "June 30". */
export function fiscalEndLabel(end: FiscalYearEnd) {
  return `${MONTHS[end.month - 1]} ${monthEnd(end) ? daysIn(2023, end.month) : end.day}`
}

/** "July 1": the day after the year ends. */
export function fiscalStartLabel(end: FiscalYearEnd) {
  if (monthEnd(end)) return `${MONTHS[end.month % 12]} 1`
  const next = new Date(Date.UTC(2023, end.month - 1, end.day + 1))
  return `${MONTHS[next.getUTCMonth()]} ${next.getUTCDate()}`
}

const PERIOD_MONTHS: Partial<Record<CustomNotificationFrequency, number>> = { quarterly: 3, biannual: 6, yearly: 12 }

export const isFiscalFrequency = (frequency: CustomNotificationFrequency) => (PERIOD_MONTHS[frequency] ?? 0) > 0

/** The days each fiscal period ends, in fiscal order: "Sep 30, Dec 31, Mar 31 and Jun 30". */
export function periodEndsLabel(end: FiscalYearEnd, frequency: CustomNotificationFrequency) {
  const months = PERIOD_MONTHS[frequency]
  if (!months) return ""
  const short = MONTHS.map((name) => name.slice(0, 3))
  const ends: string[] = []
  // Walk back from the year's end, then put them in the order the year runs.
  for (let k = 12 / months - 1; k >= 0; k--) {
    const month = ((end.month - 1 - k * months + 120) % 12) + 1
    const last = daysIn(2023, month)
    const day = monthEnd(end) || end.day > last ? last : end.day
    ends.push(`${short[month - 1]} ${day}`)
  }
  if (ends.length === 1) return ends[0]
  return `${ends.slice(0, -1).join(", ")} and ${ends[ends.length - 1]}`
}

/** "9:00 AM" from "09:00". */
export function clockLabel(time: string) {
  const [hourText, minuteText] = time.split(":")
  const hour = Number(hourText)
  const minute = Number(minuteText)
  if (!Number.isFinite(hour) || !Number.isFinite(minute)) return time
  const suffix = hour < 12 ? "AM" : "PM"
  return `${hour % 12 === 0 ? 12 : hour % 12}:${String(minute).padStart(2, "0")} ${suffix}`
}

const ordinal = (n: number) => {
  const tens = n % 100
  if (tens >= 11 && tens <= 13) return `${n}th`
  return `${n}${{ 1: "st", 2: "nd", 3: "rd" }[n % 10] ?? "th"}`
}

const days = (n: number) => (n === 1 ? "1 day" : `${n} days`)

/** The schedule in a sentence, as the server will put it. */
export function scheduleSummary(schedule: CustomNotificationSchedule) {
  const clock = clockLabel(schedule.time)
  switch (schedule.frequency) {
    case "daily":
      return `Every day at ${clock}`
    case "weekly":
      return `Every ${WEEKDAYS[schedule.weekday] ?? "week"} at ${clock}`
    case "monthly":
      if (schedule.day_of_month >= 31) return `On the last day of every month at ${clock}`
      return `On the ${ordinal(schedule.day_of_month)} of every month at ${clock}${
        schedule.day_of_month >= 29 ? " (the last day, in shorter months)" : ""
      }`
    default: {
      const period = { quarterly: "fiscal quarter", biannual: "fiscal half-year", yearly: "fiscal year" }[schedule.frequency]
      if (schedule.offset_days === 0) return `On the last day of each ${period}, at ${clock}`
      if (schedule.offset_days > 0) return `${days(schedule.offset_days)} after each ${period} ends, at ${clock}`
      return `${days(-schedule.offset_days)} before each ${period} ends, at ${clock}`
    }
  }
}
