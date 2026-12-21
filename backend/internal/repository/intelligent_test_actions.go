package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

func (r *intelligentTestRepository) DeferForCapacity(ctx context.Context, record *service.IntelligentTestRecord) error {
	until := time.Now().Add(5 * time.Second)
	if record.AvailableAt != nil && record.AvailableAt.After(until) {
		until = *record.AvailableAt
	}
	reason := record.QueueReason
	if reason == "" {
		reason = "等待账号空闲，不占用额外业务并发"
	}
	result, err := r.db.ExecContext(ctx, `UPDATE account_tests SET status='queued',queue_reason=$3,available_at=$4,started_at=NULL,lease_token=NULL,lease_until=NULL WHERE id=$1 AND status='running' AND lease_token=$2`, record.ID, record.LeaseToken, reason, until)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return fmt.Errorf("test %d lost execution lease before deferral", record.ID)
	}
	return err
}

func (r *intelligentTestRepository) Cancel(ctx context.Context, actor, id int64) (*service.IntelligentTestRecord, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	record, err := scanIntelligentRecord(tx.QueryRowContext(ctx, `SELECT `+intelligentRecordColumns+` FROM account_tests t WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return nil, err
	}
	if record.Status == "cancelled" {
		return record, nil
	}
	if record.Status != "queued" {
		return nil, infraerrors.Conflict("INTELLIGENT_TEST_NOT_QUEUED", "只能取消尚未执行的排队任务")
	}
	_, err = tx.ExecContext(ctx, `UPDATE account_tests SET status='cancelled',queue_reason='',error_message='管理员取消了排队任务',finished_at=NOW() WHERE id=$1`, id)
	if err != nil {
		return nil, err
	}
	if err = insertIntelligentAudit(ctx, tx, actor, "admin.intelligent_tests.cancel", map[string]any{"record_id": id}); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	record.Status = "cancelled"
	record.ErrorMessage = "管理员取消了排队任务"
	now := time.Now()
	record.FinishedAt = &now
	record.QueueReason = ""
	return record, nil
}

func (r *intelligentTestRepository) Reevaluate(ctx context.Context, actor, id int64, evaluate func(*service.IntelligentTestRecord) error) (*service.IntelligentTestRecord, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	record, err := scanIntelligentRecord(tx.QueryRowContext(ctx, `SELECT `+intelligentRecordColumns+` FROM account_tests t WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return nil, err
	}
	if service.IsCurrentIntelligentAssessment(record.Evaluation) {
		return record, nil
	}
	before := map[string]any{"status": record.Status, "score": record.Score, "evaluation": record.Evaluation}
	if err = evaluate(record); err != nil {
		return nil, err
	}
	if _, exists := record.Evaluation["original_judgment"]; !exists {
		record.Evaluation["original_judgment"] = before
	}
	record.Evaluation["reevaluated_at"] = time.Now().UTC().Format(time.RFC3339)
	data, err := json.Marshal(record.Evaluation)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE account_tests SET status=$2,score=$3,result_image=$4,evaluation=$5::jsonb WHERE id=$1`, id, record.Status, record.Score, record.ResultImage, string(data))
	if err != nil {
		return nil, err
	}
	if err = insertIntelligentAudit(ctx, tx, actor, "admin.intelligent_tests.reevaluate", map[string]any{"record_id": id, "previous": before, "evaluator_version": service.IntelligentEvaluatorVersion}); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return record, nil
}

// Only a legacy anomaly or an unavailable review can be retried. Check this
// again inside the lease update so concurrent requests cannot replace a score.
const pelicanRetryEligibleSQL = `(t.evaluation#>>'{visual_judgement,state}'='unavailable'
 OR (t.evaluation#>>'{visual_judgement,state}'='anomalous'
     AND t.evaluation#>>'{visual_judgement,sampler_version}' IS NULL))`

// ClaimVisualRetry reserves a completed result without putting it back in the
// generation queue. No transaction stays open during the remote review.
func (r *intelligentTestRepository) ClaimVisualRetry(ctx context.Context, actor, id int64) (string, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	token := uuid.NewString()
	res, err := tx.ExecContext(ctx, `UPDATE account_tests t
SET lease_token=$2,lease_until=NOW()+INTERVAL '150 seconds'
WHERE t.id=$1 AND t.test_type='pelican' AND t.status IN ('completed','success')
  AND `+pelicanRetryEligibleSQL+`
  AND t.config_snapshot->>'visual_judge_enabled'='true'
  AND COALESCE(t.finished_at,t.created_at)>=NOW()-INTERVAL '24 hours'
  AND (t.lease_until IS NULL OR t.lease_until<=NOW())
  AND EXISTS (SELECT 1 FROM test_settings s WHERE s.test_type=t.test_type AND s.enabled
              AND s.config->>'visual_judge_enabled'='true')`, id, token)
	if err != nil {
		return "", err
	}
	if n, err := res.RowsAffected(); err != nil {
		return "", err
	} else if n != 1 {
		return "", infraerrors.Conflict("PELICAN_RETRY_UNAVAILABLE", "记录已过期、已评分、正在评分或视觉评分已停用，请刷新后确认")
	}
	if err := insertIntelligentAudit(ctx, tx, actor, "admin.intelligent_tests.retry_visual", map[string]any{"record_id": id}); err != nil {
		return "", err
	}
	return token, tx.Commit()
}

func (r *intelligentTestRepository) FinishVisualRetry(ctx context.Context, record *service.IntelligentTestRecord) error {
	visual, err := json.Marshal(record.Evaluation["visual_judgement"])
	if err != nil {
		return err
	}
	// Keep the first assessment for the administrator. An unavailable judge
	// must never erase an existing score or convert it into a pending result.
	res, err := r.db.ExecContext(ctx, `UPDATE account_tests t
SET evaluation=(evaluation - 'visual_retry_error')
    || jsonb_build_object('visual_retried_at',NOW(),
        'original_visual_judgement',COALESCE(evaluation->'original_visual_judgement',evaluation->'visual_judgement'))
    || CASE WHEN score IS NOT NULL AND $4::double precision IS NULL
       THEN jsonb_build_object('visual_retry_error',$3::jsonb->>'reason')
       ELSE jsonb_build_object('visual_judgement',$3::jsonb) END,
    score=COALESCE($4,score),lease_token=NULL,lease_until=NULL
WHERE id=$1 AND lease_token=$2 AND test_type='pelican' AND status IN ('completed','success')
  AND `+pelicanRetryEligibleSQL, record.ID, record.LeaseToken, string(visual), record.Score)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return service.ErrIntelligentTestNotFound
	}
	return err
}
