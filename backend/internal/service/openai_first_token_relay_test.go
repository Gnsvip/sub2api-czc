package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Keep the signed peer independent of the transport client. The production
// SQL receipt/claim implementation has its own PostgreSQL integration suite.
type firstTokenProofRepo struct {
	*guideSettingRepo
	firstTokenLedger
	firstTokenCompletionLedger
	mu                                sync.Mutex
	localID, nonce, settled, received string
	key                               int64
	observed, reported                bool
}

func (r *firstTokenProofRepo) BindFirstTokenRelay(_ context.Context, id string, key int64, nonce string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.nonce != "" {
		return ErrFirstTokenEvidenceConflict
	}
	r.localID, r.key, r.nonce = id, key, nonce
	return nil
}
func (r *firstTokenProofRepo) FirstTokenLocalCost(_ context.Context, id string, key int64, nonce string) (string, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if key != r.key || nonce != r.nonce || (id != "" && r.localID != id) {
		return "", false, ErrFirstTokenInvalidEvidence
	}
	return r.settled, r.settled != "", nil
}
func (r *firstTokenProofRepo) SaveFirstTokenReceipt(_ context.Context, nonce string, account int64, _ string, cost string, confirmed bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if nonce != r.nonce || account != 15 || confirmed {
		return ErrFirstTokenInvalidEvidence
	}
	r.received = cost
	return nil
}
func (r *firstTokenProofRepo) ConfirmFirstTokenRelayCompletion(_ context.Context, id string, key int64, nonce string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if nonce != r.nonce || id != r.localID || key != r.key {
		return ErrFirstTokenInvalidEvidence
	}
	r.observed = true
	return nil
}
func (r *firstTokenProofRepo) FirstTokenRelayCompleted(_ context.Context, key int64, nonce string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.key == key && r.nonce == nonce && r.observed, nil
}
func (r *firstTokenProofRepo) SaveFirstTokenCompletion(_ context.Context, nonce string, account int64, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reported = nonce == r.nonce && account == 15
	return nil
}

type firstTokenTestTransport struct {
	HTTPUpstream
	client *http.Client
}

func (w firstTokenTestTransport) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	if req.URL.Path != firstTokenRelayPath || !HTTPUpstreamRedirectsDisabled(req.Context()) || req.Body != nil {
		return nil, ErrFirstTokenInvalidEvidence
	}
	return w.client.Do(req)
}

