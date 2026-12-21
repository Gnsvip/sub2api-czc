package service

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

const monitorIdleTest = "channel-monitor-idle"

type ChannelMonitorV2ProbeConfig struct {
	Enabled          bool                          `json:"enabled"`
	IntervalMinutes  int                           `json:"interval_minutes"`
	FailureThreshold int                           `json:"failure_threshold"`
	Targets          []ChannelMonitorV2ProbeTarget `json:"targets"`
}

type ChannelMonitorV2ProbeTarget struct {
	GroupID    int64  `json:"group_id"`
	Model      string `json:"model"`
	AllowMedia bool   `json:"allow_media,omitempty"`
}

// Only the independent observation is public. No upstream details, prompts,
// account IDs, absolute traffic counts or fabricated health scores.
type ChannelMonitorV2Availability struct {
	Source     string     `json:"source"`
	State      string     `json:"state"`
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
	DurationMS *int64     `json:"duration_ms,omitempty"`
}

// Attempt details are only available through the admin history endpoint.
// Reason is a fixed category, never a provider message or a response body.
type ChannelMonitorV2ProbeAttempt struct {
	AccountID     int64      `json:"account_id"`
	Model         string     `json:"model"`
	StatusCode    int        `json:"status_code,omitempty"`
	DurationMS    int64      `json:"duration_ms"`
	Reason        string     `json:"reason,omitempty"`
	CooldownUntil *time.Time `json:"cooldown_until,omitempty"`
}

type ChannelMonitorV2ProbeOutcome struct {
	Attempts   []ChannelMonitorV2ProbeAttempt
	Incomplete bool
}

func (o ChannelMonitorV2ProbeOutcome) Success() bool {
	return !o.Incomplete && len(o.Attempts) > 0 && o.Attempts[len(o.Attempts)-1].Reason == ""
}

type ChannelMonitorV2ProbeRound struct {
	Slot                time.Time                      `json:"slot"`
	CheckedAt           time.Time                      `json:"checked_at"`
	Model               string                         `json:"model"`
	Status              string                         `json:"status"`
	DurationMS          int64                          `json:"duration_ms"`
	ConsecutiveFailures int                            `json:"consecutive_failures"`
	Attempts            []ChannelMonitorV2ProbeAttempt `json:"attempts"`
}

type ChannelMonitorV2ProbeStore interface {
	ClaimIdleProbe(context.Context, ChannelMonitorV2ProbeTarget, int, []string, time.Time, time.Duration) (string, error)
	FinishIdleProbe(context.Context, int64, time.Time, time.Duration, time.Duration, ChannelMonitorV2ProbeOutcome, int, int64) error
	ListIdleProbes(context.Context, int64, *time.Time) ([]ChannelMonitorV2ProbeRound, error)
}

const idleProbeCooldown = 30 * time.Minute

// History is scoped to one group by ListIdleProbes. Use only the most
// recent attempt per account for this target. Older data and an expired
// cooldown cannot start a new failure streak. No scheduler state is written.
type idleProbeHistory map[int64]ChannelMonitorV2ProbeAttempt

func recentIdleProbeAttempts(rounds []ChannelMonitorV2ProbeRound, model string, now time.Time) idleProbeHistory {
	latest := make(idleProbeHistory)
	for _, round := range rounds {
		if round.Model != model || round.CheckedAt.Before(now.Add(-time.Hour)) {
			continue
		}
		for _, a := range round.Attempts {
			if _, found := latest[a.AccountID]; !found {
				latest[a.AccountID] = a
			}
		}
	}
	return latest
}

func (h idleProbeHistory) cooling(now time.Time) map[int64]struct{} {
	ids := make(map[int64]struct{})
	for id, prev := range h {
		if prev.connectionFailure() && prev.CooldownUntil != nil && prev.CooldownUntil.After(now) {
			ids[id] = struct{}{}
		}
	}
	return ids
}

