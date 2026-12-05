package mockgmail

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"time"
)

// The mock's cast and the mail every new mailbox is seeded with. Everyone
// here is fictional, and every outside domain is a reserved .example one
// (RFC 2606), so nothing can reach a real address. The only real domain is
// the CRM's own, for the internal colleague and the account itself.

type person struct {
	First, Last string
	Name        string // as they sign and appear in headers
	Email       string
	Phone       string
	Title       string
	Org         string
	header      string // a hand-encoded From header, when the default won't do
	signoff     string
	replies     []string
	topic       [2]string // subject and body of a fresh message from them
}

func (p *person) from() string {
	if p.header != "" {
		return p.header
	}
	return mailAddress(p.Name, p.Email)
}

func (p *person) domain() string { return domainOf(p.Email) }

func newCast(domain string) []*person {
	return []*person{
		{First: "José", Last: "Ramírez", Name: "José Ramírez", Email: "jose@hearthandcrumb.example", Phone: "+1 415 555 0142", Title: "Owner", Org: "Hearth & Crumb Bakery",
			signoff: "José\nHearth & Crumb Bakery",
			replies: []string{
				"Sounds good to me. I'll talk it over with the morning crew and confirm by Friday.",
				"Perfect. And if you stop by before 10, the conchas are still warm.",
				"Yes, we can do that. Just tell me how many people to expect.",
			},
			topic: [2]string{"Bread for the volunteer breakfast", "We have extra bolillos most Saturdays. Want us to set some aside for the volunteer breakfast? No charge, we'd rather they get eaten."}},
		{First: "Zoë", Last: "Lindqvist", Name: "Zoë Lindqvist", Email: "zoe@fernwoodgarden.example", Phone: "+1 415 555 0117", Title: "Garden Coordinator", Org: "Fernwood Community Garden",
			// "Zoë" B-encoded beside plain text, to exercise mixed header decoding.
			header:  "=?UTF-8?B?Wm/Dqw==?= Lindqvist <zoe@fernwoodgarden.example>",
			signoff: "Zoë\nFernwood Community Garden",
			replies: []string{
				"Thanks! I'll bring it up at Saturday's work day and get back to you.",
				"Love this. The volunteers will be thrilled; the tomato beds need all the help they can get.",
				"Got it. I'll put it on the shed whiteboard so nobody forgets.",
			},
			topic: [2]string{"Seed swap this weekend?", "We're hosting a seed swap Sunday at 11. Could SF Luv bring the kiosk so people can pay for starts with the local currency?"}},
		{First: "Marcus", Last: "Bell", Name: "Marcus Bell", Email: "marcus@kettleandnail.example", Phone: "+1 415 555 0163", Title: "Store Manager", Org: "Kettle & Nail Hardware",
			signoff: "Marcus Bell\nKettle & Nail Hardware",
			replies: []string{
				"Can do. I'll set it aside behind the counter with your name on it.",
				"Got it. We're open 8 to 6 every day but Sunday if you want to swing by.",
				"No problem. Let me know if you need anything else from the tool library.",
			},
			topic: [2]string{"Your order is ready for pickup", "The zip ties, tarps and two folding tables you asked about are in. They're at the front counter whenever you're ready."}},
		{First: "Lan", Last: "Nguyễn", Name: "Nguyễn Thị Lan", Email: "lan@lanternrow.example", Phone: "+1 415 555 0188", Title: "Organizer", Org: "Lantern Row Mutual Aid",
			signoff: "Lan\nLantern Row Mutual Aid",
			replies: []string{
				"Thank you!! I'll share this with the group tonight.",
				"This helps a lot. Our Thursday drivers can pick up anything you've got.",
				"Amazing, thank you. I'll confirm numbers by tomorrow.",
			},
			topic: [2]string{"Pantry drivers needed Thursday", "Two of our drivers are out this week. Does anyone at SF Luv have a car and two free hours on Thursday afternoon?"}},
		{First: "Priya", Last: "Raman", Name: "Priya Raman", Email: "priya.raman@halcyongrove.example", Phone: "+1 415 555 0129", Title: "Program Officer", Org: "Halcyon Grove Foundation",
			signoff: "Priya Raman\nProgram Officer, Halcyon Grove Foundation",
			replies: []string{
				"Thanks for the update. I'll review this with the committee and follow up next week.",
				"Received, thank you. Please keep the reporting template handy for the next cycle.",
				"That's helpful context. Could you add a line about it to the quarterly report?",
			},
			topic: [2]string{"Quick check-in on the grant report", "Just a reminder that the quarterly report is due at the end of the month. Let me know if the template gives you any trouble."}},
		{First: "Dana", Last: "Okafor", Name: "Dana Okafor", Email: "dana@quillstoneprint.example", Phone: "+1 415 555 0151", Title: "Account Manager", Org: "Quillstone Print Co.",
			signoff: "Dana Okafor\nQuillstone Print Co.",
			replies: []string{
				"Thanks! I'll get a proof over to you within two business days.",
				"Noted. I've updated the order; let me know if the quantities change.",
				"Will do. The press is free Wednesday, so we can turn it around quickly.",
			},
			topic: [2]string{"Proof ready: market posters", "The poster proof is ready. Can you check the QR code placement before we print 40 of them?"}},
		{First: "Kai", Last: "Moreno", Name: "Kai Moreno", Email: "kai@copperline.example", Phone: "+1 415 555 0176", Title: "Developer", Org: "Copperline Tech Collective",
			signoff: "Kai\nCopperline Tech Collective",
			replies: []string{
				"Nice, I'll open a ticket for it and ping you when there's a preview build.",
				"Should be an easy fix. I'll push something tonight.",
				"Makes sense. Want to pair on it Thursday?",
			},
			topic: [2]string{"Kiosk app update", "We pushed a kiosk update that fixes the receipt printer timeout. Restart the tablet once and it'll pick it up."}},
		{First: "Theo", Last: "Brandt", Name: "Theo Brandt", Email: "theo@foglinecoffee.example", Phone: "+1 415 555 0134", Title: "Head Roaster", Org: "Fogline Coffee Roasters",
			signoff: "Theo\nFogline Coffee Roasters",
			replies: []string{
				"Count us in. I'll bring two airpots and oat milk.",
				"Ha, yes. I'll roast an extra batch on Thursday.",
				"Works for us. Send me the address and a time.",
			},
			topic: [2]string{"New seasonal blend", "We've got a new winter blend and would love to offer it for local currency at the next market. Interested?"}},
		{First: "Mei-Ling", Last: "Chao", Name: "Mei-Ling Chao", Email: "meiling@juniperhill.example", Phone: "+1 415 555 0195", Title: "Program Director", Org: "Juniper Hill Youth Center",
			signoff: "Mei-Ling Chao\nJuniper Hill Youth Center",
			replies: []string{
				"Wonderful, thank you! I'll add it to our calendar and tell the students.",
				"That works for us. Could you send over the details we should share with families?",
				"Thank you so much. The students had a great time last time.",
			},
			topic: [2]string{"Student volunteers for December", "Six of our students need service hours this month. Do you have any shifts they could help with?"}},
		{First: "Sam", Last: "Whitfield", Name: "Sam Whitfield", Email: "sam.whitfield@mail.example", Phone: "+1 415 555 0108", Title: "Volunteer", Org: "",
			signoff: "Sam",
			replies: []string{
				"Thanks! Happy to help out again, just send me the shift details.",
				"Works for me. See you there!",
				"Sure thing. Should I bring anything?",
			},
			topic: [2]string{"Can I bring a friend to the next shift?", "My neighbor wants to volunteer too. Is it OK if she comes along to the next market setup?"}},
		{First: "Avery", Last: "Quinn", Name: "Avery Quinn", Email: "ops@" + domain, Phone: "+1 415 555 0100", Title: "Operations", Org: "SF Luv",
			signoff: "Avery",
			replies: []string{
				"On it. I'll update the shared tracker once it's done.",
				"Thanks, I'll loop in finance if anything needs approval.",
				"Got it. I'll add it to Monday's agenda.",
			},
			topic: [2]string{"Reminder: expense reports due Friday", "Please send any receipts from the market by Friday so we can close the month."}},
	}
}

