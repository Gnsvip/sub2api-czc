//go:build integration

package repository

import (
	"context"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestFirstTokenLedgerClaimsConcurrentAndPersistent(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	svc := service.NewSettingService(NewSettingRepository(client), nil)
	hash := strings.ReplaceAll(uuid.NewString(), "-", "")
	hash += hash
	const writers = 12
	type outcome struct {
		ok  bool
		err error
	}
	results := make(chan outcome, writers)
	for range writers {
		go func() {
			ok, err := svc.ClaimFirstTokenRequest(ctx, 901, hash, strings.Repeat("a", 64))
			results <- outcome{ok, err}
		}()
	}
	count := 0
	for range writers {
		r := <-results
		require.NoError(t, r.err)
		if r.ok {
			count++
		}
	}
	require.Equal(t, 1, count)
	restarted := service.NewSettingService(NewSettingRepository(client), nil)
	ok, err := restarted.ClaimFirstTokenRequest(ctx, 901, strings.ToUpper(hash), strings.Repeat("b", 64))
	require.NoError(t, err)
	require.False(t, ok, "same key with a changed body cannot bypass the claim")
	ok, err = restarted.ClaimFirstTokenRequest(ctx, 902, hash, hash)
	require.NoError(t, err)
	require.True(t, ok, "another API key has an independent namespace")
	_, err = integrationDB.ExecContext(ctx, "UPDATE first_token_request_claims SET created_at = NOW() - INTERVAL '25 hours' WHERE api_key_id = 901 AND key_hash = $1", hash)
	require.NoError(t, err)
	ok, err = restarted.ClaimFirstTokenRequest(ctx, 901, hash, hash)
	require.NoError(t, err)
	require.True(t, ok)
}

func TestFirstTokenLedgerReceiptsAndCommittedCharges(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	svc := service.NewSettingService(NewSettingRepository(client), nil)
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "test", Balance: 2})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-" + uuid.NewString()})
	account := mustCreateAccount(t, client, &service.Account{Name: uuid.NewString(), Platform: service.PlatformOpenAI})
	request := "client:" + uuid.NewString()
	inbound := uuid.NewString()
	model := "ledger-" + uuid.NewString()
	require.NoError(t, svc.BindFirstTokenRelay(ctx, request, key.ID, inbound))
	require.ErrorIs(t, svc.BindFirstTokenRelay(ctx, "client:"+uuid.NewString(), key.ID, inbound), service.ErrFirstTokenEvidenceConflict)
	e := service.FirstTokenAttempt{AttemptID: uuid.NewString(), AccountID: account.ID, APIKeyID: key.ID,
		RequestID: request, Model: model, Effort: "high", TimedOut: true, Consecutive: 2, CancelRequested: true}
	closed, cancel := context.WithCancel(ctx)
	cancel()
	require.NoError(t, svc.RecordFirstTokenAttempt(closed, e))
	require.NoError(t, svc.RecordFirstTokenAttempt(ctx, e))
	metrics, err := svc.FirstTokenMetrics(ctx)
	require.NoError(t, err)
	var timeout *service.FirstTokenAttemptView
	for i := range metrics.Recent {
		if metrics.Recent[i].AttemptID == e.AttemptID {
			timeout = &metrics.Recent[i]
		}
	}
	require.NotNil(t, timeout)
	require.Nil(t, timeout.LocalCost)
	require.Nil(t, timeout.UpstreamCost)
	require.False(t, timeout.CancelConfirmed)
	require.NoError(t, svc.RecordFirstTokenReceipt(ctx, e.AttemptID, account.ID, "up-a", "", true))
	require.NoError(t, svc.RecordFirstTokenReceipt(ctx, e.AttemptID, account.ID, "up-a", "0.10000001", false))
	require.NoError(t, svc.RecordFirstTokenReceipt(ctx, e.AttemptID, account.ID, "up-a", "0.10000001", false))
	require.ErrorIs(t, svc.RecordFirstTokenReceipt(ctx, e.AttemptID, account.ID+1, "up-a", "0.10000001", false), service.ErrFirstTokenEvidenceConflict)
	require.ErrorIs(t, svc.RecordFirstTokenReceipt(ctx, e.AttemptID, account.ID, "up-b", "0.10000001", false), service.ErrFirstTokenEvidenceConflict)
	require.ErrorIs(t, svc.RecordFirstTokenReceipt(ctx, e.AttemptID, account.ID, "up-a", "0.10", true), service.ErrFirstTokenEvidenceConflict)

	latency := int64(1543)
	retry := service.FirstTokenAttempt{AttemptID: uuid.NewString(), AccountID: account.ID, APIKeyID: key.ID,
		RequestID: request, Model: model, Effort: "high", Retry: true, Completed: true, Billable: true, FirstTokenMS: &latency}
	// Upstream confirmation can arrive ahead of the local request completion.
	require.NoError(t, svc.RecordFirstTokenReceipt(ctx, retry.AttemptID, account.ID, "up-b", "0.2", false))
	require.NoError(t, svc.RecordFirstTokenAttempt(ctx, retry))
	_, err = integrationDB.ExecContext(ctx, `
		INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,reasoning_effort,stream,inbound_endpoint,first_token_ms,actual_cost)
		VALUES ($1,$2,$3,$4,$5,'high',TRUE,'/v1/responses',1543,0.25),
		       ($1,$2,$3,$6,$5,'high',TRUE,'/v1/responses',50,0.20)`,
		user.ID, key.ID, account.ID, request, model, "client:"+uuid.NewString())
	require.NoError(t, err)
	cmd := service.UsageBillingCommand{RequestID: request, APIKeyID: key.ID, AccountID: account.ID, UserID: user.ID, Model: model, BalanceCost: 0.25}
	cmd.Normalize()
	_, err = NewBillingOutboxRepository(integrationDB).Enqueue(ctx, &service.BillingOutboxCommand{
		AttemptID: request, Billing: cmd,
	})
	require.NoError(t, err)
	amount, confirmed, err := svc.FirstTokenLocalCost(ctx, request, key.ID, inbound)
	require.NoError(t, err)
	require.False(t, confirmed, "a usage log or enqueued command alone must not confirm payment")
	require.Empty(t, amount)
	repo := NewUsageBillingRepository(client, integrationDB)
	result, err := repo.Apply(ctx, &cmd)
	require.NoError(t, err)
	require.True(t, result.Applied)
	for _, id := range []string{"", request} {
		amount, confirmed, err = svc.FirstTokenLocalCost(ctx, id, key.ID, inbound)
		require.NoError(t, err)
		require.True(t, confirmed)
		require.Equal(t, "0.25000000", amount)
	}
	for _, other := range []struct {
		request, attempt string
		key              int64
	}{
		{request, inbound, key.ID + 1}, {request, e.AttemptID, key.ID}, {"different", inbound, key.ID},
	} {
		amount, confirmed, err = svc.FirstTokenLocalCost(ctx, other.request, other.key, other.attempt)
		require.NoError(t, err)
		require.False(t, confirmed)
		require.Empty(t, amount)
	}
	metrics, err = svc.FirstTokenMetrics(ctx)
	require.NoError(t, err)
	var stats *service.FirstTokenStats
	for i := range metrics.Breakdown {
		if metrics.Breakdown[i].Model == model {
			stats = &metrics.Breakdown[i]
		}
	}
	require.NotNil(t, stats)
	require.EqualValues(t, 3, stats.Attempts)
	require.EqualValues(t, 1, stats.Timeouts)
	require.EqualValues(t, 2, stats.ConsecutiveTimeouts)
	require.EqualValues(t, 1, stats.CancelConfirmed)
	require.EqualValues(t, 1, stats.LocalConfirmed)
	require.EqualValues(t, 2, stats.UpstreamConfirmed)
	require.EqualValues(t, 2, stats.FirstTokenSamples)
	require.EqualValues(t, 50, *stats.P50MS)
	require.EqualValues(t, 1543, *stats.P95MS)
	require.EqualValues(t, 1543, *stats.P99MS)
	require.Equal(t, "0.25000000", *stats.LocalCost)
	require.Equal(t, "0.30000001", *stats.UpstreamCost)
	require.Equal(t, "0.20000000", *stats.RetryCost)
	var balance string
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance::numeric(20,8)::text FROM users WHERE id=$1", user.ID).Scan(&balance))
	require.Equal(t, "1.75000000", balance)
}
