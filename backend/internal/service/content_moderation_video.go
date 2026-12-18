package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// CheckVideoFrame keeps image data out of the text review channels. Only a
// server-configured image reviewer may receive frames; never forward caller
// credentials or follow redirects to a different destination.
func (s *ContentModerationService) CheckVideoFrame(ctx context.Context, input ContentModerationCheckInput, frame, endpoint, key string) *ContentModerationDecision {
	unavailable := &ContentModerationDecision{Action: ContentModerationActionError, StatusCode: http.StatusServiceUnavailable, Message: "Video frame moderation unavailable"}
	snap, err := s.loadRuntimeSnapshot(ctx)
	if err != nil || snap == nil || snap.config == nil {
		return unavailable
	}
	cfg := snap.config
	if !snap.riskControlEnabled || !cfg.Enabled || cfg.Mode != ContentModerationModePreBlock || input.Scope == nil || !input.Scope.InScope || !cfg.includesGroup(input.Scope.GroupID) || !cfg.includesModel(input.Model) {
		return nil
	}
	if _, trusted := snap.allowlistedUsers[input.UserID]; trusted {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) ||
		!strings.HasPrefix(frame, "data:image/") {
		return unavailable
	}
	payload, err := json.Marshal(map[string]any{
		"model": "omni-moderation-latest",
		"input": []any{map[string]any{"type": "image_url", "image_url": map[string]string{"url": frame}}},
	})
	if err != nil {
		return unavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
	if err != nil {
		return unavailable
	}
	req.Header.Set("Content-Type", "application/json")
	if key = strings.TrimSpace(key); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return unavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return unavailable
	}
	var result struct {
		Results []struct {
			Flagged *bool              `json:"flagged"`
			Scores  map[string]float64 `json:"category_scores"`
		} `json:"results"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(raw) > 65536 || json.Unmarshal(raw, &result) != nil || len(result.Results) != 1 {
		return unavailable
	}
	verdict := result.Results[0]
	if verdict.Flagged == nil && len(verdict.Scores) == 0 {
		return unavailable
	}
	block := verdict.Flagged != nil && *verdict.Flagged
	for _, score := range verdict.Scores {
		if score < 0 || score > 1 {
			return unavailable
		}
		if score >= 0.9 {
			block = true
		}
	}
	if !block {
		return nil
	}
	return &ContentModerationDecision{Blocked: true, Flagged: true, Action: ContentModerationActionBlock, StatusCode: cfg.BlockStatus, Message: cfg.BlockMessage, CategoryScores: verdict.Scores}
}