// displayNameFor names a new mailbox: a cast member's own name, or one made
// from the address.
func (s *Server) displayNameFor(email string) string {
	if p := s.byMail[email]; p != nil {
		return p.Name
	}
	local := email
	if at := strings.LastIndex(email, "@"); at > 0 {
		local = email[:at]
	}
	words := strings.FieldsFunc(local, func(r rune) bool { return r == '.' || r == '_' || r == '-' || r == '+' })
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	if len(words) == 0 {
		return email
	}
	return strings.Join(words, " ")
}

// ensureMailbox returns a mailbox, creating and seeding it the first time an
// address signs in.
func (s *Server) ensureMailbox(email string, now time.Time) *mailbox {
	if mb := s.st.Mailboxes[email]; mb != nil {
		return mb
	}
	mb := &mailbox{Email: email, Name: s.displayNameFor(email), Created: now, Messages: map[string]*message{}, Drafts: map[string]string{}}
	s.st.Mailboxes[email] = mb
	s.seed(mb, now)
	s.logf("mock gmail: created a mailbox for %s with %d threads", email, len(threadsOf(mb, now.UnixMilli())))
	return mb
}

// resetMailbox throws away a mailbox's mail and seeds it again. Its
// connections stay, so a connected CRM just sees fresh mail.
func (s *Server) resetMailbox(mb *mailbox, now time.Time) {
	mb.Messages, mb.Drafts, mb.Labels, mb.LabelSeq = map[string]*message{}, map[string]string{}, nil, 0
	s.seed(mb, now)
	s.dirty = true
}

// ── Seeding ──────────────────────────────────────────────────────────────────

type seeder struct {
	s      *Server
	mb     *mailbox
	now    time.Time
	me     string
	labels map[string]string // user label name → id
	n      int
}

type seedThread struct {
	sd      *seeder
	id      string
	subject string
	labels  []string // on every message
	folder  string   // "" (inbox), "archive" or "spam"
	trash   bool
	prevID  string
	refs    string
}

// note is one seeded message. A nil from is the account itself.
type note struct {
	from       *person
	to, cc     []string
	ago        time.Duration
	subject    string
	text, html string
	files      []attachment
	flags      []string
	tweak      func(*rawMail)
}

