package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
	"github.com/jackc/pgx/v5/pgxpool"
)

// seeder writes the mock data through the same functions the app's handlers
// use, so a rule the app enforces is a rule this has to follow. The few raw
// statements set what no handler can: a date in the past, a system flag.
type seeder struct {
	ctx     context.Context
	app     *db.AppDB
	bot     *db.BotDB
	appPool *pgxpool.Pool
	botPool *pgxpool.Pool

	orgs      map[string]int64  // by short name
	locations map[string]uint   // by name
	events    map[string]string // by title

	counts struct{ orgs, merchants, events, workflows int }
}

func (s *seeder) run() error {
	s.orgs, s.locations, s.events = map[string]int64{}, map[string]uint{}, map[string]string{}
	for _, step := range []struct {
		name string
		do   func() error
	}{
		{"people", s.seedPeople},
		{"credentials", s.seedCredentialTypes},
		{"organizations", s.seedOrganizations},
		{"improvers", s.seedImprovers},
		{"merchants", s.seedMerchants},
		{"events", s.seedEvents},
		{"workflows", s.seedWorkflows},
		{"earnings", s.seedEarnings},
		{"bulletin", s.seedBulletin},
		{"chats", s.seedChats},
		{"support", s.seedSupport},
		{"crm", s.seedCRM},
		{"partners", s.seedPartners},
	} {
		if err := step.do(); err != nil {
			return fmt.Errorf("seeding %s: %w", step.name, err)
		}
	}
	return nil
}

var pacific = func() *time.Location {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		return time.FixedZone("Pacific", -8*60*60)
	}
	return loc
}()

// day is an hour on a day counted from today, in San Francisco. Everything is
// dated this way, so the data is always current when it's built.
func day(offset, hour int) time.Time {
	now := time.Now().In(pacific)
	return time.Date(now.Year(), now.Month(), now.Day()+offset, hour, 0, 0, 0, pacific)
}

func ptr[T any](v T) *T { return &v }

func (s *seeder) exec(sql string, args ...any) error {
	_, err := s.appPool.Exec(s.ctx, sql, args...)
	return err
}

func (s *seeder) execBot(sql string, args ...any) error {
	_, err := s.botPool.Exec(s.ctx, sql, args...)
	return err
}

func (s *seeder) seedPeople() error {
	for i, p := range people {
		id := p.id()
		if err := s.app.AddUser(s.ctx, id); err != nil {
			return err
		}
		accountType := "regular"
		if p.merchant {
			accountType = "merchant"
		}
		joined := day(-200+7*i, 10)
		if _, err := s.app.AcceptUserPolicies(s.ctx, id, i%3 != 0, accountType, joined); err != nil {
			return err
		}
		if _, err := s.app.UpsertVerifiedUserEmail(s.ctx, id, p.email()); err != nil {
			return err
		}
		wallet := address(p.key)
		if err := s.exec(`
			UPDATE users SET
				contact_name = $2, contact_email = $3, contact_phone = $4,
				primary_wallet_address = $5, is_voter = $6, account_type_selected_at = $7
			WHERE id = $1;
		`, id, p.name(), p.email(), fmt.Sprintf("415-555-01%02d", i), wallet, p.voter, joined); err != nil {
			return err
		}
		if _, err := s.app.AddWallet(s.ctx, &structs.Wallet{
			Owner: id, Name: "Primary Wallet", EoaAddress: address(p.key + " owner"),
			SmartAddress: &wallet, SmartIndex: ptr(0),
		}); err != nil {
			return err
		}
		if _, err := s.app.UpsertUserProfile(s.ctx, id, &structs.UserProfileRequest{
			PublicName: p.first + " " + p.last[:1] + ".", Handle: ptr(p.key), Discoverable: p.discoverable,
		}); err != nil {
			return err
		}
		// Every third person has no picture, so the initials show up too.
		if i%3 != 2 {
			if err := s.app.SetProfileAvatar(s.ctx, id, "image/png", logo(p.name(), 256)); err != nil {
				return err
			}
		}
	}
	// Mina runs the place.
	return s.exec(`UPDATE users SET is_admin = TRUE WHERE id = $1;`, userID("mina"))
}

func (s *seeder) seedCredentialTypes() error {
	for _, t := range [][3]string{
		{"certified_volunteer", "Certified volunteer", "public"},
		{"trained_gardener", "Trained gardener", "public"},
		{"project_coordinator", "Project coordinator", "public"},
		{"spanish_translator", "Spanish translator", "public"},
		{"food_handler", "Food handler", "private"},
	} {
		if _, err := s.app.CreateGlobalCredentialType(s.ctx, t[0], t[1], t[2], ""); err != nil {
			return err
		}
	}
	return nil
}

