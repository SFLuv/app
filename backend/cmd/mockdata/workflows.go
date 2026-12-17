package main

import (
	"fmt"
	"math/big"
	"time"

	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
)

// chainID is Celo, which dev-up forks.
const chainID = 42220

func (s *seeder) seedWorkflows() error {
	check := func(title, about string) structs.WorkflowWorkItemCreateInput {
		return structs.WorkflowWorkItemCreateInput{Title: title, Description: about, RequiresWritten: true}
	}
	picture := func(title, about string) structs.WorkflowWorkItemCreateInput {
		return structs.WorkflowWorkItemCreateInput{
			Title: title, Description: about, RequiresPhoto: true, PhotoRequiredCount: 1, PhotoAspectRatio: "square",
		}
	}
	pick := func(title, about string, options ...string) structs.WorkflowWorkItemCreateInput {
		item := structs.WorkflowWorkItemCreateInput{Title: title, Description: about, RequiresDropdown: true}
		for _, o := range options {
			item.DropdownOptions = append(item.DropdownOptions, structs.WorkflowDropdownOptionCreateInput{Label: o})
		}
		return item
	}
	volunteer := []structs.WorkflowRoleCreateInput{{ClientId: "r1", Title: "Volunteer", RequiredCredentials: []string{"certified_volunteer"}}}
	step := func(title, about string, bounty uint64, role string, items ...structs.WorkflowWorkItemCreateInput) structs.WorkflowStepCreateInput {
		return structs.WorkflowStepCreateInput{
			Title: title, Description: about, Bounty: bounty, RoleClientId: role, AllowStepNotPossible: true, WorkItems: items,
		}
	}

	const (
		pending = iota
		rejected
		approved  // nobody has claimed it
		claimed   // claimed, not started
		underway  // first step done, second in progress
		completed // every step done, not paid yet
		paid
	)
	for _, w := range []struct {
		title, about, proposer string
		every                  string
		start                  time.Time
		end                    *time.Time
		supervisor             string
		roles                  []structs.WorkflowRoleCreateInput
		steps                  []structs.WorkflowStepCreateInput
		state                  int
		workers                []string // who does each step
		votes                  map[string]string
	}{
		{
			title: "Repaint the parklet on Irving", proposer: "rosa", every: "one_time", start: day(8, 9),
			about: "Scrape, prime and paint the parklet outside the café before the rain sets in.",
			roles: volunteer,
			steps: []structs.WorkflowStepCreateInput{
				step("Scrape and prime", "Take the loose paint off and get one coat of primer down.", 60, "r1", picture("Primed boards", "One photo of the whole parklet.")),
				step("Two coats of paint", "The color is on the lid.", 80, "r1", picture("Finished parklet", "From across the street.")),
			},
			state: pending, votes: map[string]string{"ada": "approve", "mina": "approve"},
		},
		{
			title: "Translate the welcome sheet", proposer: "sam", every: "one_time", start: day(4, 9),
			about: "The pantry's one-page welcome sheet, into Spanish.",
			roles: []structs.WorkflowRoleCreateInput{{ClientId: "r1", Title: "Translator", RequiredCredentials: []string{"spanish_translator"}}},
			steps: []structs.WorkflowStepCreateInput{
				step("Translate", "Plain language over literal.", 40, "r1", check("Translation", "Paste it here.")),
			},
			state: pending,
		},
		{
			title: "Leaf blower amnesty", proposer: "rosa", every: "one_time", start: day(15, 9),
			about: "Trade a blower for a rake.", roles: volunteer,
			steps: []structs.WorkflowStepCreateInput{step("Run the table", "Four hours at the market.", 400, "r1", check("How many came in?", ""))},
			state: rejected, votes: map[string]string{"theo": "deny", "priya": "deny", "ada": "approve"},
		},
		{
			title: "Water the street trees", proposer: "rosa", every: "weekly", start: day(-1, 8),
			about: "Fourteen young trees between 7th and 12th. Fifteen gallons each.",
			roles: volunteer, supervisor: "lena",
			steps: []structs.WorkflowStepCreateInput{
				step("Water the route", "Start at 7th and work west.", 45, "r1",
					pick("How do they look?", "The route as a whole.", "Healthy", "A few are struggling", "Something is wrong"),
					picture("The driest one", "So we can keep an eye on it.")),
			},
			state: claimed, workers: []string{"dev"},
		},
		{
			title: "Deliver pantry boxes", proposer: "sam", every: "weekly", start: day(0, 7),
			about: "Nine boxes to nine doors, all within a mile of the pantry.", roles: volunteer,
			steps: []structs.WorkflowStepCreateInput{step("Deliver", "The list is on the clipboard.", 50, "r1", check("Anyone not home?", "Names only."))},
			state: approved,
		},
		{
			title: "Survey the bike racks", proposer: "rosa", every: "one_time", start: day(-3, 9), end: ptr(day(18, 18)),
			about: "Walk four blocks of Valencia, count the racks, and note the broken ones.",
			roles: []structs.WorkflowRoleCreateInput{
				{ClientId: "r1", Title: "Surveyor", RequiredCredentials: []string{"certified_volunteer"}},
				{ClientId: "r2", Title: "Coordinator", RequiredCredentials: []string{"project_coordinator"}},
			},
			steps: []structs.WorkflowStepCreateInput{
				step("Count the racks", "Both sides of the street.", 35, "r1", check("Count", "One number per block."), picture("A broken one", "If there is one.")),
				step("Write it up", "One paragraph for the city.", 25, "r2", check("Summary", "")),
			},
			state: underway, workers: []string{"ben", "ada"},
		},
		{
			title: "Clear the storm drains", proposer: "rosa", every: "one_time", start: day(-9, 8),
			about: "Six drains on Judah, before the first big storm.", roles: volunteer,
			steps: []structs.WorkflowStepCreateInput{step("Clear them", "Leaves go in the green bin.", 55, "r1", picture("After", "The last drain, cleared."))},
			state: completed, workers: []string{"elle"},
		},
		{
			title: "Build two planter boxes", proposer: "rosa", every: "one_time", start: day(-30, 9),
			about: "Cedar, from the plans in the shed.",
			roles: []structs.WorkflowRoleCreateInput{
				{ClientId: "r1", Title: "Carpenter", RequiredCredentials: []string{"certified_volunteer"}},
				{ClientId: "r2", Title: "Gardener", RequiredCredentials: []string{"trained_gardener"}},
			},
			steps: []structs.WorkflowStepCreateInput{
				step("Cut and assemble", "The cut list is taped to the saw.", 90, "r1", picture("Both boxes", "Side by side.")),
				step("Fill and plant", "Soil is under the tarp.", 40, "r2", picture("Planted", "From above.")),
			},
			state: paid, workers: []string{"ada", "dev"},
		},
	} {
		if err := func() error {
			req := &structs.WorkflowCreateRequest{
				Title: w.title, Description: w.about, Recurrence: w.every, StartAt: w.start.Format(time.RFC3339),
				Roles: w.roles, Steps: w.steps,
			}
			if w.end != nil {
				req.EndAt = ptr(w.end.Format(time.RFC3339))
			}
			if w.supervisor != "" {
				req.Supervisor = &structs.WorkflowSupervisorCreateInput{UserId: userID(w.supervisor)}
			}
			made, err := s.app.CreateWorkflow(s.ctx, userID(w.proposer), req, w.start, nil)
			if err != nil {
				return err
			}
			s.counts.workflows++
			for voter, decision := range w.votes {
				if _, err := s.app.RecordWorkflowVote(s.ctx, made.Id, userID(voter), decision, ""); err != nil {
					return err
				}
			}
			switch w.state {
			case pending:
				return nil
			case rejected:
				return s.app.RejectWorkflow(s.ctx, made.Id)
			}
			if err := s.app.ApproveWorkflow(s.ctx, made.Id, userID("mina")); err != nil {
				return err
			}
			for i, key := range w.workers {
				stepID := made.Steps[i].Id
				if _, _, err := s.app.ClaimWorkflowStep(s.ctx, made.Id, stepID, userID(key)); err != nil {
					return fmt.Errorf("claiming step %d: %w", i+1, err)
				}
				if w.state == claimed {
					continue
				}
				if _, err := s.app.StartWorkflowStep(s.ctx, made.Id, stepID, userID(key)); err != nil {
					return fmt.Errorf("starting step %d: %w", i+1, err)
				}
				if w.state == underway && i == len(w.workers)-1 {
					continue
				}
				if err := s.completeStep(made.Id, &made.Steps[i], key); err != nil {
					return fmt.Errorf("completing step %d: %w", i+1, err)
				}
				if w.state != paid {
					continue
				}
				if err := s.app.RecordWorkflowStepPayoutTxHash(s.ctx, made.Id, stepID, txHash(stepID), chainID); err != nil {
					return err
				}
				if _, err := s.app.MarkWorkflowStepPaidOut(s.ctx, made.Id, stepID); err != nil {
					return err
				}
				if err := s.seedPayout(key, db.PayoutSourceWorkflowStep, stepID, float64(w.steps[i].Bounty), w.start.Add(48*time.Hour)); err != nil {
					return err
				}
			}
			if w.state == paid {
				_, err = s.app.FinalizeWorkflowPaidOutIfSettled(s.ctx, made.Id)
			}
			return err
		}(); err != nil {
			return fmt.Errorf("%s: %w", w.title, err)
		}
	}
	return nil
}

