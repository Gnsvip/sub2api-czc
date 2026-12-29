package service

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

var (
	ErrFirstTokenLedgerUnavailable = errors.New("first-token ledger unavailable")
	ErrFirstTokenInvalidEvidence   = errors.New("invalid first-token evidence")
	ErrFirstTokenEvidenceConflict  = errors.New("conflicting first-token evidence")
	firstTokenHash                 = regexp.MustCompile("^[0-9a-fA-F]{64}$")
	firstTokenAmount               = regexp.MustCompile("^(0|[1-9][0-9]{0,11})([.][0-9]{1,8})?$")
)

// One physical attempt, not the bill for the entire retry chain. Only the
// attempt handed to the normal billing pipeline may set Billable.
type FirstTokenAttempt struct {
	AttemptID         string `json:"attempt_id"`
	RequestID         string `json:"request_id"`
	UpstreamRequestID string `json:"upstream_request_id"`
	AccountID         int64  `json:"account_id"`
	APIKeyID          int64  `json:"-"`
	Model             string `json:"model"`
	RequestedModel    string `json:"requested_model"`
	UpstreamModel     string `json:"upstream_model"`
	Transport         string `json:"transport"`
	Effort            string `json:"effort"`
	FirstTokenMS      *int64 `json:"first_token_ms"`
	TimedOut          bool   `json:"timed_out"`
	CancelRequested   bool   `json:"cancel_requested"`
	CancelConfirmed   bool   `json:"cancel_confirmed"`
	Retry             bool   `json:"retry"`
	NotSent           bool   `json:"not_sent"`
	Billable          bool   `json:"-"`
	Completed         bool   `json:"completed"`
	Consecutive       int    `json:"consecutive"`
	CanceledReason    string `json:"canceled_reason"`
}

type FirstTokenAttemptView struct {
	FirstTokenAttempt
	UpstreamCompletedAfterTimeout bool      `json:"upstream_completed_after_timeout"`
	CreatedAt                     time.Time `json:"created_at"`
	UpstreamCost                  *string   `json:"upstream_cost"`
	LocalCost                     *string   `json:"local_cost"`
}

type FirstTokenStats struct {
	AccountID                     int64   `json:"account_id"`
	Model                         string  `json:"model"`
	RequestedModel                string  `json:"requested_model"`
	UpstreamModel                 string  `json:"upstream_model"`
	Transport                     string  `json:"transport"`
	Effort                        string  `json:"effort"`
	Attempts                      int64   `json:"attempts"`
	Timeouts                      int64   `json:"timeouts"`
	CancelRequested               int64   `json:"cancel_requested"`
	CancelConfirmed               int64   `json:"cancel_confirmed"`
	Retries                       int64   `json:"retries"`
	ConsecutiveTimeouts           int64   `json:"consecutive_timeouts"`
	FirstTokenSamples             int64   `json:"first_token_samples"`
	P50MS                         *int64  `json:"p50_ms"`
	P95MS                         *int64  `json:"p95_ms"`
	P99MS                         *int64  `json:"p99_ms"`
	UpstreamConfirmed             int64   `json:"upstream_confirmed"`
	LocalConfirmed                int64   `json:"local_confirmed"`
	UnknownCosts                  int64   `json:"unknown_costs"`
	UpstreamCost                  *string `json:"upstream_cost"`
	LocalCost                     *string `json:"local_cost"`
	RetryCost                     *string `json:"retry_cost"`
	UpstreamUnbilledCost          *string `json:"upstream_unbilled_cost"`
	UpstreamCompletedAfterTimeout int64   `json:"upstream_completed_after_timeout"`
}

type FirstTokenMetrics struct {
	WindowHours int                     `json:"window_hours"`
	Summary     FirstTokenStats         `json:"summary"`
	Breakdown   []FirstTokenStats       `json:"breakdown"`
	Recent      []FirstTokenAttemptView `json:"recent"`
}

type firstTokenLedger interface {
	SaveFirstTokenAttempt(context.Context, FirstTokenAttempt) error
	SaveFirstTokenReceipt(context.Context, string, int64, string, string, bool) error
	BindFirstTokenRelay(context.Context, string, int64, string) error
	FirstTokenLocalCost(context.Context, string, int64, string) (string, bool, error)
	ClaimFirstTokenRequest(context.Context, int64, string, string) (bool, error)
	ReadFirstTokenMetrics(context.Context) (*FirstTokenMetrics, error)
}

func (s *SettingService) firstTokenLedger() firstTokenLedger {
	if s == nil {
		return nil
	}
	repo, _ := s.settingRepo.(firstTokenLedger)
	return repo
}

