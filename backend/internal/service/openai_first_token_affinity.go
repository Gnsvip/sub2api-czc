package service

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tidwall/gjson"
)

// A slow turn is not an account outage. Keep local, expiring hints separate
// from quota/health gates. Store only opaque session keys, account IDs and
// timing data. Losing the cache simply restores ordinary scheduling.
const (
	firstTokenHistory      = 10 * time.Minute
	firstTokenAvoid        = 5 * time.Minute
	firstTokenScopeLimit   = 8192
	firstTokenAccountLimit = 16
)

type firstTokenScope [sha256.Size]byte
type firstTokenSessionScope [sha256.Size]byte
type firstTokenStreak struct {
	success time.Time
	last    time.Time
	count   int
}
type firstTokenHistoryEntry struct {
	scope    firstTokenScope
	last     time.Time
	accounts map[int64]firstTokenStreak
}
type firstTokenHistoryStore struct {
	sync.Mutex
	order   list.List
	entries map[firstTokenScope]*list.Element
}

var firstTokenHistoryCache = firstTokenHistoryStore{entries: make(map[firstTokenScope]*list.Element)}

func (s *firstTokenHistoryStore) remove(elem *list.Element) {
	delete(s.entries, elem.Value.(*firstTokenHistoryEntry).scope)
	s.order.Remove(elem)
}

func (s *firstTokenHistoryStore) snapshot(scope firstTokenScope, now time.Time) []int64 {
	s.Lock()
	defer s.Unlock()
	var avoided []int64
	if e := s.entries[scope]; e != nil {
		for id, streak := range e.Value.(*firstTokenHistoryEntry).accounts {
			if streak.count >= 2 && now.Sub(streak.last) < firstTokenAvoid {
				avoided = append(avoided, id)
			}
		}
	}
	return avoided
}

func (s *firstTokenHistoryStore) record(scope firstTokenScope, id int64, timeout bool, now time.Time) int {
	return s.recordAt(scope, id, timeout, now, now)
}

// An authenticated notice can race an already completed, newer turn. Its
// scope includes the identity, key, group and session as well as model/effort.
func (s *firstTokenHistoryStore) recordAt(scope firstTokenScope, id int64, timeout bool, started, now time.Time) int {
	s.Lock()
	defer s.Unlock()
	for e := s.order.Front(); e != nil && now.Sub(e.Value.(*firstTokenHistoryEntry).last) >= firstTokenHistory; e = s.order.Front() {
		s.remove(e)
	}
	e := s.entries[scope]
	if e == nil {
		if len(s.entries) >= firstTokenScopeLimit {
			s.remove(s.order.Front())
		}
		e = s.order.PushBack(&firstTokenHistoryEntry{scope: scope, accounts: make(map[int64]firstTokenStreak)})
		s.entries[scope] = e
	}
	s.order.MoveToBack(e)
	entry := e.Value.(*firstTokenHistoryEntry)
	entry.last = now
	streak, exists := entry.accounts[id]
	if !exists && len(entry.accounts) >= firstTokenAccountLimit {
		var oldest int64
		for candidate, sample := range entry.accounts {
			if oldest == 0 || sample.last.Before(entry.accounts[oldest].last) {
				oldest = candidate
			}
		}
		delete(entry.accounts, oldest)
	}
	if !timeout {
		// Fence even a first success, before any delayed relay notice arrives.
		entry.accounts[id] = firstTokenStreak{last: now, success: now}
		return 0
	}
	if !started.After(streak.success) {
		return 0
	}
	if now.Sub(streak.last) >= firstTokenHistory {
		streak.count = 0
	}
	streak.last = now
	streak.count++
	entry.accounts[id] = streak
	return streak.count
}

type firstTokenAffinityKey struct{}
type firstTokenAffinity struct {
	scope          firstTokenScope
	sessionScope   firstTokenSessionScope
	handoff        *firstTokenHandoff
	original       atomic.Int64
	group          int64
	session, model string
	avoid          []int64
	mu             sync.Mutex
	seen           map[int64]int
	pending        *firstTokenStickyWrite
}
type firstTokenStickyWrite struct {
	service *OpenAIGatewayService
	account int64
	ttl     time.Duration
}

func firstTokenAffinityFrom(ctx context.Context) *firstTokenAffinity {
	if ctx == nil {
		return nil
	}
	a, _ := ctx.Value(firstTokenAffinityKey{}).(*firstTokenAffinity)
	return a
}

// WithFirstTokenAffinity snapshots once for a new logical request. Re-entering
// the scheduler must never turn a timeout into a new retry policy mid-request.
func WithFirstTokenAffinity(ctx context.Context, key *APIKey, session, model, effort string, movable bool) context.Context {
	if ctx == nil || firstTokenAffinityFrom(ctx) != nil || key == nil || key.ID <= 0 || key.UserID <= 0 ||
		strings.TrimSpace(session) == "" || strings.TrimSpace(model) == "" {
		return ctx
	}
	group := derefGroupID(key.GroupID)
	identity, _ := json.Marshal([]any{key.UserID, key.ID, group, session, model, strings.ToLower(strings.TrimSpace(effort))})
	scope := firstTokenScope(sha256.Sum256(identity))
	a := &firstTokenAffinity{scope: scope, group: group, session: session, model: model}
	// Tracking never grants permission to move or replay. In particular a
	// large or opaque request can still reset a previous timeout streak.
	if movable {
		a.avoid = firstTokenHistoryCache.snapshot(scope, time.Now())
	}
	if len(a.avoid) > 0 {
		identity, _ = json.Marshal([]any{key.UserID, key.ID, group, session})
		a.sessionScope = firstTokenSessionScope(sha256.Sum256(identity))
	}
	return context.WithValue(ctx, firstTokenAffinityKey{}, a)
}