// completeStep hands in a step, with an answer or a photo for every item.
func (s *seeder) completeStep(workflow string, step *structs.WorkflowStep, worker string) error {
	var answers []structs.WorkflowStepItemResponse
	for _, item := range step.WorkItems {
		answer := structs.WorkflowStepItemResponse{ItemId: item.Id}
		if item.RequiresPhoto {
			taken, err := s.app.CreateWorkflowStepPhotoUpload(s.ctx, workflow, step.Id, item.Id, userID(worker),
				"photo.jpg", "image/jpeg", photo(step.Title+": "+item.Title, 1000, 1000))
			if err != nil {
				return err
			}
			answer.PhotoIDs = []string{taken.Id}
		}
		if item.RequiresWrittenResponse {
			answer.WrittenResponse = ptr("All done. Nothing unusual.")
		}
		if item.RequiresDropdown {
			answer.DropdownValue = ptr(item.DropdownOptions[0].Value)
		}
		answers = append(answers, answer)
	}
	_, err := s.app.CompleteWorkflowStep(s.ctx, workflow, step.Id, userID(worker), false, nil, answers)
	return err
}

// seedPayout writes a payment that has gone through.
func (s *seeder) seedPayout(key, source, ref string, sfluv float64, at time.Time) error {
	return s.exec(`
		INSERT INTO payout_ledger (
			idempotency_key, user_id, recipient_address, chain_id, tax_year, paid_tax_year, source, source_ref,
			amount_base, state, paid_at, tx_hash, tx_chain_id, attempts, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $5, $6, $7, $8::numeric, 'paid', $9, $10, $4, 1, $9, $9);
	`, "mock:"+source+":"+ref, userID(key), address(key), chainID, at.In(pacific).Year(), source, ref,
		baseUnits(sfluv), at, txHash(ref))
}

