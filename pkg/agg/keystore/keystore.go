// Package keystore holds the Keys the user manages at runtime and hands them to
// upstream's key lookup.
//
// Upstream reads a Provider's keys from environment variables on every attempt
// (config.ProviderConfig.AllKeys: ENV, ENV_2 ... ENV_9, process env first,
// then dotenv files). Apply points each managed Provider at variables named
// AGG_KEY_<PROVIDER> that only this package writes, so a Key deleted here
// cannot come back from a .env file. Import seeds the store from the keys
// upstream would have used, and remembers deleted ids so they stay deleted.
package keystore

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/internal/atomicfile"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/proxy"
)

// MaxKeysPerProvider is how many keys upstream reads per Provider (ENV and
// ENV_2 ... ENV_9). Enabled keys past this position are kept but unused.
const MaxKeysPerProvider = 9

var (
	ErrNotFound  = errors.New("key not found")
	ErrDuplicate = errors.New("key already stored")
)

// Key is one API key for one Provider. ID is proxy.KeyFingerprint(Secret),
// the same id the attempt observer reports.
type Key struct {
	ID       string    `json:"id"`
	Provider string    `json:"provider"`
	Label    string    `json:"label,omitempty"`
	Secret   string    `json:"secret"`
	Enabled  bool      `json:"enabled"`
	AddedAt  time.Time `json:"added_at"`
}

// Patch changes a Key's label or enabled flag; nil fields stay as they are.
type Patch struct {
	Label   *string
	Enabled *bool
}

type fileData struct {
	Keys    []Key    `json:"keys"`
	Deleted []string `json:"deleted,omitempty"`
}

// Store is the set of managed Keys, saved to one JSON file (mode 0600).
type Store struct {
	path string

	mu      sync.Mutex
	keys    []Key // user order within each Provider
	deleted map[string]bool

	applyMu  sync.Mutex // serialises env writes
	onChange func()
}

// Open loads the store at path; a missing file is an empty store. A file
// that exists but cannot be read is an error: starting empty would let
// deleted keys come back through Import.
func Open(path string) (*Store, error) {
	s := &Store{path: path, deleted: map[string]bool{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var d fileData
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("keystore %s: %w", path, err)
	}
	s.keys = d.Keys
	for _, id := range d.Deleted {
		s.deleted[id] = true
	}
	return s, nil
}

// OnChange sets the function called after every successful change, once the
// file is saved. It runs outside the store's lock.
func (s *Store) OnChange(f func()) {
	s.mu.Lock()
	s.onChange = f
	s.mu.Unlock()
}

// Keys returns a copy of all Keys in user order.
func (s *Store) Keys() []Key {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Key(nil), s.keys...)
}

// Get returns one Key by id.
func (s *Store) Get(id string) (Key, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(id); i >= 0 {
		return s.keys[i], true
	}
	return Key{}, false
}

// Add stores a new enabled Key at the end of its Provider's list.
func (s *Store) Add(provider, secret, label string) (Key, error) {
	provider, secret = strings.TrimSpace(provider), strings.TrimSpace(secret)
	if provider == "" || secret == "" {
		return Key{}, errors.New("provider and secret are required")
	}
	k := Key{
		ID:       proxy.KeyFingerprint(secret),
		Provider: provider,
		Label:    strings.TrimSpace(label),
		Secret:   secret,
		Enabled:  true,
		AddedAt:  time.Now().UTC(),
	}
	err := s.change(func(keys []Key, deleted map[string]bool) ([]Key, error) {
		for _, e := range keys {
			if e.ID == k.ID {
				return nil, fmt.Errorf("%w (id %s, provider %s)", ErrDuplicate, e.ID, e.Provider)
			}
		}
		delete(deleted, k.ID)
		return append(keys, k), nil
	})
	return k, err
}

// Update applies a Patch to the Key with this id.
func (s *Store) Update(id string, p Patch) (Key, error) {
	var out Key
	err := s.change(func(keys []Key, _ map[string]bool) ([]Key, error) {
		i := indexOf(keys, id)
		if i < 0 {
			return nil, ErrNotFound
		}
		if p.Label != nil {
			keys[i].Label = strings.TrimSpace(*p.Label)
		}
		if p.Enabled != nil {
			keys[i].Enabled = *p.Enabled
		}
		out = keys[i]
		return keys, nil
	})
	return out, err
}

// Move puts the Key at position pos (0-based) among its Provider's Keys;
// a pos past the end moves it last.
func (s *Store) Move(id string, pos int) error {
	return s.change(func(keys []Key, _ map[string]bool) ([]Key, error) {
		i := indexOf(keys, id)
		if i < 0 {
			return nil, ErrNotFound
		}
		k := keys[i]
		rest := append(keys[:i:i], keys[i+1:]...)
		at, seen := len(rest), 0
		for j, e := range rest {
			if e.Provider != k.Provider {
				continue
			}
			if seen == pos {
				at = j
				break
			}
			seen++
			at = j + 1
		}
		out := append(rest[:at:at], k)
		return append(out, rest[at:]...), nil
	})
}

