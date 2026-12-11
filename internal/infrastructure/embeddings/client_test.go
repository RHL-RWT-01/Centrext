package embeddings_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"centrext/internal/domain"
	"centrext/internal/infrastructure/embeddings"
)

func TestClientBatchesNormalizesAndSendsProviderFields(t *testing.T) {
	var calls []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer k-test" {
			http.Error(w, `{"error":{"message":"bad request"}}`, 400)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		calls = append(calls, body)
		in := body["input"].([]any)
		var data []map[string]any
		for i := len(in) - 1; i >= 0; i-- { // out of order on purpose
			data = append(data, map[string]any{"index": i, "embedding": []float64{3, 4, float64(i)}})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()

	cfg, err := embeddings.Config{Provider: embeddings.Voyage, BaseURL: "http://127.0.0.1" + strings.TrimPrefix(srv.URL, "http://127.0.0.1") + "/v1"}.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	c := embeddings.New(cfg, "k-test", 5*time.Second)
	texts := make([]string, embeddings.BatchSize+3)
	for i := range texts {
		texts[i] = fmt.Sprint("text ", i)
	}
	vs, err := c.Embed(context.Background(), texts, domain.EmbedQuery)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || len(vs) != len(texts) {
		t.Fatalf("calls=%d vectors=%d", len(calls), len(vs))
	}
	if calls[0]["input_type"] != "query" || calls[0]["model"] != "voyage-3.5-lite" {
		t.Fatalf("request: %v", calls[0])
	}
	if v := vs[0]; math.Abs(float64(v[0])-0.6) > 1e-6 || math.Abs(float64(v[1])-0.8) > 1e-6 {
		t.Fatalf("not normalized or out of order: %v", v)
	}
	if c.Model() != "voyage/voyage-3.5-lite" {
		t.Fatal(c.Model())
	}
}

func TestClientErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		w.Write([]byte(`{"error":{"message":"Incorrect API key provided"}}`))
	}))
	defer srv.Close()
	cfg, _ := embeddings.Config{Provider: embeddings.OpenAICompatible, BaseURL: srv.URL, Model: "m"}.Defaults()
	_, err := embeddings.New(cfg, "secret-key-value", time.Second).Embed(context.Background(), []string{"x"}, domain.EmbedDocument)
	if err == nil || !strings.Contains(err.Error(), "Incorrect API key") || strings.Contains(err.Error(), "secret-key-value") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigDefaults(t *testing.T) {
	if c, err := (embeddings.Config{Provider: "openai"}).Defaults(); err != nil || c.Model != "text-embedding-3-small" || c.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := (embeddings.Config{Provider: "openai", BaseURL: "http://example.com"}).Defaults(); err == nil {
		t.Fatal("plain http to a remote host must be refused")
	}
	if _, err := (embeddings.Config{Provider: "openai-compatible"}).Defaults(); err == nil {
		t.Fatal("openai-compatible needs a base URL and model")
	}
}