func TestFirstTokenTwoHopWithLateSettlement(t *testing.T) {
	t.Setenv(firstTokenRelaySecretEnv, strings.Repeat("s", 40))
	db := &firstTokenProofRepo{guideSettingRepo: &guideSettingRepo{values: map[string]string{
		SettingKeyStreamTimeoutSettings: `{"first_token":{"relay_enabled":true,"timeout_seconds":120,"retry_enabled":true}}`,
	}}}
	inner, outer := newKeepaliveForwardService(0), newKeepaliveForwardService(0)
	inner.settingService = NewSettingService(db, inner.cfg)
	outer.settingService = NewSettingService(db, outer.cfg)
	key := &APIKey{ID: 82, UserID: 91}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != firstTokenRelayPath || req.Method != "POST" || req.Header.Get("Authorization") != "Bearer loopback" {
			w.WriteHeader(404)
			return
		}
		proof, err := inner.FirstTokenRelayControl(req.Context(), key, req.Header)
		if err != nil {
			w.WriteHeader(404)
			return
		}
		_, _ = io.WriteString(w, proof)
	}))
	defer srv.Close()
	outer.httpUpstream = firstTokenTestTransport{client: srv.Client()}
	account := &Account{ID: 15, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": srv.URL}, Extra: map[string]any{"first_token_relay_enabled": true}}
	a := &firstTokenSend{turn: &firstTokenTurn{}, event: FirstTokenAttempt{AccountID: 15, TimedOut: true}}
	ctx := context.WithValue(context.Background(), firstTokenAttemptKey{}, a)
	beginFirstTokenSend(ctx)
	c, _ := newKeepaliveForwardContext()
	c.Request = httptest.NewRequest("POST", srv.URL+"/v1/responses", nil)
	c.Request.Header.Set("Authorization", "Bearer loopback")
	c.Request = outer.attachFirstTokenRelay(ctx, c.Request, account, "", openAIHTTPFirstTokenPolicy{timeout: time.Minute, relay: true}, time.Now())
	require.NotNil(t, a.relay)
	turn := &firstTokenTurn{billingID: "client:inner-request", keyID: key.ID}
	require.NoError(t, inner.acceptFirstTokenPeer(c, key, turn))
	defer turn.peer.release()
	turn.setBudget(120 * time.Second)
	require.Less(t, time.Until(turn.budgetEnd), time.Minute)
	require.Error(t, inner.acceptFirstTokenPeer(c, key, &firstTokenTurn{billingID: "client:duplicate"}))
	// A timeout notice must not cancel another key, even using the same nonce.
	foreign := a.relay.envelope
	foreign.Action = "timeout"
	h := c.Request.Header.Clone()
	h.Set(firstTokenRelayHeader, signFirstTokenEnvelope(foreign, h.Get("Authorization"), strings.Repeat("s", 40)))
	_, err := inner.FirstTokenRelayControl(ctx, &APIKey{ID: 83}, h)
	require.Error(t, err)
	require.False(t, turn.peer.timedOut())
	sent := &firstTokenSend{turn: turn}
	innerCtx := context.WithValue(context.Background(), firstTokenAttemptKey{}, sent)
	providerReq, release := (openAIHTTPFirstTokenPolicy{}).watchDisconnect(innerCtx, httptest.NewRequest("POST", "/v1/responses", nil))
	defer release()
	require.Error(t, outer.readFirstTokenReceipt(a.relay, a.event, "timeout"), "missing price must stay unknown")
	require.ErrorIs(t, providerReq.Context().Err(), context.Canceled)
	require.True(t, turn.peer.timedOut())
	require.Empty(t, db.received)
	db.mu.Lock()
	db.settled = "0.04321000"
	db.mu.Unlock()
	require.Error(t, outer.readFirstTokenReceipt(a.relay, a.event, "status"), "a paid request is not proof of completion")
	require.Equal(t, "0.04321000", db.received)
	require.False(t, db.reported)
	observeFirstTokenTerminal(innerCtx, "response.done", []byte(`{"response":{"status":"failed"}}`))
	require.False(t, sent.completedLate)
	observeFirstTokenTerminal(innerCtx, "response.completed", []byte(`{"response":{"status":"completed"}}`))
	require.True(t, sent.completedLate)
	require.NoError(t, inner.settingService.ConfirmFirstTokenRelayCompletion(ctx, turn.billingID, key.ID, turn.peer.id.attempt))
	require.NoError(t, outer.readFirstTokenReceipt(a.relay, a.event, "status"))
	require.True(t, db.reported)
	require.Equal(t, "0.04321000", db.received)
}

// A late control request can contribute one routing sample, never another
// attempt, a generation or a charge.
type lateNoticeLedger struct {
	*firstTokenProofRepo
	rows []FirstTokenAttempt
}

func (db *lateNoticeLedger) SaveFirstTokenAttempt(_ context.Context, e FirstTokenAttempt) error {
	db.rows = append(db.rows, e)
	return nil
}

