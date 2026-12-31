package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"entgo.io/ent/dialect"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/ent/user"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

// ActorID and request metadata come from the authenticated admin request.
type ManualRechargeInput struct {
	UserID, ActorID                                         int64
	Amount                                                  float64
	PaymentType, PaymentTradeNo, QuoteID, ClientIP, SrcHost string
	IdempotencyKey                                          string
}

// Amount and BonusAmount are USD credits. All other amounts are in the
// settlement currency. Never accept calculated values from the browser.
type ManualRechargeQuote struct {
	UserID      int64   `json:"user_id"`
	PaymentType string  `json:"payment_type"`
	Currency    string  `json:"currency"`
	BaseAmount  float64 `json:"base_amount"`
	PayBase     float64 `json:"pay_base"`
	FeeRate     float64 `json:"fee_rate"`
	FeeAmount   float64 `json:"fee_amount"`
	PayAmount   float64 `json:"pay_amount"`
	Amount      float64 `json:"amount"`
	BonusAmount float64 `json:"bonus_amount"`
	QuoteID     string  `json:"quote_id"`
}

// Expose the existing fulfillment lease decision without relying on the
// browser clock. A retry still needs to win the atomic lease acquisition.
func ManualRechargeLeaseExpired(o *dbent.PaymentOrder) bool {
	return IsManualPaymentOrder(o) && o.PaidAt != nil && o.Status == OrderStatusRecharging &&
		!o.UpdatedAt.After(time.Now().Add(-paymentFulfillmentLeaseDuration))
}

func ManualRechargeFeeAmount(o *dbent.PaymentOrder) *float64 {
	if !IsManualPaymentOrder(o) {
		return nil
	}
	fee, ok := o.ProviderSnapshot["fee_amount"].(float64)
	if !ok {
		return nil
	}
	return &fee
}

func (s *PaymentService) QuoteManualRecharge(ctx context.Context, req ManualRechargeInput) (*ManualRechargeQuote, error) {
	cfg, err := s.configService.GetPaymentConfig(ctx)
	if err != nil {
		return nil, err
	}
	q, _, err := s.manualRechargeQuote(ctx, s.entClient, req, cfg, false)
	return q, err
}

func (s *PaymentService) manualRechargeQuote(ctx context.Context, client *dbent.Client, req ManualRechargeInput, cfg *PaymentConfig, lock bool) (*ManualRechargeQuote, *dbent.User, error) {
	if req.ActorID <= 0 {
		return nil, nil, infraerrors.Forbidden("ADMIN_REQUIRED", "an authenticated administrator is required")
	}
	if !cfg.Enabled {
		return nil, nil, infraerrors.Forbidden("PAYMENT_DISABLED", "payment system is disabled")
	}
	switch req.PaymentType {
	case payment.TypeAlipay, payment.TypeWxpay, "bank_transfer":
	default:
		return nil, nil, infraerrors.BadRequest("INVALID_PAYMENT_TYPE", "unsupported manual payment method")
	}
	input := CreateOrderRequest{UserID: req.UserID, Amount: req.Amount, PaymentType: req.PaymentType, OrderType: payment.OrderTypeBalance}
	if _, err := s.validateOrderInput(ctx, input, cfg); err != nil {
		return nil, nil, err
	}
	const currency = payment.DefaultPaymentCurrency
	if err := validateCreateOrderAmountCurrency(req.Amount, currency); err != nil {
		return nil, nil, err
	}
	if math.IsNaN(cfg.RechargeFeeRate) || math.IsInf(cfg.RechargeFeeRate, 0) || cfg.RechargeFeeRate < 0 {
		return nil, nil, infraerrors.BadRequest("INVALID_FEE_RATE", "invalid recharge fee rate")
	}
	u := client.User.Query().Where(user.IDEQ(req.UserID), user.DeletedAtIsNil()).Select(user.FieldID, user.FieldEmail, user.FieldUsername, user.FieldNotes, user.FieldStatus)
	// Serialize manual credits for this user before checking the daily limit.
	if lock && paymentAuditDialect(client) == dialect.Postgres {
		u.ForUpdate()
	}
	target, err := u.Only(ctx)
	if dbent.IsNotFound(err) {
		return nil, nil, infraerrors.NotFound("USER_NOT_FOUND", "user not found")
	}
	if err != nil {
		return nil, nil, err
	}
	if target.Status != payment.EntityStatusActive {
		return nil, nil, infraerrors.Forbidden("USER_INACTIVE", "user account is disabled")
	}
	bonus := quoteRechargeBonus(cfg, req.Amount, currency)
	_, pay, err := calculateCreateOrderPayAmountForOrderType(bonus.PayBase, cfg.RechargeFeeRate, currency, payment.OrderTypeBalance, cfg.SubscriptionUSDToCNYRate)
	if err != nil {
		return nil, nil, err
	}
	if !isValidProviderAmount(pay) || !isValidProviderAmount(bonus.Credited) {
		return nil, nil, infraerrors.BadRequest("INVALID_AMOUNT", "invalid settlement or credit amount")
	}
	q := &ManualRechargeQuote{
		UserID: req.UserID, PaymentType: req.PaymentType, Currency: currency,
		BaseAmount: req.Amount, PayBase: bonus.PayBase, FeeRate: cfg.RechargeFeeRate,
		FeeAmount: decimal.NewFromFloat(pay).Sub(decimal.NewFromFloat(bonus.PayBase)).Round(2).InexactFloat64(),
		PayAmount: pay, Amount: bonus.Credited, BonusAmount: bonus.Bonus,
	}
	// A change detector, not authorization. Recompute every field at commit.
	data, err := json.Marshal([]any{req.ActorID, target.Email, q})
	if err != nil {
		return nil, nil, err
	}
	q.QuoteID = fmt.Sprintf("%x", sha256.Sum256(data))
	return q, target, nil
}

