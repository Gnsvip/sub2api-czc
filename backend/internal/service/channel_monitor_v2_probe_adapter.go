package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func isIdleModelProbe(ctx context.Context) bool {
	run := intelligentContext(ctx)
	return run != nil && run.testType == monitorIdleTest
}

// Use the group scheduler, a non-waiting account slot and an independent
// diagnostic session. There is no customer API key, billing or usage writer.
func newIdleModelProbe(g *GatewayService, oa *OpenAIGatewayService, tests *AccountTestService) func(context.Context, ChannelMonitorV2ProbeTarget, string) ChannelMonitorV2ProbeOutcome {
	return func(ctx context.Context, t ChannelMonitorV2ProbeTarget, platform string) ChannelMonitorV2ProbeOutcome {
		group, err := g.ResolveGroupByID(ctx, t.GroupID)
		if err != nil || group == nil || !group.IsActive() || group.Platform != platform || group.ClaudeCodeOnly ||
			platform == PlatformComposite || !group.EffectiveModelAllowlist().Allows(t.Model) {
			return ChannelMonitorV2ProbeOutcome{}
		}
		mapping, restricted := g.ResolveChannelMappingAndRestrict(ctx, &t.GroupID, t.Model)
		model := mapping.MappedModel
		if restricted || model == "" || g.checkChannelPricingRestriction(ctx, &t.GroupID, t.Model) {
			return ChannelMonitorV2ProbeOutcome{}
		}
		if monitorMediaModel(model) != t.AllowMedia || (t.AllowMedia && !group.AllowImageGeneration) {
			return ChannelMonitorV2ProbeOutcome{}
		}
		return tests.probeIdleGroup(ctx, t, platform, model, func(excluded map[int64]struct{}) (*AccountSelectionResult, error) {
			switch {
			case platform == PlatformOpenAI && IsGPTImageGenerationModel(model):
				selection, _, err := oa.SelectAccountWithSchedulerForImages(ctx, &t.GroupID, "", model, excluded, OpenAIImagesCapabilityBasic)
				return selection, err
			case platform == PlatformOpenAI || platform == PlatformGrok:
				selection, _, err := oa.SelectAccountWithSchedulerForCapability(ctx, &t.GroupID, "", "", model, excluded,
					OpenAIUpstreamTransportHTTPSSE, "", false, false, true, platform)
				return selection, err
			default:
				return g.SelectAccountWithLoadAwareness(ctx, &t.GroupID, "", model, excluded, "", 0)
			}
		})
	}
}

// Each selection is released before asking the scheduler for another account.
// No account is ever probed twice or put on cooldown by a diagnostic request.
func (s *AccountTestService) probeIdleGroup(ctx context.Context, t ChannelMonitorV2ProbeTarget, platform, model string,
	selectNext func(map[int64]struct{}) (*AccountSelectionResult, error)) ChannelMonitorV2ProbeOutcome {
	var outcome ChannelMonitorV2ProbeOutcome
	excluded := make(map[int64]struct{})
	for ctx.Err() == nil {
		selection, err := selectNext(excluded)
		if err != nil || selection == nil || selection.Account == nil || !selection.Acquired {
			if selection != nil && selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			// No free slots or no remaining candidates ends the search. A
			// scheduler fault is not evidence the remaining accounts failed.
			outcome.Incomplete = ctx.Err() != nil || (err != nil && !errors.Is(err, ErrNoAvailableAccounts))
			return outcome
		}
		attempt, interrupted := s.probeIdleSelection(ctx, t, platform, model, selection, excluded)
		if attempt != nil {
			outcome.Attempts = append(outcome.Attempts, *attempt)
		}
		if interrupted {
			outcome.Incomplete = true
			return outcome
		}
		if attempt != nil && !attempt.canFailOver() {
			return outcome
		}
	}
	outcome.Incomplete = true
	return outcome
}

