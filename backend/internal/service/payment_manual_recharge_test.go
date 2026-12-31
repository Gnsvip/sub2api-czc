//go:build unit

package service

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func manualPaymentFixture(t *testing.T) (*PaymentService, ManualRechargeInput, map[string]string, *paymentFulfillmentRedeemRepo, *float64) {
	t.Helper()
	ctx := context.Background()
	db := newPaymentConfigServiceTestClient(t)
	ensurePaymentAuditOrderActionUniqueIndex(t, ctx, db)
	u, err := db.User.Create().SetUsername("manual-recipient").SetEmail("manual@example.test").SetPasswordHash("test").SetStatus(payment.EntityStatusActive).Save(ctx)
	require.NoError(t, err)
	settings := map[string]string{
		SettingPaymentEnabled: "true", SettingBalanceRechargeMult: "2", SettingRechargeFeeRate: "1.5",
		SettingRechargeBonusTiers: `[{"min_amount":100,"bonus_percent":10}]`,
	}
	repo := &paymentFulfillmentRedeemRepo{}
	users := &mockUserRepo{getByIDUser: &User{ID: u.ID, Email: u.Email}}
	var credited float64
	users.updateBalanceFn = func(_ context.Context, id int64, value float64) error {
		require.Equal(t, u.ID, id)
		credited += value
		return nil
	}
	svc := &PaymentService{entClient: db, userRepo: users, configService: &PaymentConfigService{
		entClient: db, settingRepo: &paymentConfigSettingRepoStub{values: settings},
	}, redeemService: NewRedeemService(repo, users, nil, nil, nil, db, nil, nil)}
	req := ManualRechargeInput{ActorID: 93, UserID: u.ID, PaymentType: payment.TypeAlipay, PaymentTradeNo: " Receipt-123 ", Amount: 100, ClientIP: "127.0.0.1", SrcHost: "example.test"}
	return svc, req, settings, repo, &credited
}

func TestManualRechargeOrderCreditAndReporting(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		method, mode                    string
		amount, pay, fee, credit, bonus float64
	}{
		{payment.TypeAlipay, RechargeBonusModeBonus, 100, 101.50, 1.50, 220, 20},
		{payment.TypeWxpay, RechargeBonusModeDiscount, 100, 91.35, 1.35, 200, 20},
		{"bank_transfer", RechargeBonusModeBonus, 10.01, 10.17, 0.16, 20.02, 0},
	} {
		t.Run(tc.method, func(t *testing.T) {
			svc, req, settings, repo, credited := manualPaymentFixture(t)
			settings[SettingRechargeBonusMode] = tc.mode
			req.PaymentType, req.Amount = tc.method, tc.amount
			q, err := svc.QuoteManualRecharge(ctx, req)
			require.NoError(t, err)
			require.Zero(t, svc.entClient.PaymentOrder.Query().CountX(ctx))
			require.Equal(t, tc.pay, q.PayAmount)
			require.Equal(t, tc.fee, q.FeeAmount)
			require.Equal(t, tc.credit, q.Amount)
			require.Equal(t, tc.bonus, q.BonusAmount)
			req.QuoteID = q.QuoteID
			order, err := svc.CreateManualRecharge(ctx, req)
			require.NoError(t, err)
			require.True(t, IsManualPaymentOrder(order))
			require.Nil(t, order.ProviderInstanceID)
			require.NotNil(t, order.CompletedAt)
			require.NotNil(t, order.PaidAt)
			require.Equal(t, OrderStatusCompleted, order.Status)
			require.Equal(t, tc.method, order.PaymentType)
			require.Equal(t, "Receipt-123", order.PaymentTradeNo)
			require.Equal(t, tc.fee, *ManualRechargeFeeAmount(order))
			require.InDelta(t, tc.credit-tc.bonus, affiliateRebateBaseAmount(order), 1e-8)
			require.Equal(t, tc.credit, *credited)
			require.NoError(t, svc.ExecuteBalanceFulfillment(ctx, order.ID))
			require.Len(t, repo.useCalls, 1)
			require.Equal(t, tc.credit, *credited)
			audit := svc.entClient.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(order.ID, 10)), paymentauditlog.ActionEQ("MANUAL_RECHARGE")).OnlyX(ctx)
			require.Equal(t, "admin:93", audit.Operator)
			orders, total, err := svc.AdminListOrders(ctx, 0, OrderListParams{Keyword: "receipt-123"})
			require.NoError(t, err)
			require.Equal(t, 1, total)
			require.Equal(t, order.ID, orders[0].ID)
			_, total, err = svc.GetUserOrders(ctx, req.UserID, OrderListParams{PaymentType: tc.method})
			require.NoError(t, err)
			require.Equal(t, 1, total)
			_, err = svc.GetOrder(ctx, order.ID, req.UserID+1)
			require.Error(t, err)
			stats, err := svc.GetDashboardStats(ctx, 30)
			require.NoError(t, err)
			require.Equal(t, 1, stats.TotalCount)
			require.Equal(t, tc.pay, stats.TotalAmount["CNY"])
			req.PaymentTradeNo = "receipt-123"
			_, err = svc.CreateManualRecharge(ctx, req)
			require.Equal(t, "DUPLICATE_TRADE_NO", infraerrors.Reason(err))
			require.Equal(t, 1, svc.entClient.PaymentOrder.Query().CountX(ctx))
			require.Len(t, repo.useCalls, 1)
		})
	}
}