func (sd *seeder) thread(subject string, labels ...string) *seedThread {
	t := &seedThread{sd: sd, subject: subject}
	for _, l := range labels {
		if id, ok := sd.labels[l]; ok {
			l = id
		}
		t.labels = append(t.labels, l)
	}
	return t
}

func (t *seedThread) archived() *seedThread { t.folder = "archive"; return t }
func (t *seedThread) spam() *seedThread     { t.folder = "spam"; return t }
func (t *seedThread) trashed() *seedThread  { t.trash = true; return t }

func (t *seedThread) add(n note) *seedThread   { t.put(n, false); return t }
func (t *seedThread) draft(n note) *seedThread { t.put(n, true); return t }

func (t *seedThread) put(n note, draft bool) {
	sd := t.sd
	at := sd.now.Add(-n.ago)
	subject := n.subject
	if subject == "" {
		subject = t.subject
		if t.prevID != "" {
			subject = replySubject(t.subject)
		}
	}
	from, domain := sd.me, domainOf(sd.mb.Email)
	if n.from != nil {
		from, domain = n.from.from(), n.from.domain()
	}
	to := n.to
	if n.from != nil && len(to) == 0 {
		to = []string{sd.me}
	}
	sd.n++
	msgID := fmt.Sprintf("<%s.%d.%s@%s>", at.UTC().Format("20060102150405"), sd.n, randHex(8), domain)
	rm := &rawMail{from: from, to: strings.Join(to, ", "), cc: strings.Join(n.cc, ", "), subject: subject, date: at,
		messageID: msgID, text: n.text, html: n.html, files: n.files}
	if t.prevID != "" {
		rm.inReplyTo = t.prevID
		rm.references = strings.TrimSpace(t.refs + " " + t.prevID)
	}
	if n.tweak != nil {
		n.tweak(rm)
	}
	var labels []string
	switch {
	case draft:
		labels = []string{"DRAFT"}
	case n.from == nil:
		labels = []string{"SENT"}
	case t.folder == "spam":
		labels = []string{"SPAM"}
	case t.folder == "archive":
	default:
		labels = []string{"INBOX"}
	}
	if !draft {
		labels = append(labels, t.labels...)
		labels = append(labels, n.flags...)
		if t.trash {
			labels = append(labels, "TRASH")
		}
	}
	m := sd.s.addMessage(sd.mb, rm.bytes(), t.id, labels, at)
	if t.id == "" {
		t.id = m.ID
	}
	if draft {
		sd.mb.Drafts[sd.s.newDraftID()] = m.ID
		return
	}
	t.refs, t.prevID = rm.references, msgID
}