func TestFirstTokenRelayLateTimeout(t *testing.T) {
	secret := strings.Repeat("r", 40)
	t.Setenv(firstTokenRelaySecretEnv, secret)
	const account = int64(1508)
	for _, tc := range []struct {
		name string
		want int // Consecutive count on the next distinct local timeout.
	}{
		{"late", 2}, {"during_cleanup", 2}, {"local_timeout", 2},
		{"disconnect_only", 1}, {"stale", 1}, {"newer_success", 1},
		{"unsent", 1}, {"output", 1}, {"completed", 1}, {"uncertain", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := &lateNoticeLedger{firstTokenProofRepo: &firstTokenProofRepo{
				guideSettingRepo: &guideSettingRepo{values: map[string]string{
					SettingKeyStreamTimeoutSettings: `{"first_token":{"relay_enabled":true,"timeout_seconds":120}}`,
				}},
			}}
			inner := newKeepaliveForwardService(0)
			inner.settingService = NewSettingService(db, inner.cfg)
			key := &APIKey{ID: 84, UserID: 96}
			session := uuid.NewString()
			next := func() context.Context {
				return WithFirstTokenAffinity(context.Background(), key, session, "test-model", "high", true)
			}
			t.Cleanup(func() { RecordFirstTokenAffinity(next(), account, false) })
			notice := firstTokenEnvelope{
				Action: "open", Attempt: uuid.NewString(), Request: uuid.NewString(),
				Issued: time.Now().UnixMilli(), Deadline: time.Now().Add(time.Minute).UnixMilli(),
			}
			headers := func(e firstTokenEnvelope) http.Header {
				h := http.Header{"Authorization": {"Bearer loopback"}}
				h.Set(firstTokenRelayHeader, signFirstTokenEnvelope(e, h.Get("Authorization"), secret))
				return h
			}
			c, _ := newKeepaliveForwardContext()
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Request.Header = headers(notice)
			turn := &firstTokenTurn{billingID: "client:inner", keyID: key.ID, start: time.Now().Add(-time.Second)}
			require.NoError(t, inner.acceptFirstTokenPeer(c, key, turn))
			defer turn.peer.release()
			a := &firstTokenSend{turn: turn, sent: true, event: FirstTokenAttempt{
				AttemptID: uuid.NewString(), RequestID: turn.billingID, APIKeyID: key.ID, AccountID: account,
			}}
			switch tc.name {
			case "local_timeout":
				a.expired = true
			case "unsent":
				a.unsent = true
			case "output":
				a.progress.Store(true)
			case "completed":
				a.event.Completed = true
			case "uncertain":
				a.uncertain = true
			}
			ctx, cancel := context.WithCancel(next())
			cancel()
			inner.finishFirstTokenSend(ctx, a)
			notice.Action = "timeout"
			notify := func(e firstTokenEnvelope) {
				t.Helper()
				_, err := inner.FirstTokenRelayControl(context.Background(), key, headers(e))
				require.NoError(t, err)
			}
			if tc.name == "during_cleanup" {
				notify(notice)
			}
			if tc.name == "stale" {
				require.NotNil(t, turn.peer.late)
				turn.peer.late.until = time.Now().Add(-time.Second)
			}
			turn.peer.release()
			if tc.name == "newer_success" {
				RecordFirstTokenAffinity(next(), account, false)
			}
			if tc.name == "disconnect_only" {
				status := notice
				status.Action = "status"
				notify(status)
				wrong := notice
				wrong.Request = uuid.NewString()
				notify(wrong)
				_, err := inner.FirstTokenRelayControl(context.Background(), &APIKey{ID: key.ID + 1}, headers(notice))
				require.Error(t, err)
				invalid := headers(notice)
				invalid.Set("Authorization", "Bearer unrelated")
				_, err = inner.FirstTokenRelayControl(context.Background(), key, invalid)
				require.Error(t, err)
			} else {
				notify(notice)
				notify(notice)
			}
			require.Len(t, db.rows, 1)
			require.Equal(t, tc.want, RecordFirstTokenAffinity(next(), account, true))
		})
	}
}

func TestFirstTokenRelayLateTimeoutDuringRegistration(t *testing.T) {
	const account = int64(1509)
	key := &APIKey{ID: 85, UserID: 97}
	session := uuid.NewString()
	next := func() context.Context {
		return WithFirstTokenAffinity(context.Background(), key, session, "test-model", "high", true)
	}
	t.Cleanup(func() { RecordFirstTokenAffinity(next(), account, false) })
	p := &firstTokenPeer{}
	started := time.Now()
	ctx := next()
	// A notice can win immediately after finishFirstTokenSend sampled timeout.
	require.False(t, p.timedOut())
	p.expire()
	p.rememberDisconnect(ctx, account, started)
	p.expire()
	require.Equal(t, 2, RecordFirstTokenAffinity(next(), account, true))
}

