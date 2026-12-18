package service

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

const minInvoiceFen = 50000

var (
	errInvoiceDisabled     = infraerrors.Forbidden("INVOICE_DISABLED", "Invoice requests are disabled")
	errInvoiceInvalid      = infraerrors.BadRequest("INVOICE_INVALID", "Check the invoice details")
	errInvoiceInsufficient = infraerrors.Conflict("INVOICE_INSUFFICIENT", "Insufficient invoice balance")
	errInvoiceChanged      = infraerrors.Conflict("INVOICE_CHANGED", "The invoice request has changed. Refresh and try again")
	invoiceTaxID           = regexp.MustCompile("^[A-Z0-9]{15,32}$")
)

type InvoiceBalance struct {
	Enabled      bool  `json:"enabled"`
	PaidFen      int64 `json:"paid_fen"`
	ReservedFen  int64 `json:"reserved_fen"`
	AvailableFen int64 `json:"available_fen"`
	MinimumFen   int64 `json:"minimum_fen"`
}

type InvoiceDetails struct {
	AmountFen   int64  `json:"amount_fen"`
	Email       string `json:"email"`
	BuyerType   string `json:"buyer_type"`
	InvoiceType string `json:"invoice_type"`
	Title       string `json:"title"`
	TaxID       string `json:"tax_id"`
	Remark      string `json:"remark"`
}

type InvoiceRequest struct {
	InvoiceDetails
	RequestID string `json:"request_id"`
}

type InvoiceRecord struct {
	InvoiceDetails
	FeeFen     int64      `json:"fee_fen"`
	ID         int64      `json:"id"`
	UserID     int64      `json:"user_id"`
	Status     string     `json:"status"`
	Reply      string     `json:"reply"`
	CreatedAt  time.Time  `json:"created_at"`
	ReviewedAt *time.Time `json:"reviewed_at,omitempty"`
}

type InvoicePage struct {
	Items   []InvoiceRecord `json:"items"`
	HasMore bool            `json:"has_more"`
}

func (r *InvoiceRequest) validate() error {
	r.Title = strings.TrimSpace(r.Title)
	r.Email = strings.TrimSpace(r.Email)
	r.TaxID = strings.ToUpper(strings.TrimSpace(r.TaxID))
	r.Remark = strings.TrimSpace(r.Remark)
	if r.AmountFen < minInvoiceFen {
		return infraerrors.BadRequest("INVOICE_MINIMUM", "Each invoice must be at least CNY 500")
	}
	address, err := mail.ParseAddress(r.Email)
	if err != nil || address.Address != r.Email || len(r.Email) > 254 || strings.ContainsAny(r.Email, "\r\n\x00") ||
		r.Title == "" || strings.ContainsAny(r.Title, "\r\n\x00") || utf8.RuneCountInString(r.Title) > 150 ||
		strings.ContainsRune(r.Remark, 0) || utf8.RuneCountInString(r.Remark) > 300 || len(r.RequestID) != 36 && len(r.RequestID) != 32 || uuid.Validate(r.RequestID) != nil {
		return errInvoiceInvalid
	}
	switch r.BuyerType {
	case "personal":
		if r.InvoiceType != "ordinary" || r.TaxID != "" {
			return errInvoiceInvalid
		}
	case "company":
		if (r.InvoiceType != "ordinary" && r.InvoiceType != "special") || !invoiceTaxID.MatchString(r.TaxID) {
			return errInvoiceInvalid
		}
	default:
		return errInvoiceInvalid
	}
	return nil
}

// Ent exposes QueryContext but not QueryRowContext.
func invoiceRow(ctx context.Context, client *dbent.Client, query string, args []any, dest ...any) error {
	rows, err := client.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	if err = rows.Scan(dest...); err != nil {
		return err
	}
	return rows.Close()
}

func requireInvoicesEnabled(ctx context.Context, client *dbent.Client) error {
	// A concurrent settings change must wait for a submission already in progress.
	var enabled bool
	err := invoiceRow(ctx, client, "SELECT value = 'true' FROM settings WHERE key = $1 FOR SHARE", []any{SettingInvoiceEnabled}, &enabled)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !enabled) {
		return errInvoiceDisabled
	}
	return err
}