func (s *Server) seed(mb *mailbox, now time.Time) {
	sd := &seeder{s: s, mb: mb, now: now, me: mailAddress(mb.Name, mb.Email), labels: map[string]string{}}
	for _, l := range []struct{ name, text, bg string }{
		{"Partners", "#ffffff", "#16a766"},
		{"Grants", "#ffffff", "#4a86e8"},
		{"Receipts", "#000000", "#ffad47"},
		{"Events", "#ffffff", "#a479e2"},
	} {
		mb.LabelSeq++
		id := fmt.Sprintf("Label_%d", mb.LabelSeq)
		mb.Labels = append(mb.Labels, &userLabel{ID: id, Name: l.name, Text: l.text, Background: l.bg})
		sd.labels[l.name] = id
	}
	c := map[string]*person{}
	for _, p := range s.cast {
		c[strings.SplitN(p.Email, "@", 2)[0]] = p
	}
	jose, zoe, marcus, lan, priya := c["jose"], c["zoe"], c["marcus"], c["lan"], c["priya.raman"]
	dana, kai, theo, meiling, sam, ops := c["dana"], c["kai"], c["theo"], c["meiling"], c["sam.whitfield"], c["ops"]
	ledger := &person{Name: "The Corner Ledger", Email: "news@cornerledger.example"}
	prizes := &person{Name: "Prize Department", Email: "winner@prizes.example"}
	seo := &person{Name: "Rank Booster Pros", Email: "hello@seo-boost.example"}
	coin := &person{Name: "QuickCoin Security", Email: "alerts@quickcoin.example"}
	orders := &person{Name: "Quillstone Print Co.", Email: "orders@quillstoneprint.example"}
	h := time.Hour
	month := now.Format("January")
	lastMonth := now.AddDate(0, 0, -10).Format("January")

	// Recent, several in the last two days.
	sd.thread("Holiday market: vendor lineup", "Partners", "IMPORTANT").
		add(note{to: []string{jose.from(), theo.from()}, cc: []string{marcus.from(), ops.from()}, ago: 6*day + 2*h,
			text: "Hi José and Theo,\n\nWe're putting together the vendor lineup for the holiday market on the 19th. You were both a hit last year, so you get first pick of the tables near the entrance.\n\nCould you each let me know:\n- how many tables you need\n- whether you need power\n- your rough setup time\n\nMarcus and Avery are copied for the equipment side.\n\nThanks!"}).
		add(note{from: jose, to: []string{sd.me, theo.from()}, cc: []string{marcus.from(), ops.from()}, ago: 5*day + 20*h,
			text: "Count Hearth & Crumb in! Two tables, and yes to power: the proofing case needs an outlet.\n\nWe can set up from 7:30.\n\nJosé"}).
		add(note{from: theo, to: []string{sd.me, jose.from()}, cc: []string{marcus.from(), ops.from()}, ago: 5*day + 3*h,
			text: "Fogline's in too. One table plus room for the cart. We'll bring our own generator unless there's spare power.\n\nJosé, coffee-and-concha bundle again?\n\nTheo"}).
		add(note{to: []string{jose.from(), theo.from()}, cc: []string{marcus.from(), ops.from()}, ago: 3 * day,
			text: "Great, thank you both. Marcus, could Kettle & Nail lend us extension cords and a couple of power strips for the day?\n\nAvery, can you add both to the floor plan?"}).
		add(note{from: marcus, cc: []string{jose.from(), theo.from(), ops.from()}, ago: 20 * h, flags: []string{"UNREAD"},
			text: "Yes, we've got six heavy-duty cords and four strips you can borrow. I'll leave them labelled by the back door on the 18th.\n\nMarcus"})

	sd.thread("Spring grant cycle — letter of intent", "Grants", "IMPORTANT").
		add(note{from: priya, ago: 12 * day,
			text:  "Hello,\n\nThe spring cycle of our Neighborhood Resilience grants opens next week. Based on our call, SF Luv looks like a strong fit for the small-business track.\n\nI've attached a draft of the grant agreement so you can see the reporting terms before you write the letter of intent.\n\nBest,\nPriya",
			files: []attachment{{name: "grant-agreement-draft.pdf", ctype: "application/pdf", data: tinyPDF("Halcyon Grove Foundation", "Grant agreement (draft)", "Track: small business", "Reporting: quarterly")}}}).
		add(note{to: []string{priya.from()}, ago: 11*day - 3*h,
			text: "Hi Priya,\n\nThanks for sending this. Two questions before we draft the letter:\n\n1. Can the grant cover merchant onboarding stipends?\n2. Is quarterly reporting OK, or do you need monthly?\n\nBest"}).
		add(note{from: priya, ago: 28 * h, flags: []string{"UNREAD", "STARRED"},
			text: "Good questions.\n\n1. Yes, stipends are an allowable cost if they're under 30% of the budget.\n2. Quarterly is fine.\n\nLetters of intent are due January 15. I'm happy to review a draft before then.\n\nPriya"})

	sd.thread("The Corner Ledger — " + month + " issue").
		add(note{from: ledger, ago: 34 * h, flags: []string{"UNREAD"}, html: newsletterHTML(month),
			tweak: func(r *rawMail) {
				r.extra = append(r.extra, hdr{"List-Unsubscribe", "<https://cornerledger.example/unsubscribe?u=4821>"}, hdr{"Precedence", "bulk"})
			}})

	sd.thread("Saturday work day + compost plans").
		add(note{from: zoe, ago: 24 * h, flags: []string{"UNREAD"},
			text:  "Hi there,\n\nQuick update for Saturday's work day at Fernwood: we're starting at 9:30 instead of 10 so we can finish turning the compost before the café on the corner opens its patio (they asked nicely, and they're bringing pastries).\n\nA few naïve questions from the new volunteers that I promised to pass along:\n- Can volunteer hours be paid out in the local currency the same week?\n- Is the ratio still 3 browns = 1 green for the compost, or did we change it?\n- Who has the key to the tool shed? (Not me. I lost mine in the jalapeño bed.)\n\nSee you Saturday,\nZoë",
			tweak: func(r *rawMail) { r.textEncoding = "quoted-printable" }})

	sd.thread("Embed code for the merchant map widget", "Partners").
		add(note{from: kai, ago: 42 * h,
			text: "Hey! The embed snippet for the merchant map is in the HTML version of this message, with a live copy so you can see it.\n\nKai",
			html: scriptHTML})

	sd.thread("Fwd: Fwd: Winter pantry schedule", "Partners").
		add(note{from: lan, ago: 30 * h, flags: []string{"UNREAD"}, text: forwardText(lan, now.Add(-30*h)),
			files: []attachment{{name: "winter-pantry-schedule.pdf", ctype: "application/pdf", data: tinyPDF("Pantry Network", "Winter distribution schedule", "Pickups move 30 minutes earlier in January", "Thursday 4pm slot: open")}}})

	sd.thread("You've been selected!!! Claim your $500 gift card NOW").spam().
		add(note{from: prizes, ago: 10 * h, flags: []string{"UNREAD"},
			text: "CONGRATULATIONS!!! You have been selected to receive a $500 gift card. Claim now: https://prizes.example/claim?id=88213",
			html: `<div style="font-family:Arial;text-align:center"><h1 style="color:#d00">CONGRATULATIONS!!!</h1><p>You have been selected to receive a <b>$500 gift card</b>.</p><p><a href="https://prizes.example/claim?id=88213" style="background:#d00;color:#fff;padding:12px 24px;text-decoration:none">CLAIM NOW</a></p><img src="https://images.example/prizes/giftcard.png" width="300" alt=""></div>`})

	sd.thread("Coffee for the volunteer orientation?").
		add(note{to: []string{theo.from()}, ago: 26 * h,
			text: "Hi Theo,\n\nWe're running a volunteer orientation next Tuesday evening, about 25 people. Could Fogline do coffee? We'd pay in the local currency as usual.\n\nThanks!"})

	sd.thread("Thank you from Juniper Hill").
		add(note{from: meiling, cc: []string{ops.from()}, ago: 16 * h, flags: []string{"UNREAD"},
			text: "Hello,\n\nThank you for the workshop materials and for sending volunteers last week. The students are still talking about running the pretend market.\n\nAvery, thank you for sorting out the room booking.\n\nWarmly,\nMei-Ling"})

	sd.thread("Kiosk restock and petty cash", "IMPORTANT").
		add(note{from: ops, ago: 5 * h, flags: []string{"UNREAD"},
			text: "Hey,\n\nThe kiosk at the garden is down to its last roll of receipt paper and the petty cash box is short $20 from Saturday. Can you check the count before Thursday?\n\nAvery"})

	// The last couple of weeks.
	sd.thread("Volunteer hours for " + lastMonth).
		add(note{from: sam, ago: 4 * day,
			text:  "Hi,\n\nHere are my hours for last month, attached as a spreadsheet. Let me know if anything looks off.\n\nThanks,\nSam",
			files: []attachment{{name: "hours-" + strings.ToLower(lastMonth) + ".csv", ctype: "text/csv", data: hoursCSV(now)}}}).
		add(note{to: []string{sam.from()}, ago: 3*day + 20*h, text: "Thanks Sam! All logged. Your payout goes out Friday."})

	event := time.Date(now.Year(), now.Month(), now.Day(), 16, 0, 0, 0, now.Location()).AddDate(0, 0, 9)
	sd.thread("Invitation: Youth money workshop @ "+event.Format("Mon Jan 2, 2006 3pm")+" - 6pm", "Events").
		add(note{from: meiling, ago: 5 * day,
			text:  fmt.Sprintf("You have been invited to an event.\n\nYouth money workshop\nWhen: %s, 4pm to 6pm\nWhere: Juniper Hill Youth Center, Room 2\n\nStudents run a pretend market with real prices. We'd love a volunteer from SF Luv to explain how local currency works.", event.Format("Monday, January 2")),
			html:  fmt.Sprintf(`<p>You have been invited to an event.</p><h3>Youth money workshop</h3><p><b>When:</b> %s, 4pm to 6pm<br><b>Where:</b> Juniper Hill Youth Center, Room 2</p><p>Students run a pretend market with real prices. We'd love a volunteer from SF Luv to explain how local currency works.</p>`, event.Format("Monday, January 2")),
			files: []attachment{{name: "invite.ics", ctype: "text/calendar; charset=UTF-8; method=REQUEST", data: inviteICS(meiling, mb, event, now)}}})

	sd.thread("Invoice QS-2093: 500 flyers and 40 posters", "Receipts").
		add(note{from: dana, ago: 8 * day, text: invoiceText, html: invoiceHTML}).
		draft(note{to: []string{dana.from()}, ago: 2 * h,
			text: "Hi Dana,\n\nPaying this today. Could you send a copy with our new mailing address on it for our records?\n\nThanks"})

	sd.thread("Pedido de pan para la reunión").
		add(note{from: jose, ago: 9 * day,
			text:  "Hola,\n\n¿Podemos confirmar el pedido de pan para la reunión del jueves? Serían 40 conchas, 20 bolillos y una charola de empanadas de piña.\n\nSi prefieren algo sin azúcar, también tenemos pan integral. El precio es el mismo que la última vez.\n\n¡Gracias!\nJosé Ramírez\nHearth & Crumb Bakery",
			tweak: func(r *rawMail) { r.textCharset, r.textEncoding, r.subjectCharset = "iso-8859-1", "8bit", "iso-8859-1" }})

	sd.thread("Bed map for the new plots").
		add(note{from: zoe, ago: 7 * day,
			text:  "Hi!\n\nAttached is the bed map for the six new plots. Green is assigned, yellow is open, the brown strip is the path.\n\nZoë",
			files: []attachment{{name: "bed-map.png", ctype: "image/png", data: bedMapPNG()}}}).
		add(note{to: []string{zoe.from()}, ago: 6*day + 20*h, text: "This is great. Could one of the open plots go to the youth center?"}).
		add(note{from: zoe, ago: 6*day + 18*h, flags: []string{"STARRED"}, text: "Yes! Plot 4 is theirs. I'll tell Mei-Ling.\n\nZoë"})

	sd.thread("Follow-up on the proposal for expanding the weekend market pilot to the north lot, with additional vendor tables, a shared payment kiosk, extended hours and volunteer shifts through the end of spring", "IMPORTANT").
		add(note{from: ops, ago: 6*day + 5*h,
			text: "Hi,\n\nPulling the north lot proposal into one thread so we stop losing it. Open questions:\n\n1. Do we need a second kiosk, or can the current one move?\n2. Who covers the extra volunteer shifts after 4pm?\n3. Does the lot need its own permit?\n\nAvery"}).
		add(note{to: []string{ops.from()}, ago: 6 * day,
			text: "Thanks for pulling this together. I think the kiosk can move. I'll ask Marcus about the permit; Kettle & Nail went through it last year."})

	sd.thread("Re: Tool library hours").
		add(note{from: marcus, ago: 11 * day,
			text: "Hi,\n\nThe tool library is now open Tuesdays and Saturdays, 9 to noon. Members can borrow up to three tools for a week.\n\nWe'd take local currency for the late fees if that's easy to set up.\n\nMarcus"}).
		add(note{to: []string{marcus.from()}, ago: 10*day + 21*h,
			text: "That's easy. I'll send you the merchant setup link this afternoon."})

	sd.thread("Fogline x SF Luv: loyalty punch cards", "Partners").
		add(note{from: theo, ago: 14 * day,
			text: "Hey,\n\nWhat if customers who pay in local currency get a double punch on their loyalty card? Cheap for us, and it gives people a reason to try it.\n\nTheo"}).
		add(note{to: []string{theo.from()}, ago: 13*day + 22*h,
			text: "Love it. Let's try it for a month and compare numbers. I'll make a small sign for the register."})

	sd.thread("Partnership for spring workshops").
		add(note{to: []string{meiling.from()}, ago: 9 * day,
			text: "Hi Mei-Ling,\n\nWould Juniper Hill like to co-host a series of spring workshops on budgeting and local business? We can bring volunteers and materials.\n\nLet me know what works for your schedule."})

	// Spam and trash.
	sd.thread("Increase your site traffic 1000% overnight").spam().
		add(note{from: seo, ago: 4 * day,
			text: "Dear website owner,\n\nWe noticed your site is not ranking on page one. Our experts guarantee 1000% more traffic overnight. Reply YES for a free audit.\n\nRank Booster Pros"})

	sd.thread("URGENT: wallet verification required").spam().
		add(note{from: coin, ago: 13 * day,
			text: "Your wallet has been suspended. Verify your recovery phrase within 24 hours to avoid losing your funds: https://quickcoin.example/verify",
			html: `<p><b>Your wallet has been suspended.</b></p><p>Verify your recovery phrase within 24 hours to avoid losing your funds.</p><p><a href="https://quickcoin.example/verify">Verify now</a></p>`})

	sd.thread("Your order has shipped", "Receipts").trashed().
		add(note{from: orders, ago: 20 * day,
			text: "Order QS-2061 has shipped.\n\n200 x Window decals (4in round)\n\nTrack it at https://quillstoneprint.example/orders/QS-2061\n\nQuillstone Print Co."})

	sd.thread("Flyer proof (old version)").trashed().
		add(note{from: dana, ago: 10 * day,
			text: "Here's the first proof. Ignore this one if you already saw v2.\n\nDana"})

	// Older.
	sd.thread("Welcome to the merchant program").
		add(note{to: []string{jose.from()}, ago: 40 * day,
			text: "Hi José,\n\nWelcome aboard! Your merchant account is set up, and the kiosk QR code is on its way. Customers can start paying you in local currency this week.\n\nReply here with any questions."}).
		add(note{from: jose, ago: 39*day + 18*h,
			text: "Thank you! We put the sign in the window this morning.\n\nJosé"})

	sd.thread("Community fridge restock", "Partners").
		add(note{from: lan, ago: 28 * day,
			text: "Hi,\n\nThe community fridge on Lantern Row is empty most evenings by 7. Could SF Luv merchants donate end-of-day food?\n\nLan"}).
		add(note{to: []string{lan.from()}, cc: []string{jose.from()}, ago: 27*day + 20*h,
			text: "Great idea. Copying José from Hearth & Crumb, who has offered day-old bread before."}).
		add(note{from: jose, to: []string{lan.from()}, cc: []string{sd.me}, ago: 27 * day,
			text: "Happy to. We can drop off a bag every evening around 6:30.\n\nJosé"})

	sd.thread("Grant report due", "Grants").archived().
		add(note{from: priya, ago: 44 * day,
			text: "Hello,\n\nA reminder that the fall grant report is due in two weeks. The template is the same as last time.\n\nPriya"})

	sd.thread("Paint donation pickup").archived().
		add(note{from: marcus, ago: 16 * day,
			text: "We've got eight gallons of returned paint, mostly greens and whites. Free to a good mural.\n\nMarcus"}).
		add(note{to: []string{marcus.from()}, ago: 15 * day,
			text: "Yes please! Zoë has a garden wall that needs exactly that. We'll pick up Saturday."})

	sd.thread("Kiosk tablet setup notes").archived().
		add(note{from: kai, cc: []string{ops.from()}, ago: 19 * day,
			text: "Setup notes for the kiosk tablet:\n\n1. Hold power and volume-down to enter kiosk mode.\n2. The admin PIN is on the sticker under the stand.\n3. Restart it once a week.\n\nKai"}).
		add(note{from: ops, to: []string{kai.from(), sd.me}, ago: 18*day + 6*h,
			text: "Thanks Kai. I've put these in the shared drive under Kiosk."}).
		add(note{to: []string{kai.from()}, cc: []string{ops.from()}, ago: 18 * day,
			text: "Perfect, thank you both."})

	// A draft that isn't a reply.
	sd.thread("Thank-you note for pantry volunteers").
		draft(note{to: []string{lan.from()}, ago: 3 * h,
			text: "Hi Lan,\n\nA huge thank-you to the Thursday drivers. Could you share their names so we can"})
}

