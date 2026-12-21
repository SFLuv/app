package main

import (
	"fmt"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
)

func (s *seeder) seedBulletin() error {
	// Both features are invitation-only, so invite everyone.
	for _, p := range people {
		for _, feature := range []string{structs.BetaFeatureBulletin, structs.BetaFeatureChat} {
			if err := s.app.GrantBetaFeature(s.ctx, feature, p.id(), userID("mina")); err != nil {
				return err
			}
		}
	}

	var reported int64
	for i, b := range []struct {
		author, category, title, body, price string
		cash                                 bool
		lat, lng                             float64
		area, meet, event, status            string
		photos                               int
	}{
		{author: "hana", category: "for_sale", title: "Road bike, 54 cm", body: "Steel frame, new tires. Rides well; the bell is loud.", price: "140", cash: true, lat: 37.7638, lng: -122.4693, area: "Inner Sunset", meet: "Persimmon & Pine Café", photos: 2},
		{author: "kofi", category: "free", title: "Moving boxes, about 20", body: "Flattened and dry. First come.", lat: 37.7765, lng: -122.4382, area: "Western Addition", photos: 1},
		{author: "maya", category: "for_sale", title: "Tomato starts", body: "Four kinds. They were sown in February and they want to go outside.", price: "4", lat: 37.7533, lng: -122.4637, area: "Forest Hill", meet: "Halfmoon Books", photos: 1},
		{author: "rosa", category: "notice", title: "Garden crew needs a wheelbarrow", body: "Ours lost its wheel. Can anyone lend one for Saturday?", lat: 37.7533, lng: -122.4637, area: "Forest Hill", event: "Saturday garden crew"},
		{author: "nick", category: "for_sale", title: "Desk lamp", body: "Brass, works, has opinions about which bulb.", price: "18", cash: true, lat: 37.7526, lng: -122.4099, area: "Mission", status: "sold", photos: 1},
		{author: "zoe", category: "notice", title: "Lost: grey scarf near the dunes", body: "Knitted, long, sentimental.", lat: 37.7530, lng: -122.5000, area: "Outer Sunset"},
		{author: "nick", category: "notice", title: "EARN BIG from home!!!", body: "Ask me how.", lat: 37.7526, lng: -122.4099, area: "Mission"},
	} {
		post := &db.NewBulletinPost{
			AuthorId: userID(b.author), Category: b.category, Title: b.title, Body: b.body,
			ApproxLat: b.lat, ApproxLng: b.lng, AreaLabel: b.area, ExpiresAt: time.Now().AddDate(0, 0, 30-i),
		}
		if b.price != "" {
			post.PriceSfluv, post.AcceptsSfluv, post.AcceptsCash = ptr(b.price), true, b.cash
		}
		if b.meet != "" {
			post.MeetupLocationId = ptr(int(s.locations[b.meet]))
		}
		if b.event != "" {
			post.LinkedEventId = ptr(s.events[b.event])
		}
		id, err := s.app.CreateBulletinPost(s.ctx, post)
		if err != nil {
			return fmt.Errorf("%s: %w", b.title, err)
		}
		for n := range b.photos {
			if _, err := s.app.AddBulletinPostPhoto(s.ctx, id, "image/jpeg", photo(fmt.Sprintf("%s %d", b.title, n+1), 1200, 900)); err != nil {
				return err
			}
		}
		if err := s.exec(`
			UPDATE bulletin_posts SET status = COALESCE(NULLIF($2, ''), status), created_at = NOW() - ($3 * INTERVAL '9 hours')
			WHERE id = $1;
		`, id, b.status, i+1); err != nil {
			return err
		}
		reported = id
	}
	_, err := s.app.CreateContentReport(s.ctx, userID("maya"), &structs.ContentReportRequest{
		TargetType: "post", TargetId: fmt.Sprint(reported), Reason: "spam", Details: "Looks like a scam.",
	}, userID("nick"))
	return err
}