func (h idleProbeHistory) recordCooldowns(attempts []ChannelMonitorV2ProbeAttempt, now time.Time) {
	for i := range attempts {
		a := &attempts[i]
		prev := h[a.AccountID]
		if !a.connectionFailure() || !prev.connectionFailure() || a.Model != prev.Model {
			continue
		}
		if prev.CooldownUntil == nil {
			until := now.Add(idleProbeCooldown)
			a.CooldownUntil = &until
		} else if prev.CooldownUntil.After(now) {
			// A last-resort attempt must not extend an active cooldown.
			a.CooldownUntil = prev.CooldownUntil
		}
	}
}

func (s *ChannelMonitorV2Service) AdminIdleProbes(ctx context.Context, groupID int64, before *time.Time) ([]ChannelMonitorV2ProbeRound, error) {
	return s.repo.ListIdleProbes(ctx, groupID, before)
}

func monitorMediaModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return isOpenAIImageModel(m) || isGrokImageGenerationModel(m) || isGrokVideoGenerationModel(m) ||
		strings.Contains(m, "image") || strings.Contains(m, "video") || strings.Contains(m, "dall-e") ||
		strings.Contains(m, "sora") || strings.Contains(m, "veo-") || strings.Contains(m, "imagen") ||
		strings.Contains(m, "nano-banana")
}

func normalizeIdleProbes(cfg *ChannelMonitorV2Config) error {
	p := cfg.IdleProbes
	if p == nil {
		return nil
	}
	if p.Targets == nil {
		p.Targets = []ChannelMonitorV2ProbeTarget{}
	}
	if p.IntervalMinutes == 0 {
		p.IntervalMinutes = 5
	}
	if p.FailureThreshold == 0 {
		p.FailureThreshold = 2
	}
	if !slices.Contains([]int{5, 10, 15, 30}, p.IntervalMinutes) || p.FailureThreshold < 2 ||
		p.FailureThreshold > 5 || len(p.Targets) > 32 {
		return fmt.Errorf("%w: invalid idle probe interval, threshold or number of groups", ErrChannelMonitorV2InvalidConfig)
	}
	seen := map[int64]bool{}
	for i := range p.Targets {
		t := &p.Targets[i]
		t.Model = strings.TrimSpace(t.Model)
		if t.GroupID <= 0 || seen[t.GroupID] || t.Model == "" || len(t.Model) > 160 ||
			strings.ContainsAny(t.Model, " \r\n\t*?#") || t.Model == ChannelMonitorV2OtherModel {
			return fmt.Errorf("%w: invalid or duplicate idle probe target", ErrChannelMonitorV2InvalidConfig)
		}
		if monitorMediaModel(t.Model) {
			if !t.AllowMedia || !(isOpenAIImageModel(t.Model) || isGrokImageGenerationModel(t.Model) || isGrokVideoGenerationModel(t.Model)) {
				return fmt.Errorf("%w: media requires a supported model and per-group opt-in", ErrChannelMonitorV2InvalidConfig)
			}
		} else if validateIntelligentTextModel(t.Model) != nil {
			return fmt.Errorf("%w: unsupported probe model", ErrChannelMonitorV2InvalidConfig)
		} else {
			t.AllowMedia = false
		}
		seen[t.GroupID] = true
	}
	return nil
}

// The observation is separate from the score. Do not turn an ignored error
// (e.g. a declined payment) into a successful model response.
func ChannelMonitorV2TrafficAvailability(m ChannelMonitorV2Metric, h ChannelMonitorV2Health) *ChannelMonitorV2Availability {
	if m.RequestCount == 0 {
		return nil
	}
	if m.SuccessRequests == 0 && m.ErrorRate == 0 {
		return &ChannelMonitorV2Availability{Source: "ignored", State: "unknown"}
	}
	if h.Score != nil {
		return &ChannelMonitorV2Availability{Source: "traffic", State: h.Overall}
	}
	state := "healthy"
	switch {
	case m.SuccessRequests == 0 && math.Round(m.ErrorRate*float64(m.RequestCount)) >= 2:
		state = "critical"
	case m.ErrorRate > 0:
		state = "warning"
	case m.TTFT.P50Ms != nil && h.Thresholds.WarningTTFTMs > 0 && *m.TTFT.P50Ms >= h.Thresholds.WarningTTFTMs:
		state = "warning"
	}
	return &ChannelMonitorV2Availability{Source: "sparse", State: state}
}

