package sqlite

import (
	"context"
	"slices"
	"testing"
	"time"

	"centrext/internal/domain"
)

// embedSeed adds a namespace with one live item and one item in each hidden
// state: deleted, superseded and expired.
func embedSeed(t *testing.T, s *Store, now time.Time) {
	t.Helper()
	past := now.Add(-time.Hour)
	err := s.InTx(context.Background(), func(tx domain.Tx) error {
		if err := tx.InsertNamespace(domain.Namespace{ID: "ns", Name: "shop", StorageMode: domain.StorageLocalPrimary, CreatedAt: now}); err != nil {
			return err
		}
		items := []domain.Context{
			{ID: "live", Status: domain.StatusActive},
			{ID: "deleted", Status: domain.StatusDeleted},
			{ID: "superseded", Status: domain.StatusSuperseded, SupersededBy: "live"},
			{ID: "expired", Status: domain.StatusActive, ExpiresAt: &past},
		}
		for _, c := range items {
			c.NamespaceID, c.Type, c.CurrentVersion, c.HeadTrust = "ns", domain.TypeFact, 1, domain.TrustUserVerified
			c.CreatedAt, c.UpdatedAt = now, now
			if err := tx.InsertContext(c); err != nil {
				return err
			}
			if err := tx.InsertRevision(domain.Revision{ID: "r-" + c.ID, ContextID: c.ID, Version: 1, Title: c.ID, Body: "body of " + c.ID,
				Trust: domain.TrustUserVerified, AuthorKind: domain.ActorUser, AuthorID: "u", CreatedAt: now}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func missing(t *testing.T, s *Store, model string, nsIDs []string, now time.Time) []domain.EmbedJob {
	t.Helper()
	var jobs []domain.EmbedJob
	if err := s.Read(context.Background(), func(tx domain.Tx) error {
		var err error
		jobs, err = tx.MissingEmbeddings(model, nsIDs, now, 10)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return jobs
}

func embedded(t *testing.T, s *Store, model string, now time.Time) []string {
	t.Helper()
	var out []string
	if err := s.Read(context.Background(), func(tx domain.Tx) error {
		ecs, err := tx.EmbeddedContexts(domain.EmbeddingFilter{Model: model, NamespaceIDs: []string{"ns"}, NotExpiredAt: now})
		for _, e := range ecs {
			out = append(out, e.Context.ID)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func put(t *testing.T, s *Store, id string, version int, model string, v []float32, now time.Time) {
	t.Helper()
	if err := s.InTx(context.Background(), func(tx domain.Tx) error {
		return tx.PutEmbedding(id, version, model, v, now)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestEmbeddingsFollowHeadVersionAndModel(t *testing.T) {
	s, _ := openTemp(t)
	defer s.Close()
	now := time.Now().UTC()
	embedSeed(t, s, now)

	jobs := missing(t, s, "m/a", []string{"ns"}, now)
	if len(jobs) != 1 || jobs[0].ContextID != "live" || jobs[0].Version != 1 || jobs[0].Title != "live" || jobs[0].Body != "body of live" {
		t.Fatalf("only the live head needs a vector: %+v", jobs)
	}
	if jobs := missing(t, s, "m/a", nil, now); len(jobs) != 0 {
		t.Fatal("no namespaces, no jobs")
	}
	if jobs := missing(t, s, "m/a", []string{"other"}, now); len(jobs) != 0 {
		t.Fatal("jobs must stay inside the given namespaces")
	}

	// Vectors for hidden items, written directly, must never come back.
	for _, id := range []string{"live", "deleted", "superseded", "expired"} {
		put(t, s, id, 1, "m/a", []float32{0.6, 0.8}, now)
	}
	if got := embedded(t, s, "m/a", now); !slices.Equal(got, []string{"live"}) {
		t.Fatalf("semantic candidates must be live heads only: %v", got)
	}
	if jobs := missing(t, s, "m/a", []string{"ns"}, now); len(jobs) != 0 {
		t.Fatalf("live item has a current vector: %+v", jobs)
	}
	var ecs []domain.EmbeddedContext
	s.Read(context.Background(), func(tx domain.Tx) error {
		ecs, _ = tx.EmbeddedContexts(domain.EmbeddingFilter{Model: "m/a", NamespaceIDs: []string{"ns"}, NotExpiredAt: now})
		return nil
	})
	if len(ecs) != 1 || len(ecs[0].Vector) != 2 || ecs[0].Vector[0] != 0.6 || ecs[0].Vector[1] != 0.8 {
		t.Fatalf("vector round trip: %+v", ecs)
	}

	// Models are kept apart.
	if jobs := missing(t, s, "m/b", []string{"ns"}, now); len(jobs) != 1 {
		t.Fatalf("another model needs its own vector: %+v", jobs)
	}
	if got := embedded(t, s, "m/b", now); len(got) != 0 {
		t.Fatalf("vectors from another model must not be used: %v", got)
	}

	// A new version needs a new vector; the old one is no longer a candidate.
	if err := s.InTx(context.Background(), func(tx domain.Tx) error {
		if err := tx.InsertRevision(domain.Revision{ID: "r-live-2", ContextID: "live", Version: 2, Title: "live v2", Body: "changed",
			Trust: domain.TrustUserVerified, AuthorKind: domain.ActorUser, AuthorID: "u", CreatedAt: now}); err != nil {
			return err
		}
		c, err := tx.GetContext("live")
		if err != nil {
			return err
		}
		c.CurrentVersion = 2
		return tx.UpdateContext(c)
	}); err != nil {
		t.Fatal(err)
	}
	if jobs := missing(t, s, "m/a", []string{"ns"}, now); len(jobs) != 1 || jobs[0].Version != 2 || jobs[0].Body != "changed" {
		t.Fatalf("revised item needs a vector for v2: %+v", jobs)
	}
	if got := embedded(t, s, "m/a", now); len(got) != 0 {
		t.Fatalf("a vector of an old version must not be a candidate: %v", got)
	}
	var active, emb int
	s.Read(context.Background(), func(tx domain.Tx) error {
		var err error
		active, emb, err = tx.CountEmbeddings("m/a", []string{"ns"}, now)
		return err
	})
	if active != 1 || emb != 0 {
		t.Fatalf("count: active %d embedded %d", active, emb)
	}

	// The upsert replaces the vector, and never goes back to an older version.
	put(t, s, "live", 2, "m/a", []float32{1, 0}, now)
	put(t, s, "live", 1, "m/a", []float32{0, 1}, now)
	if got := embedded(t, s, "m/a", now); !slices.Equal(got, []string{"live"}) {
		t.Fatalf("v2 vector should be current: %v", got)
	}

	// Expiry is judged at query time.
	later := now.Add(48 * time.Hour)
	if err := s.InTx(context.Background(), func(tx domain.Tx) error {
		c, err := tx.GetContext("live")
		if err != nil {
			return err
		}
		exp := now.Add(24 * time.Hour)
		c.ExpiresAt = &exp
		return tx.UpdateContext(c)
	}); err != nil {
		t.Fatal(err)
	}
	if got := embedded(t, s, "m/a", later); len(got) != 0 {
		t.Fatalf("expired items must not be candidates: %v", got)
	}
	if jobs := missing(t, s, "m/a", []string{"ns"}, later); len(jobs) != 0 {
		t.Fatalf("expired items need no vector: %+v", jobs)
	}
}

func TestVectorEncodingRoundTrip(t *testing.T) {
	in := []float32{0, -1.5, 3.25, 1e-7}
	out, err := decodeVector(encodeVector(in))
	if err != nil || !slices.Equal(in, out) {
		t.Fatalf("%v %v", out, err)
	}
	if _, err := decodeVector([]byte{1, 2, 3}); err == nil {
		t.Fatal("a truncated blob must fail")
	}
}
