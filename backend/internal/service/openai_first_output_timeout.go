package service

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

const (
	openAIFirstOutputStageMemoryLimit        = 64 * 1024
	openAIFirstOutputStageMaxBytes           = 8 * 1024 * 1024
	openAIFirstOutputScannerFramingAllowance = 64
	openAIFirstOutputGuardQueueSize          = 1
	openAIDefaultStreamQueueSize             = 16
)

var (
	errOpenAIFirstOutputStageLimit   = errors.New("openai first-output staging limit exceeded")
	errOpenAIFirstOutputScannerLimit = errors.New("openai pre-output scanner token limit exceeded")
)

type openAIFirstOutputStage struct {
	limit      int64
	size       int64
	memory     bytes.Buffer
	tempFile   *os.File
	tempPath   string
	createTemp func() (*os.File, error)
	removeFile func(string) error
	memoryOnly bool
	cleanupErr error
	closed     bool
}

func newOpenAIFirstOutputStage(limit int64) *openAIFirstOutputStage {
	if limit < 1 {
		limit = 1
	}
	return &openAIFirstOutputStage{
		limit:      limit,
		createTemp: func() (*os.File, error) { return os.CreateTemp("", "sub2api-openai-first-output-*") },
		removeFile: os.Remove,
		memoryOnly: runtime.GOOS == "windows",
	}
}

func newDefaultOpenAIFirstOutputStage() *openAIFirstOutputStage {
	return newOpenAIFirstOutputStage(openAIFirstOutputStageMaxBytes)
}

func openAIFirstOutputEventQueueSize(guardFirstOutput bool) int {
	if guardFirstOutput {
		return openAIFirstOutputGuardQueueSize
	}
	return openAIDefaultStreamQueueSize
}

func openAIFirstOutputDynamicScanLines(guardActive *atomic.Bool) bufio.SplitFunc {
	return func(data []byte, atEOF bool) (advance int, token []byte, err error) {
		advance, token, err = bufio.ScanLines(data, atEOF)
		if err != nil || guardActive == nil || !guardActive.Load() {
			return advance, token, err
		}
		limit := openAIFirstOutputStageMaxBytes + openAIFirstOutputScannerFramingAllowance
		if token != nil {
			if len(token) > limit {
				return 0, nil, errOpenAIFirstOutputScannerLimit
			}
			return advance, token, nil
		}
		// At the limit with no delimiter, another byte would necessarily exceed
		// the guarded token budget. Fail before Scanner grows toward MaxLineSize.
		if len(data) >= limit {
			return 0, nil, errOpenAIFirstOutputScannerLimit
		}
		return advance, token, nil
	}
}

func (s *openAIFirstOutputStage) Buffered() int64 {
	if s == nil {
		return 0
	}
	return s.size
}

func (s *openAIFirstOutputStage) WriteString(value string) (int, error) {
	if err := s.prepareWrite(len(value)); err != nil {
		return 0, err
	}
	var n int
	var err error
	if s.tempFile == nil {
		n, err = s.memory.WriteString(value)
	} else {
		n, err = io.WriteString(s.tempFile, value)
	}
	s.size += int64(n)
	if err != nil {
		return n, fmt.Errorf("write first-output stage: %w", err)
	}
	return n, nil
}

func (s *openAIFirstOutputStage) Write(p []byte) (int, error) {
	if err := s.prepareWrite(len(p)); err != nil {
		return 0, err
	}
	var n int
	var err error
	if s.tempFile == nil {
		n, err = s.memory.Write(p)
	} else {
		n, err = s.tempFile.Write(p)
	}
	s.size += int64(n)
	if err != nil {
		return n, fmt.Errorf("write first-output stage: %w", err)
	}
	return n, nil
}

