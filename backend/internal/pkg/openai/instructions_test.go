package openai

import (
	"strings"
	"testing"
)

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// CodexBaseInstructionsForModel 应按模型返回对应的真实 Codex base prompt。
func TestCodexBaseInstructionsForModel(t *testing.T) {
	cases := []struct {
		model    string
		wantHead string
	}{
		{"gpt-6.3-astra", "You are Codex, an agent based on GPT-6"},
		{"gpt-6.2-sol", "You are Codex, an agent based on GPT-6"},
		{"gpt-6.2-astra", "You are Codex, an agent based on GPT-6"},
		{"gpt-6.1-sol", "You are Codex, an agent based on GPT-6"},
		{"gpt-6.1-terra", "You are Codex, an agent based on GPT-6"},
		{"gpt-6-sol", "You are Codex, an agent based on GPT-6"},
		{"gpt-6-luna", "You are Codex, an agent based on GPT-6"},
		{"gpt-6-astra", "You are Codex, an agent based on GPT-6"},
		{"gpt-6", "You are Codex, an agent based on GPT-6"},
		{"openai/gpt-6-astra", "You are Codex, an agent based on GPT-6"},
		{"OPENAI/GPT-6_ASTRA", "You are Codex, an agent based on GPT-6"},
		{"gpt-6-astra-2026-09-01", "You are Codex, an agent based on GPT-6"},
		{"gpt-5.6", "You are Codex, an agent based on GPT-5"},
		{"gpt-5.6-sol", "You are Codex, an agent based on GPT-5"},
		{"gpt-5.6-terra", "You are Codex, an agent based on GPT-5"},
		{"gpt-5.6-luna", "You are Codex, an agent based on GPT-5"},
		{"gpt-5-codex", "You are Codex, based on GPT-5"},
		{"gpt-5.3-codex", "You are Codex, based on GPT-5"},
		{"gpt-5.1-codex-max", "You are Codex, based on GPT-5"},
		{"gpt-5.2-codex", "You are Codex, based on GPT-5"},
		{"gpt-5.5", "You are Codex, a coding agent based on GPT-5"},
		{" GPT-5.5 ", "You are Codex, a coding agent based on GPT-5"},
		{"gpt-5.2", "You are GPT-5.2 running in the Codex CLI"},
		{"gpt-5.1", "You are GPT-5.1 running in the Codex CLI"},
		{"gpt-5", "You are Codex, a coding agent based on GPT-5"},   // 回退到最新（GPT-5.5）
		{"gpt-5.4", "You are Codex, a coding agent based on GPT-5"}, // 未单独维护 → 最新
		{"gpt-5.3", "You are Codex, a coding agent based on GPT-5"}, // 未单独维护 → 最新
		{"some-unknown-model", "You are Codex, a coding agent based on GPT-5"},
		{"", "You are Codex, a coding agent based on GPT-5"}, // 回退到最新
	}
	for _, c := range cases {
		got := strings.TrimSpace(CodexBaseInstructionsForModel(c.model))
		if got == "" {
			t.Errorf("model %q: got empty instructions", c.model)
			continue
		}
		if !strings.HasPrefix(got, c.wantHead) {
			t.Errorf("model %q: got prefix %q, want %q", c.model, firstLine(got), c.wantHead)
		}
	}
}

func TestCodexBaseInstructionsGPT56CatalogAndFallback(t *testing.T) {
	for _, model := range []string{"gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.6-sol-high"} {
		want := CodexCatalogInstructionsForSlug(model)
		if want == "" {
			t.Fatalf("missing catalog instructions for %q", model)
		}
		if got := strings.TrimSpace(CodexBaseInstructionsForModel(model)); got != want {
			t.Errorf("model %q did not use its catalog instructions", model)
		}
	}
	for _, model := range []string{"gpt-5.6", "gpt-5.6-2026-06-08"} {
		if got := strings.TrimSpace(CodexBaseInstructionsForModel(model)); got != strings.TrimSpace(instructionsGPT56) {
			t.Errorf("model %q did not use the GPT-5.6 fallback", model)
		}
	}
}