func (s *PaymentService) GetInvoiceBalance(ctx context.Context, userID int64) (*InvoiceBalance, error) {
	if err := requireInvoicesEnabled(ctx, s.entClient); err != nil {
		if errors.Is(err, errInvoiceDisabled) {
			return &InvoiceBalance{}, nil
		}
		return nil, err
	}
	return invoiceBalance(ctx, s.entClient, userID, false)
}

func invoiceBalance(ctx context.Context, client *dbent.Client, userID int64, lock bool) (*InvoiceBalance, error) {
	// Source money is pay_amount, not credited balance or API usage. Partial refunds
	// use the same proportional gateway conversion as calculateGatewayRefundAmount.
	orders := `SELECT status, amount, pay_amount, refund_amount FROM payment_orders
  WHERE user_id=$1 AND status IN ('COMPLETED','PARTIALLY_REFUNDED') AND pay_amount>0
    AND COALESCE(NULLIF(UPPER(TRIM(provider_snapshot->>'currency')), ''), 'CNY')='CNY'`
	if lock {
		orders += " FOR SHARE"
	}
	query := `SELECT COALESCE(SUM(CASE
  WHEN status='COMPLETED' THEN ROUND(pay_amount*100)
  WHEN amount<=0 OR refund_amount<=0 OR amount-refund_amount<=0.01 THEN 0
  ELSE ROUND(pay_amount*100)-ROUND(pay_amount*refund_amount*100/amount)
 END),0)::bigint,
 (SELECT COALESCE(SUM(amount_fen),0)::bigint FROM payment_invoices
   WHERE user_id=$1 AND status IN ('pending','issued'))
 FROM (` + orders + `) AS paid`
	balance := &InvoiceBalance{Enabled: true, MinimumFen: minInvoiceFen}
	if err := invoiceRow(ctx, client, query, []any{userID}, &balance.PaidFen, &balance.ReservedFen); err != nil {
		return nil, err
	}
	if balance.PaidFen > balance.ReservedFen {
		balance.AvailableFen = balance.PaidFen - balance.ReservedFen
	}
	return balance, nil
}

// Serialize reservations per user across all app instances. Use a separate
// statement so READ COMMITTED sees the preceding transaction's reservation.
func lockInvoiceUser(ctx context.Context, client *dbent.Client, userID int64) error {
	_, err := client.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('payment_invoice:' || $1::text, 0))", userID)
	return err
}