func (s *openAIFirstOutputStage) prepareWrite(incoming int) error {
	if s == nil || s.closed {
		return os.ErrClosed
	}
	if int64(incoming) > s.limit-s.size {
		return fmt.Errorf("%w: buffered=%d incoming=%d limit=%d", errOpenAIFirstOutputStageLimit, s.size, incoming, s.limit)
	}
	if s.tempFile != nil || s.memoryOnly || s.size+int64(incoming) <= openAIFirstOutputStageMemoryLimit {
		return nil
	}
	file, err := s.createTemp()
	if err != nil {
		// Unavailable temporary storage must not fail an otherwise valid stream.
		// Keep buffering in memory under the same stage limit.
		s.memoryOnly = true
		return nil
	}
	path := file.Name()
	// Unlink before writing any request data. Unix keeps the file descriptor
	// readable, while crashes and SIGKILL cannot leave a named plaintext spool.
	if unlinkErr := s.removeFile(path); unlinkErr != nil {
		closeErr := file.Close()
		removeErr := s.removeFile(path)
		if errors.Is(removeErr, os.ErrNotExist) {
			removeErr = nil
		}
		s.memoryOnly = true
		if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			s.tempPath = path
		}
		s.cleanupErr = errors.Join(
			s.cleanupErr,
			fmt.Errorf("unlink first-output spool before use: %w", unlinkErr),
			closeErr,
			removeErr,
		)
		return nil
	}
	if _, err := file.Write(s.memory.Bytes()); err != nil {
		_ = file.Close()
		return fmt.Errorf("initialize first-output spool: %w", err)
	}
	s.tempFile = file
	s.tempPath = path
	s.memory.Reset()
	return nil
}

func (s *openAIFirstOutputStage) CommitTo(dst io.Writer) error {
	if s == nil || s.closed {
		return os.ErrClosed
	}
	if s.tempFile == nil {
		if _, err := io.Copy(dst, bytes.NewReader(s.memory.Bytes())); err != nil {
			return err
		}
	} else {
		if _, err := s.tempFile.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("seek first-output spool: %w", err)
		}
		if _, err := io.CopyN(dst, s.tempFile, s.size); err != nil {
			return err
		}
	}
	if err := s.Close(); err != nil {
		// Delivery succeeded. Preserve cleanup failures for the handler's deferred
		// cleanup/logging pass instead of turning committed bytes into a stream error.
		s.cleanupErr = errors.Join(s.cleanupErr, err)
	}
	return nil
}

func (s *openAIFirstOutputStage) Close() error {
	if s == nil {
		return nil
	}
	if s.closed && s.tempFile == nil && s.tempPath == "" && s.cleanupErr == nil {
		return nil
	}
	s.closed = true
	s.size = 0
	s.memory.Reset()
	closeErr := s.cleanupErr
	s.cleanupErr = nil
	if s.tempFile != nil {
		closeErr = errors.Join(closeErr, s.tempFile.Close())
		s.tempFile = nil
	}
	if s.tempPath != "" {
		removeErr := s.removeFile(s.tempPath)
		if removeErr == nil || errors.Is(removeErr, os.ErrNotExist) {
			s.tempPath = ""
		} else {
			closeErr = errors.Join(closeErr, removeErr)
		}
	}
	return closeErr
}

func (s *OpenAIGatewayService) httpStreamFirstTokenTimeout() time.Duration {
	if s == nil {
		return 0
	}
	return streamFirstTokenTimeout(s.cfg)
}

func (s *OpenAIGatewayService) openAIFirstOutputTimeout(reasoningEffort string) time.Duration {
	if s == nil || s.cfg == nil {
		return 0
	}
	seconds := s.cfg.Gateway.OpenAIFirstOutputTimeoutSeconds
	switch strings.ToLower(strings.TrimSpace(reasoningEffort)) {
	case "high", "xhigh", "max", ReasoningEffortPersistent:
		if override := s.cfg.Gateway.OpenAIHighEffortFirstOutputTimeoutSeconds; override > 0 {
			seconds = override
		}
	}
	return time.Duration(seconds) * time.Second
}

const OpenAIHTTPFirstTokenTimeoutReason GatewayFailureReason = "http_first_token_timeout"

// One snapshot covers both HTTP phases. A live update never restarts a
// request's clock or changes its replay policy in the middle of an attempt.
type openAIHTTPFirstTokenPolicy struct {
	timeout     time.Duration
	retry       bool
	passthrough bool
	budget      time.Duration
	disconnect  string
	relay       bool
	effort      string
	unsent      bool
}

func (s *OpenAIGatewayService) httpFirstTokenPolicy(ctx context.Context, c *gin.Context, account *Account, stream, passthrough bool, effort string) (p openAIHTTPFirstTokenPolicy) {
	if s == nil || !stream || account == nil || account.Platform != PlatformOpenAI {
		return
	}
	var settings *FirstTokenSettings
	t := tokenTurn(ctx)
	if t != nil {
		settings = t.settings
	} else {
		settings = s.settingService.firstTokenSettings(ctx)
	}
	group := getOpenAIGroupIDFromContext(c)
	if t != nil {
		group = t.group
	}
	r := settings.Resolve(s.cfg, group, account, effort, passthrough)
	if t != nil && !t.fixed {
		t.setBudget(r.Budget)
		t.fixed = true
	}
	if a := tokenSend(ctx); a != nil {
		a.event.Effort = truncateUTF8(effort, 64)
	}
	return openAIHTTPFirstTokenPolicy{timeout: r.Timeout, budget: r.Budget, retry: r.RetryEnabled, passthrough: passthrough,
		disconnect: r.DisconnectPolicy, relay: r.RelayEnabled, effort: effort}
}