func TestManualRechargeValidatesRecipientSettingsAndQuote(t *testing.T) {
	ctx := context.Background()
	svc, req, settings, _, credited := manualPaymentFixture(t)
	q, err := svc.QuoteManualRecharge(ctx, req)
	require.NoError(t, err)
	req.QuoteID = q.QuoteID
	reject := func(bad ManualRechargeInput, reason string) {
		t.Helper()
		_, err := svc.CreateManualRecharge(ctx, bad)
		require.Error(t, err)
		require.Equal(t, reason, infraerrors.Reason(err))
	}
	for _, amount := range []float64{0, -1, 1.001, math.NaN(), math.Inf(1)} {
		bad := req
		bad.Amount = amount
		reject(bad, "INVALID_AMOUNT")
	}
	for _, trade := range []string{"a b", "a\nb", strings.Repeat("1", 129), "x\u200by"} {
		bad := req
		bad.PaymentTradeNo = trade
		reject(bad, "INVALID_TRADE_NO")
	}
	bad := req
	bad.ActorID = 0
	reject(bad, "ADMIN_REQUIRED")
	bad = req
	bad.PaymentType = payment.TypeStripe
	reject(bad, "INVALID_PAYMENT_TYPE")
	bad = req
	bad.UserID += 100
	reject(bad, "USER_NOT_FOUND")
	bad = req
	bad.Amount = 200
	reject(bad, "QUOTE_CHANGED")
	settings[SettingPaymentEnabled] = "false"
	reject(req, "PAYMENT_DISABLED")
	settings[SettingPaymentEnabled] = "true"
	settings[SettingBalancePayDisabled] = "true"
	reject(req, "BALANCE_PAYMENT_DISABLED")
	settings[SettingBalancePayDisabled] = "false"
	settings[SettingMaxRechargeAmount] = "99"
	reject(req, "INVALID_AMOUNT")
	delete(settings, SettingMaxRechargeAmount)
	settings[SettingDailyRechargeLimit] = "99"
	reject(req, "DAILY_LIMIT_EXCEEDED")
	delete(settings, SettingDailyRechargeLimit)
	settings[SettingRechargeFeeRate] = "2"
	reject(req, "QUOTE_CHANGED")
	svc.entClient.User.UpdateOneID(req.UserID).SetStatus("disabled").ExecX(ctx)
	reject(req, "USER_INACTIVE")
	require.Zero(t, *credited)
	require.Zero(t, svc.entClient.PaymentOrder.Query().CountX(ctx))
}

func TestManualRechargeWithoutExternalReceipt(t *testing.T) {
	ctx := context.Background()
	svc, req, _, repo, credited := manualPaymentFixture(t)
	req.PaymentType = "bank_transfer"
	req.PaymentTradeNo = "  "
	q, err := svc.QuoteManualRecharge(ctx, req)
	require.NoError(t, err)
	req.QuoteID = q.QuoteID
	_, err = svc.CreateManualRecharge(ctx, req)
	require.ErrorIs(t, err, ErrIdempotencyKeyRequired)
	req.IdempotencyKey = "separate-offline-payment-1"
	first, err := svc.CreateManualRecharge(ctx, req)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(first.OutTradeNo, "MD-"))
	require.Empty(t, first.PaymentTradeNo)
	require.Equal(t, OrderStatusCompleted, first.Status)
	replay, err := svc.CreateManualRecharge(ctx, req)
	require.NoError(t, err)
	require.Equal(t, first.ID, replay.ID)
	require.Equal(t, q.Amount, *credited)
	require.Len(t, repo.useCalls, 1)
	altered := req
	altered.Amount++
	changed, err := svc.QuoteManualRecharge(ctx, altered)
	require.NoError(t, err)
	altered.QuoteID = changed.QuoteID
	_, err = svc.CreateManualRecharge(ctx, altered)
	require.ErrorIs(t, err, ErrIdempotencyKeyConflict)
	req.IdempotencyKey = "separate-offline-payment-2"
	second, err := svc.CreateManualRecharge(ctx, req)
	require.NoError(t, err)
	require.NotEqual(t, first.OutTradeNo, second.OutTradeNo)
	require.Len(t, repo.useCalls, 2)
	require.Equal(t, 2*q.Amount, *credited)
}

