package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
	"github.com/google/uuid"
)

func (s *seeder) seedEvents() error {
	for _, e := range []struct {
		title, about, org, where string
		day, hour, hours         int
		reward                   uint64
		spots                    int
		every                    string // recurrence: "" for a single event
		status                   string // "" for approved
		signupURL                string // set for sign-ups handled elsewhere
		people                   []string
		attended                 int // how many of people redeemed a code
		photos                   int
		waiver                   bool
	}{
		{
			title: "Saturday garden crew", org: "garden", where: "Golden Fog Garden Plot",
			about: "Weeding, mulching and planting out. Gloves and tools are there; bring water and a hat.",
			day:   (6 - int(time.Now().In(pacific).Weekday()) + 7) % 7, hour: 10, hours: 3, reward: 20, spots: 25, every: structs.RecurrenceWeekly,
			people: []string{"hana", "kofi", "maya", "dev"}, photos: 2, waiver: true,
		},
		{
			title: "Dune grass planting", org: "shore", where: "Sunset Dunes Meeting Point",
			about: "Help hold the dunes in place. We plant in rows, so it's easy to learn.\n\nMeet by the sea wall.",
			day:   5, hour: 9, hours: 4, reward: 25, spots: 40,
			people: []string{"maya", "nick", "zoe", "ada", "elle"}, photos: 1, waiver: true,
		},
		{
			title: "Food pantry sorting", org: "food",
			about: "Two hours of sorting and boxing produce for the Thursday pickup.",
			day:   0, hour: min(time.Now().In(pacific).Hour()+1, 21), hours: 2, reward: 15, spots: 12,
			people: []string{"kofi", "hana", "ben"}, attended: 2, photos: 1, // codes already in use before it starts
		},
		{
			title: "Lantern walk stewarding", org: "house", where: "Sunset Dunes Meeting Point",
			about: "Walk the route with the crowd and point people the right way. Ends with hot chocolate.",
			day:   12, hour: 17, hours: 3, reward: 30, spots: 3,
			people: []string{"hana", "maya", "nick"}, photos: 1, // full
		},
		{
			title: "Intro to bike repair", org: "house", where: "Golden Fog Garden Plot",
			about: "Fix a flat, adjust a brake, and leave with a working bike.",
			day:   16, hour: 11, hours: 2, reward: 10, spots: 15, photos: 1,
		},
		{
			title: "Neighborhood cleanup with the Stewards", org: "shore",
			about: "Sign-ups for this one are on our own site.",
			day:   9, hour: 9, hours: 3, reward: 20, spots: 60, signupURL: "https://example.com/cleanup",
		},
		{
			title: "Seed library open day", org: "garden", where: "Golden Fog Garden Plot",
			about: "Swap seeds, meet the growers. We'd like this one listed next month.",
			day:   30, hour: 13, hours: 3, reward: 10, spots: 30, status: structs.EventReviewPending,
		},
		{
			title: "Midnight mural", org: "food",
			about: "Painting the loading dock.",
			day:   20, hour: 22, hours: 4, reward: 50, spots: 10, status: structs.EventReviewRejected,
		},
		{
			title: "Beach cleanup", org: "shore", where: "Sunset Dunes Meeting Point",
			about: "Two hours along the waterline with buckets and pickers.",
			day:   -6, hour: 9, hours: 3, reward: 20, spots: 30,
			people: []string{"hana", "kofi", "maya", "nick", "zoe", "ada"}, attended: 5, photos: 3, waiver: true,
		},
		{
			title: "Harvest supper set-up", org: "food",
			about: "Tables, chairs, string lights.",
			day:   -20, hour: 15, hours: 3, reward: 15, spots: 15,
			people: []string{"ben", "kofi", "carla", "maya"}, attended: 4, photos: 1,
		},
		{
			title: "Book cart repair", org: "house", where: "Golden Fog Garden Plot",
			about: "Sanding, painting and new wheels.",
			day:   -45, hour: 12, hours: 3, reward: 15, spots: 8,
			people: []string{"dev", "elle", "nick"}, attended: 3, photos: 1,
		},
	} {
		if err := s.seedEvent(e.title, func() (string, error) {
			start := day(e.day, e.hour)
			end := start.Add(time.Duration(e.hours) * time.Hour)
			p := &db.CreateVolunteerEventParams{
				Title: e.title, Description: e.about, Slug: strings.ToLower(strings.ReplaceAll(e.title, " ", "-")),
				Timezone: pacific.String(), StartAt: start.Unix(), EndAt: end.Unix(),
				MaxParticipants: e.spots, RewardAmount: e.reward,
				SignupMode: structs.SignupModeInternal, Visibility: "public",
				RecurrenceFrequency: structs.RecurrenceNone,
				Owner:               userID("mina"), OrganizationId: ptr(s.orgs[e.org]),
				ReviewStatus: structs.EventReviewApproved, MintCodes: true,
			}
			if e.signupURL != "" {
				p.SignupMode, p.SignupURL = structs.SignupModeExternal, e.signupURL
			}
			if e.where != "" {
				p.LocationId = ptr(int64(s.locations[e.where]))
			}
			if e.every != "" {
				p.RecurrenceFrequency = e.every
				p.RecurrenceWeekday = ptr(int(start.Weekday()))
			}
			if e.status != "" {
				p.ReviewStatus, p.MintCodes = e.status, false
			}
			id, err := s.bot.CreateVolunteerEvent(s.ctx, p)
			if err != nil {
				return "", err
			}
			for i := range e.photos {
				if _, err := s.bot.AddVolunteerEventPhoto(s.ctx, id,
					photo(fmt.Sprintf("%s %d", e.title, i+1), 1600, 900), "image/jpeg",
					fmt.Sprintf("photo-%d.jpg", i+1), 1600, 900); err != nil {
					return "", err
				}
			}
			if e.waiver {
				if err := s.bot.SetEventWaivers(s.ctx, []string{id}, []string{"seed-media-release"}); err != nil {
					return "", err
				}
			}
			for i, key := range e.people {
				if err := s.seedSignup(id, find(key), start, e.day < 0); err != nil {
					return "", err
				}
				if i < e.attended {
					at := end
					if now := time.Now(); at.After(now) {
						at = now
					}
					if err := s.seedRedemption(id, key, int(e.reward), at); err != nil {
						return "", err
					}
				}
			}
			return id, nil
		}); err != nil {
			return err
		}
	}

	survey, err := s.bot.CreateSurvey(s.ctx, &structs.Survey{
		Owner: userID("mina"), Title: "How did it go?", Intro: "Four quick questions.", BonusSfluv: 5, Shared: true,
		Questions: []*structs.EventSurveyQuestion{
			{Id: "overall", Kind: "rating", Prompt: "How was the event overall?", Required: true},
			{Id: "heard", Kind: "choice", Prompt: "How did you hear about it?", Options: []string{"A friend", "The app", "A poster"}, Required: true},
			{Id: "liked", Kind: "multi", Prompt: "What did you like?", Options: []string{"The people", "The work", "The place"}},
			{Id: "more", Kind: "text", Prompt: "Anything we should change?"},
		},
	})
	if err != nil {
		return err
	}
	return s.bot.AttachSurvey(s.ctx, []string{s.events["Beach cleanup"], s.events["Dune grass planting"]}, survey, userID("mina"))
}