// RecordFirstTokenAffinity accepts only actual deadline expirations or observed
// success. Network errors, cancellations, pool exhaustion and failed auth are
// not latency samples. One request can contribute at most one timeout per ID.
func RecordFirstTokenAffinity(ctx context.Context, accountID int64, timedOut bool) int {
	a := firstTokenAffinityFrom(ctx)
	if a == nil || accountID <= 0 {
		return 0
	}
	a.mu.Lock()
	if value, ok := a.seen[accountID]; ok {
		a.mu.Unlock()
		return value
	}
	now := time.Now()
	started := now
	if t := tokenTurn(ctx); t != nil && !t.start.IsZero() {
		started = t.start
	}
	count := firstTokenHistoryCache.recordAt(a.scope, accountID, timedOut, started, now)
	if a.seen == nil {
		a.seen = make(map[int64]int)
	}
	a.seen[accountID] = count
	pending := a.pending
	if pending != nil && pending.account == accountID {
		a.pending = nil
	}
	a.mu.Unlock()
	if !timedOut && pending != nil && pending.account == accountID && ctx.Err() == nil {
		// Honour only a bind requested by the original scheduler/admission
		// path. A profit veto or guardian can still suppress binding entirely.
		if a.handoff != nil {
			a.handoff.commit(ctx, pending)
		} else {
			_ = pending.service.persistStickySessionAccountID(ctx, &a.group, a.session, accountID, pending.ttl)
		}
	}
	return count
}

// Only this temporary copy may be relaxed on pool exhaustion. In particular a
// failed-account exclusion must survive the slow-account fallback pass.
func firstTokenPreferredExclusions(ctx context.Context, group *int64, session, model string, hard map[int64]struct{}) map[int64]struct{} {
	a := firstTokenAffinityFrom(ctx)
	if a == nil || a.group != derefGroupID(group) || session != a.session || model != a.model {
		return nil
	}
	if _, guardian := openAIGuardianParentAffinityFromContext(ctx); guardian {
		return nil
	}
	var result map[int64]struct{}
	for _, id := range a.avoid {
		if _, excluded := hard[id]; excluded {
			continue
		}
		if result == nil {
			result = make(map[int64]struct{}, len(hard)+len(a.avoid))
			for existing := range hard {
				result[existing] = struct{}{}
			}
		}
		result[id] = struct{}{}
	}
	return result
}

// FirstTokenTurnMovable recognises self-contained text turns. Refuse opaque
// history, media, hosted references and unmatched tool output rather than
// treating an unknown wire shape as proof of portability.
func FirstTokenTurnMovable(body []byte) bool {
	if len(body) > 4<<20 {
		return false
	}
	root := parseRawJSONView(body)
	if !firstTokenSafeObject(root) || !gjson.ValidBytes(body) {
		return false
	}
	fields := root.Map()
	for _, key := range []string{"previous_response_id", "conversation", "conversation_id", "encrypted_content", "compaction_trigger", "file_id", "prompt", "audio", "attachments"} {
		if fields[key].Exists() {
			return false
		}
	}
	input, messages := fields["input"], fields["messages"]
	if input.Exists() == messages.Exists() || fields["background"].Bool() {
		return false
	}
	if input.Type == gjson.String {
		return strings.TrimSpace(input.Str) != ""
	}
	if messages.Exists() {
		input = messages
	}
	if !input.IsArray() {
		return false
	}
	user := false
	var items []gjson.Result
	input.ForEach(func(_, item gjson.Result) bool {
		items = append(items, item)
		return len(items) <= 1024
	})
	if len(items) > 1024 {
		return false
	}
	for _, item := range items {
		if !firstTokenSafeObject(item) {
			return false
		}
		f := item.Map()
		for _, key := range []string{"encrypted_content", "file_id", "item_id", "response_id", "tool_calls", "tool_call_id", "function_call", "reasoning_details", "audio", "attachments"} {
			if f[key].Exists() {
				return false
			}
		}
		switch f["type"].Str {
		case "", "message":
			switch f["role"].Str {
			case "user":
				user = true
			case "assistant", "developer", "system":
			default:
				return false
			}
			if !firstTokenTextContent(f["content"]) {
				return false
			}
		case "function_call", "custom_tool_call":
			field := "arguments"
			if f["type"].Str == "custom_tool_call" {
				field = "input"
			}
			if messages.Exists() || f["name"].Str == "" || f[field].Type != gjson.String {
				return false
			}
		case "function_call_output", "custom_tool_call_output":
			if messages.Exists() || !firstTokenTextContent(f["output"]) {
				return false
			}
		default:
			return false
		}
	}
	return user && openAIWSContinuationToolsComplete(items, nil)
}

func firstTokenTextContent(content gjson.Result) bool {
	if content.Type == gjson.String {
		return true
	}
	if !content.IsArray() {
		return false
	}
	ok := false
	count := 0
	content.ForEach(func(_, part gjson.Result) bool {
		count++
		t := part.Get("type").Str
		ok = count <= 256 && firstTokenSafeObject(part) &&
			(t == "input_text" || t == "output_text" || t == "text") && part.Get("text").Type == gjson.String &&
			!part.Get("encrypted_content").Exists() && !part.Get("file_id").Exists()
		return ok
	})
	return ok
}

func firstTokenSafeObject(obj gjson.Result) bool {
	if !obj.IsObject() {
		return false
	}
	n := 0
	obj.ForEach(func(_, _ gjson.Result) bool {
		n++
		return n <= 128
	})
	return n <= 128 && !hasDuplicateJSONObjectKeys(obj)
}