func TestManualRechargeAndDelayedGatewayShareReceipt(t *testing.T) {
	ctx := context.Background()
	svc, req, _, repo, credited := manualPaymentFixture(t)
	online := svc.entClient.PaymentOrder.Create().SetUserID(req.UserID).SetUserName("test").SetUserEmail("test@example.test").
		SetPaymentType(payment.TypeAlipay).SetOrderType(payment.OrderTypeBalance).SetStatus(OrderStatusPending).
		SetOutTradeNo("online-123").SetPaymentTradeNo("Known-456").SetPayAmount(101.5).SetAmount(220).
		SetExpiresAt(time.Now().Add(time.Hour)).SetClientIP("127.0.0.1").SetSrcHost("test").SetRechargeCode("PAY-ONLINE").SaveX(ctx)
	q, err := svc.QuoteManualRecharge(ctx, req)
	require.NoError(t, err)
	req.QuoteID = q.QuoteID
	for _, trade := range []string{"known-456", "online-123"} {
		bad := req
		bad.PaymentTradeNo = trade
		_, err = svc.CreateManualRecharge(ctx, bad)
		require.Equal(t, "DUPLICATE_TRADE_NO", infraerrors.Reason(err))
	}
	_, err = svc.CreateManualRecharge(ctx, req)
	require.NoError(t, err)
	err = svc.toPaid(ctx, online, "RECEIPT-123", online.PayAmount, payment.TypeAlipay)
	require.Error(t, err)
	conflict := svc.entClient.PaymentOrder.GetX(ctx, online.ID)
	require.Equal(t, OrderStatusFailed, conflict.Status)
	require.Nil(t, conflict.PaidAt)
	require.Error(t, svc.RetryFulfillment(ctx, online.ID))
	require.ErrorIs(t, svc.ExecuteBalanceFulfillment(ctx, online.ID), ErrManualRechargeConflict)
	require.ErrorIs(t, svc.toPaid(ctx, online, "receipt-123", online.PayAmount, payment.TypeAlipay), ErrManualRechargeConflict)
	require.Equal(t, 1, svc.entClient.PaymentAuditLog.Query().Where(paymentauditlog.ActionEQ("MANUAL_RECHARGE_CONFLICT")).CountX(ctx))
	stats, err := svc.GetDashboardStats(ctx, 30)
	require.NoError(t, err)
	require.Equal(t, 1, stats.TotalCount)
	require.Zero(t, stats.PendingOrders)
	require.Equal(t, 220.0, *credited)
	require.Len(t, repo.useCalls, 1)
}

type manualFailingCodeStore struct{ *paymentFulfillmentRedeemRepo }

func (*manualFailingCodeStore) Create(context.Context, *RedeemCode) error {
	return errors.New("store unavailable")
}

func TestManualRechargePreservesSettledTradeNumber(t *testing.T) {
	ctx := context.Background()
	svc, req, _, _, _ := manualPaymentFixture(t)
	paid := time.Now()
	online := svc.entClient.PaymentOrder.Create().SetUserID(req.UserID).SetUserName("test").SetUserEmail("test@example.test").
		SetPaymentType(payment.TypeAlipay).SetOrderType(payment.OrderTypeBalance).SetStatus(OrderStatusCompleted).
		SetOutTradeNo("online-123").SetPaymentTradeNo("Receipt-123").SetPayAmount(101.5).SetAmount(220).
		SetExpiresAt(paid).SetPaidAt(paid).SetCompletedAt(paid).SetClientIP("127.0.0.1").SetSrcHost("test").SetRechargeCode("PAY-ONLINE").SaveX(ctx)
	require.NoError(t, svc.persistPendingPaymentDetails(ctx, online.ID, &payment.CreatePaymentResponse{TradeNo: "online-123"}, &payment.InstanceSelection{}))
	require.Equal(t, "Receipt-123", svc.entClient.PaymentOrder.GetX(ctx, online.ID).PaymentTradeNo)
	q, err := svc.QuoteManualRecharge(ctx, req)
	require.NoError(t, err)
	req.QuoteID = q.QuoteID
	_, err = svc.CreateManualRecharge(ctx, req)
	require.Equal(t, "DUPLICATE_TRADE_NO", infraerrors.Reason(err))
}

func TestManualRechargeRetryOriginalOrder(t *testing.T) {
	ctx := context.Background()
	svc, req, _, repo, credited := manualPaymentFixture(t)
	q, err := svc.QuoteManualRecharge(ctx, req)
	require.NoError(t, err)
	req.QuoteID = q.QuoteID
	svc.redeemService.redeemRepo = &manualFailingCodeStore{repo}
	order, err := svc.CreateManualRecharge(ctx, req)
	require.NoError(t, err)
	require.Equal(t, OrderStatusFailed, order.Status)
	require.Zero(t, *credited)
	_, err = svc.CreateManualRecharge(ctx, req)
	require.Equal(t, "DUPLICATE_TRADE_NO", infraerrors.Reason(err))
	svc.redeemService.redeemRepo = repo
	order.Status = OrderStatusRecharging
	order.UpdatedAt = time.Now()
	require.False(t, ManualRechargeLeaseExpired(order))
	order.UpdatedAt = order.UpdatedAt.Add(-paymentFulfillmentLeaseDuration)
	require.True(t, ManualRechargeLeaseExpired(order))
	require.NoError(t, svc.RetryFulfillment(ctx, order.ID))
	require.Equal(t, OrderStatusCompleted, svc.entClient.PaymentOrder.GetX(ctx, order.ID).Status)
	require.Len(t, repo.useCalls, 1)
	require.Equal(t, q.Amount, *credited)
}