func (s *seeder) seedOrganizations() error {
	for _, o := range []struct {
		key, name, lead string
		house           bool
		members         map[string]string // person → role
		approved        []string
		pending         []string
		issues          []string
	}{
		{
			key: "house", name: "SFLuv", lead: "mina", house: true,
			members:  map[string]string{"theo": "admin", "priya": "member"},
			approved: []string{"affiliate", "proposer", "supervisor", "issuer"},
			issues:   []string{"certified_volunteer", "project_coordinator", "food_handler", "spanish_translator", "trained_gardener"},
		},
		{
			key: "garden", name: "Golden Fog Community Gardens", lead: "rosa",
			members:  map[string]string{"hana": "member"},
			approved: []string{"affiliate", "proposer", "supervisor", "issuer"},
			issues:   []string{"trained_gardener"},
		},
		{
			key: "food", name: "Bayside Food Share", lead: "sam",
			members:  map[string]string{"kofi": "admin"},
			approved: []string{"affiliate", "proposer"},
		},
		{
			key: "shore", name: "Sunset Shoreline Stewards", lead: "lena",
			approved: []string{"affiliate", "supervisor"},
		},
		{
			key: "civic", name: "Civic Skills Institute", lead: "omar",
			pending: []string{"affiliate", "issuer"},
		},
	} {
		org, err := s.app.CreateOrganizationWithSuperadmin(s.ctx, o.name, userID(o.lead))
		if err != nil {
			return err
		}
		id := org.Id
		s.orgs[o.key] = id
		s.counts.orgs++
		if o.house {
			if err := s.exec(`UPDATE organizations SET is_house = TRUE WHERE id = $1;`, id); err != nil {
				return err
			}
		}
		for key, role := range o.members {
			if err := s.app.AddOrganizationMember(s.ctx, id, userID(key)); err != nil {
				return err
			}
			if role != "member" {
				if err := s.app.SetOrganizationMemberRole(s.ctx, id, userID(key), role); err != nil {
					return err
				}
			}
		}
		for _, role := range append(append([]string{}, o.approved...), o.pending...) {
			if err := s.app.UpsertOrganizationRoleRequest(s.ctx, id, &structs.OrganizationRoleRequest{
				RoleType: role, Email: find(o.lead).email(), PrimaryRewardsAccount: address(o.lead),
			}, userID(o.lead)); err != nil {
				return err
			}
		}
		for _, role := range o.approved {
			if err := s.app.SetOrganizationRoleStatus(s.ctx, id, role, "approved"); err != nil {
				return err
			}
		}
		// Proposing and supervising also need the person's own approval.
		lead := find(o.lead)
		if slices.Contains(o.approved, "proposer") {
			if _, err := s.app.UpsertProposerRequest(s.ctx, lead.id(), o.name, lead.email()); err != nil {
				return err
			}
			if _, err := s.app.UpdateProposer(s.ctx, &structs.ProposerUpdateRequest{UserId: lead.id(), Status: ptr("approved")}); err != nil {
				return err
			}
		}
		if slices.Contains(o.approved, "supervisor") {
			if _, err := s.app.UpsertSupervisorRequest(s.ctx, lead.id(), o.name, lead.email()); err != nil {
				return err
			}
			if _, err := s.app.UpdateSupervisor(s.ctx, &structs.SupervisorUpdateRequest{UserId: lead.id(), Status: ptr("approved")}); err != nil {
				return err
			}
		}
		if len(o.issues) > 0 {
			if err := s.app.SetOrganizationIssuerScopes(s.ctx, id, o.issues, userID("mina")); err != nil {
				return err
			}
		}
	}

	team, err := s.app.CreateNotificationTeam(s.ctx, s.orgs["house"], structs.NotificationTeamInput{
		Name: "Merchant support", Description: "Answers shops that write in.",
	}, userID("mina"))
	if err != nil {
		return err
	}
	if _, err = s.app.SetNotificationTeamMembers(s.ctx, s.orgs["house"], team,
		[]string{userID("theo"), userID("priya")}, userID("mina")); err != nil {
		return err
	}

	// Two reminders the team set for itself on My Team: one weekly, and one
	// that counts from the house organization's fiscal year (ends June 30).
	reminders := []structs.CustomNotificationInput{
		{
			Label:       "Check in with new shops",
			Description: "Call every shop that joined this week and ask how their first payments went.",
			Schedule:    structs.CustomNotificationSchedule{Frequency: structs.ScheduleWeekly, Time: "10:00", Weekday: int(time.Friday)},
		},
		{
			Label:       "Quarterly merchant report",
			Description: "Pull redemptions by shop for the quarter that just ended and send it to the board.",
			Schedule:    structs.CustomNotificationSchedule{Frequency: structs.ScheduleQuarterly, Time: "09:00", OffsetDays: 10},
		},
	}
	for _, input := range reminders {
		if err := input.Schedule.Validate(); err != nil {
			return err
		}
		next, err := input.Schedule.Next(time.Now(), &structs.HouseFiscalYearEnd)
		if err != nil {
			return err
		}
		if _, err := s.app.CreateCustomNotification(s.ctx, s.orgs["house"], team, input, &next.At, userID("theo")); err != nil {
			return err
		}
	}
	return nil
}

