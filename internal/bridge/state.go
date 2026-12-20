package bridge

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxSessions = 1000
	sessionTTL  = 2 * time.Hour
)

type SessionEntry struct {
	ConversationID string `json:"conversation_id"`
	MessageID      string `json:"message_id"`
	ToolsSignature string `json:"tools_signature"`
	Model          string `json:"model"`
	UpdatedAt      int64  `json:"updated_at"`
}

type SessionStore struct {
	mu       sync.RWMutex
	path     string
	sessions map[string]SessionEntry
	locksMu  sync.Mutex
	locks    map[string]*sync.Mutex
}

func NewSessionStore(dataDir string) *SessionStore {
	s := &SessionStore{
		sessions: make(map[string]SessionEntry),
		locks:    make(map[string]*sync.Mutex),
	}
	if strings.TrimSpace(dataDir) != "" {
		s.path = filepath.Join(dataDir, "sessions.json")
		s.load()
	}
	return s
}

func (s *SessionStore) LockKey(key string) func() {
	s.locksMu.Lock()
	m, ok := s.locks[key]
	if !ok {
		m = &sync.Mutex{}
		s.locks[key] = m
	}
	s.locksMu.Unlock()
	m.Lock()
	return m.Unlock
}

func (s *SessionStore) Get(key string) (SessionEntry, bool) {
	s.mu.RLock()
	entry, ok := s.sessions[key]
	s.mu.RUnlock()
	if !ok {
		return SessionEntry{}, false
	}
	if time.Since(time.Unix(entry.UpdatedAt, 0)) > sessionTTL {
		s.Delete(key)
		return SessionEntry{}, false
	}
	return entry, true
}

func (s *SessionStore) Set(key string, entry SessionEntry) {
	entry.UpdatedAt = time.Now().Unix()
	s.mu.Lock()
	s.sessions[key] = entry
	s.pruneLocked()
	s.saveLocked()
	s.mu.Unlock()
}

func (s *SessionStore) Delete(key string) {
	s.mu.Lock()
	delete(s.sessions, key)
	s.saveLocked()
	s.mu.Unlock()
}

func (s *SessionStore) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.sessions)
}

func (s *SessionStore) pruneLocked() {
	cutoff := time.Now().Add(-sessionTTL).Unix()
	for k, v := range s.sessions {
		if v.UpdatedAt < cutoff {
			delete(s.sessions, k)
		}
	}
	if len(s.sessions) <= maxSessions {
		return
	}
	type kv struct {
		k string
		t int64
	}
	items := make([]kv, 0, len(s.sessions))
	for k, v := range s.sessions {
		items = append(items, kv{k: k, t: v.UpdatedAt})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].t < items[j].t })
	for i := 0; i < len(items)-maxSessions; i++ {
		delete(s.sessions, items[i].k)
	}
}

func (s *SessionStore) load() {
	if s.path == "" {
		return
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var loaded map[string]SessionEntry
	if err := json.Unmarshal(raw, &loaded); err == nil && loaded != nil {
		s.sessions = loaded
		s.pruneLocked()
	}
}

func (s *SessionStore) saveLocked() {
	if s.path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	raw, err := json.MarshalIndent(s.sessions, "", "  ")
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, s.path)
	}
}

