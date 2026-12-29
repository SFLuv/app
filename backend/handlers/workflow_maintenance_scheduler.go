package handlers

import (
	"context"
	"strings"
	"time"
)

// WorkflowMaintenanceScheduler runs the workflow upkeep that used to happen
// only as a side effect of user traffic.
//
// Recurrence catch-up, stale payout lock recovery, payout reconciliation, and
// paid_out finalization were all triggered opportunistically from user-facing
// handlers. That had two failure modes seen in production:
//
//  1. The work ran on the requesting client's context, so a user navigating
//     away cancelled maintenance that belongs to everyone.
//  2. When nobody hit the right endpoint, the work simply never ran — recurring
//     series stopped advancing, and payouts whose confirmation wait had timed
//     out stayed "completed" forever even though the transfer had settled
//     on-chain, because reconciliation only existed behind a manual retry.
//
// Running it on a timer makes the system self-healing: correctness no longer
// depends on which pages users happen to open.
type WorkflowMaintenanceScheduler struct {
	app      *AppService
	interval time.Duration
}

const (
	defaultWorkflowMaintenanceInterval = 5 * time.Minute
	workflowMaintenanceSweepLimit      = 200
	workflowReconcileSweepTimeout      = 10 * time.Minute
)

func NewWorkflowMaintenanceScheduler(app *AppService, interval time.Duration) *WorkflowMaintenanceScheduler {
	if interval <= 0 {
		interval = defaultWorkflowMaintenanceInterval
	}
	return &WorkflowMaintenanceScheduler{app: app, interval: interval}
}

func (s *WorkflowMaintenanceScheduler) Start(ctx context.Context) {
	if s == nil || s.app == nil {
		return
	}

	go func() {
		// Run once shortly after boot so a restart repairs anything that was
		// interrupted mid-payout, rather than waiting a full interval.
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()

		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			s.RunOnce(ctx)
		}

		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.RunOnce(ctx)
			}
		}
	}()
}

// RunOnce performs a single maintenance pass. Exported so it can be invoked
// directly (tests, an admin-triggered repair) without waiting for the timer.
func (s *WorkflowMaintenanceScheduler) RunOnce(ctx context.Context) {
	if s == nil || s.app == nil {
		return
	}
	if ctx.Err() != nil {
		return
	}

	// Each step finishes once it has started, whatever happens to ctx. Checking
	// between them is what lets a shutdown wait for one step and not for ten.
	for _, step := range []func(context.Context){
		s.settleKeyRotations,
		s.backfillClaimedRoleStepAssignments,
		func(context.Context) {
			s.app.runWorkflowAvailabilityMaintenance("scheduled workflow maintenance")
		},
		s.resolveUnconfirmedPayouts,
		s.reconcileUnsettledPayouts,
		s.finalizeSettledWorkflows,
		s.finalizeElapsedPartialWorkflows,
		s.expireUnclaimedWorkflows,
		s.pruneResolvedNotificationReads,
		s.runVolunteerMaintenance,
		s.runTaxMaintenance,
	} {
		if ctx.Err() != nil {
			return
		}
		step(ctx)
	}
}

// runTaxMaintenance is the half of the W9 system that is driven by time rather
// than by a request: it asks the vendor about outstanding filings, releases
// anything completed, ends escrow windows that have run out, repairs holds that
// should already have been released, and sends the reminders.
//
// It lives on this timer rather than its own because the semantics match — this
// scheduler already exists to finish work that was interrupted, and it starts
// shortly after boot for exactly that reason.
//
// Without it none of that happens at all: money would be held indefinitely with
// no nudge, no expiry, and no recovery from a dropped webhook.
func (s *WorkflowMaintenanceScheduler) runTaxMaintenance(parent context.Context) {
	if s.app == nil || s.app.payouts == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), workflowReconcileSweepTimeout)
	defer cancel()

	s.app.payouts.RunW9Maintenance(ctx)
}

