package structs

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // schedules are in Pacific time, on servers with no zone files
)

// Custom notifications: reminders a team in the house organization sets for
// itself, with its own label and schedule. Each one is a topic of its own
// ("custom.<id>", see CustomNotificationTopicId), routed to the team that made
// it and to no other, so the team's rules decide who on it is told, exactly as
// for any topic the organization's admins give it.
//
// The schedule runs daily, weekly or monthly by the calendar, or quarterly,
// twice a year or yearly by the organization's fiscal year: a number of days
// before or after the last day of each fiscal quarter, half or year.

// Schedule frequencies.
const (
	ScheduleDaily     = "daily"
	ScheduleWeekly    = "weekly"
	ScheduleMonthly   = "monthly"
	ScheduleQuarterly = "quarterly"
	ScheduleBiannual  = "biannual"
	ScheduleYearly    = "yearly"
)

// CustomNotificationMaxOffsetDays bounds how far before or after a fiscal
// period's end a reminder can be.
const CustomNotificationMaxOffsetDays = 180

// ScheduleTimeZone is the zone every schedule's time of day is read in.
const ScheduleTimeZone = "America/Los_Angeles"

// ScheduleLocation is ScheduleTimeZone, loaded. Falls back to a fixed UTC-8 if
// the zone cannot be read, which cannot happen with the zone data embedded.
func ScheduleLocation() *time.Location {
	if loc, err := time.LoadLocation(ScheduleTimeZone); err == nil {
		return loc
	}
	return time.FixedZone("PST", -8*60*60)
}

// FiscalYearEnd is the last day of an organization's fiscal year, as a month
// and a day. A day at or past the end of its month (June 30, February 28)
// means the month's last day, so its quarters end on month ends too.
type FiscalYearEnd struct {
	Month int `json:"month"`
	Day   int `json:"day"`
}

// HouseFiscalYearEnd is the house organization's fiscal year end until its
// admins set another: a year starting July 1.
var HouseFiscalYearEnd = FiscalYearEnd{Month: 6, Day: 30}

// daysIn is the number of days in a month of a year.
func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// Validate reports whether the month and day are a real date. February 29 is
// allowed, and like February 28 means the last day of February.
func (f FiscalYearEnd) Validate() error {
	if f.Month < 1 || f.Month > 12 {
		return errors.New("the month has to be between 1 and 12")
	}
	// 2024 is a leap year, so February allows 29.
	if f.Day < 1 || f.Day > daysIn(2024, time.Month(f.Month)) {
		return errors.New("that day isn't in that month")
	}
	return nil
}

// monthEnd is whether the fiscal year ends on the last day of its month.
func (f FiscalYearEnd) monthEnd() bool {
	// 2023 is not a leap year, so February 28 counts as February's last day.
	return f.Day >= daysIn(2023, time.Month(f.Month))
}

// Start is the first day of the fiscal year, as a month and a day.
func (f FiscalYearEnd) Start() (int, int) {
	if f.monthEnd() {
		return f.Month%12 + 1, 1
	}
	next := time.Date(2023, time.Month(f.Month), f.Day+1, 0, 0, 0, 0, time.UTC)
	return int(next.Month()), next.Day()
}

// Label is the date in words: "June 30".
func (f FiscalYearEnd) Label() string {
	if f.monthEnd() {
		return time.Month(f.Month).String() + " " + strconv.Itoa(daysIn(2023, time.Month(f.Month)))
	}
	return time.Month(f.Month).String() + " " + strconv.Itoa(f.Day)
}

// endIn is the day this fiscal year's period ending in a given month and year
// ends: the month's last day for a month-end year, else the same day of the
// month, or the month's last day when it has fewer days.
func (f FiscalYearEnd) endIn(year int, month time.Month, loc *time.Location) time.Time {
	last := daysIn(year, month)
	day := f.Day
	if f.monthEnd() || day > last {
		day = last
	}
	return time.Date(year, month, day, 0, 0, 0, 0, loc)
}

// periodMonths is how many months one fiscal period lasts for a frequency.
func periodMonths(frequency string) int {
	switch frequency {
	case ScheduleQuarterly:
		return 3
	case ScheduleBiannual:
		return 6
	case ScheduleYearly:
		return 12
	}
	return 0
}

