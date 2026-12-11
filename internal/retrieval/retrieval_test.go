package retrieval

import (
	"testing"

	"centrext/internal/domain"
)

func TestBuildMatchIsSafe(t *testing.T) {
	cases := map[string]string{
		"Which database should we use?":  `"database"*`,
		`postgres" OR title:* NEAR(x y)`: `"postgres"* OR "title"* OR "near"*`,
		"":                               "",
		"a ? !":                          "",
		"Postgres postgres outbox":       `"postgres"* OR "outbox"*`,
	}
	for in, want := range cases {
		if got := BuildMatch(in); got != want {
			t.Errorf("BuildMatch(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRankPrefersTrustOnEqualMatch(t *testing.T) {
	hits := []domain.SearchHit{
		{Context: domain.Context{ID: "agent", HeadTrust: domain.TrustAgentReported}, Lexical: 2},
		{Context: domain.Context{ID: "user", HeadTrust: domain.TrustUserVerified}, Lexical: 2},
		{Context: domain.Context{ID: "weak", HeadTrust: domain.TrustUserVerified}, Lexical: 0.5},
	}
	r := Rank(hits)
	// "weak" scores 0.25 of the top result, below DefaultWeights.MinRelative, so it's dropped.
	if len(r) != 2 || r[0].Hit.Context.ID != "user" || r[1].Hit.Context.ID != "agent" {
		t.Fatalf("got %+v", r)
	}
	if r[0].Score != 1 {
		t.Fatalf("top score = %v", r[0].Score)
	}
}

func ids(r []Scored) []string {
	var out []string
	for _, s := range r {
		out = append(out, s.Hit.Context.ID)
	}
	return out
}

func ctx(id string, trust domain.Trust) domain.Context {
	return domain.Context{ID: id, HeadTrust: trust}
}

// Without any vector, hybrid ranking is the lexical ranking.
func TestHybridWithoutVectorsEqualsLexical(t *testing.T) {
	hits := []domain.SearchHit{
		{Context: ctx("a", domain.TrustSessionConfirmed), Lexical: 3},
		{Context: ctx("b", domain.TrustUserVerified), Lexical: 2.5},
		{Context: ctx("c", domain.TrustUserVerified), Lexical: 0.4},
	}
	cands := make([]Candidate, len(hits))
	for i, h := range hits {
		cands[i] = Candidate{Context: h.Context, Lexical: h.Lexical, HasLexical: true}
	}
	lex, hyb := Rank(hits), DefaultWeights.Rank(cands)
	if len(lex) != len(hyb) {
		t.Fatalf("lexical %v, hybrid %v", ids(lex), ids(hyb))
	}
	for i := range lex {
		if lex[i] != hyb[i] {
			t.Fatalf("lexical %+v, hybrid %+v", lex, hyb)
		}
	}
	// b: 2.5/3 * 1.0 = 0.833 beats a: 1 * 0.8; c is under the relative cutoff.
	if got := ids(lex); len(got) != 2 || got[0] != "b" || got[1] != "a" {
		t.Fatalf("got %v", got)
	}
}

func TestHybridRankBlendsSignals(t *testing.T) {
	w := Weights{Semantic: 0.4, Lexical: 0.25, CosineFloor: 0.2, CosineCeil: 0.7, MinCosine: 0.35, MinRelative: 0.4}
	cands := []Candidate{
		// Strong lexical match, weak semantic.
		{Context: ctx("lex", domain.TrustUserVerified), Lexical: 4, HasLexical: true, Cosine: 0.25, HasVector: true},
		// Paraphrase: no lexical hit, strong semantic.
		{Context: ctx("sem", domain.TrustUserVerified), Cosine: 0.7, HasVector: true},
		// Semantic-only below MinCosine: never a candidate.
		{Context: ctx("noise", domain.TrustUserVerified), Cosine: 0.3, HasVector: true},
		// local_only item: lexical only, no vector.
		{Context: ctx("local", domain.TrustUserVerified), Lexical: 2, HasLexical: true},
	}
	r := w.Rank(cands)
	got := ids(r)
	if len(got) != 3 || got[0] != "sem" {
		t.Fatalf("got %v %+v", got, r)
	}
	for _, s := range r {
		if s.Hit.Context.ID == "noise" {
			t.Fatal("a semantic-only candidate below MinCosine must be dropped")
		}
		if s.Score < 0 || s.Score > 1 {
			t.Fatalf("score out of range: %+v", s)
		}
	}
	// sem: semantic 1.0 -> 0.4/0.65 = 0.615; lex: (0.4*0.1 + 0.25*1)/0.65 = 0.446; local: lexical 0.5.
	if r[0].Score != 0.615 || r[1].Hit.Context.ID != "local" || r[1].Score != 0.5 || r[2].Score != 0.446 {
		t.Fatalf("scores %+v", r)
	}
}

func TestHybridRankAppliesTrustAndCutoff(t *testing.T) {
	w := Weights{Semantic: 0.4, Lexical: 0.25, CosineFloor: 0.2, CosineCeil: 0.7, MinCosine: 0.35, MinRelative: 0.6}
	cands := []Candidate{
		{Context: ctx("agent", domain.TrustAgentReported), Cosine: 0.7, HasVector: true},
		{Context: ctx("user", domain.TrustUserVerified), Cosine: 0.7, HasVector: true},
		{Context: ctx("tail", domain.TrustUserVerified), Cosine: 0.4, HasVector: true},
	}
	got := ids(w.Rank(cands))
	// user 0.615, agent 0.308 (half trust), tail 0.246: both below 0.6 of the top.
	if len(got) != 1 || got[0] != "user" {
		t.Fatalf("got %v", got)
	}
	w.MinRelative = 0
	if got := ids(w.Rank(cands)); len(got) != 3 || got[1] != "agent" {
		t.Fatalf("without a cutoff: %v", got)
	}
}

func TestRankTieBreakIsDeterministic(t *testing.T) {
	a := []Candidate{
		{Context: ctx("z", domain.TrustUserVerified), Lexical: 1, HasLexical: true},
		{Context: ctx("m", domain.TrustUserVerified), Lexical: 1, HasLexical: true},
	}
	b := []Candidate{a[1], a[0]}
	if x, y := ids(DefaultWeights.Rank(a)), ids(DefaultWeights.Rank(b)); x[0] != "m" || y[0] != "m" {
		t.Fatalf("tie order depends on input: %v %v", x, y)
	}
}

func TestPromptTermsAndMatchedTerms(t *testing.T) {
	terms := PromptTerms("Please write a migration for the Orders table in PostgreSQL, please")
	want := []string{"migration", "orders", "table", "postgresql"}
	if len(terms) != len(want) {
		t.Fatalf("terms %v", terms)
	}
	for i := range want {
		if terms[i] != want[i] {
			t.Fatalf("terms %v, want %v", terms, want)
		}
	}
	if n := MatchedTerms(terms, "Orders live in PostgreSQL behind an outbox"); n != 2 {
		t.Fatalf("matched %d, want 2", n)
	}
	// Prefix matching like FTS5: "order" matches "orders", not the reverse.
	if MatchedTerms([]string{"order"}, "orders") != 1 || MatchedTerms([]string{"orders"}, "order") != 0 {
		t.Fatal("prefix matching")
	}
	if len(PromptTerms("can you fix it please")) != 0 {
		t.Fatal("request words alone are not search terms")
	}
}

func TestEstimateTokens(t *testing.T) {
	if EstimateTokens("abcdefgh") != 2 || EstimateTokens("") != 0 || EstimateTokens("abcde") != 2 {
		t.Fatal("token estimate off")
	}
}
