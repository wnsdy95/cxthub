//go:build postgres

package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func (f *spaceDeletionFixture) store(repository domain.Repository) string {
	f.t.Helper()
	id := domain.HashContent([]byte("store " + repository.ID))
	if _, err := f.st.PutRepo(f.ctx, domain.Repo{ID: id, RepositoryID: repository.ID}); err != nil {
		f.t.Fatal(err)
	}
	return string(id)
}

func (f *spaceDeletionFixture) plan(person domain.User) AccountRemovalPlan {
	f.t.Helper()
	plan, err := f.s.PlanAccountRemoval(f.ctx, person.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return plan
}

// leaver is a person with a name and a nickname of their own.
func (f *spaceDeletionFixture) leaver(name string) domain.User {
	f.t.Helper()
	person := f.user(name)
	person.Name, person.Nickname = "Private "+suffix(), suffix()
	if err := f.st.UpsertUser(f.ctx, person); err != nil {
		f.t.Fatal(err)
	}
	return person
}

// recordedCancels stands in for PayPal.
type recordedCancels struct{ cancelled []string }

func (r *recordedCancels) CancelForDeletion(_ context.Context, id string) error {
	r.cancelled = append(r.cancelled, id)
	return nil
}

func removalOf(person domain.User) AccountRemovalRequest {
	return AccountRemovalRequest{UserID: person.ID, Confirm: person.Username, Answered: "2026-12-19", Meeting: "2026-12-20", SignInDeletedAt: time.Now().Add(-3 * time.Hour)}
}

func (f *spaceDeletionFixture) subscription(person domain.User, subject domain.BillingSubject, environment string) domain.BillingSubscription {
	f.t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	until := now.AddDate(0, 0, 20)
	sub, err := f.st.SaveBillingSubscription(f.ctx, domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"),
		Subject: subject, CreatedBy: person.ID, PlanID: "P-TEST", Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Quantity: 1,
		Status: domain.BillingActive, ActivatedAt: &now, CurrentPeriodEnd: &until, Environment: environment})
	if err != nil {
		f.t.Fatal(err)
	}
	return sub
}

// holding answers the tables that have a row with the text in any column.
func (f *spaceDeletionFixture) holding(text string) []string {
	f.t.Helper()
	rows, err := f.db.Query(f.ctx, `SELECT relname::text FROM pg_class WHERE relkind='r' AND relnamespace='public'::regnamespace ORDER BY 1`)
	if err != nil {
		f.t.Fatal(err)
	}
	var tables, found []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			f.t.Fatal(err)
		}
		tables = append(tables, table)
	}
	for _, table := range tables {
		if f.text(`SELECT EXISTS (SELECT 1 FROM `+table+` t WHERE strpos(lower(t::text),lower($1))>0)::text`, text) == "true" {
			found = append(found, table)
		}
	}
	return found
}