// runVolunteerMaintenance advances volunteer series whose latest occurrence has
// ended, mints codes for any created underfunded once the faucet can cover
// them, sends due event reminders, releases spots held by portal signups that
// were never confirmed, and clears cover photos staged for an event that was
// never submitted.
func (s *WorkflowMaintenanceScheduler) runVolunteerMaintenance(parent context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), workflowReconcileSweepTimeout)
	defer cancel()

	s.app.GenerateRecurringVolunteerEvents(ctx)
	s.app.SendDueVolunteerReminders(ctx)
	s.app.ExpireUnconfirmedSignups(ctx)
	s.app.ExpireStagedEventPhotos(ctx)
}

// pruneResolvedNotificationReads drops seen-markers whose notification has been
// resolved, so the table tracks only live notifications.
func (s *WorkflowMaintenanceScheduler) pruneResolvedNotificationReads(parent context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), workflowMaintenanceTimeout)
	defer cancel()

	if _, err := s.app.db.PruneResolvedImproverNotificationReads(ctx); err != nil {
		s.app.logger.Logf("error pruning resolved improver notification reads: %s", err)
	}
}

// settleKeyRotations finishes key rotations that landed after we stopped
// watching. First in the pass: until one is settled, nothing that account signs
// is accepted, payouts included.
func (s *WorkflowMaintenanceScheduler) settleKeyRotations(parent context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), workflowMaintenanceTimeout)
	defer cancel()

	s.app.protocolSvc.SettleRotations(ctx)
}

// resolveUnconfirmedPayouts settles faucet payouts whose confirmation was
// lost, from the chain. See payout_confirmation_sweep.go.
func (s *WorkflowMaintenanceScheduler) resolveUnconfirmedPayouts(parent context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), workflowReconcileSweepTimeout)
	defer cancel()

	s.app.ResolveUnconfirmedPayouts(ctx)
}

// reconcileUnsettledPayouts verifies on-chain the payouts that recorded a
// transaction hash but never settled, and advances the ones that actually
// succeeded. This is the sweep that clears "completed but not paid out" steps
// without anyone pressing retry.
func (s *WorkflowMaintenanceScheduler) reconcileUnsettledPayouts(parent context.Context) {
	app := s.app
	if app.bot == nil || app.bot.bot == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), workflowReconcileSweepTimeout)
	defer cancel()

	targets, err := app.db.GetUnsettledWorkflowPayoutsWithTxHash(ctx, workflowMaintenanceSweepLimit)
	if err != nil {
		app.logger.Logf("error loading unsettled workflow payouts for reconciliation: %s", err)
		return
	}

	reconciledCount := 0
	pendingCount := 0
	for _, target := range targets {
		if ctx.Err() != nil {
			return
		}

		var reconciled, pending bool
		var reconcileErr error
		if target.IsManager {
			reconciled, pending, reconcileErr = app.reconcileWorkflowManagerPayoutByHash(ctx, target.WorkflowId, target.ImproverId)
		} else {
			reconciled, pending, reconcileErr = app.reconcileWorkflowStepPayoutByHash(ctx, target.WorkflowId, target.StepId, target.ImproverId)
		}

		if reconcileErr != nil {
			app.logger.Logf(
				"error reconciling workflow payout (workflow %s step %q manager %t): %s",
				target.WorkflowId, target.StepId, target.IsManager, reconcileErr,
			)
			continue
		}
		if reconciled {
			reconciledCount++
		}
		if pending {
			pendingCount++
		}
	}

	if reconciledCount > 0 || pendingCount > 0 {
		app.logger.Logf(
			"workflow payout reconciliation sweep: checked=%d reconciled=%d still_pending=%d",
			len(targets), reconciledCount, pendingCount,
		)
	}
}

