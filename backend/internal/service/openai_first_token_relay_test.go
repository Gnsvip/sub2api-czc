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