// PeriodEnds is the last day of every fiscal period of a given length that
// ends in the calendar years from first to last, in order.
func (f FiscalYearEnd) PeriodEnds(months int, first int, last int, loc *time.Location) []time.Time {
	out := []time.Time{}
	if months <= 0 || 12%months != 0 {
		return out
	}
	for year := first - 1; year <= last+1; year++ {
		for k := range 12 / months {
			month := f.Month - k*months
			y := year
			for month <= 0 {
				month += 12
				y--
			}
			end := f.endIn(y, time.Month(month), loc)
			if end.Year() >= first && end.Year() <= last {
				out = append(out, end)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	// Duplicates can only come from the year loop overlapping; drop them.
	dedup := out[:0]
	for i, t := range out {
		if i == 0 || !t.Equal(out[i-1]) {
			dedup = append(dedup, t)
		}
	}
	return dedup
}

// PeriodEndsLabel names when a frequency's periods end within one year, for a
// person reading a schedule: "Sep 30, Dec 31, Mar 31 and Jun 30".
func (f FiscalYearEnd) PeriodEndsLabel(frequency string) string {
	months := periodMonths(frequency)
	if months == 0 {
		return ""
	}
	loc := time.UTC
	ends := f.PeriodEnds(months, 2023, 2023, loc)
	// Start the list at the first period of the fiscal year: order by days
	// from the year's first day, wrapping round.
	startMonth, startDay := f.Start()
	start := time.Date(2023, time.Month(startMonth), startDay, 0, 0, 0, 0, loc)
	sinceStart := func(t time.Time) int {
		d := int(t.Sub(start).Hours() / 24)
		if d < 0 {
			d += 365
		}
		return d
	}
	sort.Slice(ends, func(i, j int) bool { return sinceStart(ends[i]) < sinceStart(ends[j]) })
	parts := make([]string, 0, len(ends))
	for _, end := range ends {
		parts = append(parts, end.Format("Jan 2"))
	}
	return joinAnd(parts)
}

// FiscalPeriodName names the fiscal period that ends on a day: "Q2 of FY2027",
// "H1 of FY2027", "FY2027". A fiscal year is named for the calendar year it
// ends in.
func (f FiscalYearEnd) FiscalPeriodName(frequency string, end time.Time) string {
	months := periodMonths(frequency)
	if months == 0 {
		return ""
	}
	fyEnd := f.endIn(end.Year(), time.Month(f.Month), end.Location())
	if end.After(fyEnd) {
		fyEnd = f.endIn(end.Year()+1, time.Month(f.Month), end.Location())
	}
	year := "FY" + strconv.Itoa(fyEnd.Year())
	monthsToEnd := (fyEnd.Year()*12 + int(fyEnd.Month())) - (end.Year()*12 + int(end.Month()))
	switch frequency {
	case ScheduleQuarterly:
		return "Q" + strconv.Itoa(4-monthsToEnd/3) + " of " + year
	case ScheduleBiannual:
		return "H" + strconv.Itoa(2-monthsToEnd/6) + " of " + year
	}
	return year
}

// CustomNotificationSchedule is when a custom notification goes out.
type CustomNotificationSchedule struct {
	// Frequency is one of the Schedule constants.
	Frequency string `json:"frequency"`
	// Time is the time of day it goes out, "15:04", in ScheduleTimeZone.
	Time string `json:"time"`
	// Weekday, for weekly: 0 is Sunday, 6 Saturday.
	Weekday int `json:"weekday"`
	// DayOfMonth, for monthly: 1 to 31. A month without that day uses its last.
	DayOfMonth int `json:"day_of_month"`
	// OffsetDays, for quarterly, biannual and yearly: days from the last day of
	// each fiscal period. Negative is before it, positive after, 0 on the day.
	OffsetDays int `json:"offset_days"`
}

// IsFiscal is whether the schedule follows the fiscal year.
func (s CustomNotificationSchedule) IsFiscal() bool {
	return periodMonths(s.Frequency) > 0
}

// clock reads Time as an hour and a minute.
func (s CustomNotificationSchedule) clock() (int, int, error) {
	parsed, err := time.Parse("15:04", strings.TrimSpace(s.Time))
	if err != nil {
		return 0, 0, errors.New("the time has to look like 09:00")
	}
	return parsed.Hour(), parsed.Minute(), nil
}

// Validate checks the schedule makes sense for its frequency, and clears the
// fields its frequency doesn't use so what is stored says only what matters.
func (s *CustomNotificationSchedule) Validate() error {
	s.Frequency = strings.TrimSpace(strings.ToLower(s.Frequency))
	if _, _, err := s.clock(); err != nil {
		return err
	}
	hour, minute, _ := s.clock()
	s.Time = fmt.Sprintf("%02d:%02d", hour, minute)
	switch s.Frequency {
	case ScheduleDaily:
		s.Weekday, s.DayOfMonth, s.OffsetDays = 0, 0, 0
	case ScheduleWeekly:
		if s.Weekday < 0 || s.Weekday > 6 {
			return errors.New("choose a day of the week")
		}
		s.DayOfMonth, s.OffsetDays = 0, 0
	case ScheduleMonthly:
		if s.DayOfMonth < 1 || s.DayOfMonth > 31 {
			return errors.New("the day of the month has to be between 1 and 31")
		}
		s.Weekday, s.OffsetDays = 0, 0
	case ScheduleQuarterly, ScheduleBiannual, ScheduleYearly:
		if s.OffsetDays < -CustomNotificationMaxOffsetDays || s.OffsetDays > CustomNotificationMaxOffsetDays {
			return fmt.Errorf("a reminder can be at most %d days before or after the period ends", CustomNotificationMaxOffsetDays)
		}
		s.Weekday, s.DayOfMonth = 0, 0
	default:
		return errors.New("choose how often it repeats")
	}
	return nil
}

// ErrNoFiscalYearEnd is a fiscal schedule for an organization with no fiscal
// year end set.
var ErrNoFiscalYearEnd = errors.New("set the organization's fiscal year end first")

// Occurrence is one time a schedule goes out.
type Occurrence struct {
	At time.Time
	// PeriodEnd is the last day of the fiscal period it belongs to, for a
	// fiscal schedule; zero otherwise.
	PeriodEnd time.Time
}

// Next is the first time the schedule goes out strictly after a moment.
func (s CustomNotificationSchedule) Next(after time.Time, fiscal *FiscalYearEnd) (Occurrence, error) {
	loc := ScheduleLocation()
	hour, minute, err := s.clock()
	if err != nil {
		return Occurrence{}, err
	}
	local := after.In(loc)
	at := func(year int, month time.Month, day int) time.Time {
		return time.Date(year, month, day, hour, minute, 0, 0, loc)
	}

	switch s.Frequency {
	case ScheduleDaily:
		for i := 0; i <= 2; i++ {
			day := local.AddDate(0, 0, i)
			if t := at(day.Year(), day.Month(), day.Day()); t.After(after) {
				return Occurrence{At: t}, nil
			}
		}
	case ScheduleWeekly:
		for i := 0; i <= 8; i++ {
			day := local.AddDate(0, 0, i)
			if int(day.Weekday()) != s.Weekday {
				continue
			}
			if t := at(day.Year(), day.Month(), day.Day()); t.After(after) {
				return Occurrence{At: t}, nil
			}
		}
	case ScheduleMonthly:
		for i := 0; i <= 13; i++ {
			first := time.Date(local.Year(), local.Month()+time.Month(i), 1, 0, 0, 0, 0, loc)
			day := s.DayOfMonth
			if last := daysIn(first.Year(), first.Month()); day > last {
				day = last
			}
			if t := at(first.Year(), first.Month(), day); t.After(after) {
				return Occurrence{At: t}, nil
			}
		}
	case ScheduleQuarterly, ScheduleBiannual, ScheduleYearly:
		if fiscal == nil {
			return Occurrence{}, ErrNoFiscalYearEnd
		}
		ends := fiscal.PeriodEnds(periodMonths(s.Frequency), local.Year()-1, local.Year()+2, loc)
		for _, end := range ends {
			day := end.AddDate(0, 0, s.OffsetDays)
			if t := at(day.Year(), day.Month(), day.Day()); t.After(after) {
				return Occurrence{At: t, PeriodEnd: end}, nil
			}
		}
	default:
		return Occurrence{}, errors.New("unknown frequency")
	}
	return Occurrence{}, errors.New("could not find the next time")
}

// Summary says when the schedule goes out, in a sentence: "Every Monday at
// 9:00 AM", "15 days after each fiscal quarter ends, at 9:00 AM".
func (s CustomNotificationSchedule) Summary() string {
	hour, minute, err := s.clock()
	if err != nil {
		return "No schedule"
	}
	clock := time.Date(2023, 1, 1, hour, minute, 0, 0, time.UTC).Format("3:04 PM")
	switch s.Frequency {
	case ScheduleDaily:
		return "Every day at " + clock
	case ScheduleWeekly:
		return "Every " + time.Weekday(s.Weekday).String() + " at " + clock
	case ScheduleMonthly:
		if s.DayOfMonth >= 31 {
			return "On the last day of every month at " + clock
		}
		text := "On the " + ordinal(s.DayOfMonth) + " of every month at " + clock
		if s.DayOfMonth >= 29 {
			text += " (the last day, in shorter months)"
		}
		return text
	case ScheduleQuarterly, ScheduleBiannual, ScheduleYearly:
		period := map[string]string{
			ScheduleQuarterly: "fiscal quarter",
			ScheduleBiannual:  "fiscal half-year",
			ScheduleYearly:    "fiscal year",
		}[s.Frequency]
		switch {
		case s.OffsetDays == 0:
			return "On the last day of each " + period + ", at " + clock
		case s.OffsetDays > 0:
			return days(s.OffsetDays) + " after each " + period + " ends, at " + clock
		default:
			return days(-s.OffsetDays) + " before each " + period + " ends, at " + clock
		}
	}
	return "No schedule"
}

func days(n int) string {
	if n == 1 {
		return "1 day"
	}
	return strconv.Itoa(n) + " days"
}

func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

func joinAnd(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// CustomNotification is one reminder a team set for itself.
type CustomNotification struct {
	Id          int64                      `json:"id"`
	TeamId      int64                      `json:"team_id"`
	Topic       string                     `json:"topic"`
	Label       string                     `json:"label"`
	Description string                     `json:"description"`
	Schedule    CustomNotificationSchedule `json:"schedule"`
	// Summary is the schedule in words.
	Summary string `json:"summary"`
	// PeriodEnds is, for a fiscal schedule, when its periods end in a year.
	PeriodEnds string `json:"period_ends,omitempty"`
	// Paused stops it going out without deleting it.
	Paused    bool       `json:"paused"`
	NextRunAt *time.Time `json:"next_run_at,omitempty"`
	LastRunAt *time.Time `json:"last_run_at,omitempty"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// TopicDefinition is the notification topic this reminder posts under.
func (c CustomNotification) TopicDefinition() NotificationTopicDefinition {
	return NotificationTopicDefinition{
		Id:          CustomNotificationTopicId(c.Id),
		Set:         NotificationSetTeam,
		Label:       c.Label,
		Description: c.Schedule.Summary(),
	}
}

// CustomNotificationInput creates or changes a custom notification. With
// Destinations set, it also saves who on the team gets it; without, the team's
// default rule applies, or whatever rule it already had.
type CustomNotificationInput struct {
	Label        string                        `json:"label"`
	Description  string                        `json:"description"`
	Schedule     CustomNotificationSchedule    `json:"schedule"`
	Paused       bool                          `json:"paused"`
	Destinations *NotificationTeamDestinations `json:"destinations,omitempty"`
}

// MyTeam is one team as somebody on it sees it on My Team.
type MyTeam struct {
	NotificationTeam
	// MyRole is "lead", "admin" or "member". Leads and admins change where
	// things go inside the team and its custom notifications.
	MyRole string `json:"my_role"`
	// CanManage is whether the viewer can change the team's rules and custom
	// notifications: its lead or an admin of it, or an organization admin.
	CanManage bool                 `json:"can_manage"`
	Custom    []CustomNotification `json:"custom_notifications"`
}

// MyTeamsView is GET /organizations/mine/my-teams.
type MyTeamsView struct {
	Teams []MyTeam `json:"teams"`
	// Members is everybody on these teams, for names.
	Members []NotificationHubMember `json:"members"`
	// Topics is every topic these teams are given, their own custom ones
	// included, for labels.
	Topics []NotificationTopicDefinition `json:"topics"`
	// FiscalYearEnd is the organization's, which fiscal schedules follow.
	FiscalYearEnd *FiscalYearEnd `json:"fiscal_year_end,omitempty"`
	// CanEditHub is an admin of the house organization, who can open the
	// Notification Hub for every team.
	CanEditHub bool   `json:"can_edit_hub"`
	MyUserId   string `json:"my_user_id"`
	TimeZone   string `json:"time_zone"`
}

// FiscalYearEndRequest sets an organization's fiscal year end. Nil month and
// day clears it.
type FiscalYearEndRequest struct {
	Month *int `json:"month"`
	Day   *int `json:"day"`
}