func TestFirstTokenRelayLateDeadlineRace(t *testing.T) {
	secret := strings.Repeat("r", 40)
	t.Setenv(firstTokenRelaySecretEnv, secret)
	db := &lateNoticeLedger{firstTokenProofRepo: &firstTokenProofRepo{
		guideSettingRepo: &guideSettingRepo{values: map[string]string{
			SettingKeyStreamTimeoutSettings: `{"first_token":{"relay_enabled":true,"timeout_seconds":120}}`,
		}},
	}}
	inner := newKeepaliveForwardService(0)
	inner.settingService = NewSettingService(db, inner.cfg)
	key := &APIKey{ID: 86, UserID: 98}
	account := &Account{ID: 1510, Platform: PlatformOpenAI}
	session := uuid.NewString()
	start := time.Now().Truncate(time.Millisecond)
	proof := firstTokenEnvelope{
		Action: "open", Attempt: uuid.NewString(), Request: uuid.NewString(),
		Issued: start.UnixMilli(), Deadline: start.Add(time.Minute).UnixMilli(),
	}
	c, _ := newKeepaliveForwardContext()
	c.Request.Header.Set("Authorization", "Bearer loopback")
	c.Request.Header.Set("session_id", session)
	c.Request.Header.Set(firstTokenRelayHeader, signFirstTokenEnvelope(proof, "Bearer loopback", secret))
	body := []byte(`{"input":"hello","stream":true}`)
	stopQueue, finish, err := inner.PrepareFirstTokenTurn(c, key, "test-model", "test-model", body)
	require.NoError(t, err)
	finish = sync.OnceFunc(finish)
	defer finish()
	stopQueue()
	ctx := inner.FirstTokenSession(c.Request.Context(), c, key, session, body)
	turn := tokenTurn(ctx)
	require.NotNil(t, turn.peer)
	next := func() context.Context {
		return WithFirstTokenAffinity(context.Background(), key, session, turn.model, turn.effort, true)
	}
	t.Cleanup(func() { RecordFirstTokenAffinity(next(), account.ID, false) })
	a := &firstTokenSend{turn: turn, event: FirstTokenAttempt{
		AccountID: account.ID, APIKeyID: key.ID, RequestID: turn.billingID,
	}}
	ctx = context.WithValue(ctx, firstTokenAttemptKey{}, a)
	policy := inner.httpFirstTokenPolicy(ctx, c, account, true, false, turn.effort)
	require.Equal(t, 120*time.Second, policy.timeout)
	// Two seconds of transit have already elapsed. Do not restart either clock.
	dispatch := start.Add(2 * time.Second)
	require.Equal(t, 57750*time.Millisecond, policy.limit(ctx, dispatch).timeout)
	beginFirstTokenSend(ctx)

	// Simulate the local deadline firing while the sender's duplicate notices
	// race the same physical attempt and its cleanup.
	proof.Action = "timeout"
	h := c.Request.Header.Clone()
	h.Set(firstTokenRelayHeader, signFirstTokenEnvelope(proof, "Bearer loopback", secret))
	fire := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-fire
			_, err := inner.FirstTokenRelayControl(context.Background(), key, h)
			results <- err
		}()
	}
	close(fire)
	markFirstTokenTimeout(ctx, false)
	inner.finishFirstTokenSend(ctx, a)
	finish()
	for range 2 {
		require.NoError(t, <-results)
	}
	require.Len(t, db.rows, 1)
	require.True(t, db.rows[0].TimedOut)
	require.Equal(t, 1, db.rows[0].Consecutive)
	require.Equal(t, 2, RecordFirstTokenAffinity(next(), account.ID, true))
}
