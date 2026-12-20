package service

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func isIdleModelProbe(ctx context.Context) bool {
	run := intelligentContext(ctx)
	return run != nil && run.testType == monitorIdleTest
}

// Use the group scheduler, a non-waiting account slot and an independent
// diagnostic session. There is no customer API key, billing or usage writer.
func newIdleModelProbe(g *GatewayService, oa *OpenAIGatewayService, tests *AccountTestService) func(context.Context, ChannelMonitorV2ProbeTarget, string) (bool, bool) {
	return func(ctx context.Context, t ChannelMonitorV2ProbeTarget, platform string) (bool, bool) {
		group, err := g.ResolveGroupByID(ctx, t.GroupID)
		if err != nil || group == nil || !group.IsActive() || group.Platform != platform || group.ClaudeCodeOnly ||
			platform == PlatformComposite || !group.EffectiveModelAllowlist().Allows(t.Model) {
			return false, false
		}
		mapping, restricted := g.ResolveChannelMappingAndRestrict(ctx, &t.GroupID, t.Model)
		model := mapping.MappedModel
		if restricted || model == "" || g.checkChannelPricingRestriction(ctx, &t.GroupID, t.Model) {
			return false, false
		}
		if monitorMediaModel(model) != t.AllowMedia || (t.AllowMedia && !group.AllowImageGeneration) {
			return false, false
		}
		var selection *AccountSelectionResult
		switch {
		case platform == PlatformOpenAI && IsGPTImageGenerationModel(model):
			selection, _, err = oa.SelectAccountWithSchedulerForImages(ctx, &t.GroupID, "", model, nil, OpenAIImagesCapabilityBasic)
		case platform == PlatformOpenAI || platform == PlatformGrok:
			selection, _, err = oa.SelectAccountWithSchedulerForCapability(ctx, &t.GroupID, "", "", model, nil,
				OpenAIUpstreamTransportHTTPSSE, "", false, false, true, platform)
		default:
			selection, err = g.SelectAccountWithLoadAwareness(ctx, &t.GroupID, "", model, nil, "", 0)
		}
		if selection != nil && selection.ReleaseFunc != nil {
			defer selection.ReleaseFunc()
		}
		if err != nil || selection == nil || selection.Account == nil {
			// No request was sent. Do not invent a failed model response.
			return false, false
		}
		if !selection.Acquired || (selection.EffectiveGroup != nil && selection.EffectiveGroup.ID != t.GroupID) {
			return false, false
		}
		a, err := tests.accountRepo.GetByID(ctx, selection.Account.ID)
		if err != nil || a == nil || !a.matchesSchedulingGroup(&t.GroupID) || !a.IsSchedulable() || a.IsSyntheticUITest() || a.Platform != platform {
			return false, false
		}
		if !a.IsModelSupported(model) {
			return false, false
		}
		if len(a.ProxyIDs) > 1 {
			a.Proxy, a.ProxyID = selection.Account.Proxy, selection.Account.ProxyID
		}
		mapped := a.GetMappedModel(model)
		if monitorMediaModel(mapped) {
			if !t.AllowMedia || !group.AllowImageGeneration || !monitorMediaModel(model) {
				return false, false
			}
			if !(platform == PlatformOpenAI && isOpenAIImageModel(mapped)) &&
				!(platform == PlatformGrok && (isGrokImageGenerationModel(mapped) || isGrokVideoGenerationModel(mapped))) {
				return false, false
			}
			return tests.runIdleMediaProbe(ctx, a, model), true
		}
		if monitorMediaModel(model) || validateIntelligentTextModel(mapped) != nil {
			return false, false
		}
		return tests.runIdleTextProbe(ctx, a, t.GroupID, model), true
	}
}

func (s *AccountTestService) runIdleTextProbe(ctx context.Context, account *Account, groupID int64, model string) bool {
	record := &IntelligentTestRecord{AccountID: account.ID, TestType: monitorIdleTest, Input: "Reply with OK only.",
		ConfigSnapshot: &IntelligentTestConfig{GroupID: groupID, Model: model}}
	err := s.runIntelligentTestForAccount(ctx, record, account)
	return err == nil && strings.EqualFold(strings.TrimSpace(record.Result), "ok")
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

func (s *AccountTestService) runIdleMediaProbe(ctx context.Context, account *Account, model string) bool {
	repo := &intelligentReadOnlyAccountRepo{AccountRepository: s.accountRepo, capture: &intelligentCapture{}, snapshot: account}
	clone := NewAccountTestService(repo, s.claudeTokenProvider, s.grokTokenProvider, s.httpUpstream, s.cfg, s.tlsFPProfileService)
	clone.settingService, clone.pluginManager = s.settingService, s.pluginManager
	clone.openaiGatewayService = s.openaiGatewayService
	clone.agentIdentityWS = s.agentIdentityWS
	clone.grokWSDialer = s.grokWSDialer
	c, _ := gin.CreateTestContext(&idleMediaWriter{header: http.Header{}})
	c.Request = (&http.Request{Method: http.MethodPost, Header: http.Header{}}).WithContext(ctx)
	result := &idleMediaResult{}
	c.Set(monitorIdleTest, result)
	err := clone.TestAccountConnection(c, account.ID, model, "A small green dot on a plain background.", AccountTestModeDefault)
	return err == nil && result.media && result.complete
}
