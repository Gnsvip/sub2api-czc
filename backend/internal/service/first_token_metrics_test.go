//go:build unit

package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFirstTokenLedgerRejectsUntrustedOrAmbiguousEvidence(t *testing.T) {
	ctx := context.Background()
	s := NewSettingService(nil, nil)
	require.NoError(t, s.RecordFirstTokenAttempt(ctx, FirstTokenAttempt{Completed: true}),
		"normal completions must not synchronously touch the ledger")
	e := FirstTokenAttempt{AttemptID: "a", RequestID: "client:req", AccountID: 1, APIKeyID: 2, Retry: true}
	require.ErrorIs(t, s.RecordFirstTokenAttempt(ctx, e), ErrFirstTokenLedgerUnavailable)
	e.NotSent, e.Billable = true, true
	require.ErrorIs(t, s.RecordFirstTokenAttempt(ctx, e), ErrFirstTokenInvalidEvidence)
	for _, v := range []string{"", "-1", "1e3", "NaN", "1.000000009", "00.2", "1000000000000", "0\n"} {
		require.ErrorIs(t, s.RecordFirstTokenReceipt(ctx, "a", 1, "up", v, false), ErrFirstTokenInvalidEvidence)
	}
	for _, v := range []string{"0", "0.00000001", "999999999999.99999999"} {
		require.ErrorIs(t, s.RecordFirstTokenReceipt(ctx, "a", 1, "up", v, false), ErrFirstTokenLedgerUnavailable)
	}
	require.ErrorIs(t, s.RecordFirstTokenReceipt(ctx, "a", 1, "up", "", true), ErrFirstTokenLedgerUnavailable)
	require.ErrorIs(t, s.BindFirstTokenRelay(ctx, "client:req", 0, "a"), ErrFirstTokenInvalidEvidence)
	_, ok, err := s.FirstTokenLocalCost(ctx, "client:req", 2, "")
	require.ErrorIs(t, err, ErrFirstTokenInvalidEvidence)
	require.False(t, ok)
	_, err = s.ClaimFirstTokenRequest(ctx, 2, "raw-idempotency-key", strings.Repeat("1", 64))
	require.ErrorIs(t, err, ErrFirstTokenInvalidEvidence)
}

func TestFirstTokenLedgerViewUnknownAndZero(t *testing.T) {
	cost := "0.00000000"
	view := FirstTokenAttemptView{FirstTokenAttempt: FirstTokenAttempt{
		AttemptID: "attempt", RequestID: "client:xyz", APIKeyID: 123456, Billable: true,
	}, UpstreamCost: &cost}
	raw, err := json.Marshal(view)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"upstream_cost":"0.00000000"`)
	require.Contains(t, string(raw), `"local_cost":null`)
	require.NotContains(t, string(raw), "123456")
	require.NotContains(t, string(raw), "billable")
}