// finalizeSettledWorkflows advances completed workflows to paid_out once every
// step and manager payout has settled. Reconciliation above can settle the last
// outstanding payout, so this runs immediately after it.
func (s *WorkflowMaintenanceScheduler) finalizeSettledWorkflows(parent context.Context) {
	app := s.app

	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), workflowMaintenanceTimeout)
	defer cancel()

	workflowIDs, err := app.db.GetWorkflowIDsAwaitingPayoutSettlement(ctx, workflowMaintenanceSweepLimit)
	if err != nil {
		app.logger.Logf("error loading workflows awaiting payout settlement: %s", err)
		return
	}

	settledCount := 0
	for _, workflowID := range workflowIDs {
		if ctx.Err() != nil {
			return
		}
		settled, err := app.db.FinalizeWorkflowPaidOutIfSettled(ctx, workflowID)
		if err != nil {
			app.logger.Logf("error finalizing workflow %s during maintenance sweep: %s", workflowID, err)
			continue
		}
		if settled {
			settledCount++
		}
	}

	if settledCount > 0 {
		app.logger.Logf("workflow finalization sweep: finalized %d workflow(s) to paid_out", settledCount)
	}
}

// finalizeElapsedPartialWorkflows closes out workflows whose window has passed
// with a step nobody ever started.
//
// Runs on the same timer as the rest, which means it also runs shortly after
// boot — that is the sweep that retags the ones already stranded and generates
// the recurrence occurrences their stall swallowed. It will not touch a workflow
// with a completed step still awaiting payout: that is money owed, and the
// reason is logged rather than passed over silently.
func (s *WorkflowMaintenanceScheduler) finalizeElapsedPartialWorkflows(parent context.Context) {
	app := s.app

	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), workflowMaintenanceTimeout)
	defer cancel()

	workflowIDs, err := app.db.GetWorkflowIDsPossiblyElapsed(ctx, workflowMaintenanceSweepLimit)
	if err != nil {
		app.logger.Logf("error loading workflows possibly past their window: %s", err)
		return
	}

	finalized := 0
	blocked := 0
	for _, workflowID := range workflowIDs {
		if ctx.Err() != nil {
			return
		}
		done, reason, err := app.db.FinalizeWorkflowPartiallyIfElapsed(ctx, workflowID)
		if err != nil {
			app.logger.Logf("error finalizing elapsed workflow %s: %s", workflowID, err)
			continue
		}
		if done {
			finalized++
			app.logger.Logf("workflow %s finalized as partially completed (%s)", workflowID, reason)
			continue
		}
		// Only the money case is worth a line each; "still open" is the normal
		// state of most candidates and would drown the log.
		if strings.Contains(reason, "awaiting payout") {
			blocked++
			app.logger.Logf("workflow %s is past its window but NOT finalized: %s", workflowID, reason)
		}
	}

	if finalized > 0 || blocked > 0 {
		app.logger.Logf(
			"elapsed-workflow sweep: checked=%d finalized=%d blocked_on_payout=%d",
			len(workflowIDs), finalized, blocked,
		)
	}
}

// backfillClaimedRoleStepAssignments keeps a claimed role's steps assigned to
// whoever claimed it.
//
// ClaimWorkflowStep assigns every step of the role — but only those that exist
// and are unassigned at the moment of the claim. Anything that adds a step
// afterwards, or that generates an occurrence whose role is claimed later,
// leaves a step unassigned with the role already taken, and nothing put it
// right. The improver then holds the role, finishes step 1, and step 2 of the
// same role sits unassigned and unfinishable.
//
// Runs before the availability pass so a step that is about to be offered is
// offered to the person who owns it.
func (s *WorkflowMaintenanceScheduler) backfillClaimedRoleStepAssignments(parent context.Context) {
	app := s.app

	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), workflowMaintenanceTimeout)
	defer cancel()

	assigned, err := app.db.BackfillClaimedRoleStepAssignments(ctx)
	if err != nil {
		app.logger.Logf("error backfilling claimed role step assignments: %s", err)
		return
	}
	if assigned > 0 {
		app.logger.Logf(
			"claimed-role assignment backfill: %d step(s) assigned to the improver already holding their role",
			assigned,
		)
	}
}