func (s *seeder) seedChats() error {
	say := func(conversation int64, ago time.Duration, lines ...[2]string) error {
		at := time.Now().Add(-ago)
		for i, line := range lines {
			sent, err := s.app.InsertMessage(s.ctx, &db.NewMessage{
				ConversationId: conversation, SenderId: userID(line[0]), Kind: "text", Body: line[1],
			})
			if err != nil {
				return err
			}
			if err := s.exec(`UPDATE messages SET created_at = $2 WHERE id = $1;`, sent.Id, at.Add(time.Duration(3*i)*time.Minute)); err != nil {
				return err
			}
		}
		return s.exec(`UPDATE conversations SET last_message_at = (SELECT MAX(created_at) FROM messages WHERE conversation_id = $1) WHERE id = $1;`, conversation)
	}

	for _, c := range []struct {
		a, b  string
		ago   time.Duration
		lines [][2]string
	}{
		{"hana", "kofi", 50 * time.Minute, [][2]string{
			{"kofi", "Are you going on Saturday?"}, {"hana", "Yes! I'm bringing the good gloves."}, {"kofi", "See you at ten then"},
		}},
		{"maya", "june", 26 * time.Hour, [][2]string{
			{"maya", "Do you still have the rye on Fridays?"}, {"june", "We do. It's usually gone by eleven."}, {"maya", "I'll set an alarm."},
		}},
		{"ada", "mina", 5 * time.Hour, [][2]string{
			{"ada", "The rack survey is nearly done, Ben is finishing the last block."}, {"mina", "Great, thank you both."},
		}},
	} {
		conversation, _, err := s.app.GetOrCreateConversation(s.ctx, userID(c.a), userID(c.b), nil)
		if err != nil {
			return err
		}
		if err := say(conversation.Id, c.ago, c.lines...); err != nil {
			return err
		}
	}
	group, err := s.app.CreateGroupConversation(s.ctx, userID("rosa"), "Saturday garden crew",
		[]string{userID("hana"), userID("kofi"), userID("maya"), userID("dev")})
	if err != nil {
		return err
	}
	return say(group.Id, 3*time.Hour,
		[2]string{"rosa", "Mulch arrives at 9:30. Anyone free a bit early?"},
		[2]string{"dev", "I can be there at 9"},
		[2]string{"maya", "Me too, if there's coffee"},
		[2]string{"rosa", "There is always coffee"})
}

func (s *seeder) seedSupport() error {
	for i, r := range []struct{ from, category, subject, message string }{
		{"noah", structs.SupportCategoryMerchant, "Merchant onboarding", "I sent in my shop last week. Is there anything else you need from me?"},
		{"ben", structs.SupportCategoryW9, "W-9 and tax questions", "I got a note about a W-9. What happens if I don't fill it in?"},
		{"zoe", structs.SupportCategoryEvents, "Events and volunteering", "Can I bring my sister to the dune planting?"},
		{"", structs.SupportCategoryPress, "Press or media", "I'm writing about local currencies and would love twenty minutes with someone."},
	} {
		in := structs.SupportRequestSubmission{Email: "reader@example.com", Name: "A. Reader", Subject: r.subject, SubjectSlug: r.category, Message: r.message}
		source, user := "web", ""
		if r.from != "" {
			p := find(r.from)
			in.Email, in.Name, source, user = p.email(), p.name(), "app", p.id()
		}
		made, err := s.app.CreateSupportRequest(s.ctx, in, source, user)
		if err != nil {
			return err
		}
		if err := s.exec(`UPDATE support_requests SET created_at = NOW() - ($2 * INTERVAL '17 hours') WHERE id = $1;`, made.Id, i+1); err != nil {
			return err
		}
	}
	return nil
}