// ── Fixture content ──────────────────────────────────────────────────────────

func newsletterHTML(month string) string {
	return `<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>The Corner Ledger</title>
<style>body{margin:0;background:#f4efe6;font-family:Georgia,serif;color:#2b2b2b}.wrap{max-width:600px;margin:0 auto;background:#fff}h1{font-size:26px}a{color:#b5462f}</style></head>
<body><div class="wrap">
<img src="https://images.example/cornerledger/masthead-600x160.png" width="600" height="160" alt="The Corner Ledger" style="display:block;width:100%;height:auto">
<div style="padding:24px">
<p style="font-size:12px;color:#777">Small business news from the corridor &middot; ` + month + `</p>
<h1>Five shops that made the season</h1>
<p>From a bakery that doubled its morning batch to a hardware store running a free tool library, here&rsquo;s who kept the block busy this month.</p>
<p><img src="https://images.example/cornerledger/storefronts.jpg" width="552" alt="Storefronts along the corridor" style="width:100%;height:auto"></p>
<p><a href="https://cornerledger.example/issues/latest/five-shops?utm_source=email&amp;utm_medium=newsletter">Read the full story &rarr;</a></p>
<h2>Also in this issue</h2>
<ul>
<li><a href="https://cornerledger.example/issues/latest/permits">Sidewalk permits, explained</a></li>
<li><a href="https://cornerledger.example/issues/latest/markets">Winter markets calendar</a></li>
</ul>
<p style="font-size:12px;color:#777">You&rsquo;re receiving this because you subscribed at cornerledger.example. <a href="https://cornerledger.example/unsubscribe?u=4821">Unsubscribe</a></p>
</div></div>
<img src="https://images.example/cornerledger/open.gif?u=4821" width="1" height="1" alt="">
</body></html>`
}