func (p openAIHTTPFirstTokenPolicy) limit(ctx context.Context, start time.Time) openAIHTTPFirstTokenPolicy {
	if tokenTurn(ctx) == nil && p.budget > 0 && p.budget < p.timeout {
		p.timeout = p.budget
	}
	if t := tokenTurn(ctx); t != nil && !t.budgetEnd.IsZero() {
		cap := t.budgetEnd.Sub(start)
		if cap <= 0 {
			cap = time.Nanosecond
		}
		if p.timeout == 0 || cap < p.timeout {
			p.timeout = cap
		}
	}
	return p
}

// FirstTokenRequestID prefers the direct relay's configured accounting ID.
func FirstTokenRequestID(account *Account, headers http.Header) string {
	if id := usageUpstreamRequestIDPtr(account, headers, false); id != nil {
		return *id
	}
	return truncateUTF8(strings.TrimSpace(headers.Get("x-request-id")), maxUsageUpstreamRequestIDLen)
}

func (p openAIHTTPFirstTokenPolicy) apply(ctx context.Context, c *gin.Context, account *Account, err *UpstreamFailoverError, phase, responseID string, closeErr error) *UpstreamFailoverError {
	err.Reason = OpenAIHTTPFirstTokenTimeoutReason
	err.RetryableOnSameAccount = false
	if phase == "stream_idle" {
		markFirstTokenTimeout(ctx, false)
	}
	// Only non-semantic heartbeats may have been written.
	err.SafeToFailoverAfterWrite = true
	// Closing a socket proves nothing about execution or charges. An expired
	// dial that demonstrably never established a connection is safe to retry.
	t := tokenTurn(ctx)
	if !p.unsent || !p.retry || t == nil || !t.movable || t.expired() || t.sends > 1 || ctx.Err() != nil || closeErr != nil || OpenAICompactKeepaliveAdjustedWrittenSize(c) > 0 {
		err.NextAccountAction = NextAccountStop
	}
	logger.FromContext(ctx).Warn("openai.first_token_timeout_cancel",
		zap.Int64("account_id", account.ID), zap.Int64("group_id", getOpenAIGroupIDFromContext(c)),
		zap.String("phase", phase), zap.Bool("passthrough", p.passthrough),
		zap.String("upstream_request_id", FirstTokenRequestID(account, err.ResponseHeaders)),
		zap.String("upstream_response_id", truncateUTF8(responseID, maxUsageUpstreamRequestIDLen)), zap.Bool("cancel_requested", !p.unsent),
		zap.Bool("close_failed", closeErr != nil), zap.Bool("retry_allowed", err.ShouldRetryNextAccount()))
	return err
}

func (s *OpenAIGatewayService) httpFirstTokenTimeoutError(
	ctx context.Context, c *gin.Context, account *Account, start time.Time, model, effort string,
	p openAIHTTPFirstTokenPolicy, phase string, resp *http.Response, responseID string,
) *UpstreamFailoverError {
	var headers http.Header
	var closeErr error
	if resp != nil {
		headers = resp.Header
		if resp.Body != nil {
			closeErr = resp.Body.Close()
		}
	}
	markFirstTokenTimeout(ctx, p.unsent)
	if !p.unsent && tokenSend(ctx) == nil {
		MarkOpenAINearLimitFirstTokenTimeout(account)
	}
	err := s.recordFirstOutputTimeout(ctx, c, account, opsUpstreamProxyID(account), opsUpstreamProxyName(account),
		start, model, effort, p.timeout, phase, headers, p.passthrough,
		fmt.Sprintf(" cancel_requested=%t close_failed=%t retry_enabled=%t response_id=%q", !p.unsent, closeErr != nil, p.retry, truncateUTF8(responseID, maxUsageUpstreamRequestIDLen)))
	return p.apply(ctx, c, account, err, phase, responseID, closeErr)
}