func (s *seeder) seedCRM() error {
	org := s.orgs["house"]
	if err := s.app.CRMEnsureDefaults(s.ctx, org); err != nil {
		return err
	}
	if err := s.app.CRMEnsureEmailGroups(s.ctx, org); err != nil {
		return err
	}
	// Theo has the CRM through being an admin. Priya is a member, so she's
	// given it.
	if _, err := s.app.SetMemberCRMPermissions(s.ctx, org, userID("priya"),
		[]string{structs.CapCRMView, structs.CapCRMEdit}, userID("mina")); err != nil {
		return err
	}

	as := func(key string) db.CRMViewer {
		return db.CRMViewer{OrgId: org, UserId: userID(key), ActorId: userID(key), Via: "app"}
	}
	pipelines, err := s.app.CRMListPipelines(s.ctx, org)
	if err != nil {
		return err
	}
	stages := pipelines[0].Stages

	var contacts []int64
	for i, c := range []struct {
		owner, company, site, industry, stage string
		first, last, job                      string
		deal                                  string
		dollars, dealStage                    int
	}{
		{"mina", "Lantern Family Fund", "lanternfund.example.com", "Philanthropy", "opportunity", "Beatriz", "Almeida", "Program officer", "Neighborhood grants 2027", 45000, 1},
		{"mina", "Harbor & Vine Credit Union", "harborvine.example.com", "Finance", "qualified", "Gordon", "Achebe", "Community lead", "Merchant starter kits", 12000, 0},
		{"theo", "Civic Skills Institute", "civicskills.example.com", "Education", "partner", "Omar", "Haddad", "Director", "Summer apprenticeships", 20000, 2},
		{"theo", "Paper Lantern Press", "paperlantern.example.com", "Media", "lead", "Yuki", "Brandt", "Editor", "", 0, 0},
		{"priya", "Tidepool Design", "tidepool.example.com", "Design", "customer", "Ines", "Fofanah", "Partner", "Annual report", 6500, len(stages) - 1},
	} {
		v := as(c.owner)
		company, err := s.app.CRMCreateRecord(s.ctx, v, structs.CRMKindCompany, map[string]any{
			"name": c.company, "domain": c.site, "website": "https://" + c.site, "industry": c.industry,
			"lifecycle_stage": c.stage, "city": "San Francisco", "region": "CA", "country": "United States",
			"phone": fmt.Sprintf("415-555-01%02d", 80+i),
		})
		if err != nil {
			return fmt.Errorf("%s: %w", c.company, err)
		}
		contact, err := s.app.CRMCreateRecord(s.ctx, v, structs.CRMKindContact, map[string]any{
			"first_name": c.first, "last_name": c.last, "job_title": c.job, "lifecycle_stage": c.stage,
			"emails": []any{"contact" + fmt.Sprint(i+1) + "@" + c.site}, "phones": []any{fmt.Sprintf("415-555-01%02d", 90+i)},
			"city": "San Francisco", "region": "CA", "lead_status": "connected", "tags": []any{"Newsletter"},
		})
		if err != nil {
			return fmt.Errorf("%s: %w", c.first, err)
		}
		contacts = append(contacts, contact)
		if err := s.app.CRMLink(s.ctx, v, structs.CRMKindContact, contact, structs.CRMKindCompany, company, true); err != nil {
			return err
		}
		about := []structs.CRMRecordRef{{Kind: structs.CRMKindContact, Id: contact}, {Kind: structs.CRMKindCompany, Id: company}}
		if c.deal != "" {
			deal, err := s.app.CRMCreateRecord(s.ctx, v, structs.CRMKindDeal, map[string]any{
				"name": c.deal, "amount_cents": float64(c.dollars * 100), "stage_id": stages[c.dealStage].Id,
				"close_date": day(30+10*i, 0).Format(time.DateOnly),
			})
			if err != nil {
				return fmt.Errorf("%s: %w", c.deal, err)
			}
			for kind, id := range map[string]int64{structs.CRMKindContact: contact, structs.CRMKindCompany: company} {
				if err := s.app.CRMLink(s.ctx, v, structs.CRMKindDeal, deal, kind, id, true); err != nil {
					return err
				}
			}
			about = append(about, structs.CRMRecordRef{Kind: structs.CRMKindDeal, Id: deal})
		}
		for _, a := range []db.CRMActivityInput{
			{Kind: "note", Body: ptr("Met at the harvest supper. Wants to hear how the merchant side works."), OccurredAt: ptr(day(-14-i, 14))},
			{Kind: "meeting", Title: ptr("Call with " + c.first), OccurredAt: ptr(day(-5-i, 11)), DurationMinutes: ptr(30), Outcome: ptr("Keep talking")},
			{Kind: "task", Title: ptr("Send " + c.first + " the one-pager"), DueAt: ptr(day(i-1, 12)), AssigneeId: ptr(userID(c.owner)), Priority: ptr("medium"), Done: ptr(i == 3)},
		} {
			a.Records = about
			if _, err := s.app.CRMCreateActivity(s.ctx, v, a); err != nil {
				return fmt.Errorf("%s on %s: %w", a.Kind, c.company, err)
			}
		}
		if i%2 == 0 { // some shared with everyone on the CRM, some personal
			for kind, id := range map[string]int64{structs.CRMKindContact: contact, structs.CRMKindCompany: company} {
				if _, err := s.app.CRMShareMany(s.ctx, v, kind, []int64{id}, db.CRMShareInput{SubjectKind: "everyone", Level: "view"}); err != nil {
					return err
				}
			}
		}
	}

	id, err := s.app.CRMCreateEmailGroup(s.ctx, org, userID("mina"), "Newsletter", "People who asked for the monthly letter.")
	if err != nil {
		return err
	}
	group, err := s.app.CRMEmailGroup(s.ctx, org, id)
	if err != nil {
		return err
	}
	var readers []db.CRMEmailInput
	for i := range 12 {
		readers = append(readers, db.CRMEmailInput{Email: fmt.Sprintf("reader%d@example.com", i+1), Name: fmt.Sprintf("Reader %d", i+1)})
	}
	_, _, _, err = s.app.CRMAddEmailGroupMembers(s.ctx, group, userID("mina"), "manual", readers)
	return err
}

func (s *seeder) seedPartners() error {
	for i, name := range []string{"Lantern Family Fund", "Golden Fog Community Gardens", "Harbor & Vine Credit Union", "Tidepool Design"} {
		partner, err := s.app.CreatePartner(s.ctx, &structs.PartnerRequest{
			Name: name, LinkURL: "https://example.com", Active: ptr(true), Position: ptr(i),
		})
		if err != nil {
			return err
		}
		if err := s.app.SetPartnerLogo(s.ctx, partner.Id, logo(name, 320), "image/png", 320, 320); err != nil {
			return err
		}
	}
	return nil
}
