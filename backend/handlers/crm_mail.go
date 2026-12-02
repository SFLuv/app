package handlers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SFLuv/app/backend/crmmail"
	"github.com/SFLuv/app/backend/db"
	"github.com/SFLuv/app/backend/structs"
	"github.com/go-chi/chi/v5"
)

// Gmail in the CRM.
//
// Each person connects their own sfluv.org accounts. Their mailbox is read
// live with their own token and never stored; a thread is copied into the
// CRM only when someone links it to a record, and from then on anyone who
// can see the record can read it. Every route here needs crm.mail, which a
// warp never carries: an admin working as somebody can't open their mailbox
// or send as them.

// crmMailReady says whether Gmail can be connected on this server.
func crmMailReady() (crmmail.Config, []byte, error) {
	cfg, err := crmmail.ConfigFromEnv()
	if err != nil {
		return cfg, nil, err
	}
	key, err := crmmail.Key()
	if err != nil {
		return cfg, nil, err
	}
	return cfg, key, nil
}

// crmMailFail writes a Gmail error as the status it means.
func (a *AppService) crmMailFail(w http.ResponseWriter, account *db.CRMMailAccount, err error) {
	var api *crmmail.APIError
	switch {
	case errors.Is(err, crmmail.ErrNeedsAuth):
		http.Error(w, "this Gmail account needs to be connected again", http.StatusConflict)
	case errors.Is(err, crmmail.ErrRateLimited):
		http.Error(w, err.Error(), http.StatusTooManyRequests)
	case errors.As(err, &api) && api.Status == http.StatusNotFound:
		http.Error(w, "Gmail doesn't have that any more", http.StatusNotFound)
	case errors.As(err, &api) && api.Status == http.StatusBadRequest:
		http.Error(w, "Gmail refused it: "+api.Message, http.StatusUnprocessableEntity)
	default:
		a.crmFail(w, err)
	}
}

// crmMailClient opens a Gmail client for one account, refreshing its access
// token when it is about to lapse. An account whose grant is gone is marked
// so, and the person is asked to connect it again.
func (a *AppService) crmMailClient(ctx context.Context, account *db.CRMMailAccount) (*crmmail.Client, error) {
	cfg, key, err := crmMailReady()
	if err != nil {
		return nil, err
	}
	if account.Status == "needs_auth" {
		return nil, crmmail.ErrNeedsAuth
	}
	if account.AccessSealed != "" && account.AccessExpiresAt != nil && time.Until(*account.AccessExpiresAt) > time.Minute {
		access, err := crmmail.Open(key, db.CRMMailAAD(account.UserId, account.GoogleSub, "access"), account.AccessSealed)
		if err == nil && access != "" {
			return crmmail.NewClient(access), nil
		}
	}
	refresh, err := crmmail.Open(key, db.CRMMailAAD(account.UserId, account.GoogleSub, "refresh"), account.RefreshSealed)
	if err != nil {
		return nil, err
	}
	token, err := cfg.Refresh(ctx, refresh)
	if errors.Is(err, crmmail.ErrNeedsAuth) {
		_ = a.db.CRMMailSetStatus(ctx, account.Id, "needs_auth", "Google no longer accepts this connection")
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	sealed, err := crmmail.Seal(key, db.CRMMailAAD(account.UserId, account.GoogleSub, "access"), token.AccessToken)
	if err != nil {
		return nil, err
	}
	expires := token.Expiry()
	if err := a.db.CRMMailSaveAccess(ctx, account.Id, sealed, expires); err != nil {
		a.logger.Logf("crm mail: error saving a refreshed token: %s", err)
	}
	account.AccessSealed, account.AccessExpiresAt = sealed, &expires
	return crmmail.NewClient(token.AccessToken), nil
}

// crmMailAccountFor loads one of the caller's accounts from {account}.
func (a *AppService) crmMailAccountFor(w http.ResponseWriter, r *http.Request, access *CRMAccess) (*db.CRMMailAccount, *crmmail.Client, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "account"), 10, 64)
	if err != nil {
		http.Error(w, "no such account", http.StatusNotFound)
		return nil, nil, false
	}
	account, err := a.db.CRMMailAccount(r.Context(), id, access.UserId)
	if err != nil {
		a.crmFail(w, err)
		return nil, nil, false
	}
	client, err := a.crmMailClient(r.Context(), account)
	if err != nil {
		a.crmMailFail(w, account, err)
		return nil, nil, false
	}
	return account, client, true
}

// ── Accounts ─────────────────────────────────────────────────────────────────