// Completion evidence is deliberately independent of signed amounts, billing
// and transport closure. A peer must observe an actual successful terminal
// event AFTER receiving a verified timeout for the same signed attempt.
type firstTokenCompletionLedger interface {
	ConfirmFirstTokenRelayCompletion(context.Context, string, int64, string) error
	FirstTokenRelayCompleted(context.Context, int64, string) (bool, error)
	SaveFirstTokenCompletion(context.Context, string, int64, string) error
}

func (s *SettingService) firstTokenCompletionLedger() firstTokenCompletionLedger {
	if s == nil {
		return nil
	}
	repo, _ := s.settingRepo.(firstTokenCompletionLedger)
	return repo
}

func (s *SettingService) ConfirmFirstTokenRelayCompletion(ctx context.Context, requestID string, apiKeyID int64, attemptID string) error {
	if !firstTokenValidID(requestID, 256) || apiKeyID <= 0 || !firstTokenValidID(attemptID, 160) {
		return ErrFirstTokenInvalidEvidence
	}
	repo := s.firstTokenCompletionLedger()
	if repo == nil {
		return ErrFirstTokenLedgerUnavailable
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	return repo.ConfirmFirstTokenRelayCompletion(ctx, requestID, apiKeyID, attemptID)
}

func (s *SettingService) FirstTokenRelayCompleted(ctx context.Context, apiKeyID int64, attemptID string) (bool, error) {
	if apiKeyID <= 0 || !firstTokenValidID(attemptID, 160) {
		return false, ErrFirstTokenInvalidEvidence
	}
	repo := s.firstTokenCompletionLedger()
	if repo == nil {
		return false, ErrFirstTokenLedgerUnavailable
	}
	return repo.FirstTokenRelayCompleted(ctx, apiKeyID, attemptID)
}

// RecordFirstTokenCompletion is called only after the receipt signature,
// logical request and physical attempt have all been verified.
func (s *SettingService) RecordFirstTokenCompletion(ctx context.Context, attemptID string, accountID int64, upstreamRequestID string) error {
	if accountID <= 0 || !firstTokenValidID(attemptID, 160) ||
		(upstreamRequestID != "" && !firstTokenValidID(upstreamRequestID, 256)) {
		return ErrFirstTokenInvalidEvidence
	}
	repo := s.firstTokenCompletionLedger()
	if repo == nil {
		return ErrFirstTokenLedgerUnavailable
	}
	return repo.SaveFirstTokenCompletion(ctx, attemptID, accountID, upstreamRequestID)
}

func firstTokenValidID(id string, limit int) bool {
	return id != "" && len(id) <= limit && !strings.ContainsAny(id, "\r\n\x00") && id == strings.TrimSpace(id)
}

// Normal successes already have TTFT in usage_logs. Never duplicate the
// high-volume success stream, block it on a second write, or charge here.
func (s *SettingService) RecordFirstTokenAttempt(ctx context.Context, e FirstTokenAttempt) error {
	if !e.TimedOut && !e.CancelRequested && !e.CancelConfirmed && !e.Retry && !e.NotSent && e.CanceledReason == "" {
		return nil
	}
	if e.Transport == "" {
		e.Transport = "http"
	}
	if !firstTokenValidID(e.AttemptID, 160) || !firstTokenValidID(e.RequestID, 256) ||
		(e.Transport != "http" && e.Transport != "ws") || len(e.RequestedModel) > 256 || len(e.UpstreamModel) > 256 ||
		e.AccountID <= 0 || e.APIKeyID <= 0 || e.Consecutive < 0 || e.Consecutive > 2147483647 ||
		(e.FirstTokenMS != nil && *e.FirstTokenMS < 0) || (e.NotSent && (e.Billable || e.CancelConfirmed)) ||
		(e.UpstreamRequestID != "" && !firstTokenValidID(e.UpstreamRequestID, 256)) ||
		len(e.Model) > 256 || len(e.Effort) > 64 || len(e.CanceledReason) > 96 {
		return ErrFirstTokenInvalidEvidence
	}
	repo := s.firstTokenLedger()
	if repo == nil {
		return ErrFirstTokenLedgerUnavailable
	}
	// The request may already have been canceled when its timeout is recorded.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	return repo.SaveFirstTokenAttempt(ctx, e)
}

// Only call after authenticating a receipt. Empty cost means not known. A
// confirmed zero must be explicit. Never accept rounding or exponent notation.
func (s *SettingService) RecordFirstTokenReceipt(ctx context.Context, attemptID string, accountID int64, upstreamRequestID, costUSD string, cancelConfirmed bool) error {
	if !firstTokenValidID(attemptID, 160) || accountID <= 0 ||
		(upstreamRequestID != "" && !firstTokenValidID(upstreamRequestID, 256)) ||
		(costUSD != "" && !firstTokenAmount.MatchString(costUSD)) || (costUSD == "" && !cancelConfirmed) {
		return ErrFirstTokenInvalidEvidence
	}
	repo := s.firstTokenLedger()
	if repo == nil {
		return ErrFirstTokenLedgerUnavailable
	}
	return repo.SaveFirstTokenReceipt(ctx, attemptID, accountID, upstreamRequestID, costUSD, cancelConfirmed)
}

// Bind a verified inbound relay nonce to the local, server-generated billing
// request ID. Never take the billing ID from a caller-supplied header.
func (s *SettingService) BindFirstTokenRelay(ctx context.Context, requestID string, apiKeyID int64, attemptID string) error {
	if !firstTokenValidID(requestID, 256) || !firstTokenValidID(attemptID, 160) || apiKeyID <= 0 {
		return ErrFirstTokenInvalidEvidence
	}
	repo := s.firstTokenLedger()
	if repo == nil {
		return ErrFirstTokenLedgerUnavailable
	}
	return repo.BindFirstTokenRelay(ctx, requestID, apiKeyID, attemptID)
}

// OpenAI WS settlements use the upstream request ID. Preserve the original
// signed HTTP binding, then associate only the actual billable WS result.
type firstTokenRelayWSBinding interface {
	BindFirstTokenRelayWSCharge(context.Context, string, int64, string, string) error
}

func (s *SettingService) BindFirstTokenRelayWSCharge(ctx context.Context, requestID string, apiKeyID int64, attemptID, wsRequestID string) error {
	if apiKeyID <= 0 || !firstTokenValidID(requestID, 256) || !firstTokenValidID(attemptID, 160) ||
		!firstTokenValidID(wsRequestID, 256) || requestID == wsRequestID ||
		strings.HasPrefix(wsRequestID, "client:") || strings.HasPrefix(wsRequestID, "local:") ||
		strings.HasPrefix(wsRequestID, "generated:") || strings.HasPrefix(wsRequestID, "attempt:") ||
		isForcedUsageBillingRequestID(wsRequestID) {
		return ErrFirstTokenInvalidEvidence
	}
	if s == nil {
		return ErrFirstTokenLedgerUnavailable
	}
	repo, ok := s.settingRepo.(firstTokenRelayWSBinding)
	if !ok {
		return ErrFirstTokenLedgerUnavailable
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	return repo.BindFirstTokenRelayWSCharge(ctx, requestID, apiKeyID, attemptID, wsRequestID)
}

// The authenticated key and signed nonce are mandatory even if the caller
// never received response headers. A supplied billing ID must also match.
func (s *SettingService) FirstTokenLocalCost(ctx context.Context, requestID string, apiKeyID int64, attemptID string) (string, bool, error) {
	if (requestID != "" && !firstTokenValidID(requestID, 256)) || !firstTokenValidID(attemptID, 160) || apiKeyID <= 0 {
		return "", false, ErrFirstTokenInvalidEvidence
	}
	repo := s.firstTokenLedger()
	if repo == nil {
		return "", false, ErrFirstTokenLedgerUnavailable
	}
	return repo.FirstTokenLocalCost(ctx, requestID, apiKeyID, attemptID)
}

// A reused idempotency key always loses, even if its payload changed.
func (s *SettingService) ClaimFirstTokenRequest(ctx context.Context, apiKeyID int64, idempotencyHash, payloadHash string) (bool, error) {
	if apiKeyID <= 0 || !firstTokenHash.MatchString(idempotencyHash) || !firstTokenHash.MatchString(payloadHash) {
		return false, ErrFirstTokenInvalidEvidence
	}
	repo := s.firstTokenLedger()
	if repo == nil {
		return false, ErrFirstTokenLedgerUnavailable
	}
	return repo.ClaimFirstTokenRequest(ctx, apiKeyID, strings.ToLower(idempotencyHash), strings.ToLower(payloadHash))
}

func (s *SettingService) FirstTokenMetrics(ctx context.Context) (*FirstTokenMetrics, error) {
	repo := s.firstTokenLedger()
	if repo == nil {
		return nil, ErrFirstTokenLedgerUnavailable
	}
	return repo.ReadFirstTokenMetrics(ctx)
}
