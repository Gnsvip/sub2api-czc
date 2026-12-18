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
	_, input.riskControlLogOnly = snap.allowlistedUsers[input.UserID]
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
			Flagged *bool               `json:"flagged"`
			Scores  map[string]*float64 `json:"category_scores"`
		} `json:"results"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(raw) > 65536 || json.Unmarshal(raw, &result) != nil || len(result.Results) != 1 {
		return unavailable
	}
	verdict := result.Results[0]
	// Match the category-specific thresholds from sub2api v0.2.30.
	thresholds := map[string]float64{
		"harassment":             0.98,
		"harassment/threatening": 0.90,
		"hate":                   0.65,
		"hate/threatening":       0.65,
		"illicit":                0.95,
		"illicit/violent":        0.95,
		"self-harm":              0.65,
		"self-harm/intent":       0.85,
		"self-harm/instructions": 0.65,
		"sexual":                 0.65,
		"sexual/minors":          0.65,
		"violence":               0.95,
		"violence/graphic":       0.95,
	}
	block := verdict.Flagged != nil && *verdict.Flagged
	scores := make(map[string]float64)
	var category string
	var highest float64
	for name, score := range verdict.Scores {
		threshold, known := thresholds[name]
		if !known {
			continue
		}
		if score == nil || *score < 0 || *score > 1 {
			return unavailable
		}
		scores[name] = *score
		if *score >= threshold {
			block = true
		}
		if category == "" || *score > highest || (*score == highest && name < category) {
			category, highest = name, *score
		}
	}
	if verdict.Flagged == nil && len(scores) == 0 {
		return unavailable
	}
	if !block {
		return nil
	}
	// Record the decision and a hash, never the image or its data URL.
	hash := ContentModerationInput{Images: []string{frame}}.Hash()
	log := s.buildLog(input, cfg, ContentModerationActionBlock, true, category, highest, scores, "", nil, nil, "")
	log.ThresholdSnapshot = thresholds
	s.persistContentModerationLog(ctx, cfg, log, hash, false, false)
	if input.riskControlLogOnly {
		return nil
	}
	return &ContentModerationDecision{Blocked: true, Flagged: true, Action: ContentModerationActionBlock, StatusCode: cfg.BlockStatus, Message: cfg.BlockMessage, CategoryScores: scores, HighestCategory: category, HighestScore: highest, InputHash: hash}
}