func TestClientOpenAIRequestShape(t *testing.T) {
	bodies := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		bodies <- body
		n := len(body["input"].([]any))
		var data []map[string]any
		for i := range n {
			data = append(data, map[string]any{"index": i, "embedding": []float64{0, 2}})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	cfg, err := embeddings.Config{Provider: embeddings.OpenAI, BaseURL: srv.URL + "/"}.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	long := "a" + strings.Repeat("é", 20000) // the byte limit falls inside a character
	vs, err := embeddings.New(cfg, "k", time.Second).Embed(context.Background(), []string{"  ", long}, domain.EmbedDocument)
	if err != nil {
		t.Fatal(err)
	}
	body := <-bodies
	if _, ok := body["input_type"]; ok || body["encoding_format"] != "float" || body["model"] != "text-embedding-3-small" {
		t.Fatalf("openai request: %v", body)
	}
	in := body["input"].([]any)
	if in[0] != "-" {
		t.Fatalf("empty input must be replaced: %q", in[0])
	}
	if s := in[1].(string); len(s) > 24000 || !utf8.ValidString(s) || len(s) < 23990 {
		t.Fatalf("long input must be cut to the limit on a character boundary: %d bytes", len(s))
	}
	if len(vs) != 2 || vs[1][1] != 1 {
		t.Fatalf("vectors %v", vs)
	}
}

func TestClientVoyageErrorDetailAndMalformedResponses(t *testing.T) {
	embed := func(status int, reply string) error {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			w.Write([]byte(reply))
		}))
		defer srv.Close()
		cfg, _ := embeddings.Config{Provider: embeddings.OpenAICompatible, BaseURL: srv.URL, Model: "m"}.Defaults()
		_, err := embeddings.New(cfg, "k", time.Second).Embed(context.Background(), []string{"a", "b"}, domain.EmbedQuery)
		return err
	}
	if err := embed(400, `{"detail":"input_type must be query or document"}`); err == nil ||
		!strings.Contains(err.Error(), "input_type must be") || !strings.Contains(err.Error(), "400") {
		t.Fatalf("voyage detail: %v", err)
	}
	if err := embed(502, `<html>bad gateway</html>`); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("non-JSON error body: %v", err)
	}
	if err := embed(200, `{"data":[{"index":0,"embedding":[1]}]}`); err == nil {
		t.Fatal("fewer vectors than inputs must fail")
	}
	if err := embed(200, `{"data":[{"index":0,"embedding":[1]},{"index":0,"embedding":[1]}]}`); err == nil {
		t.Fatal("a duplicate index must fail")
	}
}

func TestBaseURLMustBeHTTPSOrLocal(t *testing.T) {
	ok := []string{"https://api.example.com/v1", "http://localhost:11434/v1", "http://127.0.0.1:8080"}
	bad := []string{"http://example.com/v1", "http://localhost.example.com/v1", "http://127.0.0.1.nip.io/v1",
		"ftp://example.com", "api.example.com/v1", "https://user:pass@example.com/v1"}
	for _, u := range ok {
		if _, err := (embeddings.Config{Provider: embeddings.OpenAICompatible, Model: "m", BaseURL: u}).Defaults(); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range bad {
		if _, err := (embeddings.Config{Provider: embeddings.OpenAICompatible, Model: "m", BaseURL: u}).Defaults(); err == nil {
			t.Errorf("%s must be refused", u)
		}
	}
	if _, err := (embeddings.Config{Provider: "cohere"}).Defaults(); err == nil {
		t.Error("unknown providers must be refused")
	}
}

func TestKeyEnvOrder(t *testing.T) {
	cases := map[string][]string{
		embeddings.OpenAI:           {"CENTREXT_EMBEDDINGS_KEY", "OPENAI_API_KEY"},
		embeddings.Voyage:           {"CENTREXT_EMBEDDINGS_KEY", "VOYAGE_API_KEY"},
		embeddings.OpenAICompatible: {"CENTREXT_EMBEDDINGS_KEY"},
	}
	for p, want := range cases {
		if got := embeddings.KeyEnv(p); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
}

func TestConfigFileRoundTripHoldsNoSecret(t *testing.T) {
	home := t.TempDir()
	if _, ok, err := embeddings.LoadConfig(home); ok || err != nil {
		t.Fatalf("no config yet: %v %v", ok, err)
	}
	cfg, _ := embeddings.Config{Provider: embeddings.Voyage}.Defaults()
	if err := embeddings.SaveConfig(home, cfg); err != nil {
		t.Fatal(err)
	}
	got, ok, err := embeddings.LoadConfig(home)
	if err != nil || !ok || got != cfg {
		t.Fatalf("%+v %v %v", got, ok, err)
	}
	path := filepath.Join(home, embeddings.ConfigFile)
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("config mode %v", st.Mode().Perm())
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(strings.ToLower(string(b)), "key") {
		t.Fatalf("config file must hold no key: %s", b)
	}
	if err := embeddings.RemoveConfig(home); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := embeddings.LoadConfig(home); ok {
		t.Fatal("removed config still loads")
	}
}

func TestCosine(t *testing.T) {
	if embeddings.Cosine([]float32{1, 0}, []float32{1, 0}) != 1 || embeddings.Cosine([]float32{1}, []float32{1, 0}) != 0 {
		t.Fatal("cosine")
	}
}