// scriptHTML carries things a mail viewer must never run, so the app's
// sanitizer can be seen working.
const scriptHTML = `<div style="font-family:sans-serif">
<p>Hey! Here's the embed snippet for the merchant map. Paste it into any page:</p>
<pre style="background:#f5f5f5;padding:8px">&lt;div id="sfluv-map"&gt;&lt;/div&gt;
&lt;script src="https://widgets.copperline.example/map.js"&gt;&lt;/script&gt;</pre>
<p>A live copy is below. If an alert pops up or this text turns red, the app's email sanitizer isn't doing its job.</p>
<script>alert('mock gmail: this script should never run'); document.body.style.color = 'red';</script>
<p><a href="https://copperline.example/widgets/map" onclick="alert('mock gmail: onclick should be stripped'); return false;">Preview the widget</a></p>
<p><a href="javascript:alert('mock gmail: javascript: links should be stripped')">Another preview link</a></p>
<img src="https://images.example/copperline/map-preview.png" onerror="alert('mock gmail: onerror should be stripped')" alt="Map preview" width="320">
<form action="https://collect.example/login" method="post"><input name="password" placeholder="Password"><button>Log in</button></form>
<p>Kai</p>
</div>`

const invoiceText = `Quillstone Print Co.
Invoice QS-2093

500 x Flyers, 8.5x11, full colour      $185.00
 40 x Posters, 18x24, matte            $220.00
      Design adjustments (1 hour)       $45.00
                                      --------
Total due                              $450.00

Due within 30 days. Thank you for your business!`

