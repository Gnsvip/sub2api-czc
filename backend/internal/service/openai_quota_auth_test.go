//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/stretchr/testify/require"
)

type quotaAuthRepo struct {
	*openAIRecoveryRepo
	writes      int
	writeErr    error
	beforeWrite func()
}

func (r *quotaAuthRepo) SetOpenAIOAuthErrorIfCredentialsUnchanged(ctx context.Context, id int64, credentials map[string]any, proxyID *int64, reason string) (bool, error) {
	if r.beforeWrite != nil {
		r.beforeWrite()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if r.writeErr != nil {
		return false, r.writeErr
	}
	if r.account.ID != id || !r.account.IsActive() || !reflect.DeepEqual(r.account.Credentials, credentials) || !reflect.DeepEqual(r.account.ProxyID, proxyID) {
		return false, nil
	}
	r.writes++
	r.account.Status = StatusError
	r.account.ErrorMessage = reason
	r.account.Schedulable = false
	return true, nil
}

type quotaAuthCache struct {
	stubQuotaTokenCache
	deletes atomic.Int32
}

func (c *quotaAuthCache) DeleteAccessToken(context.Context, string) error {
	c.deletes.Add(1)
	return nil
}

func newQuotaAuthFixture() (*Account, *quotaAuthRepo, *openAIRecoveryExecutor, *OpenAITokenProvider) {
	account, base, executor, _ := newOpenAIRecoveryFixture()
	repo := &quotaAuthRepo{openAIRecoveryRepo: base}
	provider := NewOpenAITokenProvider(repo, nil, nil)
	provider.SetRefreshAPI(NewOAuthRefreshAPI(repo, nil), executor)
	return account, repo, executor, provider
}

func TestOpenAIQuotaUnauthorizedRevokedRecordsRecoverableState(t *testing.T) {
	for _, code := range []string{"token_revoked", "token_invalidated"} {
		t.Run(code, func(t *testing.T) {
			account, repo, executor, provider := newQuotaAuthFixture()
			cache := &quotaAuthCache{}
			provider.tokenCache = cache
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"` + code + `","message":"private response body"}}`))
			}))
			defer server.Close()
			svc := NewOpenAIQuotaService(repo, nil, provider, newQuotaRedirectingFactory(server), nil)
			_, err := svc.QueryUsage(context.Background(), account.ID)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private response body")
			require.Equal(t, 1, repo.writes)
			require.True(t, CodexLoginCanRecoverState(repo.account.Status, repo.account.ErrorMessage))
			require.False(t, repo.account.Schedulable)
			require.Equal(t, account.Credentials, repo.account.Credentials)
			require.Equal(t, int32(1), cache.deletes.Load())
			require.Equal(t, int32(1), calls.Load())
			require.Zero(t, executor.calls.Load(), "a revoked token must go to reauthorization")
		})
	}
}

func TestOpenAIQuotaUnauthorizedRefreshAndBoundedReplay(t *testing.T) {
	for _, rejectedAgain := range []bool{false, true} {
		t.Run(map[bool]string{false: "refresh repairs usage", true: "second 401 enters reauthorization"}[rejectedAgain], func(t *testing.T) {
			account, repo, executor, provider := newQuotaAuthFixture()
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path != "/backend-api/wham/usage" {
					w.WriteHeader(http.StatusUnauthorized) // Optional detail failure stays nonfatal.
					return
				}
				calls.Add(1)
				if rejectedAgain || r.Header.Get("Authorization") != "Bearer repaired-access" {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"error":{"code":"invalid_token"}}`))
					return
				}
				_, _ = w.Write([]byte(`{"plan_type":"pro"}`))
			}))
			defer server.Close()
			svc := NewOpenAIQuotaService(repo, nil, provider, newQuotaRedirectingFactory(server), nil)
			usage, err := svc.QueryUsage(context.Background(), account.ID)
			require.Equal(t, int32(2), calls.Load())
			require.Equal(t, int32(1), executor.calls.Load())
			if rejectedAgain {
				require.Error(t, err)
				require.Equal(t, 1, repo.writes)
				require.True(t, CodexLoginCanRecoverState(repo.account.Status, repo.account.ErrorMessage))
			} else {
				require.NoError(t, err)
				require.NotNil(t, usage)
				require.Zero(t, repo.writes)
				require.Equal(t, StatusActive, repo.account.Status)
			}
		})
	}
}

func TestOpenAIQuotaUnauthorizedRefreshFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name      string
		err       error
		wantWrite bool
	}{
		{"revoked refresh", openai.NewRefreshTokenError(400, []byte(`{"error":"invalid_grant"}`)), true},
		{"network", errors.New("temporary network failure"), false},
		{"server", openai.NewRefreshTokenError(503, []byte(`{"error":"invalid_grant"}`)), false},
		{"shared client", openai.NewRefreshTokenError(401, []byte(`{"error":"invalid_client"}`)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account, repo, executor, provider := newQuotaAuthFixture()
			executor.refresh = func(context.Context, *Account) (map[string]any, error) { return nil, tc.err }
			svc := &OpenAIQuotaService{accountRepo: repo, tokenProvider: provider}
			require.Empty(t, svc.recoverQuotaUnauthorized(context.Background(), account, account.GetOpenAIAccessToken(), []byte(`{"error":{"code":"invalid_token"}}`), false))
			require.Equal(t, tc.wantWrite, repo.writes > 0)
		})
	}
}

