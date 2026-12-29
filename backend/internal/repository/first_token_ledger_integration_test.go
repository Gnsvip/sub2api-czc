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
		RequestID: request, Model: model, RequestedModel: model, UpstreamModel: model, Effort: "high", TimedOut: true, Consecutive: 2, CancelRequested: true}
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
		RequestID: request, Model: model, RequestedModel: model, UpstreamModel: model, Effort: "high", Retry: true, Completed: true, Billable: true, FirstTokenMS: &latency}
	// Upstream confirmation can arrive ahead of the local request completion.
	require.NoError(t, svc.RecordFirstTokenReceipt(ctx, retry.AttemptID, account.ID, "up-b", "0.2", false))
	require.NoError(t, svc.RecordFirstTokenAttempt(ctx, retry))
	_, err = integrationDB.ExecContext(ctx, `
		INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,reasoning_effort,stream,inbound_endpoint,first_token_ms,actual_cost)
		VALUES ($1,$2,$3,$4,$5,'high',TRUE,'/v1/responses',1543,0.25),
		       ($1,$2,$3,$6,$5,'high',TRUE,'/v1/responses',50,0.20)`,
		user.ID, key.ID, account.ID, request, model, "client:"+uuid.NewString())
	require.NoError(t, err)
	// Media rows must not affect the HTTP counts, latency percentiles or
	// confirmed costs asserted below, even on the same model and endpoint.
	_, err = integrationDB.ExecContext(ctx, `
		INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,reasoning_effort,stream,inbound_endpoint,first_token_ms,image_count,video_count)
		VALUES ($1,$2,$3,$4,$5,'high',TRUE,'/v1/responses',60000,1,0),
		       ($1,$2,$3,$6,$5,'high',TRUE,'/v1/responses',60000,0,1)`,
		user.ID, key.ID, account.ID, uuid.NewString(), model, uuid.NewString())
	require.NoError(t, err)
	ws := service.FirstTokenAttempt{AttemptID: uuid.NewString(), AccountID: account.ID, APIKeyID: key.ID,
		RequestID: uuid.NewString(), Model: model, RequestedModel: "public-model", UpstreamModel: "provider-model", Transport: "ws", Effort: "high",
		TimedOut: true, CancelRequested: true, CanceledReason: "first_token_timeout"}
	require.NoError(t, svc.RecordFirstTokenAttempt(ctx, ws))
	_, err = integrationDB.ExecContext(ctx, `
		INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,requested_model,upstream_model,
			reasoning_effort,stream,openai_ws_mode,request_type,inbound_endpoint,first_token_ms)
		VALUES ($1,$2,$3,$4,$5,'public-model','provider-model','high',TRUE,TRUE,3,'/v1/responses',87)`,
		user.ID, key.ID, account.ID, uuid.NewString(), model)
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
	var stats, wsStats *service.FirstTokenStats
	for i := range metrics.Breakdown {
		if metrics.Breakdown[i].Model == model && metrics.Breakdown[i].Transport == "http" {
			stats = &metrics.Breakdown[i]
		} else if metrics.Breakdown[i].Model == model && metrics.Breakdown[i].Transport == "ws" {
			wsStats = &metrics.Breakdown[i]
		}
	}
	require.NotNil(t, wsStats)
	require.Equal(t, "public-model", wsStats.RequestedModel)
	require.Equal(t, "provider-model", wsStats.UpstreamModel)
	require.EqualValues(t, 2, wsStats.Attempts)
	require.EqualValues(t, 1, wsStats.Timeouts)
	require.EqualValues(t, 1, wsStats.FirstTokenSamples)
	require.EqualValues(t, 87, *wsStats.P95MS)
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
	require.Equal(t, "0.10000001", *stats.UpstreamUnbilledCost)
	require.Zero(t, stats.UpstreamCompletedAfterTimeout, "cost, cancellation and a successful retry do not prove late completion")
	require.ErrorIs(t, svc.RecordFirstTokenCompletion(ctx, retry.AttemptID, account.ID, "up-b"), service.ErrFirstTokenEvidenceConflict)
	var balance string
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance::numeric(20,8)::text FROM users WHERE id=$1", user.ID).Scan(&balance))
	require.Equal(t, "1.75000000", balance)
}