// One independent loop; it never holds the rollup transaction or its leader
// lock while waiting on a model. A missed interval is never replayed.
func (s *ChannelMonitorV2Aggregator) probeLoop(ctx context.Context) {
	for ctx.Err() == nil {
		s.probeTick(ctx, time.Now().UTC())
		timer := time.NewTimer(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute + 2*time.Second)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *ChannelMonitorV2Aggregator) probeTick(ctx context.Context, now time.Time) {
	readCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if s.probe == nil || !s.passiveAggregationAllowed(readCtx) {
		return
	}
	cfg, err := s.repo.GetConfig(readCtx)
	if err != nil || cfg == nil || !cfg.Enabled || cfg.IdleProbes == nil || !cfg.IdleProbes.Enabled || normalizeIdleProbes(cfg) != nil {
		return
	}
	p := cfg.IdleProbes
	period := time.Duration(p.IntervalMinutes) * time.Minute
	slot := now.Truncate(period)
	var platforms []string
	for _, platform := range cfg.Platforms {
		if platform.Enabled {
			platforms = append(platforms, platform.Platform)
		}
	}
	if len(platforms) == 0 || len(p.Targets) == 0 {
		return
	}
	var wg sync.WaitGroup
	limit := make(chan struct{}, 2)
	for _, target := range p.Targets {
		if len(cfg.GroupIDs) > 0 && !slices.Contains(cfg.GroupIDs, target.GroupID) {
			continue
		}
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case limit <- struct{}{}:
		}
		wg.Add(1)
		go func(t ChannelMonitorV2ProbeTarget) {
			defer wg.Done()
			defer func() {
				<-limit
				if recover() != nil {
					slog.Error("idle model probe interrupted", "group_id", t.GroupID)
				}
			}()
			s.probeOne(ctx, cfg, t, platforms, slot, period)
		}(target)
	}
	wg.Wait()
}

func (s *ChannelMonitorV2Aggregator) probeOne(ctx context.Context, cfg *ChannelMonitorV2Config, t ChannelMonitorV2ProbeTarget, platforms []string, slot time.Time, period time.Duration) {
	claimCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if !s.passiveAggregationAllowed(claimCtx) {
		return
	}
	platform, err := s.repo.ClaimIdleProbe(claimCtx, t, cfg.Version, platforms, slot, period)
	if err != nil {
		slog.Warn("idle probe reservation failed", "group_id", t.GroupID, "error", err)
		return
	}
	if platform == "" {
		return
	}
	rounds, err := s.repo.ListIdleProbes(claimCtx, t.GroupID, &slot)
	if err != nil {
		// A missing hint must not disable the group's regular probe.
		slog.Warn("idle probe cooldown history unavailable", "group_id", t.GroupID, "error", err)
	}
	history := recentIdleProbeAttempts(rounds, t.Model, time.Now())
	// Each account has its own timeout. Never start another attempt in the
	// next slot, or turn an interrupted search into a failed observation.
	runCtx, stop := context.WithDeadline(ctx, slot.Add(period))
	defer stop()
	start := time.Now()
	outcome := s.probe(runCtx, t, platform, history.cooling(start))
	if ctx.Err() != nil || len(outcome.Attempts) == 0 {
		return
	}
	elapsed := time.Since(start)
	history.recordCooldowns(outcome.Attempts, time.Now().UTC())
	writeCtx, done := context.WithTimeout(ctx, 4*time.Second)
	defer done()
	// Media completion time is not comparable with a text first-token budget.
	slowMS := cfg.HealthThresholds.WarningTTFTMs
	if t.AllowMedia {
		slowMS = 0
	}
	if err := s.repo.FinishIdleProbe(writeCtx, t.GroupID, slot, period, elapsed, outcome, cfg.IdleProbes.FailureThreshold, slowMS); err != nil {
		slog.Warn("idle probe result not saved", "group_id", t.GroupID, "error", err)
	}
}