// An account with a row in every kind of table: afterwards no table holds
// its address, name, nickname or handle, its repositories are gone, what it
// pays for is cancelled, and what belongs to others is as before under
// "Deleted account".
func TestPGAccountRemoval(t *testing.T) {
	f := newSpaceDeletionPG(t)
	ctx := f.ctx
	person, other := f.leaver("leaving"), f.user("staying")
	laptop, login := "laptop-"+suffix(), "octo-"+suffix()
	org := f.organization(other, "remains-"+suffix())
	if err := f.s.UpdateOrganizationMember(ctx, other.ID, org.ID, person.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	enterprise, err := f.s.CreateEnterprise(ctx, other, "Remains", "remains-ep-"+suffix())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.PutEnterpriseMember(ctx, domain.EnterpriseMembership{EnterpriseID: enterprise.ID, UserID: person.ID, Role: domain.EnterpriseMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	own, err := f.s.CreateRepository(ctx, person, "mine")
	if err != nil {
		t.Fatal(err)
	}
	theirs := f.repository(other, org, "theirs")
	created := f.repository(person, org, "created")
	alone := f.organization(person, "alone-"+suffix())
	f.repository(person, alone, "inside")
	ownStore, theirStore := f.store(own), f.store(theirs)
	if err := f.st.AddMember(ctx, domain.Membership{RepositoryID: theirs.ID, UserID: person.ID, Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	for _, store := range []string{ownStore, theirStore} {
		f.exec(`INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
			VALUES ($1,'claude','s',$2,'{}'::jsonb,'sha256:'||repeat('0',64),1,now(),now())`, store, person.ID)
	}
	// Reports that name the person's computers: the newest of a session, one
	// that a later one replaced, and one in a deleted repository that waits.
	at := time.Now().UTC().Truncate(time.Microsecond)
	named := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Machine: laptop, Records: 2,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "r0", Last: "r0"}, Origin: &domain.AnchoredOrigin{Kind: domain.AnchoredOriginLocal, Computer: laptop},
			Commits: []domain.AnchoredCommit{{SHA: strings.Repeat("a", 40), Rule: domain.AnchoredLinkPrintedNumber}}}},
		Uncommitted: &domain.AnchoredUncommitted{Unplaced: true, AnchoredRange: domain.AnchoredRange{First: "r1", Last: "r1", FirstOrdinal: 1, LastOrdinal: 1},
			Origin: &domain.AnchoredOrigin{Kind: domain.AnchoredOriginCodex, Computer: laptop}}}
	hash, err := named.Hash()
	if err != nil {
		t.Fatal(err)
	}
	createdStore := f.store(created)
	report := domain.AnchoredSession{RepoID: domain.ContentHash(theirStore), Provider: domain.ProviderClaude, SessionID: "named", Uploader: person.ID, Body: named, BodyHash: hash, Revision: 4, CreatedAt: at, UpdatedAt: at}
	if err := f.st.PutAnchoredSession(ctx, report); err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO anchored_session_replaced_reports(repo_id,provider,session_id,revision,uploader,body,body_hash,created_at,updated_at,replaced_at,replaced_by)
		SELECT repo_id,provider,session_id,3,uploader,body,body_hash,created_at,updated_at,now(),4 FROM anchored_sessions WHERE repo_id=$1 AND session_id='named'`, theirStore)
	waiting := report
	waiting.RepoID = domain.ContentHash(createdStore)
	if err := f.st.PutAnchoredSession(ctx, waiting); err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO anchored_notes(repo_id,id,author,target_kind,created_at,body) VALUES($1,$2,$3,'worktree',now(),jsonb_build_object('machine',$4::text))`, theirStore, domain.NewAnchoredNoteID(), person.ID, laptop)
	namespace := f.text(`SELECT id FROM namespaces WHERE user_id=$1`, person.ID)
	mail := func(id string) string {
		return `{"id":"` + id + `","message":{"to":["` + strings.ToUpper(person.Email) + `"],"subject":"s"}}`
	}
	grant, invite, invitation, request := domain.NewID("grant_"), domain.NewID("inv_"), domain.NewID("ci_"), domain.NewID("scr_")
	for _, row := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO oauth_grants(id,user_id,client_id,created_at,expires_at) VALUES($1,$2,'c',now(),now()+interval '1 day')`, []any{grant, person.ID}},
		{`INSERT INTO oauth_refresh_references(token_hash,grant_id,expires_at) VALUES($1,$2,now())`, []any{domain.NewID("r"), grant}},
		{`INSERT INTO sessions(token,user_id,expires_at,grant_id) VALUES($1,$2,now()+interval '1 day',$3)`, []any{domain.NewID("tkh_"), person.ID, grant}},
		{`INSERT INTO upload_tokens(id,user_id,name,token_hash,hint,created_at) VALUES('upt_'||md5($1::text),$1::text,'laptop','tkh_'||md5($1::text)||md5($1::text||'x'),'12345678',now())`, []any{person.ID}},
		{`INSERT INTO device_pairings(code,poll_hash,user_id,expires_at) VALUES($1,$1,$2,now())`, []any{domain.NewID("d"), person.ID}},
		{`INSERT INTO account_audit(id,user_id,client_id,action,created_at) VALUES($1,$2,'c','a',now())`, []any{domain.NewID("a"), person.ID}},
		{`INSERT INTO github_identities(id,body) VALUES($1::text,jsonb_build_object('user_id',$1::text,'login',$2::text))`, []any{person.ID, login}},
		{`INSERT INTO enterprise_federation_identities(enterprise_id,protocol,issuer,subject,user_id,record) VALUES($1,'oidc','i','sub-'||$2::text,$2::text,'{}')`, []any{enterprise.ID, person.ID}},
		{`INSERT INTO enterprise_federation_sessions(enterprise_id,session_hash,record,expires_at) VALUES($1,$2,jsonb_build_object('UserID',$3::text),now())`, []any{enterprise.ID, domain.NewID("h"), person.ID}},
		{`INSERT INTO enterprise_access_denials(enterprise_id,user_id,reason,recorded_at) VALUES($1,$2,'sso',now())`, []any{enterprise.ID, person.ID}},
		{`INSERT INTO enterprise_ip_denials(enterprise_id,actor_id,address,recorded_at) VALUES($1,$2,'192.0.2.7',now())`, []any{enterprise.ID, person.ID}},
		{`INSERT INTO enterprise_scim_users(id,enterprise_id,external_id,user_name,user_name_key,active,record,version,linked_user_id,linked_at,created_at,updated_at) VALUES('scimu_'||md5($2::text),$1,'x-'||$2::text,'directory','directory',true,'{}',1,$2::text,now(),now(),now())`, []any{enterprise.ID, person.ID}},
		{`INSERT INTO collector_names(account,machine,name,updated_at) VALUES($1,'m','Laptop',now())`, []any{person.ID}},
		{`INSERT INTO reported_collectors(repo_id,account,machine,cxt_version,run_error,heard_at) VALUES($1,$2,$3,'1','',now())`, []any{theirStore, person.ID, laptop}},
		{`INSERT INTO reported_worktrees(repo_id,account,body) VALUES($1,$2,'{}')`, []any{theirStore, person.ID}},
		{`INSERT INTO claimed_pushes(repo_id,branch,sha,account,machine,pushed_at,claimed_at,clean) VALUES($1,'main',repeat('a',40),$2,$3,now(),now(),true)`, []any{theirStore, person.ID, laptop}},
		{`INSERT INTO invites(token,repository_id,email,created_by) VALUES($1,$2,$3,$4)`, []any{invite, theirs.ID, strings.ToUpper(person.Email), other.ID}},
		{`INSERT INTO repository_invite_targets(token,repository_id) VALUES($1,$2)`, []any{invite, theirs.ID}},
		{`INSERT INTO collaboration_invites(id,kind,space_id,email,record) VALUES($1,'organization',$2,$3,jsonb_build_object('email',$3::text))`, []any{invitation, org.ID, person.Email}},
		{`INSERT INTO invitation_emails(invitation_id,state,next_attempt,record) VALUES($1,'accepted',now(),$2::jsonb)`, []any{invitation, mail(invitation)}},
		{`INSERT INTO notice_emails(id,state,next_attempt,record) VALUES($1,'accepted',now(),$2::jsonb)`, []any{invitation, mail(invitation)}},
		{`INSERT INTO setting_change_requests(id,kind,target_id,requester_id,setting,value,created_at,record) VALUES($1,'repository',$2,$3,'visibility','private',now(),'{"message":"please"}')`, []any{request, theirs.ID, person.ID}},
		{`INSERT INTO setting_change_emails(request_id,recipient_id,state,next_attempt,record) VALUES($1,$2,'accepted',now(),'{}')`, []any{request, other.ID}},
		{`INSERT INTO namespace_aliases(slug,namespace_id,created_at) VALUES($1,$2,now())`, []any{"earlier-" + person.Username, namespace}},
		{`INSERT INTO identity_group_leavers(organization_id,user_id,left_at) VALUES($1,$2,now())`, []any{org.ID, person.ID}},
		{`INSERT INTO organization_break_glass_grants(id,organization_id,repository_id,user_id,reason,created_at,expires_at) VALUES($1,$2,$3,$4,'r',now(),now()+interval '1 hour')`, []any{domain.NewID("bg_"), org.ID, theirs.ID, person.ID}},
	} {
		f.exec(row.query, row.args...)
	}
	// A deleted repository the person created goes to the other owner, and a
	// deleted organization nobody else owned ends.
	if err := f.s.DeleteRepository(ctx, person.ID, created.ID, org.Slug+"/created"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DeleteOrganization(ctx, person.ID, alone.ID, alone.Slug); err != nil {
		t.Fatal(err)
	}
	ownPlan := f.subscription(person, domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: namespace}, "live")
	theirPlan := f.subscription(person, domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: org.NamespaceID}, "live")
	// The plan of the deleted organization was paused with it.
	pausedPlan := f.subscription(person, domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: alone.NamespaceID}, "live")
	f.exec(`UPDATE billing_subscriptions SET status='SUSPENDED', ended_at=now() WHERE subscription_id=$1`, pausedPlan.SubscriptionID)
	f.exec(`INSERT INTO billing_pauses(id,provider,subscription_id,deletion_id,kind,name,state,renews,created_at,updated_at)
		SELECT 'bps_'||id,'paypal',$2,id,'organization',$3,'paused',true,now(),now() FROM deletions WHERE subject_id=$1`, alone.ID, pausedPlan.SubscriptionID, alone.Slug)
	billing := &recordedCancels{}

	plan := f.plan(person)
	if len(plan.Refusals) != 0 || len(plan.PersonalRepositories) != 1 || len(plan.Subscriptions) != 2 || !plan.MeetingNeeded || len(plan.EndedDeletions) != 1 || plan.EndedDeletions[0].Name != alone.Slug {
		t.Fatalf("the plan: %+v", plan)
	}
	// Nothing happens before the wait is over, without proof, under
	// another handle, or in the other environment of PayPal.
	for name, change := range map[string]func(*AccountRemovalRequest){
		"no time":       func(r *AccountRemovalRequest) { r.SignInDeletedAt = time.Time{} },
		"too soon":      func(r *AccountRemovalRequest) { r.SignInDeletedAt = time.Now().Add(-119 * time.Minute) },
		"no proof":      func(r *AccountRemovalRequest) { r.Answered, r.Meeting = "", "" },
		"a day to come": func(r *AccountRemovalRequest) { r.Answered = "2999-01-01" },
		// The deleted organization ends with the account.
		"handle":  func(r *AccountRemovalRequest) { r.Confirm = other.Username },
		"meeting": func(r *AccountRemovalRequest) { r.Meeting = "" },
	} {
		request := removalOf(person)
		change(&request)
		if _, err := f.s.RemoveAccount(ctx, request, billing, "live"); err == nil {
			t.Fatalf("%s: not refused", name)
		}
	}
	if _, err := f.s.RemoveAccount(ctx, removalOf(person), billing, "sandbox"); !errors.Is(err, domain.ErrConflict) || len(billing.cancelled) != 0 {
		t.Fatalf("the other environment: %v, cancelled %v", err, billing.cancelled)
	}
	if got := f.plan(person); len(got.PersonalRepositories) != 1 || len(got.Subscriptions) != 2 {
		t.Fatalf("a refusal changed something: %+v", got)
	}

	// What only the command could solve is said before Firebase.
	if open := plan.NotReady(true); len(open) != 0 {
		t.Fatalf("not ready: %v", open)
	}
	if open := plan.NotReady(false); len(open) != 2 {
		t.Fatalf("not ready with two live plans: %v", open)
	}
	if _, err := f.s.RemoveAccount(ctx, removalOf(person), nil, ""); !errors.Is(err, domain.ErrBillingUnavailable) {
		t.Fatalf("live plans without PayPal: %v", err)
	}
	if got := f.text(`SELECT count(*)::text FROM sessions WHERE user_id=$1`, person.ID); got != "1" {
		t.Fatal("the refusal signed the person out")
	}

	handle, err := f.s.RemoveAccount(ctx, removalOf(person), billing, "live")
	if err != nil {
		t.Fatal(err)
	}
	if !domain.DeletedAccountHandle(handle) {
		t.Fatalf("handle %q", handle)
	}
	slices.Sort(billing.cancelled)
	want := []string{ownPlan.SubscriptionID, theirPlan.SubscriptionID}
	slices.Sort(want)
	if !slices.Equal(billing.cancelled, want) {
		t.Fatalf("cancelled at PayPal %v, want %v", billing.cancelled, want)
	}
	if got := f.text(`SELECT string_agg(status||' '||(ended_at IS NOT NULL)::text||' '||(current_period_end>now())::text, ',' ORDER BY subscription_id=$1) FROM billing_subscriptions WHERE subscription_id IN ($1,$2)`,
		ownPlan.SubscriptionID, theirPlan.SubscriptionID); got != "CANCELLED false true,CANCELLED true true" {
		t.Fatalf("the plan of the other space, then the person's own: %s", got)
	}
	// The worker cancels the paused plan, whose space is not named any more.
	if got := f.text(`SELECT state||'|'||name FROM billing_pauses WHERE subscription_id=$1`, pausedPlan.SubscriptionID); got != "cancelling|" {
		t.Fatalf("the paused plan: %s", got)
	}
	for _, text := range []string{person.Email, person.Name, person.Nickname, laptop, login} {
		if found := f.holding(text); len(found) != 0 {
			t.Errorf("%q is still in %v", text, found)
		}
	}
	// The reports are read as before, without the computer.
	read, err := f.st.GetAnchoredSession(ctx, report.RepoID, report.Provider, report.SessionID)
	if err != nil || read.Revision != 5 || read.Body.Records != 2 || read.Body.Segments[0].Origin.Kind != domain.AnchoredOriginLocal || read.Body.Machine != "" {
		t.Fatalf("the report: %+v, %v", read, err)
	}
	if kept, err := f.st.GetReplacedAnchoredReport(ctx, report.RepoID, report.Provider, report.SessionID, 3); err != nil || kept.Session.BodyHash != read.BodyHash {
		t.Fatalf("the replaced report: %+v, %v", kept, err)
	}
	if got := f.text(`SELECT count(*)::text FROM organization_audit_events t WHERE t::text ~ '2026-12-(19|20)'`); got != "0" {
		t.Fatalf("an audit log tells how the person was checked %s times", got)
	}
	after := f.plan(person)
	if len(after.Deleted) != 0 || len(after.PersonalRepositories) != 0 || len(after.Subscriptions) != 1 || after.Subscriptions[0].Own || len(after.OrganizationIDs) != 0 || !after.User.AccountRemoved() || after.User.Name != domain.DeletedAccountName {
		t.Fatalf("after the deletion: %+v", after)
	}
	if got := f.text(`SELECT concat_ws(',', (SELECT owner_id=$2 FROM repositories WHERE id=$1), (SELECT uploader=$3 FROM anchored_sessions WHERE repo_id=$4 AND session_id='s'),
		(SELECT count(*) FROM organization_memberships WHERE organization_id=$5), (SELECT count(*) FROM claimed_pushes WHERE account=$3),
		(SELECT string_agg(state, ' ' ORDER BY d.subject_id=$1) FROM deletions d WHERE d.subject_id IN ($1,$6,$7) ))`,
		created.ID, other.ID, person.ID, theirStore, org.ID, alone.ID, own.ID); got != "t,t,1,1,finalizing finalizing waiting" {
		t.Fatalf("what others keep: %s", got)
	}
	// The deletion of the repository keeps its address until its content is
	// gone.
	f.purge(own.ID)
	for i := 0; i < 500 && f.text(`SELECT state FROM deletions WHERE subject_id=$1`, own.ID) != "final"; i++ {
		if _, err := f.st.FinishDeletion(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if found := f.holding(person.Username); len(found) != 0 {
		t.Errorf("the handle is still in %v", found)
	}
	if got := f.text(`SELECT count(*)::text FROM anchored_sessions WHERE repo_id=$1`, ownStore); got != "0" {
		t.Fatalf("the person's own repository keeps %s sessions", got)
	}
	// It is done once; a token that is still valid does not fill it again,
	// and the handle can be taken by somebody else.
	if _, err := f.s.RemoveAccount(ctx, removalOf(person), billing, "live"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second time: %v", err)
	}
	if _, _, err := f.s.authenticateVerified(ctx, person); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("a sign-in after the deletion: %v", err)
	}
	next := f.user("next")
	if _, err := f.s.UpdateProfile(ctx, next, &person.Username, nil, nil, nil); err != nil {
		t.Fatalf("the freed handle: %v", err)
	}
	// Restoring what is left still works for the other owner.
	id := f.text(`SELECT id FROM deletions WHERE subject_id=$1`, created.ID)
	if _, err := f.s.RestoreDeletion(ctx, other.ID, id, nil, nil); err != nil {
		t.Fatalf("restore by the other owner: %v", err)
	}
}

// The answers given when starting a trial, and every consent to advertising by
// e-mail, go with the account; another account keeps its own.
func TestPGAccountRemovalForgetsTrialAnswersAndConsent(t *testing.T) {
	f := newSpaceDeletionPG(t)
	person, other := f.leaver("answered"), f.user("staying")
	for _, account := range []string{person.ID, other.ID} {
		f.exec(`INSERT INTO billing_trial_answers (account_id, name, job_level, role, company_size, purposes, purpose_other, answered_at) VALUES ($1, 'Alex', 'lead', 'other', 's1', '{other}', 'notes', now())`, account)
		f.exec(`INSERT INTO marketing_consents (account_id, changed_at, consented, wording) VALUES ($1, now() - interval '1 day', true, 'v1'), ($1, now(), false, 'v1')`, account)
	}
	if _, err := f.s.RemoveAccount(f.ctx, removalOf(person), &recordedCancels{}, "live"); err != nil {
		t.Fatal(err)
	}
	const kept = `SELECT (SELECT count(*) FROM billing_trial_answers WHERE account_id=$1) || ' ' || (SELECT count(*) FROM marketing_consents WHERE account_id=$1)`
	if got := f.text(kept, person.ID); got != "0 0" {
		t.Errorf("answers and consents of the deleted account: %s", got)
	}
	if got := f.text(kept, other.ID); got != "1 2" {
		t.Errorf("answers and consents of the other account: %s", got)
	}
}

// So does the choice to show teammates what is not pushed yet.
func TestPGAccountRemovalForgetsWhoShowsWhatIsNotPushed(t *testing.T) {
	f := newSpaceDeletionPG(t)
	person, other := f.leaver("showing"), f.user("staying")
	repo := string(domain.HashContent([]byte("shown")))
	f.exec(`INSERT INTO repos(id,remote_url,default_branch,team,created_at) VALUES($1,'https://git.example.test/team/shown.git','main','{}',now())`, repo)
	for _, account := range []string{person.ID, other.ID} {
		f.exec(`INSERT INTO rest_shares (repo_id, account, since) VALUES ($1, $2, now())`, repo, account)
	}
	if _, err := f.s.RemoveAccount(f.ctx, removalOf(person), &recordedCancels{}, "live"); err != nil {
		t.Fatal(err)
	}
	if got := f.text(`SELECT string_agg(account, ' ') FROM rest_shares WHERE repo_id=$1`, repo); got != other.ID {
		t.Errorf("who still shows it: %s, want %s", got, other.ID)
	}
}

// The answers given when starting a trial go with the account, and the trial
// of its own space ends. One it started for others runs on, and that the
// account had its trials stays known by its bare ID. A request that was on its
// way when the account was deleted stores nothing for it.
func TestPGAccountRemovalEndsTheTrial(t *testing.T) {
	f := newSpaceDeletionPG(t)
	person, other := f.leaver("trying"), f.user("staying")
	org := f.organization(other, "tries-"+suffix())
	theirs := f.repository(other, org, "theirs")
	if _, err := f.s.CreateRepository(f.ctx, person, "mine"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	try := func(subject domain.BillingSubject, tier domain.BillingTier) string {
		t.Helper()
		end := domain.BillingTrialEnd(tier, now)
		sub, err := f.st.SaveBillingSubscription(f.ctx, domain.BillingSubscription{Provider: domain.BillingProviderOperator, SubscriptionID: domain.NewID("trial-"), Subject: subject, CreatedBy: person.ID,
			PlanID: domain.BillingPlanTrial, Tier: tier, Interval: domain.BillingMonthly, Quantity: 1, Status: domain.BillingActive, ActivatedAt: &now, CurrentPeriodEnd: &end})
		if err != nil {
			t.Fatal(err)
		}
		return sub.SubscriptionID
	}
	own := try(domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: f.text(`SELECT id FROM namespaces WHERE user_id=$1`, person.ID)}, domain.BillingTierPro)
	started := try(domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: theirs.ID}, domain.BillingTierBasic)
	name := "Answered " + suffix()
	if err := f.st.SaveBillingTrialAnswers(f.ctx, person.ID, domain.BillingTrialAnswers{Name: name, JobLevel: "lead", Role: "other", CompanySize: "s1", Purposes: []string{"other"}, PurposeOther: "for " + name}, now); err != nil {
		t.Fatal(err)
	}
	if plan := f.plan(person); len(plan.Refusals) != 0 {
		t.Fatalf("the plan: %+v", plan)
	}
	billing := &recordedCancels{}
	if _, err := f.s.RemoveAccount(f.ctx, removalOf(person), billing, "live"); err != nil {
		t.Fatal(err)
	}
	if len(billing.cancelled) != 0 {
		t.Fatalf("PayPal was asked about a trial: %v", billing.cancelled)
	}
	for _, text := range []string{name, person.Email, person.Name} {
		if found := f.holding(text); len(found) != 0 {
			t.Errorf("%q is still in %v", text, found)
		}
	}
	for id, runs := range map[string]bool{own: false, started: true} {
		trial, err := f.st.GetBillingSubscription(f.ctx, domain.BillingProviderOperator, id)
		if err != nil || trial.Entitles(time.Now()) != runs || trial.CreatedBy != person.ID {
			t.Errorf("the trial (runs %t): %+v %v", runs, trial, err)
		}
	}
	if tiers, err := f.st.BillingTrialTiers(f.ctx, person.ID); err != nil || len(tiers) != 2 {
		t.Errorf("the trials of the account: %v %v", tiers, err)
	}
	yes := true
	_, patched := f.st.UpdateUserPreferences(f.ctx, person.ID, domain.UserPreferencesPatch{MarketingConsent: &yes})
	for what, err := range map[string]error{"a consent": f.st.SaveMarketingConsent(f.ctx, person.ID, true, now), "a consent of the settings": patched,
		"answers": f.st.SaveBillingTrialAnswers(f.ctx, person.ID, domain.BillingTrialAnswers{Name: name, JobLevel: "lead", Role: "it", CompanySize: "s1", Purposes: []string{"audit"}}, now)} {
		if !errors.Is(err, domain.ErrUnauthorized) {
			t.Errorf("%s after the deletion: %v", what, err)
		}
	}
	if left := f.text(`SELECT (SELECT count(*) FROM billing_trial_answers WHERE account_id=$1) || ' ' || (SELECT count(*) FROM marketing_consents WHERE account_id=$1)`, person.ID); left != "0 0" {
		t.Errorf("answers and consents after the deletion: %s", left)
	}
}

// The only owner of an organization or enterprise, and the owner of an
// organization's repository, hands it over first; a legal hold on what only
// they could restore stops it too. Nothing is changed.
func TestPGAccountRemovalRefusals(t *testing.T) {
	f := newSpaceDeletionPG(t)
	person, other := f.leaver("only"), f.user("second")
	org := f.organization(person, "only-"+suffix())
	repository := f.repository(person, org, "work")
	if _, err := f.s.CreateEnterprise(f.ctx, person, "Only", "only-ep-"+suffix()); err != nil {
		t.Fatal(err)
	}
	if got := f.plan(person).Refusals; len(got) != 3 {
		t.Fatalf("refused by %v", got)
	}
	if _, err := f.s.RemoveAccount(f.ctx, removalOf(person), nil, ""); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("the only owner: %v", err)
	}
	if user, err := f.st.GetUser(f.ctx, person.ID); err != nil || user.Email != person.Email {
		t.Fatalf("a refusal changed the account: %v", err)
	}
	if err := f.s.UpdateOrganizationMember(f.ctx, person.ID, org.ID, other.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	if got := f.plan(person); len(got.Refusals) != 2 || got.OrganizationRepositories[0].ID != repository.ID {
		t.Fatalf("with a second owner: %v", got.Refusals)
	}
}

// After an older backup was restored the deletion is repeated with the day
// it was done, without any other proof.
func TestPGAccountRemovalRepeated(t *testing.T) {
	f := newSpaceDeletionPG(t)
	person := f.user("again")
	request := AccountRemovalRequest{UserID: person.ID, Confirm: person.Username, DoneOn: "2999-01-01"}
	if _, err := f.s.RemoveAccount(f.ctx, request, nil, ""); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a day to come: %v", err)
	}
	request.DoneOn = "2026-12-01"
	if _, err := f.s.RemoveAccount(f.ctx, request, nil, ""); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an account made after that day: %v", err)
	}
	f.exec(`UPDATE users SET created_at='2026-11-30' WHERE id=$1`, person.ID)
	if _, err := f.s.RemoveAccount(f.ctx, request, nil, ""); err != nil {
		t.Fatal(err)
	}
	if !f.plan(person).User.AccountRemoved() {
		t.Fatal("the account is not empty")
	}
}

// The answer from the account's address is enough for the personal
// repositories, also those that were deleted before or by a run that failed;
// an organization deleted less than three months before needs the meeting.
func TestPGAccountRemovalAfterAnAnswer(t *testing.T) {
	f := newSpaceDeletionPG(t)
	person := f.leaver("answered")
	own, err := f.s.CreateRepository(f.ctx, person, "mine")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.DeleteRepository(f.ctx, person.ID, own.ID, person.Username+"/mine"); err != nil {
		t.Fatal(err)
	}
	if plan := f.plan(person); plan.MeetingNeeded || len(plan.EndedDeletions) != 1 {
		t.Fatalf("a personal repository deleted before: %+v", plan)
	}
	org := f.organization(person, "early-"+suffix())
	if err := f.s.DeleteOrganization(f.ctx, person.ID, org.ID, org.Slug); err != nil {
		t.Fatal(err)
	}
	request := removalOf(person)
	request.Meeting = ""
	if _, err := f.s.RemoveAccount(f.ctx, request, nil, ""); !f.plan(person).MeetingNeeded || !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an organization deleted now, without a meeting: %v", err)
	}
	f.exec(`UPDATE deletions SET deleted_at=now()-interval '4 months' WHERE subject_id=$1`, org.ID)
	if _, err := f.s.CreateRepository(f.ctx, person, "second"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RemoveAccount(f.ctx, request, nil, ""); err != nil {
		t.Fatal(err)
	}
	if got := f.text(`SELECT count(*)::text FROM deletions WHERE deleted_by=$1 AND state='finalizing'`, person.ID); got != "3" {
		t.Fatalf("%s deletions go for good, want 3", got)
	}
}

// Nobody can take a handle that looks like a deleted account's.
func TestPGHandlesOfDeletedAccountsAreReserved(t *testing.T) {
	f := newSpaceDeletionPG(t)
	user := f.user("taker")
	handle := "deleted-abcd1234"
	if _, err := f.s.UpdateProfile(f.ctx, user, &handle, nil, nil, nil); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("a user's handle: %v", err)
	}
	if _, err := f.s.CreateOrganization(f.ctx, user, "Org", handle); !errors.Is(err, domain.ErrValidation) {
		t.Errorf("an organization: %v", err)
	}
	if _, err := f.s.CreateEnterprise(f.ctx, user, "Enterprise", handle); !errors.Is(err, domain.ErrValidation) {
		t.Errorf("an enterprise: %v", err)
	}
	org := f.organization(user, "renamed-"+suffix())
	if _, err := f.s.RenameCollaborationSpace(f.ctx, user.ID, "organization", org.ID, org.Slug, handle); !errors.Is(err, domain.ErrValidation) {
		t.Errorf("a renamed organization: %v", err)
	}
	first, _, err := f.s.authenticateVerified(f.ctx, domain.User{ID: domain.NewID("u_"), Email: handle + "@example.test"})
	if err != nil || domain.DeletedAccountHandle(first.Username) {
		t.Errorf("a new account got %q: %v", first.Username, err)
	}
}
