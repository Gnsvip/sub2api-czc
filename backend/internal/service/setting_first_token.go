package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

type FirstTokenResolution struct {
	Timeout, Budget                        time.Duration
	HighEffort, RetryEnabled, RelayEnabled bool
	DisconnectPolicy                       string
}

func validDisconnectPolicy(policy string) bool {
	switch policy {
	case "legacy", "before_first", "always", "never":
		return true
	}
	return false
}

func (p *FirstTokenSettings) Resolve(cfg *config.Config, groupID int64, account *Account, effort string, passthrough bool) FirstTokenResolution {
	r := FirstTokenResolution{Timeout: streamFirstTokenTimeout(cfg), DisconnectPolicy: "before_first"}
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "high", "xhigh", "max", ReasoningEffortPersistent:
		r.HighEffort = true
		if cfg == nil {
			r.Timeout = config.DefaultStreamHighEffortFirstTokenTimeout * time.Second
		} else if v := cfg.Gateway.StreamHighEffortFirstTokenTimeout; v != nil {
			r.Timeout = time.Duration(*v) * time.Second
		}
	}
	if !passthrough && cfg != nil && cfg.Gateway.OpenAIFirstOutputTimeoutSeconds > 0 {
		r.Timeout = time.Duration(cfg.Gateway.OpenAIFirstOutputTimeoutSeconds) * time.Second
	}
	// An explicit high-effort deadline works independently of the normal
	// deadline, even when regular requests are disabled or passed through.
	if cfg != nil && r.HighEffort && cfg.Gateway.OpenAIHighEffortFirstOutputTimeoutSeconds > 0 {
		r.Timeout = time.Duration(cfg.Gateway.OpenAIHighEffortFirstOutputTimeoutSeconds) * time.Second
	}
	if p != nil {
		r.RetryEnabled, r.RelayEnabled = p.RetryEnabled, p.RelayEnabled
		timeout, groupTimeout := p.TimeoutSeconds, p.GroupTimeoutSeconds
		budget, groupBudget := p.BudgetSeconds, p.GroupBudgetSeconds
		if r.HighEffort {
			if p.SplitByEffort || p.HighEffortTimeoutSeconds != nil || len(p.GroupHighEffortTimeoutSeconds) > 0 {
				timeout, groupTimeout = p.HighEffortTimeoutSeconds, p.GroupHighEffortTimeoutSeconds
			}
			budget, groupBudget = p.HighEffortBudgetSeconds, p.GroupHighEffortBudgetSeconds
		}
		if v := groupTimeout[groupID]; v != nil {
			timeout = v
		}
		if timeout != nil {
			r.Timeout = time.Duration(*timeout) * time.Second
		}
		r.Budget = r.Timeout
		if v := groupBudget[groupID]; v != nil {
			budget = v
		}
		if budget != nil && r.Timeout != 0 {
			r.Budget = time.Duration(*budget) * time.Second
		}
		if validDisconnectPolicy(p.DisconnectPolicy) {
			r.DisconnectPolicy = p.DisconnectPolicy
		}
		if group := p.GroupDisconnectPolicy[groupID]; validDisconnectPolicy(group) {
			r.DisconnectPolicy = group
		}
	} else {
		r.Budget = r.Timeout
	}
	if account != nil {
		if policy := account.GetExtraString("first_token_disconnect_policy"); validDisconnectPolicy(policy) {
			r.DisconnectPolicy = policy
		} else if v, ok := account.Extra["cancel_upstream_on_client_disconnect"].(bool); ok {
			if v {
				r.DisconnectPolicy = "always"
			} else {
				r.DisconnectPolicy = "never"
			}
		}
	}
	return r
}

func (p *FirstTokenSettings) validate() error {
	if p == nil {
		return nil
	}
	valid := func(seconds *int) bool {
		return seconds == nil || (*seconds >= 0 && *seconds <= 600)
	}
	for _, seconds := range []*int{p.TimeoutSeconds, p.HighEffortTimeoutSeconds, p.BudgetSeconds, p.HighEffortBudgetSeconds} {
		if !valid(seconds) {
			return fmt.Errorf("first token timeout and budget must be between 0 and 600")
		}
	}
	for _, values := range []map[int64]*int{p.GroupTimeoutSeconds, p.GroupHighEffortTimeoutSeconds, p.GroupBudgetSeconds, p.GroupHighEffortBudgetSeconds} {
		for group, seconds := range values {
			if group <= 0 || !valid(seconds) {
				return fmt.Errorf("invalid first token timeout for group %d (expected positive ID and 0-600 seconds)", group)
			}
		}
	}
	if p.DisconnectPolicy != "" && !validDisconnectPolicy(p.DisconnectPolicy) {
		return fmt.Errorf("invalid first token disconnect policy")
	}
	for group, policy := range p.GroupDisconnectPolicy {
		if group <= 0 || !validDisconnectPolicy(policy) {
			return fmt.Errorf("invalid first token disconnect policy for group %d", group)
		}
	}
	return nil
}

type cachedFirstTokenSettings struct {
	policy  *FirstTokenSettings
	expires time.Time
}

// Cache a private, immutable snapshot. A local save invalidates immediately,
// other instances refresh within five seconds. Never enable retry on read failure.
func (s *SettingService) firstTokenSettings(ctx context.Context) *FirstTokenSettings {
	if s == nil || s.settingRepo == nil {
		return nil
	}
	if entry := s.firstTokenCache.Load(); entry != nil && time.Now().Before(entry.expires) {
		return entry.policy
	}
	s.firstTokenMu.Lock()
	defer s.firstTokenMu.Unlock()
	last := s.firstTokenCache.Load()
	if last != nil && time.Now().Before(last.expires) {
		return last.policy
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	settings, err := s.GetStreamTimeoutSettings(readCtx)
	entry := &cachedFirstTokenSettings{expires: time.Now().Add(5 * time.Second)}
	if err == nil && settings.FirstToken.validate() == nil {
		entry.policy = settings.FirstToken
	} else {
		entry.expires = time.Now().Add(time.Second)
		if last != nil && last.policy != nil {
			safe := *last.policy
			safe.RetryEnabled = false
			safe.RelayEnabled = false
			entry.policy = &safe
		}
	}
	s.firstTokenCache.Store(entry)
	return entry.policy
}

// FirstTokenDefaults reports the deployment values without persisting them.
func (s *SettingService) FirstTokenDefaults() (normal, high, passthrough int) {
	var p *FirstTokenSettings
	return int(p.Resolve(s.cfg, 0, nil, "", false).Timeout / time.Second),
		int(p.Resolve(s.cfg, 0, nil, "high", false).Timeout / time.Second),
		int(p.Resolve(s.cfg, 0, nil, "", true).Timeout / time.Second)
}

func (s *SettingService) FirstTokenPassthroughHighDefault() int {
	var p *FirstTokenSettings
	return int(p.Resolve(s.cfg, 0, nil, "high", true).Timeout / time.Second)
}
