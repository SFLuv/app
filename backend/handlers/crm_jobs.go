package handlers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SFLuv/app/backend/crmmail"
	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/logger"
	"github.com/SFLuv/app/backend/structs"
)

// The CRM's background work, run by the jobs leader only:
//   - task reminders, every minute;
//   - linked threads kept current with new replies, every ten minutes;
//   - mail linked automatically for people who turned that on, every ten
//     minutes.
//
// Each step claims its rows before acting (reminders are marked sent in the
// same statement that reads them), so a restart or a second leader can't send
// a reminder twice.

// StartCRMJobs runs the CRM jobs until ctx ends.
func StartCRMJobs(ctx context.Context, a *AppService, appLogger *logger.LogCloser) {
	go func() {
		minute := time.NewTicker(time.Minute)
		mail := time.NewTicker(10 * time.Minute)
		defer minute.Stop()
		defer mail.Stop()
		// The first mail pass waits a couple of minutes, so boot isn't spent
		// calling Gmail.
		first := time.After(2 * time.Minute)
		for {
			select {
			case <-ctx.Done():
				return
			case <-minute.C:
				a.crmSendReminders(ctx)
			case <-first:
				a.crmGooglePass(ctx)
			case <-mail.C:
				a.crmGooglePass(ctx)
			}
		}
	}()
	// Mass email has its own loop: a send can take minutes, and reminders
	// shouldn't wait on it. Ten seconds, so "send in 10 seconds" is close to
	// true; a send a restart cut short resumes on the first pass.
	go func() {
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				a.crmRunMassEmails(ctx)
			}
		}
	}()
}

// crmGooglePass is the ten-minute pass over everyone's Google connections:
// replies on linked threads, mail to link automatically, replies to and
// changes in meetings' calendar events, and Google Contacts for the people
// who sync them.
func (a *AppService) crmGooglePass(ctx context.Context) {
	a.crmFollowThreads(ctx)
	a.crmAutoLinkMail(ctx)
	a.crmFollowCalendars(ctx)
	a.crmSyncAllContacts(ctx)
}

func (a *AppService) crmSendReminders(ctx context.Context) {
	reminders, err := a.db.CRMClaimDueReminders(ctx, 100)
	if err != nil {
		a.logger.Logf("crm: error reading due reminders: %s", err)
		return
	}
	for _, r := range reminders {
		path := "/crm/tasks"
		if r.RecordKind != "" && r.RecordId > 0 {
			path = crmPath(r.RecordKind, r.RecordId)
		}
		body := ""
		if r.DueAt != nil {
			body = "Due " + r.DueAt.In(crmLA()).Format("Mon Jan 2, 3:04 PM")
		}
		a.crmNotify(ctx, r.AssigneeId, "crm.task_reminder", "Reminder: "+r.Title, body, path)
	}
}

func crmLA() *time.Location {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		return time.UTC
	}
	return loc
}

// crmFollowThreads adds new replies to linked threads.
func (a *AppService) crmFollowThreads(ctx context.Context) {
	if _, _, err := crmMailReady(); err != nil {
		return
	}
	followed, err := a.db.CRMMailThreadsToFollow(ctx, 200)
	if err != nil {
		a.logger.Logf("crm mail: error listing linked threads: %s", err)
		return
	}
	clients := map[int64]*crmmail.Client{}
	accounts := map[int64]*db.CRMMailAccount{}
	broken := map[int64]bool{}
	for _, f := range followed {
		if ctx.Err() != nil {
			return
		}
		if broken[f.AccountId] {
			continue
		}
		client, ok := clients[f.AccountId]
		if !ok {
			account, err := a.db.CRMMailAccount(ctx, f.AccountId, "")
			if err != nil {
				broken[f.AccountId] = true
				continue
			}
			// Someone who lost mail in the CRM (or left) stops having their
			// mailbox read for it, even though their grant still works.
			if owner, err := a.ResolveCRMAccess(ctx, account.UserId); err != nil || !owner.Permissions.Mail {
				broken[f.AccountId] = true
				continue
			}
			client, err = a.crmMailClient(ctx, account)
			if err != nil {
				broken[f.AccountId] = true
				continue
			}
			clients[f.AccountId], accounts[f.AccountId] = client, account
		}
		minimal, err := client.GetThread(ctx, f.GmailThreadId, "minimal", nil)
		if err != nil {
			if errors.Is(err, crmmail.ErrRateLimited) || errors.Is(err, crmmail.ErrNeedsAuth) {
				broken[f.AccountId] = true
			}
			// Gone from Gmail (deleted): the saved copy stays as it is.
			_, _ = a.db.CRMMailAddMessages(ctx, f.ThreadId, nil, nil)
			continue
		}
		fresh := false
		for _, m := range minimal.Messages {
			if !f.Known[m.Id] {
				fresh = true
				break
			}
		}
		if !fresh {
			_, _ = a.db.CRMMailAddMessages(ctx, f.ThreadId, nil, nil)
			continue
		}
		full, err := client.GetThread(ctx, f.GmailThreadId, "full", nil)
		if err != nil {
			continue
		}
		in := crmThreadInput(accounts[f.AccountId], full)
		if _, err := a.db.CRMMailAddMessages(ctx, f.ThreadId, in.Participants, in.Messages); err != nil {
			a.logger.Logf("crm mail: error saving new replies on thread %d: %s", f.ThreadId, err)
		}
	}
}

