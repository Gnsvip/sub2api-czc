//go:build unit

package handler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type openAIImagesFailoverAccountRepo struct {
	service.AccountRepository
	accounts []service.Account
}

func (r openAIImagesFailoverAccountRepo) GetByID(_ context.Context, id int64) (*service.Account, error) {
	for i := range r.accounts {
		if r.accounts[i].ID == id {
			account := r.accounts[i]
			return &account, nil
		}
	}
	return nil, service.ErrNoAvailableAccounts
}

func (r openAIImagesFailoverAccountRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, _ int64, platform string) ([]service.Account, error) {
	return r.accountsForPlatform(platform), nil
}

func (r openAIImagesFailoverAccountRepo) ListSchedulableByPlatform(_ context.Context, platform string) ([]service.Account, error) {
	return r.accountsForPlatform(platform), nil
}

func (r openAIImagesFailoverAccountRepo) ListSchedulableUngroupedByPlatform(_ context.Context, platform string) ([]service.Account, error) {
	return r.accountsForPlatform(platform), nil
}

func (r openAIImagesFailoverAccountRepo) accountsForPlatform(platform string) []service.Account {
	out := make([]service.Account, 0, len(r.accounts))
	for _, account := range r.accounts {
		if account.Platform == platform {
			out = append(out, account)
		}
	}
	return out
}

type openAIImagesFailoverHTTPUpstream struct {
	service.HTTPUpstream
	mu         sync.Mutex
	accountIDs []int64
}

func (u *openAIImagesFailoverHTTPUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	u.accountIDs = append(u.accountIDs, accountID)
	u.mu.Unlock()
	return &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
			"X-Request-Id": []string{"req_img_failover"},
		},
		Body: io.NopCloser(bytes.NewBufferString(
			"data: {\"type\":\"error\",\"error\":{\"type\":\"server_error\",\"code\":\"server_error\",\"message\":\"image backend unavailable\"}}\n\n",
		)),
	}, nil
}

func (u *openAIImagesFailoverHTTPUpstream) calls() []int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]int64(nil), u.accountIDs...)
}

func TestOpenAIGatewayHandlerImages_ServerErrorFailsOverAndReturnsClearErrorWhenExhausted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(3130)
	accounts := []service.Account{
		{
			ID:          1,
			Name:        "image-account-1",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeOAuth,
			Status:      service.StatusActive,
			Schedulable: true,
			Concurrency: 0,
			Priority:    0,
			Credentials: map[string]any{"access_token": "token-1"},
		},
		{
			ID:          2,
			Name:        "image-account-2",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeOAuth,
			Status:      service.StatusActive,
			Schedulable: true,
			Concurrency: 0,
			Priority:    1,
			Credentials: map[string]any{"access_token": "token-2"},
		},
	}
	accountRepo := openAIImagesFailoverAccountRepo{accounts: accounts}
	upstream := &openAIImagesFailoverHTTPUpstream{}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	gatewayService := service.NewOpenAIGatewayService(
		accountRepo,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		cfg,
		nil,
		nil,
		nil,
		nil,
		nil,
		upstream,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	billingService := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingService.Stop)
	concurrencyService := service.NewConcurrencyService(nil)
	handler := NewOpenAIGatewayHandler(
		gatewayService,
		concurrencyService,
		billingService,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
		nil,
		nil,
		nil,
		nil,
		cfg,
	)
	handler.maxAccountSwitches = 10

	body := []byte(`{"model":"gpt-image-1","prompt":"draw a cat","quality":"high","size":"1536x1024"}`)
	core, observedLogs := observer.New(zap.DebugLevel)
	requestCtx := logger.IntoContext(context.Background(), zap.New(core))
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body)).WithContext(requestCtx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
		ID:      99,
		GroupID: &groupID,
		Group: &service.Group{
			ID:                   groupID,
			AllowImageGeneration: true,
		},
		User: &service.User{ID: 100},
	})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100, Concurrency: 0})

	handler.Images(c)

	accountSelectingLogs := observedLogs.FilterMessage("openai.images.account_selecting").All()
	require.NotEmpty(t, accountSelectingLogs)
	loggedFields := make(map[string]string)
	for _, field := range accountSelectingLogs[0].Context {
		loggedFields[field.Key] = field.String
	}
	require.Equal(t, "high", loggedFields["img_quality"])
	require.Equal(t, "1536x1024", loggedFields["img_size"])
	require.NotContains(t, loggedFields, "prompt")

	require.Equal(t, []int64{1, 2}, upstream.calls())
	require.Equal(t, http.StatusBadGateway, rec.Code)
	require.Equal(t, "upstream_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
	require.Equal(t, "Upstream service temporarily unavailable", gjson.GetBytes(rec.Body.Bytes(), "error.message").String())

	rawEvents, ok := c.Get(service.OpsUpstreamErrorsKey)
	require.True(t, ok)
	events, ok := rawEvents.([]*service.OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.Len(t, events, 2)
	require.Equal(t, "failover", events[0].Kind)
	require.Equal(t, "failover", events[1].Kind)
}

type imageDialRepo struct {
	openAIImagesFailoverAccountRepo
	cooled []int64
}

func (r *imageDialRepo) SetTempUnschedulable(_ context.Context, id int64, _ time.Time, _ string) error {
	r.cooled = append(r.cooled, id)
	return nil
}

func (r *imageDialRepo) SetModelRateLimit(_ context.Context, _ int64, _ string, _ time.Time, _ ...string) error {
	return nil
}

type imageDialUpstream struct {
	service.HTTPUpstream
	calls   []int64
	attempt func(*http.Request, int64) (*http.Response, error)
}

func (u *imageDialUpstream) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	u.calls = append(u.calls, id)
	return u.attempt(req, id)
}

