package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type busyThenOKRunner struct {
	calls int
}

func (r *busyThenOKRunner) RunIntelligentTest(_ context.Context, rec *IntelligentTestRecord) error {
	r.calls++
	if r.calls == 1 {
		return &TestAdmissionWaitError{Until: time.Now().Add(15 * time.Millisecond), Reason: "rpm"}
	}
	rec.Result = "<svg viewBox=\"0 0 10 10\"></svg>"
	return nil
}

type alwaysBusyRunner struct{}

func (alwaysBusyRunner) RunIntelligentTest(_ context.Context, _ *IntelligentTestRecord) error {
	return &TestAdmissionWaitError{Until: time.Now().Add(time.Hour), Reason: "rpm"}
}

func TestIntelligentTestRunRetriesBusyWithoutRequeue(t *testing.T) {
	t.Parallel()
	runner := &busyThenOKRunner{}
	svc := &IntelligentTestService{runner: runner, evaluators: DefaultIntelligentTestEvaluators()}
	rec := &IntelligentTestRecord{
		Status: "running",
		ConfigSnapshot: &IntelligentTestConfig{
			Prompt:         "x",
			Evaluator:      "svg_structure",
			TimeoutSeconds: 2,
		},
	}
	svc.run(context.Background(), rec)
	require.NotEqual(t, "queued", rec.Status)
	require.Equal(t, 2, runner.calls)
}

func TestIntelligentTestRunBusyTimeoutIsRateLimitedNotQueued(t *testing.T) {
	t.Parallel()
	svc := &IntelligentTestService{runner: alwaysBusyRunner{}, evaluators: DefaultIntelligentTestEvaluators()}
	rec := &IntelligentTestRecord{
		Status: "running",
		ConfigSnapshot: &IntelligentTestConfig{
			Prompt:         "x",
			Evaluator:      "svg_structure",
			TimeoutSeconds: 1,
		},
	}
	svc.run(context.Background(), rec)
	require.Equal(t, "rate_limited", rec.Status)
	require.NotEqual(t, "queued", rec.Status)
	require.Contains(t, rec.ErrorMessage, "账号繁忙")
}

func TestIntelligentTestStartEnqueuedClaimsQueuedRecords(t *testing.T) {
	t.Parallel()
	repo := &startEnqueuedRepo{
		byID: map[int64]*IntelligentTestRecord{
			7: {ID: 7, Status: "queued", LeaseToken: "tok", ConfigSnapshot: &IntelligentTestConfig{TimeoutSeconds: 30, Evaluator: "svg_structure"}},
		},
	}
	svc := &IntelligentTestService{repo: repo, runner: &busyThenOKRunner{}, evaluators: DefaultIntelligentTestEvaluators()}
	out := &IntelligentTestEnqueued{Records: []*IntelligentTestRecord{{ID: 7, Status: "queued"}}}
	svc.startEnqueued(context.Background(), out)
	require.Equal(t, []int64{7}, repo.claimed)
	require.Equal(t, "running", out.Records[0].Status)
	require.Nil(t, out.Records[0].ConfigSnapshot)
}

type startEnqueuedRepo struct {
	IntelligentTestRepository
	byID    map[int64]*IntelligentTestRecord
	claimed []int64
}

func (r *startEnqueuedRepo) ClaimID(_ context.Context, id int64) (*IntelligentTestRecord, error) {
	r.claimed = append(r.claimed, id)
	rec := r.byID[id]
	if rec == nil {
		return nil, nil
	}
	out := *rec
	out.Status = "running"
	if rec.ConfigSnapshot != nil {
		cfg := *rec.ConfigSnapshot
		out.ConfigSnapshot = &cfg
	}
	return &out, nil
}

func (r *startEnqueuedRepo) Finish(context.Context, *IntelligentTestRecord) error { return nil }

type pelicanRetryRepo struct {
	IntelligentTestRepository
	record *IntelligentTestRecord
	saved  *IntelligentTestRecord
}

func (r *pelicanRetryRepo) IsAdmin(_ context.Context, actor int64) (bool, error) {
	return actor == 9, nil
}

func (r *pelicanRetryRepo) Get(context.Context, int64) (*IntelligentTestRecord, error) {
	return r.record, nil
}

func (r *pelicanRetryRepo) ClaimVisualRetry(context.Context, int64, int64) (string, error) {
	return "lease", nil
}

func (r *pelicanRetryRepo) FinishVisualRetry(_ context.Context, record *IntelligentTestRecord) error {
	r.saved = record
	return nil
}

func TestAutoPelicanRetryUsesSavedPictureOnly(t *testing.T) {
	ctx := context.Background()
	cfg := IntelligentTestConfig{Evaluator: "svg_structure", Prompt: "original", VisualJudgeEnabled: true, TimeoutSeconds: 1200, VisualPassScore: 65}
	evaluators := DefaultIntelligentTestEvaluators()
	require.NoError(t, validateIntelligentTestConfig(&cfg, evaluators, true))
	require.Error(t, validateIntelligentTestConfig(&cfg, evaluators, false))
	cfg.TimeoutSeconds++
	require.Error(t, validateIntelligentTestConfig(&cfg, evaluators, true))
	cfg.TimeoutSeconds = 600
	const drawing = "<html><body><svg></svg></body></html>"
	repo := &pelicanRetryRepo{record: &IntelligentTestRecord{
		ID: 7, TestType: "pelican", Status: "completed", Result: drawing, RawTruncated: true, ConfigSnapshot: &cfg,
		Evaluation: map[string]any{"visual_judgement": unavailablePelicanAssessment(65, "error")},
	}}
	var calls int
	svc := &IntelligentTestService{repo: repo, runCtx: ctx, visualJudge: func(_ context.Context, output, prompt string, threshold int) *PelicanVisualAssessment {
		calls++
		if output != drawing || prompt != "original" || threshold != 65 {
			t.Error("review did not use the original drawing, subject and threshold")
		}
		score := 78.0
		return &PelicanVisualAssessment{State: "passed", Score: &score, Threshold: threshold}
	}}
	require.ErrorIs(t, svc.RetryVisual(ctx, 1, 7), ErrIntelligentTestForbidden)
	repo.record.Result = "<html><svg>"
	require.Error(t, svc.RetryVisual(ctx, 9, 7))
	repo.record.Result = drawing
	require.NoError(t, svc.RetryVisual(ctx, 9, 7))
	svc.wg.Wait()
	require.NotNil(t, repo.saved)
	require.Equal(t, "lease", repo.saved.LeaseToken)
	require.Equal(t, "completed", repo.saved.Status)
	require.Equal(t, 78.0, *repo.saved.Score)
	require.Error(t, svc.RetryVisual(ctx, 9, 7))
	require.Equal(t, 1, calls)
	repo.record.Evaluation["visual_judgement"] = &PelicanVisualAssessment{State: "anomalous", Threshold: 65}
	svc.visualJudge = func(context.Context, string, string, int) *PelicanVisualAssessment {
		calls++
		score := 49.0
		return &PelicanVisualAssessment{State: "anomalous", Score: &score, Threshold: 65}
	}
	require.NoError(t, svc.RetryVisual(ctx, 9, 7))
	svc.wg.Wait()
	require.Equal(t, 49.0, *repo.saved.Score)
	require.Equal(t, 2, publicPelicanVisualAssessment(repo.saved.Evaluation).SamplerVersion)
	require.Error(t, svc.RetryVisual(ctx, 9, 7), "a new low score must stand")
	require.Equal(t, 2, calls)
}