// Delete removes the Key and remembers its id, so Import never brings the
// same secret back from the environment.
func (s *Store) Delete(id string) error {
	return s.change(func(keys []Key, deleted map[string]bool) ([]Key, error) {
		i := indexOf(keys, id)
		if i < 0 {
			return nil, ErrNotFound
		}
		deleted[id] = true
		return append(keys[:i:i], keys[i+1:]...), nil
	})
}

// Import adds every key a Provider reads from its api_key_env variables
// (ENV, ENV_2 ...) that the store neither holds nor has deleted, labelled
// with the variable name. A literal api_key is config, often a placeholder
// for a local server, and is not imported. It returns how many keys it added.
func (s *Store) Import(cfg *config.Config) (int, error) {
	type found struct{ provider, label, secret string }
	var add []found
	for i := range cfg.Providers {
		p := cfg.Providers[i]
		if p.APIKeyEnv == "" {
			continue
		}
		label := p.APIKeyEnv
		p.APIKey = ""
		for _, secret := range p.AllKeys() {
			add = append(add, found{p.ID, label, secret})
		}
	}
	n := 0
	err := s.change(func(keys []Key, deleted map[string]bool) ([]Key, error) {
		now := time.Now().UTC()
		for _, f := range add {
			id := proxy.KeyFingerprint(f.secret)
			if deleted[id] || indexOf(keys, id) >= 0 {
				continue
			}
			keys = append(keys, Key{ID: id, Provider: f.provider, Label: f.label, Secret: f.secret, Enabled: true, AddedAt: now})
			n++
		}
		if n == 0 {
			return nil, errNoChange
		}
		return keys, nil
	})
	if errors.Is(err, errNoChange) {
		err = nil
	}
	return n, err
}

// Apply makes the store the only source of keys for every Provider that has
// api_key_env set or has Keys in the store: it points the Provider at
// EnvName(id) (dropping any literal api_key) and writes its enabled Keys, in
// user order, to ENV, ENV_2 ... ENV_9 in the process environment. Other
// Providers (keyless, or a literal api_key only) are left alone.
func (s *Store) Apply(cfg *config.Config) {
	byProvider := map[string][]string{}
	for _, k := range s.Keys() {
		if k.Enabled {
			byProvider[k.Provider] = append(byProvider[k.Provider], k.Secret)
		}
	}

	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		secrets, stored := byProvider[p.ID]
		if p.APIKeyEnv == "" && !stored {
			continue
		}
		if len(secrets) > MaxKeysPerProvider {
			log.Printf("keystore: %s has %d enabled keys; only the first %d are used", p.ID, len(secrets), MaxKeysPerProvider)
		}
		env := EnvName(p.ID)
		p.APIKeyEnv, p.APIKey = env, ""
		for j, name := range slotNames(env) {
			if j < len(secrets) {
				os.Setenv(name, secrets[j])
			} else {
				os.Unsetenv(name)
			}
		}
	}
}

// EnvName is the environment variable Apply uses for a Provider's first key.
func EnvName(provider string) string {
	var b strings.Builder
	b.WriteString("AGG_KEY_")
	for _, r := range strings.ToUpper(provider) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// Mask shows enough of a secret to recognise it: its first and last 4
// characters, or nothing for short secrets.
func Mask(secret string) string {
	if secret == "" {
		return ""
	}
	if len(secret) < 12 {
		return "…"
	}
	return secret[:4] + "…" + secret[len(secret)-4:]
}

func slotNames(env string) []string {
	names := []string{env}
	for i := 2; i <= MaxKeysPerProvider; i++ {
		names = append(names, fmt.Sprintf("%s_%d", env, i))
	}
	return names
}

var errNoChange = errors.New("no change")

// change runs f on copies of the state, saves the result, then commits it
// and notifies OnChange. On any error the state is left untouched.
func (s *Store) change(f func(keys []Key, deleted map[string]bool) ([]Key, error)) error {
	s.mu.Lock()
	keys := append([]Key(nil), s.keys...)
	deleted := make(map[string]bool, len(s.deleted))
	for id := range s.deleted {
		deleted[id] = true
	}
	keys, err := f(keys, deleted)
	if err == nil {
		err = save(s.path, keys, deleted)
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.keys, s.deleted = keys, deleted
	notify := s.onChange
	s.mu.Unlock()
	if notify != nil {
		notify()
	}
	return nil
}

// save writes the file atomically and private (atomicfile.Write).
func save(path string, keys []Key, deleted map[string]bool) error {
	d := fileData{Keys: keys}
	if d.Keys == nil {
		d.Keys = []Key{}
	}
	for id := range deleted {
		d.Deleted = append(d.Deleted, id)
	}
	sort.Strings(d.Deleted)
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, append(b, '\n'))
}

func (s *Store) index(id string) int { return indexOf(s.keys, id) }

func indexOf(keys []Key, id string) int {
	for i, k := range keys {
		if k.ID == id {
			return i
		}
	}
	return -1
}