// crmAutoLinkMail links recent mail with known contacts for the people who
// asked for it: threads from the last two days whose participants include a
// contact they can edit.
func (a *AppService) crmAutoLinkMail(ctx context.Context) {
	if _, _, err := crmMailReady(); err != nil {
		return
	}
	accounts, err := a.db.CRMAutoLinkAccounts(ctx)
	if err != nil {
		a.logger.Logf("crm mail: error listing auto-link accounts: %s", err)
		return
	}
	for _, account := range accounts {
		if ctx.Err() != nil {
			return
		}
		if err := a.crmAutoLinkAccount(ctx, account); err != nil {
			a.logger.Logf("crm mail: auto-link for account %d: %s", account.Id, err)
		}
		_ = a.db.CRMMailMarkSynced(ctx, account.Id)
	}
}

func (a *AppService) crmAutoLinkAccount(ctx context.Context, account *db.CRMMailAccount) error {
	access, err := a.ResolveCRMAccess(ctx, account.UserId)
	if err != nil {
		return err
	}
	if !access.Permissions.Mail || !access.Permissions.Edit {
		return nil
	}
	v := access.Viewer()
	client, err := a.crmMailClient(ctx, account)
	if err != nil {
		return err
	}
	list, err := client.ListThreads(ctx, nil, "newer_than:2d -in:draft -in:chats -in:spam -in:trash", "", 50)
	if err != nil {
		return err
	}
	ids := []string{}
	for _, t := range list.Threads {
		ids = append(ids, t.Id)
	}
	threads := crmFetchThreads(ctx, client, ids)
	links, _, err := a.db.CRMMailLinksFor(ctx, v, account.Id, ids)
	if err != nil {
		return err
	}
	dismissed, err := a.db.CRMMailDismissed(ctx, account.Id, ids)
	if err != nil {
		return err
	}
	for _, t := range threads {
		if t == nil || len(t.Messages) == 0 {
			continue
		}
		item := summarize(account, t)
		contacts, err := a.db.CRMMailContactsFor(ctx, v, item.emails, structs.CRMLevelEdit)
		if err != nil {
			return err
		}
		already := map[int64]bool{}
		for id := range dismissed[t.Id] {
			already[id] = true
		}
		for _, l := range links[t.Id] {
			if l.Kind == structs.CRMKindContact {
				already[l.Id] = true
			}
		}
		records := []structs.CRMRecordRef{}
		for _, e := range item.emails {
			for _, c := range contacts[e] {
				if !already[c.Id] {
					already[c.Id] = true
					records = append(records, structs.CRMRecordRef{Kind: structs.CRMKindContact, Id: c.Id})
				}
			}
		}
		if len(records) == 0 {
			continue
		}
		if _, err := a.crmLinkGmailThread(ctx, v, account, client, t.Id, records); err != nil {
			return fmt.Errorf("linking thread %s: %w", t.Id, err)
		}
	}
	return nil
}