func (s *seeder) seedImprovers() error {
	credentials := map[string][]string{
		"ada":   {"certified_volunteer", "project_coordinator", "trained_gardener"},
		"ben":   {"certified_volunteer", "food_handler"},
		"carla": {"certified_volunteer", "spanish_translator"},
		"dev":   {"certified_volunteer", "trained_gardener"},
		"elle":  {"certified_volunteer"},
		"frank": nil,
	}
	for _, key := range []string{"ada", "ben", "carla", "dev", "elle", "frank"} {
		p := find(key)
		if _, err := s.app.UpsertImproverRequest(s.ctx, p.id(), &structs.ImproverRequest{
			FirstName: p.first, LastName: p.last, Email: p.email(),
		}); err != nil {
			return err
		}
		if key == "frank" {
			if _, err := s.app.UpdateImprover(s.ctx, &structs.ImproverUpdateRequest{
				UserId: p.id(), Status: ptr("pending"),
			}); err != nil {
				return err
			}
		}
		for _, credential := range credentials[key] {
			if _, err := s.app.IssueCredential(s.ctx, userID("mina"), &structs.CredentialIssueRequest{
				UserId: p.id(), CredentialType: credential,
			}); err != nil {
				return fmt.Errorf("%s for %s: %w", credential, key, err)
			}
		}
	}
	return nil
}

// week is the same hours every open day, Monday first. closed lists the days
// off, 0 for Monday.
func week(openHour, closeHour int, closed ...int) []structs.LocationDayHours {
	days := make([]structs.LocationDayHours, 7)
	for i := range days {
		days[i] = structs.LocationDayHours{Weekday: i, Intervals: []structs.LocationHoursInterval{
			{OpenMinute: openHour * 60, CloseMinute: closeHour * 60},
		}}
		for _, c := range closed {
			if c == i {
				days[i] = structs.LocationDayHours{Weekday: i, IsClosed: true}
			}
		}
	}
	return days
}