// ListCRMMailAccounts is the caller's connected accounts, and whether this
// server can connect any.
func (a *AppService) ListCRMMailAccounts(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	cfg, _, readyErr := crmMailReady()
	accounts, err := a.db.CRMMailAccounts(r.Context(), access.UserId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	out := map[string]any{"accounts": accounts, "configured": readyErr == nil, "domain": cfg.AllowedDomain}
	if readyErr != nil {
		out["setup_problem"] = readyErr.Error()
	}
	// On a local stack with the mock on, the screens say so and link to its
	// controls, so nobody mistakes the fixtures for a real mailbox.
	if mock := crmmail.MockURL(); mock != "" {
		out["mock_url"] = mock + "/"
	}
	writeJSON(w, http.StatusOK, out)
}

// ConnectCRMMail starts a Google sign-in and returns where to send the person.
func (a *AppService) ConnectCRMMail(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	cfg, key, err := crmMailReady()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	var req struct {
		ReturnTo  string `json:"return_to"`
		LoginHint string `json:"login_hint"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req)
	// Only paths inside the CRM, so the callback can't be made to send
	// someone anywhere else.
	if !strings.HasPrefix(req.ReturnTo, "/crm") || strings.Contains(req.ReturnTo, "//") {
		req.ReturnTo = "/crm/settings?section=mail"
	}
	state, hash, err := crmmail.NewState()
	if err != nil {
		a.crmFail(w, err)
		return
	}
	verifier, challenge, err := crmmail.NewVerifier()
	if err != nil {
		a.crmFail(w, err)
		return
	}
	sealed, err := crmmail.Seal(key, "crm_mail_oauth_states:"+hash, verifier)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	if err := a.db.CRMMailCreateState(r.Context(), hash, access.UserId, sealed, req.ReturnTo); err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"authorize_url": cfg.AuthorizeURL(state, challenge, strings.TrimSpace(req.LoginHint))})
}

// FinishCRMMailConnect completes a Google sign-in. Google sends the person
// back to a CRM page in the web app, which posts the code and state here
// with their own session. The state only works for the person who started
// the sign-in: a link handed to someone else can't put their mailbox on the
// first person's CRM, because it finishes in the other person's session and
// is refused.
func (a *AppService) FinishCRMMailConnect(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var req struct {
		Code  string `json:"code"`
		State string `json:"state"`
		Error string `json:"error"`
	}
	if !crmDecode(w, r, 8<<10, &req) {
		return
	}
	fail := func(status int, returnTo, msg string) {
		writeJSON(w, status, map[string]string{"error": msg, "return_to": returnTo})
	}
	if strings.TrimSpace(req.State) == "" {
		fail(http.StatusBadRequest, "", "The sign-in didn't come back with what it needed. Try again.")
		return
	}
	ctx := r.Context()
	hash := crmmail.HashState(req.State)
	userId, verifierSealed, returnTo, err := a.db.CRMMailTakeState(ctx, hash)
	if err != nil {
		fail(http.StatusBadRequest, "", "That sign-in expired. Try connecting again.")
		return
	}
	if userId != access.UserId {
		a.logger.Logf("crm mail: %s tried to finish a sign-in started by %s", access.UserId, userId)
		fail(http.StatusForbidden, "", "This sign-in was started by someone else. Connect Gmail from your own CRM settings.")
		return
	}
	if req.Error != "" {
		msg := "Google didn't grant access."
		if req.Error == "access_denied" {
			msg = "You didn't allow access, so nothing was connected."
		}
		fail(http.StatusBadRequest, returnTo, msg)
		return
	}
	cfg, key, err := crmMailReady()
	if err != nil {
		fail(http.StatusServiceUnavailable, returnTo, "Gmail isn't set up on this server.")
		return
	}
	verifier, err := crmmail.Open(key, "crm_mail_oauth_states:"+hash, verifierSealed)
	if err != nil {
		fail(http.StatusBadRequest, returnTo, "That sign-in couldn't be checked. Try again.")
		return
	}
	token, err := cfg.Exchange(ctx, req.Code, verifier)
	if err != nil {
		a.logger.Logf("crm mail: token exchange failed for %s: %s", userId, err)
		fail(http.StatusBadGateway, returnTo, "Google didn't finish the sign-in. Try again.")
		return
	}
	identity, err := crmmail.UserInfo(ctx, token.AccessToken)
	if err != nil || !cfg.Allowed(identity) {
		_ = crmmail.Revoke(ctx, token.RefreshToken)
		fail(http.StatusForbidden, returnTo, fmt.Sprintf("Only %s Gmail accounts can be connected.", cfg.AllowedDomain))
		return
	}
	if !strings.Contains(token.Scope, "gmail.modify") {
		_ = crmmail.Revoke(ctx, token.RefreshToken)
		fail(http.StatusForbidden, returnTo, "Gmail access wasn't granted. Connect again and allow it.")
		return
	}
	if token.RefreshToken == "" {
		fail(http.StatusBadGateway, returnTo, "Google didn't issue a lasting connection. Try connecting again.")
		return
	}
	refreshSealed, err := crmmail.Seal(key, db.CRMMailAAD(userId, identity.Sub, "refresh"), token.RefreshToken)
	if err != nil {
		fail(http.StatusInternalServerError, returnTo, "The connection couldn't be saved.")
		return
	}
	accessSealed, err := crmmail.Seal(key, db.CRMMailAAD(userId, identity.Sub, "access"), token.AccessToken)
	if err != nil {
		fail(http.StatusInternalServerError, returnTo, "The connection couldn't be saved.")
		return
	}
	if _, err := a.db.CRMMailUpsertAccount(ctx, access.OrganizationId, userId, identity.Email, identity.Sub, refreshSealed, accessSealed, token.Expiry(), token.Scope); err != nil {
		a.logger.Logf("crm mail: error saving account for %s: %s", userId, err)
		fail(http.StatusInternalServerError, returnTo, "The connection couldn't be saved.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"email": identity.Email, "return_to": returnTo})
}

// DisconnectCRMMail removes an account and revokes its grant at Google.
// Threads already linked from it stay on their records.
func (a *AppService) DisconnectCRMMail(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "account"), 10, 64)
	if err != nil {
		http.Error(w, "no such account", http.StatusNotFound)
		return
	}
	account, err := a.db.CRMMailDeleteAccount(r.Context(), id, access.UserId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	if _, key, err := crmMailReady(); err == nil {
		if refresh, err := crmmail.Open(key, db.CRMMailAAD(account.UserId, account.GoogleSub, "refresh"), account.RefreshSealed); err == nil {
			if err := crmmail.Revoke(r.Context(), refresh); err != nil {
				a.logger.Logf("crm mail: revoking %d at Google failed: %s", account.Id, err)
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// CRMMailSendAs lists the addresses an account can send as.
func (a *AppService) CRMMailSendAs(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	account, client, ok := a.crmMailAccountFor(w, r, access)
	if !ok {
		return
	}
	list, err := client.SendAsAddresses(r.Context())
	if err != nil {
		// The alias list is a convenience; the account's own address works.
		list = []crmmail.SendAs{{Email: account.Email, IsPrimary: true, IsDefault: true}}
	}
	writeJSON(w, http.StatusOK, list)
}

// ── Reading mail ─────────────────────────────────────────────────────────────

// crmMailListItem is one thread in the inbox list.
type crmMailListItem struct {
	AccountId    int64                  `json:"account_id"`
	AccountEmail string                 `json:"account_email"`
	ThreadId     string                 `json:"thread_id"`
	Subject      string                 `json:"subject"`
	From         string                 `json:"from"`
	Participants []string               `json:"participants"`
	Snippet      string                 `json:"snippet"`
	Date         time.Time              `json:"date"`
	Unread       bool                   `json:"unread"`
	Starred      bool                   `json:"starred"`
	MessageCount int                    `json:"message_count"`
	Labels       []string               `json:"labels"`
	Linked       []structs.CRMRecordRef `json:"linked"`
	Suggested    []structs.CRMRecordRef `json:"suggested"`
	emails       []string
}

var crmMailFolders = map[string][]string{
	"inbox":     {"INBOX"},
	"starred":   {"STARRED"},
	"important": {"IMPORTANT"},
	"sent":      {"SENT"},
	"drafts":    {"DRAFT"},
	"spam":      {"SPAM"},
	"trash":     {"TRASH"},
	"all":       {},
}

// crmMailLabelFolder is a folder naming one of the person's own Gmail labels,
// "label:<name>". Labels are matched by name, so the combined inbox shows a
// label across every account that has one by that name.
const crmMailLabelFolder = "label:"

// crmMailQueryFilters are the quick filters that are Gmail searches.
var crmMailQueryFilters = map[string]string{
	"unread":      "is:unread",
	"starred":     "is:starred",
	"attachments": "has:attachment",
}

// crmMailRecordFilters are the quick filters on what the CRM knows about a
// thread, applied after Gmail answers.
var crmMailRecordFilters = map[string]bool{"linked": true, "unlinked": true, "suggested": true}

// summarize turns a thread read with format=metadata into a list row.
func summarize(account *db.CRMMailAccount, t *crmmail.Thread) crmMailListItem {
	item := crmMailListItem{AccountId: account.Id, AccountEmail: account.Email, ThreadId: t.Id, MessageCount: len(t.Messages),
		Linked: []structs.CRMRecordRef{}, Suggested: []structs.CRMRecordRef{}, Labels: []string{}, Participants: []string{}}
	seen := map[string]bool{}
	names := []string{}
	labels := map[string]bool{}
	for i := range t.Messages {
		p := crmmail.Parse(&t.Messages[i])
		if i == 0 {
			item.Subject = p.Subject
		}
		item.Snippet = p.Snippet
		item.Date = p.Date
		item.From = crmmail.NameOf(p.From)
		for _, l := range p.Labels {
			labels[l] = true
		}
		for _, addr := range append(append([]string{p.From}, p.To...), p.Cc...) {
			email := crmmail.EmailOf(addr)
			if email == "" || seen[email] {
				continue
			}
			seen[email] = true
			if email != account.Email {
				item.emails = append(item.emails, email)
				names = append(names, crmmail.NameOf(addr))
			}
		}
	}
	item.Participants = names
	item.Unread = labels["UNREAD"]
	item.Starred = labels["STARRED"]
	for l := range labels {
		item.Labels = append(item.Labels, l)
	}
	sort.Strings(item.Labels)
	return item
}

// crmFetchThreads reads metadata for many threads at once, eight at a time.
func crmFetchThreads(ctx context.Context, client *crmmail.Client, ids []string) []*crmmail.Thread {
	out := make([]*crmmail.Thread, len(ids))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			t, err := client.GetThread(ctx, id, "metadata", []string{"From", "To", "Cc", "Subject", "Date"})
			if err == nil {
				out[i] = t
			}
		}(i, id)
	}
	wg.Wait()
	return out
}

// ListCRMMailThreads is one page of the inbox: one account's, or every
// account's merged newest first. `page` carries each account's own page token.
func (a *AppService) ListCRMMailThreads(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	folder := q.Get("folder")
	labelName := ""
	labels, ok := crmMailFolders[folder]
	if strings.HasPrefix(folder, crmMailLabelFolder) {
		labelName = strings.TrimSpace(strings.TrimPrefix(folder, crmMailLabelFolder))
		ok = labelName != ""
	}
	if !ok {
		labels = crmMailFolders["inbox"]
	}
	// Quick filters: the Gmail ones join the search, the CRM ones are
	// applied to each page once its links are known.
	search := strings.TrimSpace(q.Get("q"))
	recordFilter := ""
	for _, f := range strings.Split(q.Get("filter"), ",") {
		f = strings.TrimSpace(f)
		if term, isQuery := crmMailQueryFilters[f]; isQuery {
			search = strings.TrimSpace(search + " " + term)
		} else if crmMailRecordFilters[f] {
			recordFilter = f
		}
	}
	accounts, err := a.db.CRMMailAccounts(ctx, access.UserId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	if want := q.Get("account"); want != "" && want != "all" {
		id, _ := strconv.ParseInt(want, 10, 64)
		filtered := []*db.CRMMailAccount{}
		for _, acc := range accounts {
			if acc.Id == id {
				filtered = append(filtered, acc)
			}
		}
		accounts = filtered
	}
	tokens := map[string]string{}
	if raw := q.Get("page"); raw != "" {
		if decoded, err := base64.RawURLEncoding.DecodeString(raw); err == nil {
			_ = json.Unmarshal(decoded, &tokens)
		}
	}
	paging := strings.TrimSpace(q.Get("page")) != ""

	type result struct {
		items []crmMailListItem
		next  string
		err   error
		acc   *db.CRMMailAccount
	}
	results := make([]result, len(accounts))
	var wg sync.WaitGroup
	for i, acc := range accounts {
		key := strconv.FormatInt(acc.Id, 10)
		pageToken, has := tokens[key]
		if paging && !has {
			continue // this account has no more pages
		}
		wg.Add(1)
		go func(i int, acc *db.CRMMailAccount, pageToken string) {
			defer wg.Done()
			res := result{acc: acc}
			client, err := a.crmMailClient(ctx, acc)
			if err != nil {
				res.err = err
				results[i] = res
				return
			}
			want := labels
			if labelName != "" {
				id, err := crmMailLabelId(ctx, client, labelName)
				if err != nil {
					res.err = err
					results[i] = res
					return
				}
				if id == "" {
					results[i] = res // this account has no label by that name
					return
				}
				want = []string{id}
			}
			list, err := client.ListThreads(ctx, want, search, pageToken, 20)
			if err != nil {
				res.err = err
				results[i] = res
				return
			}
			ids := make([]string, 0, len(list.Threads))
			for _, t := range list.Threads {
				ids = append(ids, t.Id)
			}
			for _, t := range crmFetchThreads(ctx, client, ids) {
				if t != nil && len(t.Messages) > 0 {
					res.items = append(res.items, summarize(acc, t))
				}
			}
			res.next = list.NextPageToken
			results[i] = res
		}(i, acc, pageToken)
	}
	wg.Wait()

	items := []crmMailListItem{}
	next := map[string]string{}
	problems := []map[string]any{}
	for _, res := range results {
		if res.acc == nil {
			continue
		}
		if res.err != nil {
			msg, code := "couldn't be read", "error"
			if errors.Is(res.err, crmmail.ErrNeedsAuth) {
				msg, code = "needs to be connected again", "needs_auth"
			} else if errors.Is(res.err, crmmail.ErrRateLimited) {
				msg, code = "is being rate limited by Gmail", "rate_limited"
			}
			problems = append(problems, map[string]any{"account_id": res.acc.Id, "email": res.acc.Email, "problem": msg, "code": code})
			continue
		}
		if res.next != "" {
			next[strconv.FormatInt(res.acc.Id, 10)] = res.next
		}
		// Links and suggestions, per account.
		threadIds := []string{}
		emails := []string{}
		for _, it := range res.items {
			threadIds = append(threadIds, it.ThreadId)
			emails = append(emails, it.emails...)
		}
		links, _, err := a.db.CRMMailLinksFor(ctx, v, res.acc.Id, threadIds)
		if err != nil {
			a.crmFail(w, err)
			return
		}
		contacts := map[string][]structs.CRMRecordRef{}
		if access.Permissions.Edit {
			// Only contacts the person could link it to, which takes edit.
			if contacts, err = a.db.CRMMailContactsFor(ctx, v, emails, structs.CRMLevelEdit); err != nil {
				a.crmFail(w, err)
				return
			}
		}
		for _, it := range res.items {
			if l := links[it.ThreadId]; l != nil {
				it.Linked = l
			}
			seen := map[int64]bool{}
			for _, l := range it.Linked {
				if l.Kind == structs.CRMKindContact {
					seen[l.Id] = true
				}
			}
			for _, e := range it.emails {
				for _, c := range contacts[e] {
					if !seen[c.Id] {
						seen[c.Id] = true
						it.Suggested = append(it.Suggested, c)
					}
				}
			}
			switch {
			case recordFilter == "linked" && len(it.Linked) == 0,
				recordFilter == "unlinked" && len(it.Linked) > 0,
				recordFilter == "suggested" && len(it.Suggested) == 0:
				continue
			}
			items = append(items, it)
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Date.After(items[j].Date) })
	out := map[string]any{"items": items, "problems": problems}
	if len(next) > 0 {
		encoded, _ := json.Marshal(next)
		out["next_page"] = base64.RawURLEncoding.EncodeToString(encoded)
	}
	writeJSON(w, http.StatusOK, out)
}

// crmMailLabelId finds the id of the person's own label with this name, or
// "" when the account has none.
func crmMailLabelId(ctx context.Context, client *crmmail.Client, name string) (string, error) {
	list, err := client.ListLabels(ctx)
	if err != nil {
		return "", err
	}
	for _, l := range list {
		if l.Type == "user" && strings.EqualFold(l.Name, name) {
			return l.Id, nil
		}
	}
	return "", nil
}

// crmMailLabel is one of the person's own labels, for the folder list and
// the label picker.
type crmMailLabel struct {
	Id         string `json:"id"`
	Name       string `json:"name"`
	Text       string `json:"text_color,omitempty"`
	Background string `json:"background_color,omitempty"`
}

// crmMailAccountOverview is what the inbox picker shows for one account.
type crmMailAccountOverview struct {
	AccountId   int64          `json:"account_id"`
	Email       string         `json:"email"`
	InboxUnread int            `json:"inbox_unread"`
	SpamUnread  int            `json:"spam_unread"`
	Drafts      int            `json:"drafts"`
	Labels      []crmMailLabel `json:"labels"`
	Problem     string         `json:"problem,omitempty"`
	Code        string         `json:"code,omitempty"`
}

// CRMMailOverview is every account's unread counts and labels: the inbox
// picker and the folder list.
func (a *AppService) CRMMailOverview(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	accounts, err := a.db.CRMMailAccounts(ctx, access.UserId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	out := make([]crmMailAccountOverview, len(accounts))
	var wg sync.WaitGroup
	for i, acc := range accounts {
		wg.Add(1)
		go func(i int, acc *db.CRMMailAccount) {
			defer wg.Done()
			o := crmMailAccountOverview{AccountId: acc.Id, Email: acc.Email, Labels: []crmMailLabel{}}
			defer func() { out[i] = o }()
			fail := func(err error) {
				o.Problem, o.Code = "couldn't be read", "error"
				if errors.Is(err, crmmail.ErrNeedsAuth) {
					o.Problem, o.Code = "needs to be connected again", "needs_auth"
				} else if errors.Is(err, crmmail.ErrRateLimited) {
					o.Problem, o.Code = "is being rate limited by Gmail", "rate_limited"
				}
			}
			client, err := a.crmMailClient(ctx, acc)
			if err != nil {
				fail(err)
				return
			}
			list, err := client.ListLabels(ctx)
			if err != nil {
				fail(err)
				return
			}
			for _, l := range list {
				if l.Type != "user" || l.LabelListVisibility == "labelHide" {
					continue
				}
				label := crmMailLabel{Id: l.Id, Name: l.Name}
				if l.Color != nil {
					label.Text, label.Background = l.Color.Text, l.Color.Background
				}
				o.Labels = append(o.Labels, label)
			}
			sort.Slice(o.Labels, func(x, y int) bool { return strings.ToLower(o.Labels[x].Name) < strings.ToLower(o.Labels[y].Name) })
			for _, id := range []string{"INBOX", "SPAM", "DRAFT"} {
				l, err := client.GetLabel(ctx, id)
				if err != nil {
					continue // a count is a convenience
				}
				switch id {
				case "INBOX":
					o.InboxUnread = l.ThreadsUnread
				case "SPAM":
					o.SpamUnread = l.ThreadsUnread
				case "DRAFT":
					o.Drafts = l.MessagesTotal
				}
			}
		}(i, acc)
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

// GetCRMMailThread is one thread in full, with what it's linked to and who in
// it is already a contact.
func (a *AppService) GetCRMMailThread(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	account, client, ok := a.crmMailAccountFor(w, r, access)
	if !ok {
		return
	}
	ctx := r.Context()
	thread, err := client.GetThread(ctx, chi.URLParam(r, "thread"), "full", nil)
	if err != nil {
		a.crmMailFail(w, account, err)
		return
	}
	messages := make([]*crmmail.Parsed, 0, len(thread.Messages))
	emails := []string{}
	seen := map[string]bool{}
	for i := range thread.Messages {
		p := crmmail.Parse(&thread.Messages[i])
		messages = append(messages, p)
		for _, addr := range append(append([]string{p.From}, p.To...), p.Cc...) {
			e := crmmail.EmailOf(addr)
			if e != "" && e != account.Email && !seen[e] {
				seen[e] = true
				emails = append(emails, e)
			}
		}
	}
	links, threadIds, err := a.db.CRMMailLinksFor(ctx, v, account.Id, []string{thread.Id})
	if err != nil {
		a.crmFail(w, err)
		return
	}
	contacts := map[string][]structs.CRMRecordRef{}
	if access.Permissions.Edit {
		if contacts, err = a.db.CRMMailContactsFor(ctx, v, emails, structs.CRMLevelEdit); err != nil {
			a.crmFail(w, err)
			return
		}
	}
	suggested := []structs.CRMRecordRef{}
	linkedIds := map[int64]bool{}
	for _, l := range links[thread.Id] {
		if l.Kind == structs.CRMKindContact {
			linkedIds[l.Id] = true
		}
	}
	for _, e := range emails {
		for _, c := range contacts[e] {
			if !linkedIds[c.Id] {
				linkedIds[c.Id] = true
				suggested = append(suggested, c)
			}
		}
	}
	linked := links[thread.Id]
	if linked == nil {
		linked = []structs.CRMRecordRef{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account_id":    account.Id,
		"account_email": account.Email,
		"thread_id":     thread.Id,
		"crm_thread_id": threadIds[thread.Id],
		"messages":      messages,
		"linked":        linked,
		"suggested":     suggested,
		"participants":  emails,
	})
}

// ModifyCRMMailThread marks a thread read or unread, stars, archives or trashes it.
func (a *AppService) ModifyCRMMailThread(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	account, client, ok := a.crmMailAccountFor(w, r, access)
	if !ok {
		return
	}
	var req crmMailModifyRequest
	if !crmDecode(w, r, 1<<10, &req) {
		return
	}
	if msg := req.valid(); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	if err := req.apply(r.Context(), client, chi.URLParam(r, "thread")); err != nil {
		a.crmMailFail(w, account, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// crmMailModifyRequest is one change to a thread's labels. Label is the id
// of one of the person's own labels, for label and unlabel.
type crmMailModifyRequest struct {
	Action string `json:"action"`
	Label  string `json:"label"`
}

var crmMailActions = map[string]bool{
	"read": true, "unread": true, "star": true, "unstar": true, "important": true, "unimportant": true,
	"archive": true, "unarchive": true, "trash": true, "untrash": true, "spam": true, "unspam": true,
	"label": true, "unlabel": true,
}

func (m crmMailModifyRequest) valid() string {
	if !crmMailActions[m.Action] {
		return "unknown action"
	}
	if m.Action == "label" || m.Action == "unlabel" {
		label := strings.TrimSpace(m.Label)
		// Only the person's own labels, which Gmail always names Label_<n>:
		// the system ones (INBOX, SPAM…) each have their own action.
		if !strings.HasPrefix(label, "Label_") || len(label) > 255 || strings.ContainsAny(label, "\r\n") {
			return "pick one of your own labels"
		}
	}
	return ""
}

func (m crmMailModifyRequest) apply(ctx context.Context, client *crmmail.Client, id string) error {
	switch m.Action {
	case "read":
		return client.ModifyThread(ctx, id, nil, []string{"UNREAD"})
	case "unread":
		return client.ModifyThread(ctx, id, []string{"UNREAD"}, nil)
	case "star":
		return client.ModifyThread(ctx, id, []string{"STARRED"}, nil)
	case "unstar":
		return client.ModifyThread(ctx, id, nil, []string{"STARRED"})
	case "important":
		return client.ModifyThread(ctx, id, []string{"IMPORTANT"}, nil)
	case "unimportant":
		return client.ModifyThread(ctx, id, nil, []string{"IMPORTANT"})
	case "archive":
		return client.ModifyThread(ctx, id, nil, []string{"INBOX"})
	case "unarchive":
		return client.ModifyThread(ctx, id, []string{"INBOX"}, nil)
	case "spam":
		return client.ModifyThread(ctx, id, []string{"SPAM"}, []string{"INBOX"})
	case "unspam":
		return client.ModifyThread(ctx, id, []string{"INBOX"}, []string{"SPAM"})
	case "trash":
		return client.TrashThread(ctx, id)
	case "untrash":
		return client.UntrashThread(ctx, id)
	case "label":
		return client.ModifyThread(ctx, id, []string{strings.TrimSpace(m.Label)}, nil)
	case "unlabel":
		return client.ModifyThread(ctx, id, nil, []string{strings.TrimSpace(m.Label)})
	}
	return fmt.Errorf("unknown action %q", m.Action)
}

// ModifyCRMMailThreads makes one change to many threads, across accounts, as
// the inbox's bulk actions do. Each thread succeeds or fails on its own.
func (a *AppService) ModifyCRMMailThreads(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var req struct {
		crmMailModifyRequest
		Threads []struct {
			AccountId int64  `json:"account_id"`
			ThreadId  string `json:"thread_id"`
		} `json:"threads"`
	}
	if !crmDecode(w, r, 64<<10, &req) {
		return
	}
	if msg := req.valid(); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	if len(req.Threads) == 0 || len(req.Threads) > 100 {
		http.Error(w, "pick between 1 and 100 threads", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	type failure struct {
		AccountId int64  `json:"account_id"`
		ThreadId  string `json:"thread_id"`
		Error     string `json:"error"`
	}
	var mu sync.Mutex
	failed := []failure{}
	fail := func(accountId int64, threadId, msg string) {
		mu.Lock()
		failed = append(failed, failure{accountId, threadId, msg})
		mu.Unlock()
	}
	byAccount := map[int64][]string{}
	for _, t := range req.Threads {
		if strings.TrimSpace(t.ThreadId) != "" {
			byAccount[t.AccountId] = append(byAccount[t.AccountId], t.ThreadId)
		}
	}
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for accountId, ids := range byAccount {
		account, err := a.db.CRMMailAccount(ctx, accountId, access.UserId)
		if err != nil {
			for _, id := range ids {
				fail(accountId, id, "not one of your accounts")
			}
			continue
		}
		client, err := a.crmMailClient(ctx, account)
		if err != nil {
			for _, id := range ids {
				fail(accountId, id, crmMailProblem(err))
			}
			continue
		}
		for _, id := range ids {
			wg.Add(1)
			go func(accountId int64, id string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				if err := req.apply(ctx, client, id); err != nil {
					fail(accountId, id, crmMailProblem(err))
				}
			}(accountId, id)
		}
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"done": len(req.Threads) - len(failed), "failed": failed})
}

// crmMailProblem is a Gmail error as a person reads it.
func crmMailProblem(err error) string {
	var api *crmmail.APIError
	switch {
	case errors.Is(err, crmmail.ErrNeedsAuth):
		return "the account needs to be connected again"
	case errors.Is(err, crmmail.ErrRateLimited):
		return "Gmail is rate limiting the account"
	case errors.As(err, &api) && api.Status == http.StatusNotFound:
		return "Gmail doesn't have it any more"
	case errors.As(err, &api):
		return "Gmail refused it: " + api.Message
	}
	return "it couldn't be changed"
}

// GetCRMMailAttachment downloads one attachment, through the server so the
// token never reaches the browser.
func (a *AppService) GetCRMMailAttachment(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	account, client, ok := a.crmMailAccountFor(w, r, access)
	if !ok {
		return
	}
	data, err := client.Attachment(r.Context(), chi.URLParam(r, "message"), chi.URLParam(r, "attachment"))
	if err != nil {
		a.crmMailFail(w, account, err)
		return
	}
	name := strings.Map(func(c rune) rune {
		if c == '"' || c == '\r' || c == '\n' || c == '\\' || c == '/' {
			return '_'
		}
		return c
	}, r.URL.Query().Get("name"))
	if name == "" {
		name = "attachment"
	}
	// Always a download, never rendered in the app's origin.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

// ── Sending and linking ──────────────────────────────────────────────────────

type crmMailSendRequest struct {
	AccountId int64    `json:"account_id"`
	From      string   `json:"from"`
	To        []string `json:"to"`
	Cc        []string `json:"cc"`
	Bcc       []string `json:"bcc"`
	Subject   string   `json:"subject"`
	BodyText  string   `json:"body_text"`
	BodyHTML  string   `json:"body_html"`
	// ReplyTo threads the message under one already in the account.
	ReplyTo *struct {
		ThreadId  string `json:"thread_id"`
		MessageId string `json:"message_id"`
	} `json:"reply_to"`
	// Draft is the Gmail draft this message continues, by its message id: a
	// save replaces it and a send sends this and discards it.
	Draft *struct {
		MessageId string `json:"message_id"`
	} `json:"draft"`
	// Links puts the thread on these records once it's sent.
	Links       []structs.CRMRecordRef `json:"links"`
	Attachments []struct {
		Name string `json:"name"`
		Mime string `json:"mime"`
		Data string `json:"data"`
	} `json:"attachments"`
}

func (a *AppService) crmBuildOutgoing(ctx context.Context, account *db.CRMMailAccount, client *crmmail.Client, req *crmMailSendRequest, draft bool) (*crmmail.Outgoing, string, error) {
	invalid := func(field, msg string) error { return &db.CRMValidationError{Field: field, Message: msg} }
	to, err := crmmail.CleanAddresses(req.To)
	if err != nil {
		return nil, "", invalid("to", err.Error())
	}
	cc, err := crmmail.CleanAddresses(req.Cc)
	if err != nil {
		return nil, "", invalid("cc", err.Error())
	}
	bcc, err := crmmail.CleanAddresses(req.Bcc)
	if err != nil {
		return nil, "", invalid("bcc", err.Error())
	}
	if len(to)+len(cc)+len(bcc) == 0 && !draft {
		return nil, "", invalid("to", "add at least one recipient")
	}
	if len(to)+len(cc)+len(bcc) > 100 {
		return nil, "", invalid("to", "at most 100 recipients")
	}
	from := strings.ToLower(strings.TrimSpace(req.From))
	fromName := ""
	if from == "" || from == account.Email {
		from = account.Email
	} else {
		aliases, err := client.SendAsAddresses(ctx)
		if err != nil {
			return nil, "", err
		}
		ok := false
		for _, al := range aliases {
			if al.Email == from {
				ok, fromName = true, al.DisplayName
			}
		}
		if !ok {
			return nil, "", invalid("from", "that address isn't one this account can send as")
		}
	}
	if fromName == "" {
		if p, err := a.db.CRMPerson(ctx, account.UserId); err == nil && p.Name != p.Email {
			fromName = p.Name
		}
	}
	out := &crmmail.Outgoing{From: from, FromName: fromName, To: to, Cc: cc, Bcc: bcc, Subject: strings.TrimSpace(req.Subject), Text: req.BodyText, HTML: req.BodyHTML, Draft: draft}
	threadId := ""
	if req.ReplyTo != nil && req.ReplyTo.ThreadId != "" {
		threadId = req.ReplyTo.ThreadId
		if req.ReplyTo.MessageId != "" {
			original, err := client.GetMessage(ctx, req.ReplyTo.MessageId, "metadata", []string{"Message-ID", "References", "Subject"})
			if err != nil {
				return nil, "", err
			}
			if original.ThreadId != threadId {
				return nil, "", invalid("reply_to", "that message isn't in that thread")
			}
			p := crmmail.Parse(original)
			out.InReplyTo = p.MessageIdHeader
			out.References = strings.TrimSpace(p.References + " " + p.MessageIdHeader)
		}
	}
	total := 0
	for _, f := range req.Attachments {
		data, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			return nil, "", invalid("attachments", "an attachment couldn't be read")
		}
		total += len(data)
		if total > crmmail.MaxSendBytes {
			return nil, "", invalid("attachments", "attachments can be at most 24 MB together")
		}
		out.Files = append(out.Files, crmmail.File{Name: f.Name, Mime: f.Mime, Data: data})
	}
	return out, threadId, nil
}

// SendCRMMail sends from one of the caller's accounts and, when asked, links
// the thread to records. A reply in a thread that's already linked is added
// to its records' timelines straight away.
func (a *AppService) SendCRMMail(w http.ResponseWriter, r *http.Request) {
	a.crmSendOrDraft(w, r, false)
}

// SaveCRMMailDraft saves a Gmail draft instead of sending.
func (a *AppService) SaveCRMMailDraft(w http.ResponseWriter, r *http.Request) {
	a.crmSendOrDraft(w, r, true)
}

func (a *AppService) crmSendOrDraft(w http.ResponseWriter, r *http.Request, draft bool) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var req crmMailSendRequest
	if !crmDecode(w, r, 36<<20, &req) {
		return
	}
	ctx := r.Context()
	account, err := a.db.CRMMailAccount(ctx, req.AccountId, access.UserId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	client, err := a.crmMailClient(ctx, account)
	if err != nil {
		a.crmMailFail(w, account, err)
		return
	}
	// Check the records before sending, so a link that would fail doesn't
	// leave a sent message unlinked.
	for _, l := range req.Links {
		if err := a.db.CRMRequireLevel(ctx, v, l.Kind, l.Id, structs.CRMLevelEdit); err != nil {
			a.crmFail(w, err)
			return
		}
	}
	out, threadId, err := a.crmBuildOutgoing(ctx, account, client, &req, draft)
	if err != nil {
		var invalid *db.CRMValidationError
		if errors.As(err, &invalid) {
			a.crmFail(w, err)
		} else {
			a.crmMailFail(w, account, err)
		}
		return
	}
	message, err := out.Build()
	if err != nil {
		a.crmFail(w, &db.CRMValidationError{Field: "body", Message: err.Error()})
		return
	}
	// The draft this continues, if it's still there. One that's gone (sent
	// or discarded in Gmail meanwhile) just means this is a new message.
	draftId := ""
	if req.Draft != nil && strings.TrimSpace(req.Draft.MessageId) != "" {
		if draftId, err = client.DraftForMessage(ctx, strings.TrimSpace(req.Draft.MessageId)); err != nil {
			a.crmMailFail(w, account, err)
			return
		}
	}
	var sent *crmmail.Sent
	switch {
	case draft && draftId != "":
		sent, err = client.UpdateDraft(ctx, draftId, message, threadId)
	case draft:
		sent, err = client.SaveDraft(ctx, message, threadId)
	default:
		sent, err = client.Send(ctx, message, threadId)
	}
	if err != nil {
		a.crmMailFail(w, account, err)
		return
	}
	resultThread := sent.ThreadId
	if sent.Message != nil {
		resultThread = sent.Message.ThreadId
	}
	if draft {
		messageId := ""
		if sent.Message != nil {
			messageId = sent.Message.Id
		}
		writeJSON(w, http.StatusCreated, map[string]string{"draft_id": sent.Id, "message_id": messageId, "thread_id": resultThread})
		return
	}
	if draftId != "" {
		// Sent, so the draft it came from goes. If that fails the person
		// has a stale draft, not a lost message.
		if err := client.DeleteDraft(ctx, draftId); err != nil {
			a.logger.Logf("crm mail: sent, but discarding draft %s failed: %s", draftId, err)
		}
	}
	// Link, or bring an already-linked thread up to date.
	_, already, _ := a.db.CRMMailLinksFor(ctx, v, account.Id, []string{resultThread})
	if len(req.Links) > 0 || already[resultThread] > 0 {
		if _, err := a.crmLinkGmailThread(ctx, v, account, client, resultThread, req.Links); err != nil {
			a.logger.Logf("crm mail: sent, but linking thread %s failed: %s", resultThread, err)
		}
	}
	writeJSON(w, http.StatusCreated, map[string]string{"message_id": sent.Id, "thread_id": resultThread})
}

// DiscardCRMMailDraft deletes a draft, named by its message id. Gmail
// deletes drafts outright rather than trashing them.
func (a *AppService) DiscardCRMMailDraft(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	account, client, ok := a.crmMailAccountFor(w, r, access)
	if !ok {
		return
	}
	ctx := r.Context()
	draftId, err := client.DraftForMessage(ctx, chi.URLParam(r, "message"))
	if err != nil {
		a.crmMailFail(w, account, err)
		return
	}
	if draftId == "" {
		http.Error(w, "that draft isn't in Gmail any more", http.StatusNotFound)
		return
	}
	if err := client.DeleteDraft(ctx, draftId); err != nil {
		a.crmMailFail(w, account, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// crmLinkGmailThread reads a thread in full and saves it on records (or, with
// no records, refreshes the copy already saved).
func (a *AppService) crmLinkGmailThread(ctx context.Context, v db.CRMViewer, account *db.CRMMailAccount, client *crmmail.Client, gmailThreadId string, records []structs.CRMRecordRef) ([]structs.CRMRecordRef, error) {
	thread, err := client.GetThread(ctx, gmailThreadId, "full", nil)
	if err != nil {
		return nil, err
	}
	in := crmThreadInput(account, thread)
	if len(records) == 0 {
		_, ids, err := a.db.CRMMailLinksFor(ctx, v, account.Id, []string{gmailThreadId})
		if err != nil || ids[gmailThreadId] == 0 {
			return nil, err
		}
		_, err = a.db.CRMMailAddMessages(ctx, ids[gmailThreadId], in.Participants, in.Messages)
		return nil, err
	}
	_, added, err := a.db.CRMMailLinkThread(ctx, v, in, records)
	return added, err
}

func crmThreadInput(account *db.CRMMailAccount, thread *crmmail.Thread) db.CRMMailThreadInput {
	in := db.CRMMailThreadInput{AccountId: account.Id, OwnerId: account.UserId, GmailThreadId: thread.Id}
	seen := map[string]bool{}
	for i := range thread.Messages {
		p := crmmail.Parse(&thread.Messages[i])
		if i == 0 {
			in.Subject = p.Subject
		}
		if p.Date.After(in.LastMessageAt) {
			in.LastMessageAt = p.Date
		}
		direction := "in"
		if p.FromEmail == account.Email || slices.Contains(p.Labels, "SENT") {
			direction = "out"
		}
		// Drafts aren't part of the conversation the CRM keeps.
		if slices.Contains(p.Labels, "DRAFT") {
			continue
		}
		for _, addr := range append(append([]string{p.From}, p.To...), p.Cc...) {
			e := crmmail.EmailOf(addr)
			if e != "" && !seen[e] {
				seen[e] = true
				in.Participants = append(in.Participants, addr)
			}
		}
		in.Messages = append(in.Messages, db.CRMMailMessageInput{
			GmailId: p.Id, From: p.From, To: p.To, Cc: p.Cc, Subject: p.Subject, Snippet: p.Snippet,
			Text: p.Text, HTML: p.HTML, SentAt: p.Date, Direction: direction, Attachments: p.Attachments,
		})
	}
	if in.LastMessageAt.IsZero() {
		in.LastMessageAt = time.Now()
	}
	return in
}

// LinkCRMMailThread links a thread in one of the caller's accounts to records.
func (a *AppService) LinkCRMMailThread(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	account, client, ok := a.crmMailAccountFor(w, r, access)
	if !ok {
		return
	}
	var req struct {
		Records []structs.CRMRecordRef `json:"records"`
	}
	if !crmDecode(w, r, 16<<10, &req) {
		return
	}
	added, err := a.crmLinkGmailThread(r.Context(), v, account, client, chi.URLParam(r, "thread"), req.Records)
	if err != nil {
		var invalid *db.CRMValidationError
		if errors.As(err, &invalid) || errors.Is(err, db.ErrCRMNotFound) || errors.Is(err, db.ErrCRMForbidden) {
			a.crmFail(w, err)
		} else {
			a.crmMailFail(w, account, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"linked": added})
}

// UnlinkCRMMailThread takes a linked thread off a record. Edit on the record
// is enough; it doesn't need the mailbox.
func (a *AppService) UnlinkCRMMailThread(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	threadId, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such thread", http.StatusNotFound)
		return
	}
	recordId, ok := crmID(r, "record")
	if !ok {
		http.Error(w, "no such record", http.StatusNotFound)
		return
	}
	if err := a.db.CRMMailUnlinkThread(r.Context(), v, threadId, chi.URLParam(r, "kind"), recordId); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// crmTimelineMail adds linked mail threads to a record's timeline.
func (a *AppService) crmTimelineMail(v db.CRMViewer, kind string, id int64) func(ctx context.Context, before *time.Time, limit int) ([]structs.CRMTimelineItem, error) {
	return func(ctx context.Context, before *time.Time, limit int) ([]structs.CRMTimelineItem, error) {
		cutoff := time.Now().Add(24 * time.Hour)
		if before != nil {
			cutoff = *before
		}
		threads, err := a.db.CRMMailThreadsForRecord(ctx, v, kind, id, cutoff, limit)
		if err != nil {
			return nil, err
		}
		items := make([]structs.CRMTimelineItem, 0, len(threads))
		for _, t := range threads {
			items = append(items, structs.CRMTimelineItem{Type: "mail", At: t.LastMessageAt, Mail: t})
		}
		return items, nil
	}
}

// ── Templates and settings ───────────────────────────────────────────────────

// ListCRMMailTemplates is the caller's templates and the shared ones.
func (a *AppService) ListCRMMailTemplates(w http.ResponseWriter, r *http.Request) {
	_, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	list, err := a.db.CRMListTemplates(r.Context(), v)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// SaveCRMMailTemplate creates (POST) or changes (PUT) a template.
func (a *AppService) SaveCRMMailTemplate(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var id int64
	if r.Method == http.MethodPut {
		if id, ok = crmID(r, "id"); !ok {
			http.Error(w, "no such template", http.StatusNotFound)
			return
		}
	}
	var t db.CRMMailTemplate
	if !crmDecode(w, r, 128<<10, &t) {
		return
	}
	saved, err := a.db.CRMSaveTemplate(r.Context(), v, id, t, access.Permissions.Settings)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": saved})
}

// DeleteCRMMailTemplate removes a template.
func (a *AppService) DeleteCRMMailTemplate(w http.ResponseWriter, r *http.Request) {
	access, v, ok := crmCtx(w, r)
	if !ok {
		return
	}
	id, ok := crmID(r, "id")
	if !ok {
		http.Error(w, "no such template", http.StatusNotFound)
		return
	}
	if err := a.db.CRMDeleteTemplate(r.Context(), v, id, access.Permissions.Settings); err != nil {
		a.crmFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetCRMMailSettings is the caller's mail preferences.
func (a *AppService) GetCRMMailSettings(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	s, err := a.db.CRMGetMailSettings(r.Context(), access.UserId)
	if err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

// SetCRMMailSettings saves the caller's mail preferences.
func (a *AppService) SetCRMMailSettings(w http.ResponseWriter, r *http.Request) {
	access, _, ok := crmCtx(w, r)
	if !ok {
		return
	}
	var s db.CRMMailSettings
	if !crmDecode(w, r, 1<<10, &s) {
		return
	}
	if err := a.db.CRMSetMailSettings(r.Context(), access.OrganizationId, access.UserId, s); err != nil {
		a.crmFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}