const invoiceHTML = `<table width="100%" cellpadding="0" cellspacing="0" border="0" style="background:#eeeeee;font-family:Helvetica,Arial,sans-serif">
<tr><td align="center" style="padding:24px">
<table width="560" cellpadding="0" cellspacing="0" border="0" style="background:#ffffff;border:1px solid #dddddd">
<tr><td colspan="2" style="padding:20px;background:#3b3f5c;color:#ffffff;font-size:20px"><b>Quillstone Print Co.</b></td></tr>
<tr><td style="padding:16px 20px">Invoice <b>QS-2093</b></td><td align="right" style="padding:16px 20px;color:#666666">Due in 30 days</td></tr>
<tr><td colspan="2" style="padding:0 20px">
<table width="100%" cellpadding="6" cellspacing="0" border="0" style="border-collapse:collapse;font-size:14px">
<tr style="background:#f5f5f5"><th align="left">Item</th><th align="right">Qty</th><th align="right">Amount</th></tr>
<tr><td style="border-bottom:1px solid #eeeeee">Flyers, 8.5x11, full colour</td><td align="right" style="border-bottom:1px solid #eeeeee">500</td><td align="right" style="border-bottom:1px solid #eeeeee">$185.00</td></tr>
<tr><td style="border-bottom:1px solid #eeeeee">Posters, 18x24, matte</td><td align="right" style="border-bottom:1px solid #eeeeee">40</td><td align="right" style="border-bottom:1px solid #eeeeee">$220.00</td></tr>
<tr><td style="border-bottom:1px solid #eeeeee">Design adjustments</td><td align="right" style="border-bottom:1px solid #eeeeee">1 hr</td><td align="right" style="border-bottom:1px solid #eeeeee">$45.00</td></tr>
<tr><td colspan="2" align="right"><b>Total due</b></td><td align="right"><b>$450.00</b></td></tr>
</table></td></tr>
<tr><td colspan="2" style="padding:20px;color:#666666;font-size:12px">Thank you for your business! <a href="https://quillstoneprint.example/invoices/QS-2093">View this invoice online</a></td></tr>
</table></td></tr></table>`