func (s *seeder) seedEvent(title string, create func() (string, error)) error {
	id, err := create()
	if err != nil {
		return fmt.Errorf("%s: %w", title, err)
	}
	s.events[title] = id
	s.counts.events++
	return nil
}

// seedSignup signs somebody up. The app won't take a sign-up for an event that
// has ended, which is right, so a past one is written directly.
func (s *seeder) seedSignup(event string, p person, start time.Time, past bool) error {
	if !past {
		_, err := s.bot.CreateVolunteerSignup(s.ctx, &db.VolunteerSignupParams{
			EventId: event, UserId: ptr(p.id()), Email: p.email(),
			FirstName: p.first, LastName: p.last, Source: "web",
		})
		return err
	}
	at := start.Add(-72 * time.Hour).Unix()
	return s.execBot(`
		INSERT INTO event_signups (id, event_id, user_id, email, first_name, last_name, source, cancel_token, created_at, confirmed_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'web', $7, $8, $8);
	`, uuid.NewString(), event, p.id(), p.email(), p.first, p.last, uuid.NewString(), at)
}

// seedRedemption spends one of the event's codes into somebody's wallet, and
// records the payout it came with.
func (s *seeder) seedRedemption(event, key string, reward int, at time.Time) error {
	var code string
	if err := s.botPool.QueryRow(s.ctx, `
		UPDATE codes SET redeemed = TRUE
		WHERE id = (SELECT id FROM codes WHERE event = $1 AND NOT redeemed ORDER BY code_number LIMIT 1)
		RETURNING id;
	`, event).Scan(&code); err != nil {
		return err
	}
	if err := s.execBot(`
		INSERT INTO redemptions (address, code, chain_id, event, redeemed_at) VALUES ($1, $2, $3, $4, $5);
	`, address(key), code, chainID, event, at); err != nil {
		return err
	}
	return s.seedPayout(key, db.PayoutSourceRedemptionCode, code, float64(reward), at)
}
