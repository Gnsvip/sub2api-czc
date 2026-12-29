package service

import (
	"context"
	"fmt"
	"time"
)

func (p *FirstTokenSettings) validate() error {
	if p == nil {
		return nil
	}
	valid := func(seconds *int) bool {
		return seconds == nil || (*seconds >= 0 && *seconds <= 600)
	}
	if !valid(p.TimeoutSeconds) {
		return fmt.Errorf("first_token.timeout_seconds must be between 0 and 600")
	}
	for group, seconds := range p.GroupTimeoutSeconds {
		if group <= 0 || !valid(seconds) {
			return fmt.Errorf("invalid first token timeout for group %d (expected positive ID and 0-600 seconds)", group)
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
			entry.policy = &safe
		}
	}
	s.firstTokenCache.Store(entry)
	return entry.policy
}

// FirstTokenDefaults reports the deployment values without persisting them.
func (s *SettingService) FirstTokenDefaults() (normal, high, passthrough int) {
	passthrough = int(streamFirstTokenTimeout(s.cfg) / time.Second)
	normal = passthrough
	if s.cfg != nil && s.cfg.Gateway.OpenAIFirstOutputTimeoutSeconds > 0 {
		normal = s.cfg.Gateway.OpenAIFirstOutputTimeoutSeconds
		high = s.cfg.Gateway.OpenAIHighEffortFirstOutputTimeoutSeconds
	}
	if high <= 0 {
		high = normal
	}
	return normal, high, passthrough
}
