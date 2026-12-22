package service

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Orders created before the feature and orders created with this name need no extra row.
// Never resolve their names against the current payment settings.
const originalOrderContent = "模型服务"

func validateOrderContent(raw string) (string, error) {
	content := strings.TrimSpace(raw)
	if content == "" || utf8.RuneCountInString(content) > 40 || strings.IndexFunc(content, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
	}) >= 0 {
		return "", infraerrors.BadRequest("INVALID_ORDER_CONTENT", "Order content must contain 1–40 visible characters on one line")
	}
	return content, nil
}

func defaultOrderContent(raw string) string {
	content, err := validateOrderContent(raw)
	if err != nil {
		return originalOrderContent
	}
	return content
}

// OrderContents batches only the orders already authorized by GetOrder or the list query.
func (s *PaymentService) OrderContents(ctx context.Context, orders ...*dbent.PaymentOrder) (map[int64]string, error) {
	ids := make([]int64, 0, len(orders))
	for _, order := range orders {
		if order != nil {
			ids = append(ids, order.ID)
		}
	}
	return loadOrderContents(ctx, s.entClient, ids)
}

func loadOrderContents(ctx context.Context, client *dbent.Client, ids []int64) (map[int64]string, error) {
	names := make(map[int64]string, len(ids))
	if len(ids) == 0 {
		return names, nil
	}
	for _, id := range ids {
		names[id] = originalOrderContent
	}
	rows, err := client.QueryContext(ctx, "SELECT order_id, content FROM payment_order_contents WHERE order_id = ANY($1)", pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var content string
		if err := rows.Scan(&id, &content); err != nil {
			return nil, err
		}
		names[id] = content
	}
	return names, rows.Err()
}

// UpdateOrderContent serializes edits, including the first edit of a legacy order.
// The name and its audit entry must commit together. Payment amounts and status never change.
func (s *PaymentService) UpdateOrderContent(ctx context.Context, id, adminID int64, expected, raw string) (string, error) {
	content, err := validateOrderContent(raw)
	if err != nil {
		return "", err
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.PaymentOrder.Query().Where(paymentorder.IDEQ(id)).ForUpdate().OnlyID(ctx); err != nil {
		if dbent.IsNotFound(err) {
			return "", infraerrors.NotFound("NOT_FOUND", "order not found")
		}
		return "", err
	}
	client := tx.Client()
	names, err := loadOrderContents(ctx, client, []int64{id})
	if err != nil {
		return "", err
	}
	before := names[id]
	if before == content {
		return content, nil
	}
	if expected != before {
		return "", infraerrors.Conflict("ORDER_CONTENT_CHANGED", "Order content has changed. Refresh and try again")
	}
	_, err = client.ExecContext(ctx, `INSERT INTO payment_order_contents (order_id, content) VALUES ($1, $2)
		ON CONFLICT (order_id) DO UPDATE SET content = EXCLUDED.content`, id, content)
	if err != nil {
		return "", err
	}
	// The audit table has a unique constraint on (order_id, action).
	detail, err := json.Marshal(map[string]string{"before": before, "after": content})
	if err != nil {
		return "", err
	}
	err = tx.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(id, 10)).
		SetAction("ORDER_CONTENT_" + uuid.NewString()).
		SetOperator("admin:" + strconv.FormatInt(adminID, 10)).
		SetDetail(string(detail)).Exec(ctx)
	if err != nil {
		return "", err
	}
	return content, tx.Commit()
}
