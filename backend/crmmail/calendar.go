package crmmail

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Google Calendar, for CRM meetings. A meeting logged with a calendar goes
// on the organizer's primary calendar as an event, and the people invited to
// it get Google's own invitation. Only events the CRM made are ever touched:
// each carries the activity's id in a private extended property, and the
// CRM keeps the event's id beside the activity.

// CalendarZone is the zone events are written in. Times are exact either
// way; the zone only decides how Google shows them to the organizer.
const CalendarZone = "America/Los_Angeles"

// CalendarAttendee is one guest on an event.
type CalendarAttendee struct {
	Email          string `json:"email"`
	DisplayName    string `json:"displayName,omitempty"`
	ResponseStatus string `json:"responseStatus,omitempty"`
	Organizer      bool   `json:"organizer,omitempty"`
	Self           bool   `json:"self,omitempty"`
	Optional       bool   `json:"optional,omitempty"`
}

// EventTime is a start or end.
type EventTime struct {
	DateTime string `json:"dateTime,omitempty"`
	Date     string `json:"date,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
}

// Time reads an event time; an all-day one is midnight in the calendar's zone.
func (t EventTime) Time() (time.Time, bool) {
	if t.DateTime != "" {
		v, err := time.Parse(time.RFC3339, t.DateTime)
		return v, err == nil
	}
	if t.Date != "" {
		loc, err := time.LoadLocation(CalendarZone)
		if err != nil {
			loc = time.UTC
		}
		v, err := time.ParseInLocation("2006-01-02", t.Date, loc)
		return v, err == nil
	}
	return time.Time{}, false
}

func eventTime(t time.Time) EventTime {
	return EventTime{DateTime: t.Format(time.RFC3339), TimeZone: CalendarZone}
}

type conferenceSolutionKey struct {
	Type string `json:"type"`
}

type conferenceCreateRequest struct {
	RequestId             string                `json:"requestId"`
	ConferenceSolutionKey conferenceSolutionKey `json:"conferenceSolutionKey"`
}

type conferenceEntryPoint struct {
	EntryPointType string `json:"entryPointType"`
	Uri            string `json:"uri"`
}

// ConferenceData is a Meet link being made, or made.
type ConferenceData struct {
	CreateRequest *conferenceCreateRequest `json:"createRequest,omitempty"`
	EntryPoints   []conferenceEntryPoint   `json:"entryPoints,omitempty"`
}

type extendedProperties struct {
	Private map[string]string `json:"private,omitempty"`
}

// CalendarEvent is an event as the Calendar API sends and takes it.
type CalendarEvent struct {
	Id                 string              `json:"id,omitempty"`
	Status             string              `json:"status,omitempty"`
	HtmlLink           string              `json:"htmlLink,omitempty"`
	HangoutLink        string              `json:"hangoutLink,omitempty"`
	Summary            string              `json:"summary"`
	Description        string              `json:"description,omitempty"`
	Location           string              `json:"location,omitempty"`
	Start              EventTime           `json:"start"`
	End                EventTime           `json:"end"`
	Attendees          []CalendarAttendee  `json:"attendees,omitempty"`
	ConferenceData     *ConferenceData     `json:"conferenceData,omitempty"`
	ExtendedProperties *extendedProperties `json:"extendedProperties,omitempty"`
	Updated            string              `json:"updated,omitempty"`
}

// MeetLink is the event's video link, if it has one.
func (e *CalendarEvent) MeetLink() string {
	if e == nil {
		return ""
	}
	if e.HangoutLink != "" {
		return e.HangoutLink
	}
	if e.ConferenceData != nil {
		for _, p := range e.ConferenceData.EntryPoints {
			if p.EntryPointType == "video" {
				return p.Uri
			}
		}
	}
	return ""
}

// ActivityProperty names the CRM activity an event was made for.
const ActivityProperty = "sfluvCrmActivity"

// EventInput is a meeting as the CRM writes it to a calendar.
type EventInput struct {
	ActivityId  string
	Summary     string
	Description string
	Location    string
	Start       time.Time
	End         time.Time
	Attendees   []CalendarAttendee
	// Meet asks Google for a Meet link (on a new event, or one without).
	Meet bool
}

func (in EventInput) end() time.Time {
	if in.End.After(in.Start) {
		return in.End
	}
	return in.Start.Add(30 * time.Minute)
}

func newRequestId() string {
	raw := make([]byte, 12)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

func sendUpdates(notify bool) string {
	if notify {
		return "all"
	}
	return "none"
}

// InsertEvent puts a meeting on the account's primary calendar. With notify,
// Google emails every guest an invitation.
func (c *Client) InsertEvent(ctx context.Context, in EventInput, notify bool) (*CalendarEvent, error) {
	ev := CalendarEvent{
		Summary:            in.Summary,
		Description:        in.Description,
		Location:           in.Location,
		Start:              eventTime(in.Start),
		End:                eventTime(in.end()),
		Attendees:          in.Attendees,
		ExtendedProperties: &extendedProperties{Private: map[string]string{ActivityProperty: in.ActivityId}},
	}
	if in.Meet {
		ev.ConferenceData = &ConferenceData{CreateRequest: &conferenceCreateRequest{RequestId: newRequestId(), ConferenceSolutionKey: conferenceSolutionKey{Type: "hangoutsMeet"}}}
	}
	q := url.Values{}
	q.Set("sendUpdates", sendUpdates(notify))
	q.Set("conferenceDataVersion", "1")
	var out CalendarEvent
	if err := c.call(ctx, http.MethodPost, endpoints.calendar, "/calendars/primary/events", q, ev, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateEvent rewrites a CRM meeting's event with what the CRM now holds:
// its title, description, place, times and guests. A guest dropped from the
// list is uninvited; with notify, Google tells everyone what changed.
func (c *Client) UpdateEvent(ctx context.Context, eventId string, in EventInput, notify bool) (*CalendarEvent, error) {
	attendees := in.Attendees
	if attendees == nil {
		attendees = []CalendarAttendee{}
	}
	patch := map[string]any{
		"summary":     in.Summary,
		"description": in.Description,
		"location":    in.Location,
		"start":       eventTime(in.Start),
		"end":         eventTime(in.end()),
		"attendees":   attendees,
	}
	if in.Meet {
		patch["conferenceData"] = ConferenceData{CreateRequest: &conferenceCreateRequest{RequestId: newRequestId(), ConferenceSolutionKey: conferenceSolutionKey{Type: "hangoutsMeet"}}}
	}
	q := url.Values{}
	q.Set("sendUpdates", sendUpdates(notify))
	q.Set("conferenceDataVersion", "1")
	var out CalendarEvent
	if err := c.call(ctx, http.MethodPatch, endpoints.calendar, "/calendars/primary/events/"+idPath(eventId), q, patch, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetEvent reads an event, for following replies and reschedules.
func (c *Client) GetEvent(ctx context.Context, eventId string) (*CalendarEvent, error) {
	var out CalendarEvent
	if err := c.call(ctx, http.MethodGet, endpoints.calendar, "/calendars/primary/events/"+idPath(eventId), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteEvent cancels an event. With notify, guests are told it's off. An
// event already gone is not an error.
func (c *Client) DeleteEvent(ctx context.Context, eventId string, notify bool) error {
	q := url.Values{}
	q.Set("sendUpdates", sendUpdates(notify))
	err := c.call(ctx, http.MethodDelete, endpoints.calendar, "/calendars/primary/events/"+idPath(eventId), q, nil, nil)
	var api *APIError
	if errors.As(err, &api) && (api.Status == http.StatusNotFound || api.Status == http.StatusGone) {
		return nil
	}
	return err
}

// GuestsFrom turns a list of addresses into calendar guests, leaving out the
// organizer's own address and any repeat.
func GuestsFrom(organizer string, guests []CalendarAttendee) []CalendarAttendee {
	seen := map[string]bool{strings.ToLower(organizer): true}
	out := []CalendarAttendee{}
	for _, g := range guests {
		e := strings.ToLower(strings.TrimSpace(g.Email))
		if e == "" || seen[e] {
			continue
		}
		seen[e] = true
		out = append(out, CalendarAttendee{Email: e, DisplayName: g.DisplayName, ResponseStatus: g.ResponseStatus})
	}
	return out
}