func TestFirstTokenLedgerCompletionIndependentOfCosts(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	svc := service.NewSettingService(NewSettingRepository(client), nil)
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "test", Balance: 2})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-" + uuid.NewString()})
	account := mustCreateAccount(t, client, &service.Account{Name: uuid.NewString(), Platform: service.PlatformOpenAI})
	req, inbound, model := "client:"+uuid.NewString(), uuid.NewString(), "late-"+uuid.NewString()
	require.NoError(t, svc.BindFirstTokenRelay(ctx, req, key.ID, inbound))
	completed, err := svc.FirstTokenRelayCompleted(ctx, key.ID, inbound)
	require.NoError(t, err)
	require.False(t, completed)
	require.ErrorIs(t, svc.ConfirmFirstTokenRelayCompletion(ctx, "other", key.ID, inbound), service.ErrFirstTokenEvidenceConflict)
	require.ErrorIs(t, svc.ConfirmFirstTokenRelayCompletion(ctx, req, key.ID+1, inbound), service.ErrFirstTokenEvidenceConflict)
	closed, cancel := context.WithCancel(ctx)
	cancel()
	require.NoError(t, svc.ConfirmFirstTokenRelayCompletion(closed, req, key.ID, inbound))
	completed, err = svc.FirstTokenRelayCompleted(ctx, key.ID, inbound)
	require.NoError(t, err)
	require.True(t, completed)
	completed, err = svc.FirstTokenRelayCompleted(ctx, key.ID+1, inbound)
	require.NoError(t, err)
	require.False(t, completed)
	_, confirmed, err := svc.FirstTokenLocalCost(ctx, req, key.ID, inbound)
	require.NoError(t, err)
	require.False(t, confirmed)

	e := service.FirstTokenAttempt{AttemptID: uuid.NewString(), AccountID: account.ID, APIKeyID: key.ID,
		RequestID: req, Model: model, Effort: "high", TimedOut: true, CancelRequested: true, Billable: true}
	read := func() service.FirstTokenStats {
		t.Helper()
		m, err := svc.FirstTokenMetrics(ctx)
		require.NoError(t, err)
		for _, s := range m.Breakdown {
			if s.Model == model {
				return s
			}
		}
		t.Fatal("missing completion statistics")
		return service.FirstTokenStats{}
	}
	require.NoError(t, svc.RecordFirstTokenCompletion(ctx, e.AttemptID, account.ID, "late"))
	require.NoError(t, svc.RecordFirstTokenAttempt(ctx, e))
	require.NoError(t, svc.RecordFirstTokenCompletion(ctx, e.AttemptID, account.ID, "late"))
	require.ErrorIs(t, svc.RecordFirstTokenCompletion(ctx, e.AttemptID, account.ID+1, "late"), service.ErrFirstTokenEvidenceConflict)
	require.ErrorIs(t, svc.RecordFirstTokenCompletion(ctx, e.AttemptID, account.ID, "other"), service.ErrFirstTokenEvidenceConflict)
	require.ErrorIs(t, svc.RecordFirstTokenReceipt(ctx, e.AttemptID, account.ID, "late", "", true), service.ErrFirstTokenEvidenceConflict)
	stats := read()
	require.EqualValues(t, 1, stats.UpstreamCompletedAfterTimeout)
	require.Nil(t, stats.UpstreamCost)
	require.Nil(t, stats.UpstreamUnbilledCost)
	require.NoError(t, svc.RecordFirstTokenReceipt(ctx, e.AttemptID, account.ID, "late", "0.3", false))
	stats = read()
	require.Equal(t, "0.30000000", *stats.UpstreamCost)
	require.Nil(t, stats.UpstreamUnbilledCost, "a missing local settlement does not mean unbilled")

	cmd := service.UsageBillingCommand{RequestID: req, APIKeyID: key.ID, AccountID: account.ID, UserID: user.ID, Model: model}
	cmd.Normalize()
	_, err = NewBillingOutboxRepository(integrationDB).Enqueue(ctx, &service.BillingOutboxCommand{AttemptID: req, Billing: cmd})
	require.NoError(t, err)
	require.Nil(t, read().UpstreamUnbilledCost, "queued zero commands are not proof")
	result, err := NewUsageBillingRepository(client, integrationDB).Apply(ctx, &cmd)
	require.NoError(t, err)
	require.True(t, result.Applied)
	stats = read()
	require.Equal(t, "0.00000000", *stats.LocalCost)
	require.Equal(t, "0.30000000", *stats.UpstreamUnbilledCost)
	require.EqualValues(t, 1, stats.UpstreamCompletedAfterTimeout)
}

