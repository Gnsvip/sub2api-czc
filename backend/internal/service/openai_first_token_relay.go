package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

const firstTokenRelayHeader = "X-Sub2api-First-Token"
const firstTokenRelayPath = "/v1/sub2api/first-token"
const firstTokenRelaySecretEnv = "SUB2API_FIRST_TOKEN_RELAY_SECRET"

type firstTokenEnvelope struct {
	Action                string `json:"action"`
	Attempt               string `json:"attempt"`
	Request               string `json:"request"`
	Issued                int64  `json:"issued"`
	Deadline              int64  `json:"deadline,omitempty"`
	CompletedAfterTimeout bool   `json:"completed_after_timeout,omitempty"`
	Cost                  string `json:"cost,omitempty"`
}

// A normal API key is necessary but not sufficient for relay control. Bind
// every short-lived proof to its bearer, action and server-generated nonce.
// Do not use relay-supplied IDs as the local billing request ID.
func signFirstTokenEnvelope(e firstTokenEnvelope, auth, secret string) string {
	if len(secret) < 32 || !strings.HasPrefix(auth, "Bearer ") || len(auth) <= 7 {
		return ""
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return ""
	}
	data := base64.RawURLEncoding.EncodeToString(raw)
	m := hmac.New(sha256.New, []byte(secret))
	_, _ = io.WriteString(m, "sub2api/first-token/v1\x00"+auth+"\x00"+data)
	return data + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func readFirstTokenEnvelope(value, auth, secret string) (firstTokenEnvelope, bool) {
	var e firstTokenEnvelope
	if len(value) > 1024 || value == "" {
		return e, false
	}
	data, _, ok := strings.Cut(value, ".")
	if !ok {
		return e, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil || json.Unmarshal(raw, &e) != nil {
		return e, false
	}
	if !hmac.Equal([]byte(value), []byte(signFirstTokenEnvelope(e, auth, secret))) {
		return e, false
	}
	age := time.Since(time.UnixMilli(e.Issued))
	return e, age >= -5*time.Second && age <= 30*time.Second && uuid.Validate(e.Attempt) == nil && uuid.Validate(e.Request) == nil
}

type firstTokenPeerKey struct {
	key     int64
	attempt string
}
type firstTokenPeer struct {
	id      firstTokenPeerKey
	end     time.Time
	request string
	mu      sync.Mutex
	timeout bool
	cancel  func()
	late    *firstTokenLateDisconnect
}

// The outer relay closes its data stream before sending the signed timeout
// notice. Retain only pre-output disconnects while the two notice attempts
// can race cleanup. They must never consume slots reserved for active peers.
const (
	firstTokenLateTTL   = 15 * time.Second
	firstTokenLateLimit = 4096
)

type firstTokenLateDisconnect struct {
	scope   firstTokenScope
	account int64
	started time.Time
	until   time.Time
}

var firstTokenPeers = struct {
	sync.Mutex
	active map[firstTokenPeerKey]*firstTokenPeer
	recent map[firstTokenPeerKey]*firstTokenPeer
}{
	active: make(map[firstTokenPeerKey]*firstTokenPeer),
	recent: make(map[firstTokenPeerKey]*firstTokenPeer),
}

func (p *firstTokenPeer) rememberDisconnect(ctx context.Context, account int64, started time.Time) {
	if p == nil || account <= 0 || started.IsZero() {
		return
	}
	a := firstTokenAffinityFrom(ctx)
	if a == nil {
		return
	}
	p.mu.Lock()
	if p.late != nil {
		p.mu.Unlock()
		return
	}
	sample := &firstTokenLateDisconnect{
		scope: a.scope, account: account,
		started: started, until: time.Now().Add(firstTokenLateTTL),
	}
	p.late = sample
	confirmed := p.timeout
	p.mu.Unlock()
	// Exactly the second arrival records: either expire below, or this
	// disconnect if the notice raced the caller's earlier timedOut check.
	if confirmed {
		sample.record(p.id)
	}
}

func (d *firstTokenLateDisconnect) record(id firstTokenPeerKey) {
	if d == nil || !time.Now().Before(d.until) {
		return
	}
	// Preserve the original attempt and bill. Only future selection changes.
	count := firstTokenHistoryCache.recordAt(d.scope, d.account, true, d.started, time.Now())
	logger.L().Info("openai.first_token_late_timeout", zap.String("relay_attempt_id", id.attempt),
		zap.Int64("account_id", d.account), zap.Int("consecutive", count))
}

func (p *firstTokenPeer) release() {
	if p == nil {
		return
	}
	firstTokenPeers.Lock()
	if firstTokenPeers.active[p.id] == p {
		delete(firstTokenPeers.active, p.id)
		p.mu.Lock()
		p.cancel = nil // No transport, attempt, context or request body survives cleanup.
		if p.late != nil && !p.timeout && len(firstTokenPeers.recent) < firstTokenLateLimit {
			firstTokenPeers.recent[p.id] = p
			time.AfterFunc(time.Until(p.late.until), func() {
				firstTokenPeers.Lock()
				if firstTokenPeers.recent[p.id] == p {
					delete(firstTokenPeers.recent, p.id)
				}
				firstTokenPeers.Unlock()
			})
		}
		p.mu.Unlock()
	}
	firstTokenPeers.Unlock()
}
func (p *firstTokenPeer) timedOut() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.timeout
}
func (p *firstTokenPeer) expire() {
	p.mu.Lock()
	if p.timeout {
		p.mu.Unlock()
		return
	}
	p.timeout = true
	if p.cancel != nil {
		p.cancel()
	}
	sample := p.late
	p.mu.Unlock()
	sample.record(p.id)
}
func (p *firstTokenPeer) watch(cancel context.CancelFunc, a *firstTokenSend) func() {
	if p == nil {
		return func() {}
	}
	p.mu.Lock()
	p.cancel = func() {
		if a != nil && !a.progress.Load() {
			a.canceled.Store(true)
			cancel()
		}
	}
	if p.timeout {
		p.cancel()
	}
	p.mu.Unlock()
	return func() { p.mu.Lock(); p.cancel = nil; p.mu.Unlock() }
}

func (s *OpenAIGatewayService) acceptFirstTokenPeer(c *gin.Context, key *APIKey, t *firstTokenTurn) error {
	raw := c.GetHeader(firstTokenRelayHeader)
	if raw == "" {
		return nil
	}
	e, ok := readFirstTokenEnvelope(raw, c.GetHeader("Authorization"), os.Getenv(firstTokenRelaySecretEnv))
	if !ok || e.Action != "open" || e.Cost != "" || e.CompletedAfterTimeout {
		return ErrFirstTokenInvalidEvidence
	}
	end := time.UnixMilli(e.Deadline).Add(-250 * time.Millisecond)
	if remaining := time.Until(end); remaining <= 0 || remaining > 11*time.Minute {
		return ErrFirstTokenInvalidEvidence
	}
	p := &firstTokenPeer{id: firstTokenPeerKey{key.ID, e.Attempt}, end: end, request: e.Request}
	firstTokenPeers.Lock()
	if len(firstTokenPeers.active) >= 16384 || firstTokenPeers.active[p.id] != nil || firstTokenPeers.recent[p.id] != nil {
		firstTokenPeers.Unlock()
		return ErrFirstTokenEvidenceConflict
	}
	firstTokenPeers.active[p.id] = p
	firstTokenPeers.Unlock()
	if err := s.settingService.BindFirstTokenRelay(c.Request.Context(), t.billingID, key.ID, e.Attempt); err != nil {
		p.release()
		return err
	}
	t.peer = p
	logger.FromContext(c.Request.Context()).Debug("openai.first_token_relay_received", zap.String("relay_request_id", e.Request), zap.String("relay_attempt_id", e.Attempt), zap.String("request_id", t.billingID))
	return nil
}

// Called only behind existing API-key authentication. A timeout notice can
// target only this key's exact physical attempt. A cancel request is never
// returned as evidence that the provider stopped or waived the charge.
func (s *OpenAIGatewayService) FirstTokenRelayControl(ctx context.Context, key *APIKey, h http.Header) (string, error) {
	if key == nil || key.ID <= 0 || s == nil {
		return "", ErrFirstTokenInvalidEvidence
	}
	cfg := s.settingService.firstTokenSettings(ctx)
	if cfg == nil || !cfg.RelayEnabled {
		return "", ErrFirstTokenInvalidEvidence
	}
	auth, secret := h.Get("Authorization"), os.Getenv(firstTokenRelaySecretEnv)
	e, ok := readFirstTokenEnvelope(h.Get(firstTokenRelayHeader), auth, secret)
	if !ok || (e.Action != "timeout" && e.Action != "status") || e.Cost != "" || e.CompletedAfterTimeout {
		return "", ErrFirstTokenInvalidEvidence
	}
	if e.Action == "timeout" {
		id := firstTokenPeerKey{key.ID, e.Attempt}
		firstTokenPeers.Lock()
		p := firstTokenPeers.active[id]
		if p == nil {
			p = firstTokenPeers.recent[id]
		}
		firstTokenPeers.Unlock()
		if p != nil && p.request == e.Request {
			p.expire()
		}
	}
	cost, confirmed, err := s.settingService.FirstTokenLocalCost(ctx, "", key.ID, e.Attempt)
	if err != nil {
		return "", err
	}
	e.CompletedAfterTimeout, _ = s.settingService.FirstTokenRelayCompleted(ctx, key.ID, e.Attempt)
	e.Action = "receipt"
	e.Issued = time.Now().UnixMilli()
	if confirmed {
		e.Cost = cost
	}
	return signFirstTokenEnvelope(e, auth, secret), nil
}

type firstTokenRelayTarget struct {
	url, auth, proxy string
	concurrency      int
	envelope         firstTokenEnvelope
}

func (s *OpenAIGatewayService) attachFirstTokenRelay(ctx context.Context, req *http.Request, account *Account, proxy string, policy openAIHTTPFirstTokenPolicy, start time.Time) *http.Request {
	a := tokenSend(ctx)
	if req.Header != nil {
		req.Header.Del(firstTokenRelayHeader)
	}
	if !policy.relay || a == nil || a.turn.peer != nil || !usesCustomOpenAICompatibleUpstream(account) || !account.getExtraBool("first_token_relay_enabled") || req.URL == nil || req.URL.Scheme != "https" || req.URL.User != nil || !strings.HasSuffix(req.URL.Path, "/v1/responses") || policy.timeout <= 0 {
		return req
	}
	if a.turn.logicalID == "" {
		a.turn.logicalID = uuid.NewString()
	}
	e := firstTokenEnvelope{Action: "open", Attempt: a.event.AttemptID, Request: a.turn.logicalID, Issued: time.Now().UnixMilli(), Deadline: start.Add(policy.timeout).UnixMilli()}
	auth := req.Header.Get("Authorization")
	signed := signFirstTokenEnvelope(e, auth, os.Getenv(firstTokenRelaySecretEnv))
	if signed == "" {
		return req
	}
	u := *req.URL
	u.Path = strings.TrimSuffix(u.Path, "/v1/responses") + firstTokenRelayPath
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	a.relay = &firstTokenRelayTarget{url: u.String(), auth: auth, proxy: proxy, concurrency: account.Concurrency, envelope: e}
	req.Header.Set(firstTokenRelayHeader, signed)
	return req.WithContext(WithHTTPUpstreamRedirectsDisabled(req.Context()))
}

var firstTokenRechecks = make(chan struct{}, 64)

// Poll only exceptional attempts. This is a control request with no user
// payload, not a replay of the generation. A late/absent bill stays unknown.
func (s *OpenAIGatewayService) reconcileFirstTokenRelay(target *firstTokenRelayTarget, e FirstTokenAttempt) {
	select {
	case firstTokenRechecks <- struct{}{}:
	default:
		logger.L().Warn("openai.first_token_recheck_saturated", zap.String("attempt_id", e.AttemptID))
		return
	}
	go func() {
		defer func() { <-firstTokenRechecks }()
		for i, d := range []time.Duration{0, 2 * time.Second, 8 * time.Second, 30 * time.Second, 90 * time.Second} {
			if d > 0 {
				time.Sleep(d)
			}
			action := "status"
			if i < 2 && e.TimedOut {
				action = "timeout"
			}
			if s.readFirstTokenReceipt(target, e, action) == nil {
				return
			}
		}
		logger.L().Info("openai.first_token_reconciliation_incomplete", zap.String("attempt_id", e.AttemptID))
	}()
}
func (s *OpenAIGatewayService) readFirstTokenReceipt(target *firstTokenRelayTarget, e FirstTokenAttempt, action string) error {
	ctx, cancel := context.WithTimeout(WithHTTPUpstreamRedirectsDisabled(context.Background()), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.url, nil)
	if err != nil {
		return ErrFirstTokenInvalidEvidence
	}
	query := target.envelope
	query.Action = action
	query.Issued = time.Now().UnixMilli()
	secret := os.Getenv(firstTokenRelaySecretEnv)
	proof := signFirstTokenEnvelope(query, target.auth, secret)
	if proof == "" {
		return ErrFirstTokenInvalidEvidence
	}
	req.Header.Set("Authorization", target.auth)
	req.Header.Set(firstTokenRelayHeader, proof)
	resp, err := s.httpUpstream.Do(req, target.proxy, e.AccountID, target.concurrency)
	if err != nil || resp == nil {
		return ErrFirstTokenLedgerUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ErrFirstTokenLedgerUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	if err != nil {
		return ErrFirstTokenLedgerUnavailable
	}
	reply, ok := readFirstTokenEnvelope(string(raw), target.auth, secret)
	if !ok || reply.Action != "receipt" || reply.Request != query.Request || reply.Attempt != e.AttemptID {
		return ErrFirstTokenInvalidEvidence
	}
	if reply.CompletedAfterTimeout && e.TimedOut {
		if err := s.settingService.RecordFirstTokenCompletion(ctx, e.AttemptID, e.AccountID, e.UpstreamRequestID); err != nil {
			logger.L().Warn("openai.first_token_completion_unavailable", zap.String("attempt_id", e.AttemptID))
		}
	}
	if reply.Cost == "" {
		return errors.New("receipt pending")
	}
	if err := s.settingService.RecordFirstTokenReceipt(ctx, e.AttemptID, e.AccountID, e.UpstreamRequestID, reply.Cost, false); err != nil {
		return err
	}
	if e.TimedOut && !reply.CompletedAfterTimeout {
		return errors.New("completion unknown")
	}
	return nil
}