// WebSocket reports its own connection and proxy attribution.
func (s *OpenAIGatewayService) newOpenAIFirstOutputTimeoutError(
	ctx context.Context, c *gin.Context, account *Account, proxyID *int64, proxyName string,
	startTime time.Time, originalModel, reasoningEffort string, timeout time.Duration, phase string, responseHeaders http.Header,
) *UpstreamFailoverError {
	return s.recordFirstOutputTimeout(ctx, c, account, proxyID, proxyName, startTime, originalModel, reasoningEffort, timeout, phase, responseHeaders, false, "")
}

func (s *OpenAIGatewayService) recordFirstOutputTimeout(
	ctx context.Context, c *gin.Context, account *Account, proxyID *int64, proxyName string,
	startTime time.Time, originalModel, reasoningEffort string, timeout time.Duration, phase string, responseHeaders http.Header, passthrough bool, detail string,
) *UpstreamFailoverError {
	elapsed := time.Since(startTime)
	requestID := FirstTokenRequestID(account, responseHeaders)
	logger.FromContext(ctx).Warn("openai.first_output_timeout",
		zap.Int64("account_id", account.ID), zap.String("model", originalModel), zap.String("effort", reasoningEffort),
		zap.String("phase", phase), zap.Duration("elapsed", elapsed), zap.Duration("limit", timeout),
		zap.String("upstream_request_id", requestID))
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID: proxyID, ProxyName: proxyName, Passthrough: passthrough,
		Platform: account.Platform, AccountID: account.ID, AccountName: account.Name,
		UpstreamStatusCode: http.StatusGatewayTimeout, UpstreamRequestID: requestID,
		Kind: "first_output_timeout", Message: "OpenAI upstream produced no semantic output before the deadline",
		Detail: fmt.Sprintf("phase=%s elapsed_ms=%d timeout_ms=%d", phase, elapsed.Milliseconds(), timeout.Milliseconds()) + detail,
	})
	if phase != "before_dispatch" && tokenSend(ctx) == nil && s.rateLimitService != nil && !account.isBPSCredential() {
		s.rateLimitService.HandleStreamTimeout(ctx, account, originalModel)
	}
	return &UpstreamFailoverError{
		StatusCode:      http.StatusGatewayTimeout,
		ResponseBody:    []byte(`{"error":{"type":"first_output_timeout","message":"Upstream produced no output before the deadline"}}`),
		ResponseHeaders: responseHeaders.Clone(), SafeToFailoverAfterWrite: true,
	}
}