func TestOpenAIGatewayHandlerImages_DialFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name       string
		edit, pool bool
		limit      int
		failure    string
		want       []int64
		status     int
	}{
		{"generation DNS then success", false, false, 2, "dns", []int64{8475, 8476}, 200},
		{"edit DNS then success in pool", true, true, 2, "dns", []int64{8475, 8476}, 200},
		{"no remaining accounts", false, false, 5, "all", []int64{8475, 8476}, 502},
		{"switch budget", false, true, 0, "all", []int64{8475}, 502},
		{"response timeout", false, false, 2, "timeout", []int64{8475}, 502},
		{"balance", false, false, 2, "balance", []int64{8475}, 402},
		{"parameter", true, false, 2, "invalid", []int64{8475}, 400},
		{"safety wrapped in 502", false, false, 2, "safety", []int64{8475}, 502},
		{"gateway timeout", false, false, 2, "gateway", []int64{8475}, 504},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &imageDialRepo{}
			for i, id := range []int64{8475, 8476} {
				repo.accounts = append(repo.accounts, service.Account{
					ID: id, Name: "image", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
					Status: service.StatusActive, Schedulable: true, Priority: i,
					Credentials: map[string]any{"api_key": "test", "base_url": "https://image.invalid", "pool_mode": tc.pool},
				})
			}
			endpoint := "/v1/images/generations"
			body := `{"model":"gpt-image-2","prompt":"draw"}`
			if tc.edit {
				endpoint = "/v1/images/edits"
				body = `{"model":"gpt-image-2","prompt":"edit","images":[{"image_url":"https://example.com/source.png"}]}`
			}
			sent := make(chan string, 3)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, _ := io.ReadAll(r.Body)
				sent <- r.URL.Path + " " + string(data)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"created":1700000000,"data":[{"b64_json":"aW1hZ2U="}]}`)
			}))
			defer server.Close()
			target, err := url.Parse(server.URL)
			require.NoError(t, err)
			mock := &imageDialUpstream{}
			mock.attempt = func(req *http.Request, id int64) (*http.Response, error) {
				if id == 8476 && tc.failure != "all" {
					req.URL.Scheme, req.URL.Host = target.Scheme, target.Host
					return server.Client().Do(req)
				}
				switch tc.failure {
				case "dns", "all":
					// Use a real HTTP transport so DNS failures get net/http's URL wrapping.
					transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
						return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Name: "image.invalid", Err: "no such host", IsNotFound: true}}
					}}
					defer transport.CloseIdleConnections()
					return (&http.Client{Transport: transport}).Do(req)
				case "timeout":
					return nil, errors.New("net/http: timeout awaiting response headers")
				}
				status := tc.status
				cause := map[string]string{"balance": "insufficient_balance", "invalid": "invalid_value", "safety": "moderation_blocked", "gateway": "timeout"}[tc.failure]
				if tc.failure == "balance" {
					status = 502
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":{"code":"` + cause + `","message":"rejected"}}`))}, nil
			}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 3)}
			gateway := service.NewOpenAIGatewayService(repo, usage, nil, nil, nil, nil, nil, cfg, nil, nil,
				service.NewBillingService(cfg, nil), nil, nil, mock, service.NewDeferredService(repo, nil, time.Minute), nil, nil, nil, nil, nil, nil, nil)
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
			h.maxAccountSwitches = tc.limit
			core, logs := observer.New(zap.InfoLevel)
			ctx := logger.IntoContext(context.Background(), zap.New(core))
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(body)).WithContext(ctx)
			c.Request.Header.Set("Content-Type", "application/json")
			groupID := int64(66)
			c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 99, UserID: 100, GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1}, User: &service.User{ID: 100}})
			c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100})
			h.Images(c)
			require.Equal(t, tc.want, mock.calls)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			require.NotContains(t, rec.Body.String(), "image.invalid")
			if tc.failure == "dns" || tc.failure == "all" {
				events := c.MustGet(service.OpsUpstreamErrorsKey).([]*service.OpsUpstreamErrorEvent)
				require.Equal(t, int64(8475), events[0].AccountID)
				require.Equal(t, "images_dns", events[0].Reason)
				if tc.pool {
					require.Empty(t, repo.cooled)
				} else {
					require.Equal(t, tc.want[:len(events)], repo.cooled)
				}
			}
			if tc.status != 200 {
				require.Empty(t, sent)
				require.Empty(t, usage.created)
				return
			}
			require.Len(t, sent, 1)
			require.Equal(t, endpoint+" "+body, <-sent)
			require.Equal(t, "aW1hZ2U=", gjson.Get(rec.Body.String(), "data.0.b64_json").String())
			require.Equal(t, int64(8476), c.GetInt64(opsAccountIDKey))
			require.Equal(t, 1, logs.FilterMessage("openai.images.upstream_failover_switching").Len())
			require.Equal(t, 1, logs.FilterMessage("openai.images.upstream_failover_completed").Len())
			require.Len(t, usage.created, 1)
			require.Equal(t, int64(8476), (<-usage.created).AccountID)
		})
	}
}
