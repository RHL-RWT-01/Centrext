package eval

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"centrext/internal/domain"
	"centrext/internal/fsutil"
)

// OfflineEmbedder is a deterministic domain.Embedder for the hybrid eval runs
// in go test: a hashed bag of content words, with a small synonym table so
// some paraphrases land close. It needs no network and no recorded vectors.
// It is a weak stand-in for a real model; its numbers guard the hybrid wiring
// against regressions and say little about real-world quality.
type OfflineEmbedder struct{}

var _ domain.Embedder = OfflineEmbedder{}

// offlineDims is the hashed vector size; collisions are rare at this size.
const offlineDims = 512

// Model implements domain.Embedder.
func (OfflineEmbedder) Model() string { return "offline/hashed-synonyms-v1" }

// Embed implements domain.Embedder. Documents and queries share one space.
func (OfflineEmbedder) Embed(_ context.Context, texts []string, _ domain.EmbedKind) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float64, offlineDims)
		for _, tok := range offlineTokens(t) {
			h := fnv.New32a()
			h.Write([]byte(tok))
			v[h.Sum32()%offlineDims]++
		}
		var n float64
		for _, x := range v {
			n += x * x
		}
		n = math.Sqrt(n)
		vec := make([]float32, offlineDims)
		for j, x := range v {
			if n > 0 {
				vec[j] = float32(x / n)
			}
		}
		out[i] = vec
	}
	return out, nil
}

// offlineTokens lowercases, drops stop words, folds plurals and maps
// synonyms to one concept token.
func offlineTokens(text string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}) {
		if len(w) < 2 || offlineStop[w] {
			continue
		}
		if c, ok := synonyms[w]; ok {
			out = append(out, "~"+c)
			continue
		}
		if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = w[:len(w)-1]
		}
		if c, ok := synonyms[w]; ok {
			w = "~" + c
		}
		out = append(out, w)
	}
	return out
}

var offlineStop = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`the and for with what how are is of to in on we do our an it be or at by
		this that should use using which where when why who can you your my me i us they them their there here
		from into about not no all any some does did has have was were been will would could just also then
		than so if as up out like get set make need want please one per each its new only`) {
		m[w] = true
	}
	return m
}()

// synonyms maps a word to its concept. Groups are broad engineering and
// everyday terms, not the eval's answers.
var synonyms = func() map[string]string {
	groups := [][]string{
		{"payment", "payments", "billing", "checkout", "charge", "charges", "pay"},
		{"auth", "authentication", "login", "logins", "signin", "session", "sessions", "token", "tokens", "jwt", "cookie", "cookies"},
		{"money", "price", "prices", "pricing", "cents", "currency", "amount", "amounts"},
		{"time", "times", "timestamp", "timestamps", "timezone", "timezones", "date", "dates", "utc", "datetime"},
		{"job", "jobs", "async", "background", "queue", "queues", "worker", "workers"},
		{"image", "images", "photo", "photos", "picture", "pictures"},
		{"translation", "translations", "translate", "localize", "localization", "i18n", "locale", "locales"},
		{"deploy", "deploys", "deployment", "deployments", "release", "releases", "rollout"},
		{"secret", "secrets", "credential", "credentials", "password", "passwords"},
		{"observability", "tracing", "traces", "metrics", "monitoring", "telemetry"},
		{"database", "databases", "db", "postgres", "postgresql", "sql"},
		{"error", "errors", "failure", "failures", "exception", "exceptions"},
		{"brief", "concise", "short", "terse", "succinct"},
		{"food", "diet", "meal", "meals", "dinner", "lunch", "recipe", "recipes"},
		{"backup", "backups", "restore", "recovery", "snapshot", "snapshots"},
		{"frontend", "react", "ui", "interface"},
	}
	m := map[string]string{}
	for _, g := range groups {
		for _, w := range g {
			m[w] = g[0]
		}
	}
	return m
}()

// VectorCache is a domain.Embedder that replays recorded vectors, so the
// hybrid eval runs offline and deterministically. With a live embedder set,
// it records vectors it doesn't have yet (ADR-023).
type VectorCache struct {
	mu      sync.Mutex
	model   string
	vectors map[string][]float32 // key: sha256(kind, text)
	live    domain.Embedder
	misses  int
}

type cacheFile struct {
	Model   string            `json:"model"`
	Vectors map[string]string `json:"vectors"` // base64 of little-endian float32
}

// LoadVectorCache reads a cache file. live may be nil (replay only).
func LoadVectorCache(path string, live domain.Embedder) (*VectorCache, error) {
	c := &VectorCache{vectors: map[string][]float32{}, live: live}
	if live != nil {
		c.model = live.Model()
	}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) && live != nil {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	var f cacheFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if live != nil && f.Model != live.Model() {
		return nil, fmt.Errorf("%s holds %s vectors, not %s", path, f.Model, live.Model())
	}
	c.model = f.Model
	for k, v := range f.Vectors {
		raw, err := base64.StdEncoding.DecodeString(v)
		if err != nil || len(raw)%4 != 0 {
			return nil, fmt.Errorf("%s: malformed vector %s", path, k)
		}
		vec := make([]float32, len(raw)/4)
		for i := range vec {
			vec[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))
		}
		c.vectors[k] = vec
	}
	return c, nil
}

func cacheKey(kind domain.EmbedKind, text string) string {
	h := sha256.Sum256([]byte(string(kind) + "\x00" + text))
	return hex.EncodeToString(h[:12])
}

// Model implements domain.Embedder.
func (c *VectorCache) Model() string { return c.model }

// Misses counts texts that had no recorded vector.
func (c *VectorCache) Misses() int { c.mu.Lock(); defer c.mu.Unlock(); return c.misses }

// Embed implements domain.Embedder.
func (c *VectorCache) Embed(ctx context.Context, texts []string, kind domain.EmbedKind) ([][]float32, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([][]float32, len(texts))
	var missing []int
	for i, t := range texts {
		if v, ok := c.vectors[cacheKey(kind, t)]; ok {
			out[i] = v
		} else {
			missing = append(missing, i)
		}
	}
	if len(missing) == 0 {
		return out, nil
	}
	c.misses += len(missing)
	if c.live == nil {
		return nil, fmt.Errorf("no recorded vector for %d text(s); record again (see internal/eval)", len(missing))
	}
	in := make([]string, len(missing))
	for j, i := range missing {
		in[j] = texts[i]
	}
	vs, err := c.live.Embed(ctx, in, kind)
	if err != nil {
		return nil, err
	}
	for j, i := range missing {
		out[i] = vs[j]
		c.vectors[cacheKey(kind, texts[i])] = vs[j]
	}
	return out, nil
}

// Save writes the cache. Output is deterministic (sorted keys).
func (c *VectorCache) Save(path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := cacheFile{Model: c.model, Vectors: map[string]string{}}
	for k, vec := range c.vectors {
		raw := make([]byte, 4*len(vec))
		for i, x := range vec {
			binary.LittleEndian.PutUint32(raw[i*4:], math.Float32bits(x))
		}
		f.Vectors[k] = base64.StdEncoding.EncodeToString(raw)
	}
	b, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, append(b, '\n'), 0o644)
}