func (s *AccountTestService) probeIdleSelection(ctx context.Context, t ChannelMonitorV2ProbeTarget, platform, model string,
	selection *AccountSelectionResult, excluded map[int64]struct{}) (*ChannelMonitorV2ProbeAttempt, bool) {
	id := selection.Account.ID
	_, seen := excluded[id]
	excluded[id] = struct{}{}
	if selection.ReleaseFunc != nil {
		defer selection.ReleaseFunc()
	}
	if seen || (selection.EffectiveGroup != nil && selection.EffectiveGroup.ID != t.GroupID) {
		return nil, true
	}
	a, err := s.accountRepo.GetByID(ctx, id)
	if err != nil || ctx.Err() != nil {
		return nil, true
	}
	if a == nil || a.ID != id || !a.matchesSchedulingGroup(&t.GroupID) || !a.IsSchedulable() ||
		a.IsSyntheticUITest() || a.Platform != platform || !a.IsModelSupported(model) {
		return nil, false
	}
	if len(a.ProxyIDs) > 1 {
		a.Proxy, a.ProxyID = selection.Account.Proxy, selection.Account.ProxyID
	}
	mapped := a.GetMappedModel(model)
	if monitorMediaModel(mapped) != t.AllowMedia {
		return nil, false
	}
	timeout := 30 * time.Second
	if t.AllowMedia {
		if !(platform == PlatformOpenAI && isOpenAIImageModel(mapped)) &&
			!(platform == PlatformGrok && (isGrokImageGenerationModel(mapped) || isGrokVideoGenerationModel(mapped))) {
			return nil, false
		}
		timeout = 2 * time.Minute
	} else if validateIntelligentTextModel(mapped) != nil {
		return nil, false
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	var result ChannelMonitorV2ProbeAttempt
	if t.AllowMedia {
		result = s.runIdleMediaProbe(callCtx, a, model)
	} else {
		result = s.runIdleTextProbe(callCtx, a, t.GroupID, model)
	}
	result.AccountID, result.Model = id, mapped
	result.DurationMS = time.Since(start).Milliseconds()
	return &result, ctx.Err() != nil
}

func (a ChannelMonitorV2ProbeAttempt) canFailOver() bool {
	return a.StatusCode == http.StatusServiceUnavailable && (a.Reason == "no_account" || a.Reason == "no_channel")
}

func idleProbeFailure(code int, message string) ChannelMonitorV2ProbeAttempt {
	text := strings.ToLower(message)
	category := ClassifyChannelMonitorV2Error(ChannelMonitorV2ErrorInput{UpstreamStatusCode: code, Message: text})
	switch {
	case code == http.StatusServiceUnavailable && channelMonitorV2ContainsAny(text,
		"no available account", "no healthy account", "no eligible account", "no schedulable account", "no accounts available", "no account available",
		"no healthy upstream account", "no available upstream account", "no_available_account",
		"无可用账号", "无可用的账号", "无可用账户", "没有可用的账号", "没有可用账号"):
		category = "no_account"
	case code == http.StatusServiceUnavailable && channelMonitorV2ContainsAny(text,
		"no available channel", "no healthy channel", "no suitable channel", "no_available_channel", "no channels available", "no channel available",
		"no available provider", "no available route", "no available upstream", "no_available_provider",
		"无可用渠道", "无可用的渠道", "没有可用的渠道", "没有可用渠道", "未找到可用渠道", "无可用线路"):
		category = "no_channel"
	case strings.Contains(text, "without a nonempty text"):
		category = "empty_output"
	case channelMonitorV2ContainsAny(text, "ended before", "unexpected eof", "incomplete response"):
		category = "transport_or_stream"
	}
	return ChannelMonitorV2ProbeAttempt{StatusCode: code, Reason: category}
}

func (s *AccountTestService) runIdleTextProbe(ctx context.Context, account *Account, groupID int64, model string) ChannelMonitorV2ProbeAttempt {
	record := &IntelligentTestRecord{AccountID: account.ID, TestType: monitorIdleTest, Input: "Reply with OK only.",
		ConfigSnapshot: &IntelligentTestConfig{GroupID: groupID, Model: model}}
	capture := &intelligentCapture{}
	err := s.runIntelligentTestWithCapture(ctx, record, account, capture)
	if err != nil {
		return idleProbeFailure(capture.status, record.ErrorMessage+" "+err.Error())
	}
	result := ChannelMonitorV2ProbeAttempt{StatusCode: capture.status}
	if !strings.EqualFold(strings.TrimSpace(record.Result), "ok") {
		result.Reason = "unexpected_output"
	}
	return result
}

// Only an actual image/video event followed by successful completion counts.
// Discard the response locally instead of buffering base64 in test history.
type idleMediaResult struct {
	media, complete bool
}

type idleMediaWriter struct{ header http.Header }

func (w *idleMediaWriter) Header() http.Header       { return w.header }
func (*idleMediaWriter) WriteHeader(int)             {}
func (*idleMediaWriter) Flush()                      {}
func (*idleMediaWriter) Write(p []byte) (int, error) { return len(p), nil }

func (s *AccountTestService) runIdleMediaProbe(ctx context.Context, account *Account, model string) ChannelMonitorV2ProbeAttempt {
	capture := &intelligentCapture{statusOnly: true}
	repo := &intelligentReadOnlyAccountRepo{AccountRepository: s.accountRepo, capture: capture, snapshot: account}
	transport := &intelligentHTTPUpstream{inner: s.httpUpstream, capture: capture}
	clone := NewAccountTestService(repo, s.claudeTokenProvider, s.grokTokenProvider, transport, s.cfg, s.tlsFPProfileService)
	clone.settingService, clone.pluginManager = s.settingService, s.pluginManager
	clone.openaiGatewayService = s.openaiGatewayService
	clone.agentIdentityWS = s.agentIdentityWS
	clone.grokWSDialer = s.grokWSDialer
	c, _ := gin.CreateTestContext(&idleMediaWriter{header: http.Header{}})
	c.Request = (&http.Request{Method: http.MethodPost, Header: http.Header{}}).WithContext(ctx)
	result := &idleMediaResult{}
	c.Set(monitorIdleTest, result)
	err := clone.TestAccountConnection(c, account.ID, model, "A small green dot on a plain background.", AccountTestModeDefault)
	if err != nil && !result.media {
		return idleProbeFailure(capture.status, err.Error())
	}
	attempt := ChannelMonitorV2ProbeAttempt{StatusCode: capture.status}
	if err != nil || !result.media || !result.complete {
		attempt.Reason = "incomplete_media"
	}
	return attempt
}