func (s *PaymentService) ApplyInvoice(ctx context.Context, userID int64, req InvoiceRequest) error {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	client := tx.Client()
	if err = requireInvoicesEnabled(ctx, client); err != nil {
		return err
	}
	if err = req.validate(); err != nil {
		return err
	}
	if err = lockInvoiceUser(ctx, client, userID); err != nil {
		return err
	}

	// Replaying a submission after a lost response must not reserve money twice.
	var previous InvoiceDetails
	err = invoiceRow(ctx, client, `SELECT amount_fen,email,buyer_type,invoice_type,title,tax_id,remark
  FROM payment_invoices WHERE user_id=$1 AND request_id=$2`, []any{userID, req.RequestID},
		&previous.AmountFen, &previous.Email, &previous.BuyerType, &previous.InvoiceType, &previous.Title, &previous.TaxID, &previous.Remark)
	if err == nil {
		if previous != req.InvoiceDetails {
			return errInvoiceChanged
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	balance, err := invoiceBalance(ctx, client, userID, true)
	if err != nil {
		return err
	}
	if req.AmountFen > balance.AvailableFen {
		return errInvoiceInsufficient
	}
	_, err = client.ExecContext(ctx, `INSERT INTO payment_invoices
  (user_id,request_id,amount_fen,email,buyer_type,invoice_type,title,tax_id,remark)
  VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, userID, req.RequestID, req.AmountFen, req.Email, req.BuyerType, req.InvoiceType, req.Title, req.TaxID, req.Remark)
	if err != nil {
		return err
	}
	return tx.Commit()
}

type InvoiceTitle struct {
	BuyerType string `json:"buyer_type"`
	Title     string `json:"title"`
	TaxID     string `json:"tax_id"`
}

// MyInvoiceTitles keeps each buyer's most recently submitted tax ID for a title.
// Exclude rejected requests so a correction is not overwritten by a rejected typo.
func (s *PaymentService) MyInvoiceTitles(ctx context.Context, userID int64) ([]InvoiceTitle, error) {
	if err := requireInvoicesEnabled(ctx, s.entClient); err != nil {
		return nil, err
	}
	rows, err := s.entClient.QueryContext(ctx, `
		SELECT buyer_type, title, tax_id FROM (
			SELECT DISTINCT ON (buyer_type, title) buyer_type, title, tax_id, id
			FROM payment_invoices
			WHERE user_id = $1 AND status IN ('pending', 'issued')
			ORDER BY buyer_type, title, id DESC
		) AS latest
		ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	titles := []InvoiceTitle{}
	for rows.Next() {
		var item InvoiceTitle
		if err := rows.Scan(&item.BuyerType, &item.Title, &item.TaxID); err != nil {
			return nil, err
		}
		titles = append(titles, item)
	}
	return titles, rows.Err()
}

func (s *PaymentService) MyInvoices(ctx context.Context, userID int64, page, size int) (*InvoicePage, error) {
	if err := requireInvoicesEnabled(ctx, s.entClient); err != nil {
		return nil, err
	}
	return s.listInvoices(ctx, "WHERE user_id=$1", []any{userID}, page, size)
}

func (s *PaymentService) AdminInvoices(ctx context.Context, status string, page, size int) (*InvoicePage, error) {
	switch status {
	case "":
		return s.listInvoices(ctx, "", nil, page, size)
	case "pending", "issued", "rejected":
		return s.listInvoices(ctx, "WHERE status=$1", []any{status}, page, size)
	default:
		return nil, errInvoiceInvalid
	}
}

func (s *PaymentService) listInvoices(ctx context.Context, filter string, args []any, page, size int) (*InvoicePage, error) {
	query := `SELECT id,user_id,amount_fen,fee_fen,email,buyer_type,invoice_type,title,tax_id,remark,status,reply,created_at,reviewed_at
 FROM payment_invoices ` + filter + " ORDER BY id DESC"
	if len(args) == 0 {
		query += " LIMIT $1 OFFSET $2"
	} else {
		query += " LIMIT $2 OFFSET $3"
	}
	rows, err := s.entClient.QueryContext(ctx, query, append(args, size+1, (page-1)*size)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := &InvoicePage{Items: []InvoiceRecord{}}
	for rows.Next() {
		if len(result.Items) == size {
			result.HasMore = true
			break
		}
		var item InvoiceRecord
		if err = rows.Scan(&item.ID, &item.UserID, &item.AmountFen, &item.FeeFen, &item.Email, &item.BuyerType, &item.InvoiceType,
			&item.Title, &item.TaxID, &item.Remark, &item.Status, &item.Reply, &item.CreatedAt, &item.ReviewedAt); err != nil {
			return nil, err
		}
		result.Items = append(result.Items, item)
	}
	return result, rows.Err()
}

// Review remains available to administrators when user submissions are hidden.
func (s *PaymentService) ReviewInvoice(ctx context.Context, id int64, status, reply string) error {
	reply = strings.TrimSpace(reply)
	if (status != "issued" && status != "rejected") || (status == "rejected" && reply == "") ||
		utf8.RuneCountInString(reply) > 300 || strings.ContainsRune(reply, 0) {
		return errInvoiceInvalid
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	client := tx.Client()
	var userID int64
	err = invoiceRow(ctx, client, "SELECT user_id FROM payment_invoices WHERE id=$1 AND status='pending' FOR UPDATE", []any{id}, &userID)
	if errors.Is(err, sql.ErrNoRows) {
		return errInvoiceChanged
	}
	if err != nil {
		return err
	}
	if err = lockInvoiceUser(ctx, client, userID); err != nil {
		return err
	}
	if status == "issued" {
		// A refund may have reduced the net amount after the initial request.
		balance, err := invoiceBalance(ctx, client, userID, true)
		if err != nil {
			return err
		}
		if balance.ReservedFen > balance.PaidFen {
			return errInvoiceInsufficient
		}
	}
	_, err = client.ExecContext(ctx, `UPDATE payment_invoices SET status=$2,reply=$3,reviewed_at=NOW() WHERE id=$1 AND status='pending'`, id, status, reply)
	if err != nil {
		return err
	}
	return tx.Commit()
}