func (s *seeder) seedMerchants() error {
	for i, m := range []struct {
		owner, name, kind, about, street, zip string
		lat, lng                              float64
		hours                                 []structs.LocationDayHours
		tips, setup, pending, volunteer       bool
	}{
		{"june", "Persimmon & Pine Café", "Cafe", "Coffee, breakfast and a wall of board games.", "1420 Irving St", "94122", 37.76381, -122.47421, week(7, 16), true, false, false, false},
		{"june", "Persimmon Bakehouse", "Bakery", "Sourdough, buns and whatever came out of the oven last.", "3905 Judah St", "94122", 37.76047, -122.50437, week(6, 14, 0), true, false, false, false},
		{"mateo", "Taquería Tres Nubes", "Restaurant", "Tacos, aguas frescas and Sunday pozole.", "2890 24th St", "94110", 37.75262, -122.40993, week(11, 22), true, false, false, false},
		{"grace", "Halfmoon Books", "Bookstore", "Used and new. Story hour on Saturdays.", "540 Clement St", "94118", 37.78287, -122.46439, week(10, 19, 1), false, false, false, false},
		{"grace", "Halfmoon Print Shop", "Print shop", "Posters, zines and letterpress.", "552 Clement St", "94118", 37.78291, -122.46468, week(10, 17, 5, 6), false, false, false, false},
		{"felix", "Foghorn Cycles", "Bike shop", "Repairs while you wait, if the wait is short.", "1188 Valencia St", "94110", 37.75471, -122.42093, week(10, 18, 6), false, false, false, false},
		{"felix", "Moreau Produce", "Grocery", "Fruit and vegetables from growers within a day's drive.", "760 Divisadero St", "94117", 37.77651, -122.43825, week(8, 20), false, false, false, false},
		{"ivy", "Dogpatch Noodle Counter", "Restaurant", "Twelve stools and one very good broth.", "2410 3rd St", "94107", 37.76012, -122.38861, week(11, 21, 0), true, false, false, false},
		{"ivy", "Ivy Tran Ceramics", "Studio", "Classes and a small shop.", "888 Innes Ave", "94124", 37.73211, -122.37562, week(12, 18, 0, 1), false, true, false, false},
		{"noah", "Bergman Hardware", "Hardware store", "Keys cut, screens mended.", "1599 Ocean Ave", "94112", 37.72445, -122.45936, week(8, 18, 6), false, false, true, false},
		{"rosa", "Golden Fog Garden Plot", "Community garden", "Where the Saturday garden crew meets.", "1890 7th Ave", "94122", 37.75329, -122.46369, week(9, 17), false, false, false, true},
		{"lena", "Sunset Dunes Meeting Point", "Beach", "By the sea wall, next to the bike racks.", "Great Hwy & Noriega St", "94122", 37.75301, -122.50973, week(8, 18), false, false, false, true},
	} {
		p := find(m.owner)
		location := &structs.Location{
			ListingSource: structs.ListingSourceManual,
			OwnerID:       p.id(), Name: m.name, Description: m.about, Type: m.kind,
			Street: m.street, City: "San Francisco", State: "CA", ZIP: m.zip, Lat: m.lat, Lng: m.lng,
			Phone: fmt.Sprintf("415-555-01%02d", 40+i), Email: p.email(),
			AdminPhone: fmt.Sprintf("415-555-01%02d", 60+i), AdminEmail: p.email(),
			ContactName: p.name(), ContactPhone: fmt.Sprintf("415-555-01%02d", 60+i),
			Website: "https://example.com/" + strings.ToLower(strings.Join(strings.Fields(asciiOnly(m.name)), "-")),
			Rating:  4 + float64(i%10)/10, ReferralSource: "A friend",
			AcceptsTips: ptr(m.tips), HasStaffTablet: ptr(i%2 == 0),
		}
		if !m.pending {
			location.Approval = ptr(true)
		}
		if err := s.app.AddLocation(s.ctx, location); err != nil {
			return fmt.Errorf("%s: %w", m.name, err)
		}
		id := location.ID
		if id == 0 {
			if err := s.appPool.QueryRow(s.ctx, `SELECT id FROM locations WHERE name = $1;`, m.name).Scan(&id); err != nil {
				return err
			}
		}
		s.locations[m.name] = id

		if err := s.app.SetLocationHours(s.ctx, id, m.hours); err != nil {
			return err
		}
		if i%4 != 3 { // a few shops have no photo, as in life
			if _, err := s.app.SetLocationPhoto(s.ctx, id, photo(m.name, 1200, 800), "image/jpeg"); err != nil {
				return err
			}
		}
		if i%2 == 0 {
			if _, err := s.app.SetLocationIcon(s.ctx, id, logo(m.name, 256), "image/png"); err != nil {
				return err
			}
		}
		kind := "merchant"
		if m.volunteer {
			kind = "volunteer"
		}
		if err := s.exec(`
			UPDATE locations SET location_kind = $2, hours_manual = TRUE, in_setup = $3,
				approved_at = CASE WHEN approval THEN NOW() - ($4 * INTERVAL '1 day') END
			WHERE id = $1;
		`, id, kind, m.setup, 150-10*i); err != nil {
			return err
		}
		if m.volunteer || m.pending {
			continue
		}
		s.counts.merchants++
		if err := s.exec(`UPDATE users SET is_merchant = TRUE, merchant_since = COALESCE(merchant_since, NOW() - INTERVAL '120 days') WHERE id = $1;`, p.id()); err != nil {
			return err
		}

		till, tipJar := address(m.name+" till"), ""
		wallets := []string{till}
		if m.tips {
			tipJar = address(m.name + " tips")
			wallets = append(wallets, tipJar)
		}
		for n, w := range wallets {
			if _, err := s.app.AddWallet(s.ctx, &structs.Wallet{
				Owner: p.id(), Name: m.name + []string{" till", " tips"}[n], EoaAddress: address(m.owner + " owner"),
				SmartAddress: ptr(w), SmartIndex: ptr(10*(i+1) + n),
			}); err != nil {
				return err
			}
		}
		if _, err := s.app.UpdateLocationWalletSettings(s.ctx, p.id(), uint64(id), &structs.LocationWalletSettingsUpdateRequest{
			PaymentWalletAddresses: []string{till}, DefaultPaymentWalletAddress: till, TippingWalletAddress: tipJar,
		}); err != nil {
			return fmt.Errorf("wallets for %s: %w", m.name, err)
		}
	}
	return nil
}