func baseUnits(sfluv float64) string {
	return new(big.Int).SetInt64(int64(sfluv * 1e6)).String()
}

// seedEarnings puts three people at the tax tiers: past the notice, past the
// warning, and over the limit with the last payment held for a W-9.
func (s *seeder) seedEarnings() error {
	now := time.Now().In(pacific)
	earlier := func(i int) time.Time { // this year, even in January
		at := now.AddDate(0, 0, -7*(i+1))
		if at.Year() != now.Year() {
			return time.Date(now.Year(), 1, 1, 0, 0, i+1, 0, pacific)
		}
		return at
	}
	for key, amounts := range map[string][]float64{
		"carla": {120, 150, 150},
		"ben":   {180, 180, 170},
		"dev":   {200, 200, 190},
	} {
		for i, amount := range amounts {
			if err := s.seedPayout(key, db.PayoutSourceAdminManual, fmt.Sprintf("%s-%d", key, i+1), amount, earlier(i)); err != nil {
				return err
			}
		}
	}
	held := now.Add(-26 * time.Hour)
	if held.Year() != now.Year() {
		held = now
	}
	if err := s.exec(`
		INSERT INTO payout_ledger (
			idempotency_key, user_id, recipient_address, chain_id, tax_year, source, source_ref,
			amount_base, state, escrowed_at, created_at, updated_at
		) VALUES ('mock:held', $1, $2, $3, $4, 'admin_manual', 'dev-held', $5::numeric, 'escrowed', $6, $6, $6);
	`, userID("dev"), address("dev"), chainID, now.Year(), baseUnits(60), held); err != nil {
		return err
	}
	// Ada filed last month.
	return s.exec(`
		INSERT INTO w9_filings (user_id, tax_year, status, provider, threshold_crossed_at, requested_at, completed_at, tin_type, tin_match)
		VALUES ($1, $2, 'manually_cleared', 'mock', $3, $3, $3, '', '');
	`, userID("ada"), now.Year(), earlier(3))
}
