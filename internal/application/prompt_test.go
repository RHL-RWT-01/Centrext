package application_test

import (
	"testing"

	"centrext/internal/application"
	"centrext/internal/domain"
)

func TestPromptContextGateTrustAndExclusions(t *testing.T) {
	f := newFixture(t)
	claude := f.agent("claude-code")
	db := f.propose(claude, application.ProposeInput{Kind: domain.KindCreate, Origin: domain.OriginExplicit, Type: domain.TypeArchitecture,
		Title: "Orders database", Body: "Orders live in PostgreSQL behind a transactional outbox."}).Context.Context
	f.propose(claude, application.ProposeInput{Kind: domain.KindCreate, Origin: domain.OriginSilent, Type: domain.TypeObservation,
		Title: "Orders migration flaky", Body: "The orders migration in PostgreSQL timed out once."})

	ask := func(actor domain.Actor, prompt string, exclude ...string) []string {
		t.Helper()
		res, err := f.svc.PromptContext(f.ctx, actor, application.PromptQuery{Prompt: prompt, NamespaceID: f.ns.ID, Exclude: exclude})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, it := range res.Items {
			ids = append(ids, it.Context.ID)
		}
		return ids
	}
	if got := ask(claude, "write a migration for the orders table in postgresql"); len(got) != 1 || got[0] != db.ID {
		t.Fatalf("expected the architecture item only (agent_reported is never injected): %v", got)
	}
	if got := ask(claude, "can you order these functions alphabetically"); len(got) != 0 {
		t.Fatalf("one incidental word must not inject anything: %v", got)
	}
	if got := ask(claude, "write a migration for the orders table in postgresql", db.ID); len(got) != 0 {
		t.Fatalf("items already delivered this session must be skipped: %v", got)
	}
	if got := ask(claude, "postgresql"); len(got) != 0 {
		t.Fatalf("a prompt with fewer than DefaultMinTerms terms must inject nothing: %v", got)
	}
	elsewhere, err := f.svc.CreateNamespace(f.ctx, f.user, application.NewNamespace{Name: "elsewhere"})
	if err != nil {
		t.Fatal(err)
	}
	other := f.agent("cursor", elsewhere.ID)
	if _, err := f.svc.PromptContext(f.ctx, other, application.PromptQuery{Prompt: "orders postgresql", NamespaceID: f.ns.ID}); err == nil {
		t.Fatal("an agent without access must be refused")
	}
}

func TestPromptContextBudgetLimitAndUsage(t *testing.T) {
	f := newFixture(t)
	claude := f.agent("claude-code")
	for _, it := range [][2]string{
		{"Orders database", "Orders live in PostgreSQL behind a transactional outbox."},
		{"Orders read path", "Orders reads go to PostgreSQL replicas behind a pooler."},
	} {
		f.propose(claude, application.ProposeInput{Kind: domain.KindCreate, Origin: domain.OriginExplicit, Type: domain.TypeArchitecture,
			Title: it[0], Body: it[1]})
	}
	prompt := "write a migration for the orders table in postgresql"

	res, err := f.svc.PromptContext(f.ctx, claude, application.PromptQuery{Prompt: prompt, NamespaceID: f.ns.ID})
	if err != nil || len(res.Items) != 1 || !res.Truncated || res.TokensUsed > 400 {
		t.Fatalf("default limit is one item: %+v %v", res, err)
	}
	res, err = f.svc.PromptContext(f.ctx, claude, application.PromptQuery{Prompt: prompt, NamespaceID: f.ns.ID, TokenBudget: 5})
	if err != nil || len(res.Items) != 0 || !res.Truncated {
		t.Fatalf("items over the budget are dropped and flagged: %+v %v", res, err)
	}

	retrieved := func() int {
		t.Helper()
		stats, err := f.svc.CaptureStats(f.ctx, f.user)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, s := range stats {
			n += s.RetrievedByOther
		}
		return n
	}
	// The user's own lookups record no usage.
	if _, err := f.svc.PromptContext(f.ctx, f.user, application.PromptQuery{Prompt: prompt, NamespaceID: f.ns.ID, Limit: 2}); err != nil {
		t.Fatal(err)
	}
	if n := retrieved(); n != 0 {
		t.Fatalf("user prompt context recorded usage: %d", n)
	}
	cursor := f.agent("cursor")
	if res, err := f.svc.PromptContext(f.ctx, cursor, application.PromptQuery{Prompt: prompt, NamespaceID: f.ns.ID}); err != nil || len(res.Items) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if n := retrieved(); n != 1 {
		t.Fatalf("an agent's prompt context should record one retrieval, got %d", n)
	}
}
