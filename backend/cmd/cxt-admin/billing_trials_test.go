//go:build postgres

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestBillingTrialsOptions(t *testing.T) {
	for _, args := range [][]string{{"extra"}, {"--apply"}, {"--answers", "--mail-list"}, {"--answers", "--delete-answers", "alex"}, {"--answers", "--apply"}} {
		if _, err := parseBillingTrialsOptions(args, ""); err == nil || !strings.Contains(err.Error(), "usage: cxt-admin billing-trials") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if _, err := parseBillingTrialsOptions([]string{"-h"}, ""); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
	if o, err := parseBillingTrialsOptions([]string{"--answers"}, ""); err != nil || !o.answers || o.directory != "schemas/db/migrations" {
		t.Fatalf("defaults %+v %v", o, err)
	}
	if o, err := parseBillingTrialsOptions([]string{"--mail-list"}, ""); err != nil || !o.mailList || o.answers {
		t.Fatalf("the mail list %+v %v", o, err)
	}
	if o, err := parseBillingTrialsOptions([]string{"--delete-answers", "alex", "--apply"}, ""); err != nil || o.forget != "alex" || !o.apply {
		t.Fatalf("deleting answers %+v %v", o, err)
	}
}

// The operator reads who tried what and what was answered: the counts, and the
// answers themselves only when asked for. A trial has its own word in the list
// of a space's subscriptions.
func TestBillingTrialsPGCommandLists(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("CXT_TEST_DSN"))
	if dsn == "" {
		t.Skip("CXT_TEST_DSN unset; requires a disposable local PostgreSQL fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	const migrations = "../../../schemas/db/migrations"
	if _, err := storage.ApplyMigrations(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CXT_POSTGRES_DSN", dsn)
	t.Setenv("CXT_MIGRATIONS_DIR", migrations)
	now := time.Now().UTC().Truncate(time.Second)
	person := func(name string) (domain.User, domain.Namespace) {
		t.Helper()
		user := domain.User{ID: domain.NewID("u_"), Username: name + domain.NewID("")[:10], Email: domain.NewID(name) + "@example.test", Name: name}
		if err := storage.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
		space := domain.Namespace{ID: domain.NewID("ns_"), Slug: user.Username, Kind: domain.NamespaceUser, UserID: user.ID, CreatedAt: now}
		if err := storage.CreateNamespace(ctx, space); err != nil {
			t.Fatal(err)
		}
		return user, space
	}
	try := func(user domain.User, space domain.Namespace, start, end time.Time) string {
		t.Helper()
		sub := domain.BillingSubscription{Provider: domain.BillingProviderOperator, SubscriptionID: domain.NewID("trial-"), Subject: domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: space.ID},
			CreatedBy: user.ID, PlanID: domain.BillingPlanTrial, Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Quantity: 1, Status: domain.BillingActive,
			CurrentPeriodEnd: &end, ActivatedAt: &start, CreatedAt: start, UpdatedAt: start}
		if _, err := storage.SaveBillingSubscription(ctx, sub); err != nil {
			t.Fatal(err)
		}
		if err := storage.SaveBillingTrialAnswers(ctx, user.ID, domain.BillingTrialAnswers{Name: "Answer of " + user.Username, JobLevel: "lead", Role: "platform", CompanySize: "s2_10",
			Purposes: []string{"review", "other"}, PurposeOther: "keeping notes"}, start); err != nil {
			t.Fatal(err)
		}
		return sub.SubscriptionID
	}
	alex, alexSpace := person("alex")
	mina, minaSpace := person("mina")
	running := try(alex, alexSpace, now, now.AddDate(0, 0, 14))
	ended := try(mina, minaSpace, now.AddDate(0, 0, -20), now.AddDate(0, 0, -6))
	if _, err := storage.EndBillingTrial(ctx, domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: minaSpace.ID}, now); err != nil {
		t.Fatal(err)
	}
	next := now.AddDate(0, 1, 0)
	if _, err := storage.SaveBillingSubscription(ctx, domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"), Subject: domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: minaSpace.ID},
		CreatedBy: mina.ID, PlanID: "P-TEST", Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Quantity: 1, Status: domain.BillingActive, ActivatedAt: &now, CurrentPeriodEnd: &next, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	listed := func(args ...string) (billingTrialsAnswer, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if err := runBillingTrials(ctx, args, &stdout, &stderr); err != nil {
			t.Fatal(err)
		}
		var answer billingTrialsAnswer
		if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
		return answer, stdout.String()
	}
	answer, text := listed()
	rows := map[string]domain.BillingTrialRow{}
	for _, row := range answer.Trials {
		rows[row.SubscriptionID] = row
	}
	if r := rows[running]; !r.Running || r.Bought || r.Slug != alexSpace.Slug || r.AccountID != alex.ID || r.Tier != domain.BillingTierPro || !r.StartedAt.Equal(now) || r.EndsAt == nil || !r.EndsAt.Equal(now.AddDate(0, 0, 14)) {
		t.Fatalf("the running trial: %+v", r)
	}
	if r := rows[ended]; r.Running || !r.Bought || r.Slug != minaSpace.Slug || r.EndsAt == nil || !r.EndsAt.Equal(now.AddDate(0, 0, -6)) {
		t.Fatalf("the ended trial: %+v", r)
	}
	if answer.Answered["job_level"]["lead"] < 2 || answer.Answered["role"]["platform"] < 2 || answer.Answered["company_size"]["s2_10"] < 2 || answer.Answered["purposes"]["review"] < 2 || answer.Answered["purposes"]["other"] < 2 {
		t.Fatalf("the counts: %v", answer.Answered)
	}
	if answer.Answers != nil || strings.Contains(text, "Answer of") || strings.Contains(text, "keeping notes") {
		t.Fatalf("answers nobody asked for: %s", text)
	}
	if _, text := listed("--answers"); !strings.Contains(text, "Answer of "+alex.Username) || !strings.Contains(text, "keeping notes") {
		t.Fatalf("the answers: %s", text)
	}

	// Only whose last word is yes is on the mail list, with an address, and
	// nothing about anybody else is in it.
	sam, _ := person("sam")
	kim, _ := person("kim")
	gone, _ := person("gone")
	first, _ := person("first")
	second, _ := person("second")
	say := func(user domain.User, words ...bool) {
		t.Helper()
		for _, word := range words {
			if err := storage.SaveMarketingConsent(ctx, user.ID, word, now); err != nil {
				t.Fatal(err)
			}
		}
	}
	say(alex, false, true)
	say(mina, true, false)
	say(sam, true)
	say(gone, true)
	// The first account's person went on with a second one, and said no there.
	say(first, true)
	now = now.Add(time.Second)
	say(second, false)
	gone.Email, second.Email = "", strings.ToUpper(first.Email)
	for _, user := range []domain.User{gone, second} {
		if err := storage.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	_, text = listed("--mail-list")
	var mail map[string][]map[string]any
	if err := json.Unmarshal([]byte(text), &mail); err != nil || len(mail) != 1 {
		t.Fatalf("the mail list: %s %v", text, err)
	}
	mailed := map[any]map[string]any{}
	for _, row := range mail["mail_list"] {
		mailed[row["email"]] = row
	}
	answers, _ := mailed[alex.Email]["answers"].(map[string]any)
	if row := mailed[alex.Email]; len(row) != 3 || row["name"] != "alex" || answers["name"] != "Answer of "+alex.Username || answers["purpose_other"] != "keeping notes" {
		t.Fatalf("alex on the mail list: %v", row)
	}
	if row := mailed[sam.Email]; len(row) != 2 || row["name"] != "sam" {
		t.Fatalf("sam, who never answered, on the mail list: %v", row)
	}
	for _, user := range []domain.User{mina, kim, gone, first, second} {
		if strings.Contains(text, user.Username) || strings.Contains(text, user.ID) || mailed[user.Email] != nil {
			t.Fatalf("%s is on the mail list: %s", user.Name, text)
		}
	}

	// A person asks for the answers to be deleted: theirs go, and nothing else.
	deletion := func(name string, args ...string) billingTrialAnswersDeletion {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if err := runBillingTrials(ctx, append([]string{"--delete-answers", name}, args...), &stdout, &stderr); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(stdout.String(), "Answer of") {
			t.Fatalf("answers in the report: %s", stdout.String())
		}
		var done billingTrialAnswersDeletion
		if err := json.Unmarshal(stdout.Bytes(), &done); err != nil || done.Username != name {
			t.Fatalf("%s: %v", stdout.String(), err)
		}
		return done
	}
	answered := func(user domain.User) bool {
		t.Helper()
		_, err := storage.BillingTrialAnswers(ctx, user.ID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}
	if done := deletion(alex.Username); !done.Answered || done.Deleted || !answered(alex) {
		t.Fatalf("before --apply: %+v", done)
	}
	if done := deletion(alex.Username, "--apply"); !done.Deleted || answered(alex) || !answered(mina) {
		t.Fatalf("with --apply: %+v", done)
	}
	if done := deletion(alex.Username, "--apply"); done.Answered || done.Deleted {
		t.Fatalf("a second time: %+v", done)
	}
	if done := deletion(sam.Username); done.Answered || done.Deleted {
		t.Fatalf("somebody who never answered: %+v", done)
	}
	if err := runBillingTrials(ctx, []string{"--delete-answers", "nobody-" + alex.Username, "--apply"}, &bytes.Buffer{}, &bytes.Buffer{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an unknown handle: %v", err)
	}
	if answer, _ := listed(); len(answer.Trials) < 2 {
		t.Fatalf("the trials stay: %+v", answer.Trials)
	}
	if consent, err := storage.MarketingConsent(ctx, alex.ID); err != nil || !consent.Consented {
		t.Fatalf("the consent stays: %+v %v", consent, err)
	}

	var stdout, stderr bytes.Buffer
	if err := runBillingGrant(ctx, []string{"--space", minaSpace.Slug, "--list"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	var grants struct {
		Subscriptions []struct {
			SubscriptionID string `json:"subscription_id"`
			Trial          bool   `json:"trial"`
		} `json:"subscriptions"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &grants); err != nil || len(grants.Subscriptions) != 2 {
		t.Fatalf("the subscriptions of a space: %s %v", stdout.String(), err)
	}
	for _, sub := range grants.Subscriptions {
		if sub.Trial != (sub.SubscriptionID == ended) {
			t.Fatalf("a trial and a purchase in the list: %s", stdout.String())
		}
	}
}