var ErrManualRechargeConflict = infraerrors.Conflict("DUPLICATE_TRADE_NO", "payment reference already exists; check the original order")

// The existing partial unique index on out_trade_no arbitrates concurrent
// submissions even across processes, users, payment methods and browser keys.
func manualOrderNumber(trade string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(trade))))
	return fmt.Sprintf("manual_%x", sum[:20])
}

// Share the same short transaction lock with the online PAID transition.
// A callback arriving after a manual credit must not credit the receipt again.
func lockPaymentReference(ctx context.Context, tx *dbent.Tx, number string) error {
	if paymentAuditDialect(tx.Client()) != dialect.Postgres {
		return nil
	}
	_, err := tx.Client().ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))", number)
	return err
}

func (s *PaymentService) CreateManualRecharge(ctx context.Context, req ManualRechargeInput) (*dbent.PaymentOrder, error) {
	trade := strings.TrimSpace(req.PaymentTradeNo)
	if utf8.RuneCountInString(trade) > 128 || strings.IndexFunc(trade, func(r rune) bool { return !unicode.IsPrint(r) || unicode.IsSpace(r) }) >= 0 {
		return nil, infraerrors.BadRequest("INVALID_TRADE_NO", "use up to 128 characters without whitespace for the optional reference")
	}
	number := manualOrderNumber(trade)
	if trade == "" {
		// No external reference exists. Keep the payment field empty, and
		// derive a separate local number for each admin submission. This also
		// protects retries after the HTTP idempotency record expires.
		key, err := NormalizeIdempotencyKey(req.IdempotencyKey)
		if err != nil {
			return nil, err
		}
		if key == "" {
			return nil, ErrIdempotencyKeyRequired
		}
		number = "MD-" + strings.ToUpper(HashIdempotencyKey(fmt.Sprintf("%d:%s", req.ActorID, key))[:32])
	}
	cfg, err := s.configService.GetPaymentConfig(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	q, target, err := s.manualRechargeQuote(ctx, tx.Client(), req, cfg, true)
	if err != nil {
		return nil, err
	}
	if q.QuoteID != req.QuoteID {
		return nil, infraerrors.Conflict("QUOTE_CHANGED", "recheck the recipient, fee and credit before confirming")
	}
	if err := lockPaymentReference(ctx, tx, number); err != nil {
		return nil, err
	}
	ref := paymentorder.OutTradeNoEQ(number)
	if trade != "" {
		ref = paymentorder.Or(ref, paymentorder.PaymentTradeNoEqualFold(trade), paymentorder.OutTradeNoEqualFold(trade))
	}
	existing, err := tx.PaymentOrder.Query().Where(ref).First(ctx)
	if err != nil && !dbent.IsNotFound(err) {
		return nil, err
	}
	if existing != nil {
		if trade == "" {
			if !IsManualPaymentOrder(existing) || existing.UserID != q.UserID || existing.ProviderSnapshot["quote_id"] != q.QuoteID {
				return nil, ErrIdempotencyKeyConflict
			}
			return existing.Unwrap(), nil
		}
		return nil, ErrManualRechargeConflict
	}
	if err := s.checkDailyLimit(ctx, tx, req.UserID, q.PayBase, cfg.DailyLimit); err != nil {
		return nil, err
	}
	now := time.Now()
	b := tx.PaymentOrder.Create().
		SetUserID(target.ID).SetUserEmail(target.Email).SetUserName(target.Username).SetNillableUserNotes(psNilIfEmpty(target.Notes)).
		SetAmount(q.Amount).SetPayAmount(q.PayAmount).SetFeeRate(q.FeeRate).SetBonusAmount(q.BonusAmount).
		SetRechargeCode("").SetOutTradeNo(number).SetPaymentType(q.PaymentType).SetPaymentTradeNo(trade).
		SetProviderKey(ManualPaymentProviderKey).SetProviderSnapshot(map[string]any{
		"schema_version": 2, "provider_key": ManualPaymentProviderKey, "currency": q.Currency,
		"base_amount": q.BaseAmount, "pay_base": q.PayBase, "fee_amount": q.FeeAmount, "quote_id": q.QuoteID,
	}).
		SetOrderType(payment.OrderTypeBalance).SetStatus(OrderStatusPaid).SetPaidAt(now).SetExpiresAt(now).
		SetClientIP(req.ClientIP).SetSrcHost(req.SrcHost)
	order, err := savePaymentOrder(ctx, tx, b, cfg)
	if err != nil {
		if dbent.IsConstraintError(err) && strings.Contains(err.Error(), "out_trade_no") {
			return nil, ErrManualRechargeConflict
		}
		return nil, err
	}
	detail, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	if err = tx.PaymentAuditLog.Create().SetOrderID(strconv.FormatInt(order.ID, 10)).SetAction("MANUAL_RECHARGE").
		SetOperator("admin:" + strconv.FormatInt(req.ActorID, 10)).SetDetail(string(detail)).Exec(ctx); err != nil {
		return nil, fmt.Errorf("audit manual payment: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit manual payment: %w", err)
	}

	// A committed receipt is never recreated. Keep the PAID/FAILED record
	// visible for reconciliation even if the browser disconnects or credit fails.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := s.ExecuteBalanceFulfillment(finish, order.ID); err != nil {
		slog.Error("manual payment needs fulfillment review", "orderID", order.ID, "error", err)
	}
	current, err := s.entClient.PaymentOrder.Get(finish, order.ID)
	if err != nil {
		return order.Unwrap(), nil
	}
	return current, nil
}