// Bound the header wait and keep the cancellation handle alive through body
// reads. Closing the response cancels the detached HTTP context before Close.
func (s *OpenAIGatewayService) sendResponsesWithDeadline(
	ctx context.Context, c *gin.Context, req *http.Request, proxy string, account *Account, stream bool,
	start time.Time, policy openAIHTTPFirstTokenPolicy, model, effort string,
) (*http.Response, error) {
	var guard *openAIFirstOutputHeaderGuard
	if a := tokenSend(ctx); a != nil && a.sent {
		// A second physical send here can only follow a compatibility rejection.
		// Never spend a second retry after switching because of a timeout.
		if a.turn.timeoutRetried || firstTokenUnsafeReplay(ctx) {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return nil, &UpstreamFailoverError{StatusCode: http.StatusBadGateway, ResponseBody: openAITransportFailoverBody, NextAccountAction: NextAccountStop}
		}
		s.finishFirstTokenSend(ctx, a)
		a.sent = false
		a.event.AttemptID = ""
		a.event.UpstreamRequestID = ""
		a.relay = nil
	}
	if policy.timeout > 0 {
		if time.Since(start) >= policy.timeout || FirstTokenBudgetExpired(ctx) {
			markFirstTokenTimeout(ctx, true)
			// Preparation or a previous compatibility retry consumed the budget.
			// No request left the gateway on this iteration.
			if req.Body != nil {
				_ = req.Body.Close()
			}
			err := s.recordFirstOutputTimeout(ctx, c, account, opsUpstreamProxyID(account), opsUpstreamProxyName(account),
				start, model, effort, policy.timeout, "before_dispatch", nil, policy.passthrough, " cancel_requested=false sent=false")
			err.Reason = OpenAIHTTPFirstTokenTimeoutReason
			err.NextAccountAction = NextAccountStop
			return nil, err
		}
		var guarded context.Context
		guarded, guard = newOpenAIFirstOutputHeaderGuard(req.Context(), start.Add(policy.timeout))
		original := req
		req = req.WithContext(guarded)
		defer func() {
			if req.GetBody == nil {
				original.GetBody = nil
			}
		}()
	}
	beginFirstTokenSend(ctx)
	if a := tokenSend(ctx); a != nil {
		a.event.Transport = "http"
		a.event.UpstreamModel = truncateUTF8(strings.TrimSpace(c.GetString(OpsUpstreamModelKey)), 256)
	}
	req, cleanup := policy.watchDisconnect(ctx, req)
	req = s.attachFirstTokenRelay(ctx, req, account, proxy, policy, start)
	resp, err := s.doOpenAIResponsesUpstream(c, req, proxy, account, stream)
	if a := tokenSend(ctx); a != nil {
		if resp != nil {
			a.event.UpstreamRequestID = FirstTokenRequestID(account, resp.Header)
			// 5xx or a gateway timeout can follow an accepted generation. Do not
			// restart it on another route without positive non-execution evidence.
			if resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestTimeout {
				a.uncertain = true
			}
		}
		if (err != nil && !firstTokenDialFailure(err)) || (resp == nil && err == nil) {
			a.uncertain = true
		}
	}
	if err != nil || resp == nil || resp.Body == nil {
		cleanup()
	} else {
		resp.Body = &openAIRequestContextReadCloser{ReadCloser: resp.Body, cleanup: cleanup}
	}
	expired := guard != nil && (guard.stopHeaderWait() || !time.Now().Before(start.Add(policy.timeout)))
	// A shorter transport header deadline can also expire after submission.
	headerTimeout := stream && account.Platform == PlatformOpenAI && err != nil && strings.Contains(err.Error(), "timeout awaiting response headers")
	if (expired || headerTimeout) && (ctx.Err() == nil || policy.disconnect == "never" || policy.disconnect == "legacy") {
		a := tokenSend(ctx)
		policy.unsent = resp == nil && firstTokenDialFailure(err) && !CodexUnsafeReplay(ctx) && (a == nil || !a.uncertain)
		if guard != nil {
			guard.close()
		}
		phase := "response_headers"
		if !expired {
			phase = "transport_response_headers"
		}
		return nil, s.httpFirstTokenTimeoutError(ctx, c, account, start, model, effort, policy, phase, resp, "")
	}
	if guard != nil {
		if err != nil || resp == nil || resp.Body == nil {
			guard.close()
		} else {
			resp.Body = &openAIRequestContextReadCloser{ReadCloser: resp.Body, cleanup: guard.close}
		}
	}
	return resp, err
}

type openAIFirstOutputHeaderGuard struct {
	cancel context.CancelFunc
	timer  *time.Timer
	fired  chan struct{}
	once   sync.Once
}

func newOpenAIFirstOutputHeaderGuard(
	ctx context.Context,
	deadline time.Time,
) (context.Context, *openAIFirstOutputHeaderGuard) {
	guardedCtx, cancel := context.WithCancel(ctx)
	guard := &openAIFirstOutputHeaderGuard{cancel: cancel, fired: make(chan struct{})}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		remaining = time.Nanosecond
	}
	guard.timer = time.AfterFunc(remaining, func() {
		cancel()
		close(guard.fired)
	})
	return guardedCtx, guard
}

func (g *openAIFirstOutputHeaderGuard) stopHeaderWait() bool {
	if g.timer.Stop() {
		return false
	}
	<-g.fired
	return true
}

func (g *openAIFirstOutputHeaderGuard) close() {
	g.once.Do(func() {
		g.timer.Stop()
		g.cancel()
	})
}

// Passthrough scans synchronously. Close the body to unblock Scan and join
// the callback before writing any semantic byte or returning a retry verdict.
func watchFirstTokenBody(body io.ReadCloser, start time.Time, timeout time.Duration) func() bool {
	if timeout <= 0 {
		return func() bool { return false }
	}
	done := make(chan struct{})
	timer := time.AfterFunc(time.Until(start.Add(timeout)), func() {
		defer close(done)
		_ = body.Close()
	})
	return sync.OnceValue(func() bool {
		if timer.Stop() {
			return !time.Now().Before(start.Add(timeout))
		}
		<-done
		return true
	})
}

type openAIRequestContextReadCloser struct {
	io.ReadCloser
	cleanup func()
	once    sync.Once
	err     error
}

func (r *openAIRequestContextReadCloser) Close() error {
	r.once.Do(func() {
		r.cleanup()
		r.err = r.ReadCloser.Close()
	})
	return r.err
}