func forwardText(lan *person, at time.Time) string {
	first := at.Add(-26 * time.Hour).Format("Mon, Jan 2, 2006 at 3:04 PM")
	second := at.Add(-3 * time.Hour).Format("Mon, Jan 2, 2006 at 3:04 PM")
	return fmt.Sprintf(`Hi! Passing this along. The winter schedule is attached. Could SF Luv cover the Thursday 4pm slot at the Lantern Row pickup?

Lan

---------- Forwarded message ---------
From: Ruth Adeyemi <ruth@riverbendpantry.example>
Date: %s
Subject: Fwd: Winter pantry schedule
To: %s <%s>

Lan, see below. We're short two drivers in January.

Ruth

---------- Forwarded message ---------
From: Pantry Network Dispatch <dispatch@pantrynetwork.example>
Date: %s
Subject: Winter pantry schedule
To: Partner pantries <partners@pantrynetwork.example>

Hello partners,

The winter distribution schedule is attached. Pickup windows move 30 minutes earlier starting the first week of January. Please confirm your driver slots by replying to this message.

Pantry Network Dispatch`, second, lan.Name, lan.Email, first)
}

func hoursCSV(now time.Time) []byte {
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).AddDate(0, -1, 0)
	var b bytes.Buffer
	b.WriteString("date,volunteer,hours,activity,location\r\n")
	rows := []struct {
		day   int
		hours string
		what  string
		where string
	}{
		{2, "3", "Market setup", "Fernwood Community Garden"},
		{6, "2.5", "Pantry driving", "Lantern Row Mutual Aid"},
		{13, "4", "Holiday flyer drop", "Corridor merchants"},
		{20, "3", "Market setup", "Fernwood Community Garden"},
		{27, "1.5", "Kiosk help desk", "Hearth & Crumb Bakery"},
	}
	for _, r := range rows {
		fmt.Fprintf(&b, "%s,Sam Whitfield,%s,%s,\"%s\"\r\n", start.AddDate(0, 0, r.day-1).Format("2006-01-02"), r.hours, r.what, r.where)
	}
	return b.Bytes()
}

func inviteICS(organizer *person, mb *mailbox, start, now time.Time) []byte {
	const layout = "20060102T150405Z"
	lines := []string{
		"BEGIN:VCALENDAR",
		"PRODID:-//Juniper Hill Youth Center//Calendar//EN",
		"VERSION:2.0",
		"CALSCALE:GREGORIAN",
		"METHOD:REQUEST",
		"BEGIN:VEVENT",
		"DTSTART:" + start.UTC().Format(layout),
		"DTEND:" + start.Add(2*time.Hour).UTC().Format(layout),
		"DTSTAMP:" + now.UTC().Format(layout),
		"ORGANIZER;CN=" + organizer.Name + ":mailto:" + organizer.Email,
		"UID:youth-money-workshop-" + start.Format("20060102") + "@juniperhill.example",
		"ATTENDEE;CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=TRUE;CN=" + mb.Name + ":mailto:" + mb.Email,
		"SUMMARY:Youth money workshop",
		"DESCRIPTION:Students run a pretend market with real prices.",
		"LOCATION:Juniper Hill Youth Center\\, Room 2",
		"STATUS:CONFIRMED",
		"SEQUENCE:0",
		"END:VEVENT",
		"END:VCALENDAR",
	}
	return []byte(strings.Join(lines, "\r\n") + "\r\n")
}

// tinyPDF is a valid one-page PDF with a few lines of text: real enough to
// open in a viewer, small enough to seed into every mailbox.
func tinyPDF(lines ...string) []byte {
	var content strings.Builder
	content.WriteString("BT /F1 16 Tf 72 720 Td")
	for i, l := range lines {
		if i > 0 {
			content.WriteString(" 0 -24 Td")
		}
		esc := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(l)
		fmt.Fprintf(&content, " (%s) Tj", esc)
	}
	content.WriteString(" ET")
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", content.Len(), content.String()),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

// bedMapPNG draws a small garden plan: six plots either side of a path.
func bedMapPNG() []byte {
	const w, h = 96, 64
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	soil := color.RGBA{0x8d, 0x6e, 0x4f, 0xff}
	taken := color.RGBA{0x4c, 0xaf, 0x50, 0xff}
	open := color.RGBA{0xf2, 0xc9, 0x4c, 0xff}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, soil)
		}
	}
	for i := 0; i < 6; i++ {
		x0, y0 := 6+(i%3)*30, 4+(i/3)*34
		fill := taken
		if i == 3 || i == 5 {
			fill = open
		}
		for y := y0; y < y0+24; y++ {
			for x := x0; x < x0+24; x++ {
				img.Set(x, y, fill)
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// peopleRows is the cast as the CRM's contact import reads it.
func (s *Server) peopleRows() [][]string {
	rows := [][]string{{"first_name", "last_name", "email", "phone", "title", "organization"}}
	for _, p := range s.cast {
		rows = append(rows, []string{p.First, p.Last, p.Email, p.Phone, p.Title, p.Org})
	}
	return rows
}
