package service

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync/atomic"
	"time"
)

const codexLongSessionSettingKey = "codex_long_session_v1"

type CodexLongSessionPolicy struct {
	Mode        string `json:"mode"`
	StatsMiB    int64  `json:"stats_mib"`
	SoftMiB     int64  `json:"soft_mib"`
	HardMiB     int64  `json:"hard_mib"`
	RecoveryMiB int64  `json:"recovery_mib"`
	// Omitted fields preserve legacy installations without enrolling them in
	// lossy image processing or introducing a new forwarding quota.
	HistoryImagesEnabled bool  `json:"history_images_enabled,omitempty"`
	HistoryImagesMiB     int64 `json:"history_images_mib,omitempty"`
	ForwardBudgetMiB     int64 `json:"forward_budget_mib,omitempty"`
	ForwardBudgetAuto    bool  `json:"forward_budget_auto,omitempty"`
}

type CodexLongSessionSettings struct {
	Global CodexLongSessionPolicy            `json:"global"`
	Groups map[string]CodexLongSessionPolicy `json:"groups"`
}

func defaultCodexLongSessionSettings() CodexLongSessionSettings {
	return CodexLongSessionSettings{Global: CodexLongSessionPolicy{
		Mode: "smart", StatsMiB: 10, SoftMiB: 60, HardMiB: 96, RecoveryMiB: 128,
		HistoryImagesEnabled: true, HistoryImagesMiB: 80, ForwardBudgetMiB: 512, ForwardBudgetAuto: true,
	}, Groups: map[string]CodexLongSessionPolicy{}}
}

func (p CodexLongSessionPolicy) valid() bool {
	return (p.Mode == "off" || p.Mode == "observe" || p.Mode == "smart") &&
		p.StatsMiB >= 1 && p.StatsMiB <= p.SoftMiB && p.SoftMiB <= p.HardMiB && p.HardMiB <= 96 && p.HardMiB <= p.RecoveryMiB && p.RecoveryMiB <= 128 &&
		p.HistoryImagesMiB >= 0 && p.HistoryImagesMiB <= 96 &&
		(!p.HistoryImagesEnabled || (p.StatsMiB <= p.HistoryImagesMiB && p.HistoryImagesMiB <= p.HardMiB)) &&
		(p.ForwardBudgetMiB == 0 || (p.ForwardBudgetMiB >= 32 && p.ForwardBudgetMiB <= 65536))
}

func (s CodexLongSessionSettings) Validate() error {
	if !s.Global.valid() || s.Groups == nil || len(s.Groups) > 4096 {
		return errors.New("invalid Codex policy: require a mode, groups and 1 <= stats <= soft <= hard <= 96 MiB and hard <= recovery <= 128 MiB, enabled image threshold between stats and hard, forwarding budget 0 or 32-65536 MiB")
	}
	for id, p := range s.Groups {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil || n <= 0 || strconv.FormatInt(n, 10) != id || !p.valid() {
			return errors.New("invalid group ID or Codex group policy")
		}
	}
	return nil
}

func (s CodexLongSessionSettings) ForGroup(group int64) CodexLongSessionPolicy {
	if len(s.Groups) > 0 {
		if p, ok := s.Groups[strconv.FormatInt(group, 10)]; ok {
			return p
		}
	}
	return s.Global
}

type codexPolicySnapshot struct {
	settings CodexLongSessionSettings
	until    time.Time
}

// Reads return an immutable snapshot. Serialize misses with updates, so a stale
// in-flight DB read cannot replace a new setting. Other replicas refresh within 5s.
func (s *SettingService) GetCodexLongSession(ctx context.Context) (CodexLongSessionSettings, error) {
	if s == nil || s.settingRepo == nil {
		// An unavailable settings service isn't evidence of a fresh deployment.
		disabled := defaultCodexLongSessionSettings()
		disabled.Global.Mode = "off"
		return disabled, nil
	}
	if cached := s.codexPolicy.Load(); cached != nil && time.Now().Before(cached.until) {
		return cached.settings, nil
	}
	s.codexPolicyMu.Lock()
	defer s.codexPolicyMu.Unlock()
	cached := s.codexPolicy.Load()
	if cached != nil && time.Now().Before(cached.until) {
		return cached.settings, nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	raw, err := s.settingRepo.GetValue(ctx, codexLongSessionSettingKey)
	var value CodexLongSessionSettings
	if errors.Is(err, ErrSettingNotFound) || (err == nil && raw == "") {
		value = defaultCodexLongSessionSettings()
		err = nil
	} else if err == nil {
		if err = json.Unmarshal([]byte(raw), &value); err == nil {
			err = value.Validate()
		}
	}
	if err != nil {
		if cached != nil {
			s.codexPolicy.Store(&codexPolicySnapshot{cached.settings, time.Now().Add(time.Second)})
			return cached.settings, nil
		}
		return value, err
	}
	s.codexPolicy.Store(&codexPolicySnapshot{value, time.Now().Add(5 * time.Second)})
	return value, nil
}

func (s *SettingService) SetCodexLongSession(ctx context.Context, settings CodexLongSessionSettings) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	s.codexPolicyMu.Lock()
	defer s.codexPolicyMu.Unlock()
	if err = s.settingRepo.Set(ctx, codexLongSessionSettingKey, string(data)); err != nil {
		return err
	}
	s.codexPolicy.Store(nil)
	return nil
}

type codexLongPolicyKey struct{}

type codexSocketPolicy struct {
	settings *SettingService
	groupID  int64
	current  atomic.Pointer[CodexLongSessionPolicy]
}

func (s *SettingService) WithCodexWebSocketPolicy(ctx context.Context, id int64, p CodexLongSessionPolicy) context.Context {
	ref := &codexSocketPolicy{settings: s, groupID: id}
	ref.current.Store(&p)
	return context.WithValue(ctx, codexLongPolicyKey{}, ref)
}

// Refresh only at turn boundaries. A policy update never interrupts a stream.
func RefreshCodexWebSocketPolicy(ctx context.Context) CodexLongSessionPolicy {
	if ref, ok := ctx.Value(codexLongPolicyKey{}).(*codexSocketPolicy); ok {
		if settings, err := ref.settings.GetCodexLongSession(ctx); err == nil {
			next := settings.ForGroup(ref.groupID)
			if *ref.current.Load() != next {
				ref.current.Store(&next)
			}
		}
	}
	return CodexPolicyFromContext(ctx)
}

func WithCodexLongSession(ctx context.Context, p CodexLongSessionPolicy) context.Context {
	return context.WithValue(ctx, codexLongPolicyKey{}, p)
}
func CodexPolicyFromContext(ctx context.Context) CodexLongSessionPolicy {
	if ctx == nil {
		return CodexLongSessionPolicy{}
	}
	switch p := ctx.Value(codexLongPolicyKey{}).(type) {
	case *codexSocketPolicy:
		return *p.current.Load()
	case CodexLongSessionPolicy:
		return p
	default:
		return CodexLongSessionPolicy{}
	}
}
func CodexLongSessionActive(ctx context.Context) bool {
	return CodexPolicyFromContext(ctx).Mode == "smart"
}
func CodexLongSessionObserved(ctx context.Context) bool {
	mode := CodexPolicyFromContext(ctx).Mode
	return mode == "smart" || mode == "observe"
}