func TestFirstTokenLedgerHTTPToWSChargeBinding(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	svc := service.NewSettingService(NewSettingRepository(client), nil)
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "test", Balance: 2})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-" + uuid.NewString()})
	account := mustCreateAccount(t, client, &service.Account{Name: uuid.NewString(), Platform: service.PlatformOpenAI})
	request, attempt, wsID := "client:"+uuid.NewString(), uuid.NewString(), "resp_"+uuid.NewString()
	require.NoError(t, svc.BindFirstTokenRelay(ctx, request, key.ID, attempt))
	require.ErrorIs(t, svc.BindFirstTokenRelayWSCharge(ctx, "wrong-request", key.ID, attempt, wsID), service.ErrFirstTokenEvidenceConflict)
	require.ErrorIs(t, svc.BindFirstTokenRelayWSCharge(ctx, request, key.ID+1, attempt, wsID), service.ErrFirstTokenEvidenceConflict)
	require.ErrorIs(t, svc.BindFirstTokenRelayWSCharge(ctx, request, key.ID, "wrong-attempt", wsID), service.ErrFirstTokenEvidenceConflict)
	require.NoError(t, svc.BindFirstTokenRelayWSCharge(ctx, request, key.ID, attempt, wsID))
	require.NoError(t, svc.BindFirstTokenRelayWSCharge(ctx, request, key.ID, attempt, wsID))
	require.ErrorIs(t, svc.BindFirstTokenRelayWSCharge(ctx, request, key.ID, attempt, "other"), service.ErrFirstTokenEvidenceConflict)
	cmd := service.UsageBillingCommand{RequestID: wsID, APIKeyID: key.ID, AccountID: account.ID, UserID: user.ID, Model: "ws-test", BalanceCost: 0.125}
	cmd.Normalize()
	_, err := NewBillingOutboxRepository(integrationDB).Enqueue(ctx, &service.BillingOutboxCommand{AttemptID: wsID, Billing: cmd})
	require.NoError(t, err)
	_, found, err := svc.FirstTokenLocalCost(ctx, request, key.ID, attempt)
	require.NoError(t, err)
	require.False(t, found)
	result, err := NewUsageBillingRepository(client, integrationDB).Apply(ctx, &cmd)
	require.NoError(t, err)
	require.True(t, result.Applied)
	for _, id := range []string{"", request, wsID} {
		amount, ok, err := svc.FirstTokenLocalCost(ctx, id, key.ID, attempt)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "0.12500000", amount)
	}
	_, found, err = svc.FirstTokenLocalCost(ctx, wsID, key.ID+1, attempt)
	require.NoError(t, err)
	require.False(t, found)
	_, found, err = svc.FirstTokenLocalCost(ctx, "unknown", key.ID, attempt)
	require.NoError(t, err)
	require.False(t, found)
	// The same provider ID must not replay an old settlement on a fresh turn.
	_, err = integrationDB.ExecContext(ctx, `UPDATE billing_attempt_outbox SET created_at=NOW()-INTERVAL '1 hour' WHERE attempt_id=$1 AND api_key_id=$2`, wsID, key.ID)
	require.NoError(t, err)
	_, found, err = svc.FirstTokenLocalCost(ctx, wsID, key.ID, attempt)
	require.NoError(t, err)
	require.False(t, found)
}