// ComputeSessionKey hashes the conversation anchor + tool signature + model + explicit session hint.
func ComputeSessionKey(messages []OpenAIMessage, toolsSig, model, hint string) string {
	h := sha256.New()
	h.Write([]byte(model))
	h.Write([]byte("|"))
	h.Write([]byte(toolsSig))
	h.Write([]byte("|"))
	if strings.TrimSpace(hint) != "" {
		h.Write([]byte("hint:"))
		h.Write([]byte(strings.TrimSpace(hint)))
	} else {
		for _, m := range messages {
			if strings.EqualFold(m.Role, "user") {
				h.Write([]byte("first_user:"))
				h.Write([]byte(NormalizeContent(m.Content)))
				break
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// AccountRecord represents a synced ChatGPT access token account.
type AccountRecord struct {
	ID            string    `json:"id"`
	Email         string    `json:"email,omitempty"`
	Label         string    `json:"label,omitempty"`
	AccessToken   string    `json:"access_token"`
	Source        string    `json:"source,omitempty"` // "extension-http", "extension-ws", "manual", "auth-file"
	Enabled       bool      `json:"enabled"`
	ExpiresAt     time.Time `json:"expires_at,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
	CooldownUntil  time.Time            `json:"cooldown_until,omitempty"`
	ModelCooldowns map[string]time.Time `json:"model_cooldowns,omitempty"`
	LastError      string               `json:"last_error,omitempty"`
}

func (a AccountRecord) IsExpired() bool {
	return !a.ExpiresAt.IsZero() && time.Now().After(a.ExpiresAt)
}

func (a AccountRecord) IsReady() bool {
	if !a.Enabled || strings.TrimSpace(a.AccessToken) == "" {
		return false
	}
	if a.IsExpired() {
		return false
	}
	if !a.CooldownUntil.IsZero() && time.Now().Before(a.CooldownUntil) {
		return false
	}
	return true
}

func (a AccountRecord) IsReadyForModel(model string) bool {
	if !a.IsReady() {
		return false
	}
	model = strings.ToLower(strings.TrimSpace(model))
	if model != "" && a.ModelCooldowns != nil {
		if until, ok := a.ModelCooldowns[model]; ok && !until.IsZero() && time.Now().Before(until) {
			return false
		}
	}
	return true
}

type AccountStore struct {
	mu       sync.RWMutex
	path     string
	accounts map[string]AccountRecord
	rr       atomic.Uint64
}

func NewAccountStore(dataDir string) *AccountStore {
	st := &AccountStore{
		accounts: make(map[string]AccountRecord),
	}
	if strings.TrimSpace(dataDir) != "" {
		st.path = filepath.Join(dataDir, "accounts.json")
		st.load()
	}
	return st
}

// UpsertToken saves or updates an account from a ChatGPT JWT access token.
// Returns (record, action) where action is "added" or "updated".
func (s *AccountStore) UpsertToken(token, email, label, source string) (AccountRecord, string) {
	token = strings.TrimSpace(token)
	token = strings.TrimPrefix(token, "Bearer ")
	token = strings.TrimSpace(token)

	jwtEmail, jwtExp := InspectJWT(token)
	if strings.TrimSpace(email) == "" {
		email = jwtEmail
	}
	email = strings.ToLower(strings.TrimSpace(email))

	id := email
	if id == "" {
		sum := sha256.Sum256([]byte(token))
		id = "chatgpt-" + hex.EncodeToString(sum[:6])
	}
	if strings.TrimSpace(label) == "" {
		if email != "" {
			label = email
		} else {
			label = id
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	_, existed := s.accounts[id]
	rec := AccountRecord{
		ID:          id,
		Email:       email,
		Label:       label,
		AccessToken: token,
		Source:      source,
		Enabled:     true,
		ExpiresAt:   jwtExp,
		UpdatedAt:   time.Now().UTC(),
	}
	s.accounts[id] = rec
	s.saveLocked()
	if existed {
		return rec, "updated"
	}
	return rec, "added"
}

func (s *AccountStore) Delete(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.accounts[id]; !ok {
		return false
	}
	delete(s.accounts, id)
	s.saveLocked()
	return true
}

func (s *AccountStore) SetEnabled(id string, enabled bool) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.accounts[id]
	if !ok {
		return false
	}
	rec.Enabled = enabled
	s.accounts[id] = rec
	s.saveLocked()
	return true
}

func (s *AccountStore) MarkCooldown(id string, duration time.Duration, reason string) {
	id = strings.ToLower(strings.TrimSpace(id))
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.accounts[id]
	if !ok {
		return
	}
	rec.CooldownUntil = time.Now().Add(duration)
	rec.LastError = reason
	s.accounts[id] = rec
	s.saveLocked()
}

func (s *AccountStore) MarkModelCooldown(id, model string, duration time.Duration, reason string) {
	model = strings.ToLower(strings.TrimSpace(model))
	if model == "" {
		s.MarkCooldown(id, duration, reason)
		return
	}
	id = strings.ToLower(strings.TrimSpace(id))
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.accounts[id]
	if !ok {
		return
	}
	if rec.ModelCooldowns == nil {
		rec.ModelCooldowns = make(map[string]time.Time)
	}
	rec.ModelCooldowns[model] = time.Now().Add(duration)
	rec.LastError = reason
	s.accounts[id] = rec
	s.saveLocked()
}

func (s *AccountStore) ClearCooldowns() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, rec := range s.accounts {
		rec.CooldownUntil = time.Time{}
		rec.ModelCooldowns = nil
		rec.LastError = ""
		s.accounts[id] = rec
	}
	s.saveLocked()
}

func (s *AccountStore) Get(id string) (AccountRecord, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.accounts[id]
	return rec, ok
}

func (s *AccountStore) List() []AccountRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AccountRecord, 0, len(s.accounts))
	for _, rec := range s.accounts {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// PickReady returns a pinned account if ready, otherwise round-robins across ready accounts.
func (s *AccountStore) PickReady(pinnedID string) (AccountRecord, bool) {
	return s.PickReadyForModel(pinnedID, "")
}

// PickReadyForModel returns a pinned account if ready for the given model,
// otherwise round-robins across accounts ready for that model.
func (s *AccountStore) PickReadyForModel(pinnedID, model string) (AccountRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if pinnedID = strings.ToLower(strings.TrimSpace(pinnedID)); pinnedID != "" {
		if rec, ok := s.accounts[pinnedID]; ok && rec.IsReadyForModel(model) {
			return rec, true
		}
	}
	ready := make([]AccountRecord, 0, len(s.accounts))
	for _, rec := range s.accounts {
		if rec.IsReadyForModel(model) {
			ready = append(ready, rec)
		}
	}
	if len(ready) == 0 {
		return AccountRecord{}, false
	}
	sort.Slice(ready, func(i, j int) bool { return ready[i].ID < ready[j].ID })
	idx := s.rr.Add(1) - 1
	return ready[idx%uint64(len(ready))], true
}

func (s *AccountStore) HasReady() bool {
	_, ok := s.PickReady("")
	return ok
}

func (s *AccountStore) load() {
	if s.path == "" {
		return
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var loaded map[string]AccountRecord
	if err := json.Unmarshal(raw, &loaded); err == nil && loaded != nil {
		s.accounts = loaded
	}
}

func (s *AccountStore) saveLocked() {
	if s.path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	raw, err := json.MarshalIndent(s.accounts, "", "  ")
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, s.path)
	}
}

// InspectJWT decodes the payload of a JWT access token without verifying the signature
// to extract email and expiration time for display and expiry tracking.
func InspectJWT(token string) (email string, expiresAt time.Time) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return "", time.Time{}
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", time.Time{}
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", time.Time{}
	}
	if exp, ok := claims["exp"].(float64); ok && exp > 0 {
		expiresAt = time.Unix(int64(exp), 0).UTC()
	}
	if profile, ok := claims["https://api.openai.com/profile"].(map[string]any); ok {
		if e, ok := profile["email"].(string); ok && strings.TrimSpace(e) != "" {
			email = strings.TrimSpace(e)
		}
	}
	if email == "" {
		if e, ok := claims["email"].(string); ok {
			email = strings.TrimSpace(e)
		}
	}
	return email, expiresAt
}
