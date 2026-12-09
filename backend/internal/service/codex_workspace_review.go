package service

import (
	"context"
	"errors"
	"maps"
)

const codexBusinessPremium = "self_serve_business_prolite"

type CodexWorkspaceChoice struct {
	ID   string `json:"id"`
	Plan string `json:"plan_type"`
}

type CodexWorkspaceReview struct {
	Mode     string                 `json:"mode,omitempty"`
	Target   string                 `json:"target,omitempty"`
	Choices  []CodexWorkspaceChoice `json:"choices,omitempty"`
	Selected string                 `json:"selected,omitempty"`
	Reason   string                 `json:"reason,omitempty"`
	Final    string                 `json:"final,omitempty"`
	Plan     string                 `json:"plan,omitempty"`
}

func codexWorkspaceBinding(stored map[string]any, target string) map[string]any {
	if target == "" {
		return stored
	}
	// Only the locked task's administrator-selected target may change this field.
	// Email and user identity still have to match the existing credentials.
	result := maps.Clone(stored)
	result["chatgpt_account_id"] = target
	return result
}

func ValidateCodexWorkspaceBinding(stored, candidate map[string]any, target string) (*OpenAITokenInfo, error) {
	if target != "" && (excelMapString(stored, "email") == "" || excelMapString(stored, "chatgpt_account_id") == "") {
		return nil, errors.New("missing previous workspace identity")
	}
	return ValidateCodexLoginIdentity(codexWorkspaceBinding(stored, target), candidate)
}

func (s *OpenAIOAuthService) RecordCodexWorkspace(ctx context.Context, id int64, worker string, review CodexWorkspaceReview) error {
	// Worker reports observations only. Target and mode are administrator/task state.
	if review.Target != "" || review.Mode != "" || review.Final != "" || review.Plan != "" ||
		len(review.Choices) == 0 || len(review.Choices) > 100 {
		return errors.New("invalid workspace review")
	}
	seen := map[string]string{}
	premium := 0
	unknown := false
	for _, choice := range review.Choices {
		wid, err := NormalizeCodexPreferredWorkspaceID(choice.ID)
		if err != nil || wid == "" || wid != choice.ID || seen[wid] != "" {
			return errors.New("invalid workspace id")
		}
		switch choice.Plan {
		case "unknown":
			unknown = true
		case codexBusinessPremium:
			premium++
		case "free", "go", "plus", "pro", "prolite", "promax", "team", "business", "self_serve_business_usage_based", "enterprise", "ent26", "enterprise_cbp_usage_based", "enterprise_cbp_automation", "edu", "edu_plus", "edu_pro":
		default:
			return errors.New("invalid workspace plan")
		}
		seen[wid] = choice.Plan
	}
	switch review.Reason {
	case "":
		if review.Selected != "" {
			return errors.New("workspace selection has no reason")
		}
	case "specified", "original":
		if seen[review.Selected] == "" {
			return errors.New("workspace selection missing")
		}
	case "unique_premium":
		if premium != 1 || unknown || seen[review.Selected] != codexBusinessPremium {
			return errors.New("workspace selection is ambiguous")
		}
	default:
		return errors.New("invalid workspace selection reason")
	}
	repo, err := s.codexLoginRepo()
	if err != nil {
		return err
	}
	return repo.RecordCodexWorkspace(ctx, id, worker, review)
}