func TestOpenAIQuotaUnauthorizedLateResponseCannotOverwriteNewAuthorization(t *testing.T) {
	for _, change := range []string{"token", "refresh token", "version", "proxy", "disabled", "other error"} {
		t.Run(change, func(t *testing.T) {
			account, repo, _, provider := newQuotaAuthFixture()
			repo.beforeWrite = func() {
				repo.mu.Lock()
				defer repo.mu.Unlock()
				switch change {
				case "token":
					repo.account.Credentials["access_token"] = "new-authorization"
				case "refresh token":
					repo.account.Credentials["refresh_token"] = "rotated-refresh"
				case "version":
					repo.account.Credentials["_token_version"] = 2
				case "proxy":
					id := int64(8)
					repo.account.ProxyID = &id
				case "disabled":
					repo.account.Status = StatusDisabled
				case "other error":
					repo.account.Status = StatusError
					repo.account.ErrorMessage = "unrelated error"
				}
			}
			svc := &OpenAIQuotaService{accountRepo: repo, tokenProvider: provider}
			require.Empty(t, svc.recoverQuotaUnauthorized(context.Background(), account, account.GetOpenAIAccessToken(), []byte(`{"error":{"code":"token_revoked"}}`), false))
			require.Zero(t, repo.writes)
		})
	}
}

func TestOpenAIQuotaUnauthorizedNonAuthStatusesDoNotChangeAccount(t *testing.T) {
	for _, status := range []int{403, 429, 500} {
		account, repo, executor, provider := newQuotaAuthFixture()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"code":"token_revoked"}}`))
		}))
		svc := NewOpenAIQuotaService(repo, nil, provider, newQuotaRedirectingFactory(server), nil)
		_, err := svc.QueryUsage(context.Background(), account.ID)
		server.Close()
		require.Error(t, err)
		require.Zero(t, repo.writes)
		require.Zero(t, executor.calls.Load())
	}
}

func TestOpenAIQuotaUnauthorizedCapturesCredentialsBeforeRequest(t *testing.T) {
	account, repo, _, provider := newQuotaAuthFixture()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next := shallowCopyMap(account.Credentials)
		next["access_token"] = "manual-authorization"
		_ = repo.UpdateCredentials(context.Background(), account.ID, next)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"token_revoked"}}`))
	}))
	defer server.Close()
	svc := NewOpenAIQuotaService(repo, nil, provider, newQuotaRedirectingFactory(server), nil)
	_, err := svc.QueryUsage(context.Background(), account.ID)
	require.Error(t, err)
	require.Zero(t, repo.writes)
	require.Equal(t, "manual-authorization", repo.account.GetOpenAIAccessToken())
	require.Equal(t, StatusActive, repo.account.Status)
}

func TestOpenAIQuotaUnauthorizedOldCacheReplaysDurableToken(t *testing.T) {
	account, repo, executor, provider := newQuotaAuthFixture()
	provider.tokenCache = &quotaAuthCache{stubQuotaTokenCache: stubQuotaTokenCache{tokens: map[string]string{
		OpenAITokenCacheKey(account): "stale-cache-token",
	}}}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/backend-api/wham/usage" {
			calls.Add(1)
			if r.Header.Get("Authorization") == "Bearer stale-cache-token" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"token_revoked"}}`))
				return
			}
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	svc := NewOpenAIQuotaService(repo, nil, provider, newQuotaRedirectingFactory(server), nil)
	_, err := svc.QueryUsage(context.Background(), account.ID)
	require.NoError(t, err)
	require.Equal(t, int32(2), calls.Load())
	require.Zero(t, executor.calls.Load())
	require.Zero(t, repo.writes)
}

func TestOpenAIQuotaUnauthorizedDoesNotReauthorizeTerminalPolicyFailures(t *testing.T) {
	for _, code := range []string{"account_deactivated", "account_deleted", "account_retired", "cyber_policy"} {
		account, repo, executor, provider := newQuotaAuthFixture()
		svc := &OpenAIQuotaService{accountRepo: repo, tokenProvider: provider}
		require.Empty(t, svc.recoverQuotaUnauthorized(context.Background(), account, account.GetOpenAIAccessToken(), []byte(`{"error":{"code":"`+code+`"}}`), false))
		require.Zero(t, repo.writes)
		require.Zero(t, executor.calls.Load())
	}
}

func TestOpenAIQuotaUnauthorizedMissingRefreshAndPersistenceFailure(t *testing.T) {
	for _, failWrite := range []bool{false, true} {
		account, repo, _, provider := newQuotaAuthFixture()
		delete(account.Credentials, "refresh_token")
		delete(repo.account.Credentials, "refresh_token")
		if failWrite {
			repo.writeErr = errors.New("synthetic write failure")
		}
		svc := &OpenAIQuotaService{accountRepo: repo, tokenProvider: provider}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		require.Empty(t, svc.recoverQuotaUnauthorized(ctx, account, account.GetOpenAIAccessToken(), nil, false))
		require.Equal(t, !failWrite, repo.writes > 0)
	}
}
