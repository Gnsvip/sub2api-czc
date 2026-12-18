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

func knownCodexWorkspacePlan(plan string) bool {
	switch plan {
	case codexBusinessPremium, "free", "go", "plus", "pro", "prolite", "promax", "team", "business", "self_serve_business_usage_based", "enterprise", "ent26", "enterprise_cbp_usage_based", "enterprise_cbp_automation", "edu", "edu_plus", "edu_pro":
		return true
	}
	return false
}

// Check the observed workspace and its catalog plan again with token-derived
// metadata. New enrollment and explicit rebinding require an observed choice.
func (r CodexWorkspaceReview) MatchesToken(info *OpenAITokenInfo) bool {
	if r.Selected == "" {
		return r.Mode != "initial" && r.Mode != "reselect"
	}
	if r.Selected != info.ChatGPTAccountID {
		return false
	}
	for _, choice := range r.Choices {
		if choice.ID == r.Selected {
			return choice.Plan == "unknown" || choice.Plan == info.PlanType
		}
	}
	return false
}

// HasAutomaticSelection checks the worker's reported choice against the
// catalog. Only an unambiguous Free workspace can substitute for a missing
// Premium workspace. An administrator can still specify a workspace directly.
func (r CodexWorkspaceReview) HasAutomaticSelection() bool {
	if r.Selected == "" {
		return false
	}
	premium, free := 0, 0
	selectedPlan := ""
	for _, choice := range r.Choices {
		if choice.ID == r.Selected {
			selectedPlan = choice.Plan
		}
		switch choice.Plan {
		case codexBusinessPremium:
			premium++
		case "free":
			free++
		default:
			if !knownCodexWorkspacePlan(choice.Plan) {
				return false
			}
		}
	}
	if premium > 0 {
		return premium == 1 && r.Reason == "unique_premium" && selectedPlan == codexBusinessPremium
	}
	return free == 1 && r.Reason == "unique_free" && selectedPlan == "free"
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
	if review.Final != "" {
		idValue, err := NormalizeCodexPreferredWorkspaceID(review.Final)
		if err != nil || idValue != review.Final || review.Target != "" || review.Mode != "" ||
			review.Reason != "" || review.Selected != "" || len(review.Choices) != 0 ||
			(!knownCodexWorkspacePlan(review.Plan) && review.Plan != "unknown") {
			return errors.New("invalid final workspace observation")
		}
		repo, err := s.codexLoginRepo()
		if err != nil {
			return err
		}
		return repo.RecordCodexWorkspace(ctx, id, worker, review)
	}
	// Worker reports observations only. Target and mode are administrator/task state.
	if review.Target != "" || review.Mode != "" || review.Final != "" || review.Plan != "" ||
		len(review.Choices) == 0 || len(review.Choices) > 100 {
		return errors.New("invalid workspace review")
	}
	seen := map[string]string{}
	for _, choice := range review.Choices {
		wid, err := NormalizeCodexPreferredWorkspaceID(choice.ID)
		if err != nil || wid == "" || wid != choice.ID || seen[wid] != "" {
			return errors.New("invalid workspace id")
		}
		if !knownCodexWorkspacePlan(choice.Plan) && choice.Plan != "unknown" {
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
	case "unique_premium", "unique_free":
		if !review.HasAutomaticSelection() {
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
