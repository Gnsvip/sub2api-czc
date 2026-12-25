package service

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func tiboRouteStatusResponse(status int) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"denied"}}`))}
}

type tiboZeroDialer struct{}

func (tiboZeroDialer) DialCount() int { return 0 }

type tiboRouteCase struct {
	svc      *OpenAIGatewayService
	account  *Account
	upstream *httpUpstreamRecorder
	dialer   tiboZeroDialer
}

// tiboAccountRepo is a fake database row. Like the real repository it owns
// its row and hands out copies, so a background probe persisting a verdict
// never writes the Extra map a request is reading. Tests change the row with
// setAccount and read writes with updateFor.
type tiboAccountRepo struct {
	AccountRepository
	mu      sync.Mutex
	account *Account
	updates map[int64]map[string]any
	gets    atomic.Int32
}

func cloneTiboAccount(account *Account) *Account {
	copied := *account
	copied.Extra = maps.Clone(account.Extra)
	copied.Credentials = maps.Clone(account.Credentials)
	return &copied
}

func (r *tiboAccountRepo) setAccount(mutate func(*Account)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	mutate(r.account)
}

func (r *tiboAccountRepo) updateFor(id int64) (map[string]any, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	update, ok := r.updates[id]
	return update, ok
}

func (r *tiboAccountRepo) GetByID(_ context.Context, id int64) (*Account, error) {
	r.gets.Add(1)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.account == nil || r.account.ID != id {
		return nil, errOpenAITiboAccountUnavailable
	}
	return cloneTiboAccount(r.account), nil
}

func (r *tiboAccountRepo) ListByPlatform(_ context.Context, _ string) ([]Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.account == nil {
		return nil, nil
	}
	return []Account{*cloneTiboAccount(r.account)}, nil
}

func (r *tiboAccountRepo) UpdateExtra(_ context.Context, id int64, extra map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.updates == nil {
		r.updates = map[int64]map[string]any{}
	}
	r.updates[id] = extra
	if r.account != nil && r.account.ID == id {
		next := maps.Clone(r.account.Extra)
		if next == nil {
			next = map[string]any{}
		}
		maps.Copy(next, extra)
		r.account.Extra = next
	}
	return nil
}

func cookieWSCompletion(model, answer string) []byte {
	b, _ := json.Marshal(map[string]any{"type": "response.completed", "response": map[string]any{
		"model": model, "status": "completed", "output": []any{map[string]any{"type": "message", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "text": answer}}}},
	}})
	return b
}

func cookieWSHTTPResponse(answer string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + string(cookieWSCompletion(openAICodexTicketDefaultModel, answer)) + "\n\n"))}
}

func newTiboRouteCase(t *testing.T, _, _ bool, responses ...*http.Response) *tiboRouteCase {
	t.Helper()
	gin.SetMode(gin.TestMode)
	upstream := &httpUpstreamRecorder{responses: responses}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream, cache: &stubGatewayCache{}, toolCorrector: NewCodexToolCorrector()}
	account := &Account{
		ID: 23141, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 20, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"access_token": "test-token", "chatgpt_account_id": "test-chatgpt"},
		Extra:       map[string]any{"openai_passthrough": true},
	}
	svc.accountRepo = &tiboAccountRepo{account: cloneTiboAccount(account), updates: map[int64]map[string]any{}}
	return &tiboRouteCase{svc: svc, account: account, upstream: upstream}
}

func (tc *tiboRouteCase) forward(t *testing.T) (*OpenAIForwardResult, *httptest.ResponseRecorder, *gin.Context) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
	// Probe independently, then exercise the route with a model allowed by its latest point.
	tc.svc.openAITiboRequestVerdicts(context.Background(), tc.account)
	requestAccount := cloneTiboAccount(tc.account)
	if repo, ok := tc.svc.accountRepo.(*tiboAccountRepo); ok {
		if update, wrote := repo.updateFor(tc.account.ID); wrote {
			requestAccount.Extra[OpenAIAstraPolicyExtraKey] = update[OpenAIAstraPolicyExtraKey]
		}
	}
	model := "gpt-6-luna"
	if requestAccount.AllowsOpenAIOAuthModelPolicy("gpt-6-astra") {
		model = "gpt-6-astra"
	}
	result, err := tc.svc.Forward(context.Background(), c, requestAccount, []byte(`{"model":"`+model+`","input":"hello","stream":false}`))
	require.NoError(t, err)
	require.NotNil(t, result)
	return result, rec, c
}

func (tc *tiboRouteCase) hosts() []string {
	hosts := make([]string, 0, len(tc.upstream.requests))
	for _, req := range tc.upstream.requests {
		hosts = append(hosts, req.URL.Host)
	}
	return hosts
}

func requireTiboProbe(t *testing.T, body []byte) {
	t.Helper()
	require.Contains(t, string(body), openAITiboProbePrompt)
	require.Contains(t, string(body), `"model":"gpt-6-astra"`)
	require.Contains(t, string(body), `"effort":"xhigh"`)
}

func TestTiboRouteAppliesForTicketAccountWithoutCookieWS(t *testing.T) {
	tc := newTiboRouteCase(t, false, false, cookieWSHTTPResponse("true."), cookieWSHTTPResponse("http ok"))
	tc.svc.cfg.Gateway.OpenAICodexTicket.Mode = "turn_state"
	tc.svc.cfg.Gateway.OpenAICodexTicket.CookieWSAccountIDs = nil
	require.True(t, tc.svc.openAITiboRouteApplies(tc.account))
	result, rec, _ := tc.forward(t)
	require.False(t, result.OpenAIWSMode)
	require.NotNil(t, result.RouteDegraded)
	require.False(t, *result.RouteDegraded)
	require.Contains(t, rec.Body.String(), "http ok")
}

func TestOpenAICodexTicketStatusesOmitsRowsWithoutTiboRoutes(t *testing.T) {
	account := &Account{Extra: astraHealthyTestExtra(nil),
		Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	require.Nil(t, (&AccountTestService{}).OpenAICodexTicketStatuses(account, config.OpenAICodexTicketConfig{}, time.Now()))

	tc := newTiboRouteCase(t, false, false)
	got := (&AccountTestService{openaiGatewayService: tc.svc}).OpenAICodexTicketStatuses(tc.account, config.OpenAICodexTicketConfig{}, time.Now())
	require.Len(t, got, 1)
	require.Equal(t, openAICodexTicketDefaultModel, got[0].Model)
	require.Equal(t, "http", got[0].TiboRoutes[0].Route)
}

func TestTiboRouteAppliesForOpenAIAPIKey(t *testing.T) {
	tc := newTiboRouteCase(t, false, false)
	tc.account.Type = AccountTypeAPIKey
	tc.account.Credentials = map[string]any{"api_key": "sk-test", "base_url": "http://127.0.0.1:18083"}
	require.True(t, tc.svc.openAITiboRouteApplies(tc.account))
	require.Equal(t, "", openAITiboAccountSkipReason(tc.account, time.Now()))
	got := (&AccountTestService{openaiGatewayService: tc.svc}).OpenAICodexTicketStatuses(tc.account, config.OpenAICodexTicketConfig{}, time.Now())
	require.Len(t, got, 1)
	require.Equal(t, "http", got[0].TiboRoutes[0].Route)
}

func TestTiboCodexReauthorizationUsesFreshTokenAndExistingProbe(t *testing.T) {
	for _, answer := range []string{"True", "False"} {
		t.Run(answer, func(t *testing.T) {
			tc := newTiboRouteCase(t, false, false, cookieWSHTTPResponse(answer))
			// An intentionally unusable token provider proves the candidate probe
			// does not consult old cached credentials or refresh the live account.
			tc.svc.openAITokenProvider = &OpenAITokenProvider{}
			tc.account.Credentials["access_token"] = "fresh-reauthorized-token"
			tc.account.Credentials["chatgpt_account_id"] = "fresh-workspace"
			proxyID := int64(31)
			tc.account.ProxyID = &proxyID
			tc.account.Proxy = &Proxy{ID: proxyID, Protocol: "http", Host: "127.0.0.1", Port: 18081, Status: StatusActive}
			tc.account.Status = StatusError
			tc.account.Extra[OpenAIAstraProbeEnabledExtraKey] = false
			result := tc.svc.probeCodexLoginAstra(context.Background(), tc.account)
			require.Equal(t, answer == "True", result.Healthy())
			require.Len(t, tc.upstream.requests, 1)
			req := tc.upstream.requests[0]
			require.Equal(t, "Bearer fresh-reauthorized-token", req.Header.Get("Authorization"))
			require.Equal(t, "fresh-workspace", req.Header.Get("chatgpt-account-id"))
			require.Equal(t, chatgptCodexURL, req.URL.String())
			require.Equal(t, tc.account.Proxy.URL(), tc.upstream.lastProxyURL)
			require.Equal(t, StatusError, tc.account.Status)
			require.Equal(t, false, tc.account.Extra[OpenAIAstraProbeEnabledExtraKey])
			_, wrote := tc.svc.accountRepo.(*tiboAccountRepo).updateFor(tc.account.ID)
			require.False(t, wrote, "uncommitted credentials must not publish a probe point or move groups")
		})
	}
	tc := newTiboRouteCase(t, false, false, tiboRouteStatusResponse(429))
	require.Equal(t, "unknown", tc.svc.probeCodexLoginAstra(context.Background(), tc.account).Verdict)
	sem := tc.svc.openAITiboProbeSem()
	for len(sem) < cap(sem) {
		sem <- struct{}{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result := tc.svc.probeCodexLoginAstra(ctx, tc.account)
	require.False(t, result.Healthy())
	require.Len(t, tc.upstream.requests, 1, "cancelled semaphore wait must not send a request")
	for len(sem) > 0 {
		<-sem
	}
}

func TestTiboCodexRecoveryReplacesWarmVerdictWithoutSecondProbe(t *testing.T) {
	for _, answer := range []string{"True", "False"} {
		t.Run(answer, func(t *testing.T) {
			ctx := context.Background()
			tc := newTiboRouteCase(t, false, false, cookieWSHTTPResponse(answer))
			repo := mustTestValue[*tiboAccountRepo](t, tc.svc.accountRepo)
			state := tc.svc.openAITiboAccountState(tc.account.ID)
			r := &state.http
			old := time.Now().Add(-time.Minute)
			r.forceDegraded(old)
			r.parked, r.dwellDeferred, r.clientErrorStreak = true, true, 3
			r.probes, r.pending = []time.Time{old}, []openAITiboVerdict{openAITiboHealthy}
			done := make(chan struct{})
			r.inflight, r.done = true, done
			previous := openAITiboVerdictRecordFor(r).history(r.recent)
			repo.setAccount(func(a *Account) { a.Extra[OpenAIAstraPolicyExtraKey] = previous })
			result := tc.svc.probeCodexLoginAstra(ctx, tc.account)
			require.True(t, result.Definitive())
			tc.svc.syncCodexLoginAstra(ctx, tc.account.ID, &result)
			require.True(t, r.checkedAt.Equal(old), "uncommitted results cannot replace the warm state")
			history := result.History(previous, true)
			reset := time.Now().Add(30 * time.Minute)
			repo.setAccount(func(a *Account) {
				a.Extra[OpenAIAstraPolicyExtraKey] = history
				a.Extra[OpenAIAstraProbeIntervalExtraKey] = 7
				a.RateLimitResetAt = &reset
			})
			tc.svc.syncCodexLoginAstra(ctx, tc.account.ID, &result)
			require.Equal(t, result.Verdict, string(r.verdict))
			require.True(t, result.SampledAt.Equal(r.checkedAt))
			require.Len(t, r.recent, 2)
			require.Empty(t, r.pending)
			require.False(t, r.dwellDeferred)
			require.Zero(t, r.clientErrorStreak)
			require.False(t, r.parked)
			require.Equal(t, reset, r.holdUntil)
			require.Equal(t, []time.Time{old}, r.probes)
			require.True(t, r.inflight)
			require.Equal(t, done, r.done)
			if answer == "True" {
				require.True(t, r.degradedCooldownUntil.IsZero())
				require.True(t, r.nextProbeAt.Equal(result.SampledAt.Add(7*time.Minute)))
				require.Equal(t, reset, r.nextDue())
			} else {
				require.GreaterOrEqual(t, r.degradedCooldownUntil.Sub(result.SampledAt), openAITiboCooldownMin)
				require.LessOrEqual(t, r.degradedCooldownUntil.Sub(result.SampledAt), openAITiboCooldownMax)
				require.Equal(t, r.degradedCooldownUntil, r.nextDue())
			}
			tc.svc.recordOpenAITiboSample(state, openAITiboRouteHTTP, tc.account, openAITiboProbeSample{startedAt: old, verdict: openAITiboDegraded})
			select {
			case <-done:
			default:
				t.Fatal("superseded probe did not release waiters")
			}
			require.False(t, r.inflight)
			require.Len(t, r.recent, 2)
			require.False(t, r.due(time.Now()))
			account, err := repo.GetByID(ctx, tc.account.ID)
			require.NoError(t, err)
			status := tc.svc.openAITiboRouteStatuses(account, time.Now())
			require.Len(t, status, 1)
			require.Equal(t, result.Verdict, status[0].Confirmed)
			require.Equal(t, result.Verdict, status[0].Verdict)
			require.Len(t, status[0].RecentSamples, 2)
			require.Len(t, tc.upstream.requests, 1)
		})
	}
}

func TestTiboProbeAPIKeyUsesResponsesBaseURL(t *testing.T) {
	tc := newTiboRouteCase(t, false, false, cookieWSHTTPResponse("True"))
	tc.account.Type = AccountTypeAPIKey
	tc.account.Credentials = map[string]any{"api_key": "sk-test", "base_url": "http://127.0.0.1:18083"}
	now := time.Now()
	state := tc.svc.openAITiboAccountState(tc.account.ID)
	state.mu.Lock()
	started := tc.svc.startOpenAITiboProbeLocked(state, openAITiboRouteHTTP, tc.account, true, tc.svc.openAITiboRouteConfig(), now)
	state.mu.Unlock()
	require.NotNil(t, started)
	tc.svc.openaiTiboProbeWG.Wait()
	require.NotEmpty(t, tc.upstream.requests)
	require.Equal(t, "http://127.0.0.1:18083/v1/responses", tc.upstream.requests[0].URL.String())
	require.Equal(t, "Bearer sk-test", tc.upstream.requests[0].Header.Get("Authorization"))
	require.NotEqual(t, "chatgpt.com", tc.upstream.requests[0].Host)
}

func TestTiboRouteHTTPTrueStaysOnHTTP(t *testing.T) {
	tc := newTiboRouteCase(t, false, true, cookieWSHTTPResponse("true."), cookieWSHTTPResponse("http ok"))
	result, rec, _ := tc.forward(t)
	require.False(t, result.OpenAIWSMode)
	require.Zero(t, tc.dialer.DialCount(), "healthy HTTP must not use Cookie WS")
	require.Equal(t, []string{"chatgpt.com", "chatgpt.com"}, tc.hosts(), "probe, then business HTTP")
	requireTiboProbe(t, tc.upstream.bodies[0])
	require.Contains(t, string(tc.upstream.bodies[1]), "hello")
	require.False(t, result.OpenAIWSMode)
	require.Contains(t, rec.Body.String(), "http ok")
	require.NotNil(t, result.RouteDegraded)
	require.False(t, *result.RouteDegraded)
	requireNoOpenAIRoutingHeaders(t, rec.Header())
}

func TestTiboRouteDegradedStaysOnHTTP(t *testing.T) {
	tc := newTiboRouteCase(t, false, true, cookieWSHTTPResponse("False"), cookieWSHTTPResponse("http ok"))
	result, rec, _ := tc.forward(t)
	require.False(t, result.OpenAIWSMode)
	require.Equal(t, []string{"chatgpt.com", "chatgpt.com"}, tc.hosts())
	require.Zero(t, tc.dialer.DialCount())
	require.Empty(t, tc.upstream.requests[1].Header.Get(openAICodexTurnStateHeader))
	require.Contains(t, rec.Body.String(), "http ok")
	require.NotNil(t, result.RouteDegraded)
	require.True(t, *result.RouteDegraded)
}

func TestTiboRouteEverythingUnusableStillSendsHTTP(t *testing.T) {
	tc := newTiboRouteCase(t, false, false, cookieWSHTTPResponse("False"), cookieWSHTTPResponse("http ok"))
	result, rec, _ := tc.forward(t)
	require.False(t, result.OpenAIWSMode)
	require.Equal(t, []string{"chatgpt.com", "chatgpt.com"}, tc.hosts())
	require.Zero(t, tc.dialer.DialCount())
	require.Contains(t, rec.Body.String(), "http ok")
	require.NotNil(t, result.RouteDegraded)
	require.True(t, *result.RouteDegraded, "only degraded routes remain; recorded in usage, not headers")
	requireNoOpenAIRoutingHeaders(t, rec.Header())
}

// A cold account whose first probe is unknown has no confirmed verdict, so it
// still sends HTTP, and unknown does not become a verdict.
func TestTiboRouteProbeFailureIsNotHealthy(t *testing.T) {
	tc := newTiboRouteCase(t, false, true, tiboRouteStatusResponse(http.StatusTooManyRequests), cookieWSHTTPResponse("http ok"))
	result, rec, _ := tc.forward(t)
	require.False(t, result.OpenAIWSMode)
	require.Contains(t, rec.Body.String(), "http ok")
	state := tc.svc.loadOpenAITiboAccountState(tc.account.ID)
	require.NotNil(t, state)
	require.Empty(t, state.http.verdict, "unknown samples never become a verdict")
	require.Equal(t, 1, state.http.unknownStreak)
	require.Equal(t, openAITiboUnknown, tc.svc.openAITiboEffective(tc.account.ID, openAITiboRouteHTTP, time.Now()))
}

// tiboSafeUpstream serves probe and business requests from separate queues
// and is safe for a background probe racing a business request.
type tiboSafeUpstream struct {
	mu         sync.Mutex
	probeGate  chan struct{}
	probes     int
	businesses int
}

func (u *tiboSafeUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	if strings.Contains(string(body), openAITiboProbePrompt) {
		if u.probeGate != nil {
			<-u.probeGate
		}
		u.mu.Lock()
		u.probes++
		u.mu.Unlock()
		return cookieWSHTTPResponse("True"), nil
	}
	u.mu.Lock()
	u.businesses++
	u.mu.Unlock()
	return cookieWSHTTPResponse("http ok"), nil
}

func (u *tiboSafeUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

// One probe serves many requests. A due verdict is served immediately while a
// background probe refreshes it; only a never-sampled account waits.
func TestTiboRouteVerdictIsCachedAndRefreshedWhenStale(t *testing.T) {
	tc := newTiboRouteCase(t, false, false, cookieWSHTTPResponse("True"), cookieWSHTTPResponse("http ok"), cookieWSHTTPResponse("http ok"))
	tc.forward(t)
	tc.forward(t)
	require.Len(t, tc.upstream.requests, 3, "one probe for two requests")
	requireTiboProbe(t, tc.upstream.bodies[0])
	state := tc.svc.loadOpenAITiboAccountState(tc.account.ID)
	require.Equal(t, openAITiboHealthy, state.http.verdict)
	require.WithinDuration(t, time.Now().Add(5*time.Minute), state.http.nextProbeAt, time.Minute, "healthy cadence")

	safe := &tiboSafeUpstream{probeGate: make(chan struct{})}
	tc.svc.httpUpstream = safe
	state.mu.Lock()
	state.http.nextProbeAt = time.Now().Add(-time.Second)
	checkedBefore := state.http.checkedAt
	state.mu.Unlock()
	// The probe is held until the request has finished: the request must not wait for it.
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
	// Probe independently, then exercise the route with a model allowed by its latest point.
	tc.svc.openAITiboRequestVerdicts(context.Background(), tc.account)
	requestAccount := cloneTiboAccount(tc.account)
	if repo, ok := tc.svc.accountRepo.(*tiboAccountRepo); ok {
		if update, wrote := repo.updateFor(tc.account.ID); wrote {
			requestAccount.Extra[OpenAIAstraPolicyExtraKey] = update[OpenAIAstraPolicyExtraKey]
		}
	}
	model := "gpt-6-luna"
	if requestAccount.AllowsOpenAIOAuthModelPolicy("gpt-6-astra") {
		model = "gpt-6-astra"
	}
	result, err := tc.svc.Forward(context.Background(), c, requestAccount, []byte(`{"model":"`+model+`","input":"hello","stream":false}`))
	require.NoError(t, err)
	require.False(t, result.OpenAIWSMode, "served on the confirmed verdict")
	require.NotNil(t, result.RouteDegraded)
	require.False(t, *result.RouteDegraded, "healthy HTTP is not the degraded fallback")
	close(safe.probeGate)
	tc.svc.openaiTiboProbeWG.Wait()
	safe.mu.Lock()
	require.Equal(t, 1, safe.probes)
	require.Equal(t, 1, safe.businesses)
	safe.mu.Unlock()
	state.mu.Lock()
	defer state.mu.Unlock()
	require.True(t, state.http.checkedAt.After(checkedBefore), "the agreeing probe refreshed the verdict")
}

func TestTiboRouteModelSwapIsDegraded(t *testing.T) {
	tc := newTiboRouteCase(t, false, true)
	body := "data: " + string(cookieWSCompletion("gpt-5.6-luna", "True")) + "\n\n"
	tc.upstream.responses = []*http.Response{{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}}
	sample := tc.svc.probeOpenAITiboHTTP(context.Background(), tc.account)
	require.Equal(t, http.StatusOK, sample.status)
	require.Equal(t, openAITiboDegraded, sample.verdict)
	require.Equal(t, "", tc.upstream.lastProxyURL)
}

func TestTiboRouteProbeRetryAfterIsKept(t *testing.T) {
	tc := newTiboRouteCase(t, false, true)
	resp := tiboRouteStatusResponse(http.StatusTooManyRequests)
	resp.Header.Set("Retry-After", "600")
	tc.upstream.responses = []*http.Response{resp}
	sample := tc.svc.probeOpenAITiboHTTP(context.Background(), tc.account)
	require.Equal(t, openAITiboUnknown, sample.verdict)
	require.Equal(t, http.StatusTooManyRequests, sample.status)
	require.NotNil(t, sample.retryAt)
	require.WithinDuration(t, time.Now().Add(10*time.Minute), *sample.retryAt, 5*time.Second)
}
