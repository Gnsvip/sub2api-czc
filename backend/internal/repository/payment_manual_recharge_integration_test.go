//go:build integration

package repository

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestManualRechargeConcurrentReceiptCreditsOnce(t *testing.T) {
	// Fulfillment commits several independent transactions. Use a freshly
	// migrated database so these writes and site settings stay local to this test.
	db, name := newUnifiedRiskIntegrationDatabase(t, integrationDB)
	t.Cleanup(func() { dropUnifiedRiskIntegrationDatabase(t, integrationDB, db, name) })
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	settings := NewSettingRepository(client)
	require.NoError(t, settings.SetMultiple(ctx, map[string]string{
		service.SettingPaymentEnabled:      "true",
		service.SettingInvoiceEnabled:      "true",
		service.SettingBalanceRechargeMult: "0.2",
		service.SettingRechargeFeeRate:     "2",
		service.SettingRechargeBonusMode:   service.RechargeBonusModeBonus,
		service.SettingRechargeBonusTiers:  `[{"min_amount":100,"bonus_percent":10}]`,
		service.SettingOrderContent:        "测试充值",
	}))
	users := NewUserRepository(client, db)
	codes := NewRedeemCodeRepository(client)
	redeem := service.NewRedeemService(codes, users, nil, NewRedeemCache(testRedis(t)), nil, client, nil, nil)
	cfg := service.NewPaymentConfigService(client, settings, nil)
	svc := service.NewPaymentService(client, payment.NewRegistry(), nil, redeem, nil, cfg, users, nil, nil)
	admin := mustCreateUser(t, client, &service.User{Role: service.RoleAdmin, Email: "admin@example.com"})
	first := mustCreateUser(t, client, &service.User{Email: "first@example.com"})
	second := mustCreateUser(t, client, &service.User{Email: "second@example.com"})

	// Different recipients and methods exercise the receipt lock across user
	// rows. Each request is also sent twice, as with a double submit.
	inputs := []service.ManualRechargeInput{
		{ActorID: admin.ID, UserID: first.ID, PaymentType: payment.TypeAlipay, PaymentTradeNo: "Receipt-123", Amount: 100},
		{ActorID: admin.ID, UserID: second.ID, PaymentType: payment.TypeWxpay, PaymentTradeNo: "receipt-123", Amount: 100},
	}
	for i := range inputs {
		inputs[i].ClientIP, inputs[i].SrcHost = "127.0.0.1", "example.com"
		q, err := svc.QuoteManualRecharge(ctx, inputs[i])
		require.NoError(t, err)
		require.Equal(t, 102.0, q.PayAmount)
		require.Equal(t, 2.0, q.FeeAmount)
		require.Equal(t, 2.0, q.BonusAmount)
		require.Equal(t, 22.0, q.Amount)
		inputs[i].QuoteID = q.QuoteID
	}
	var results [4]*dbent.PaymentOrder
	var errs [4]error
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			results[index], errs[index] = svc.CreateManualRecharge(ctx, inputs[index%len(inputs)])
		}(i)
	}
	close(start)
	wg.Wait()
	var winner *dbent.PaymentOrder
	for i, err := range errs {
		if err != nil {
			require.Equal(t, "DUPLICATE_TRADE_NO", infraerrors.Reason(err), "attempt %d: %v", i, err)
			require.Nil(t, results[i])
			continue
		}
		require.Nil(t, winner, "two requests accepted the same payment")
		winner = results[i]
		require.NotNil(t, winner)
		req := inputs[i%len(inputs)]
		require.Equal(t, req.UserID, winner.UserID)
		require.Equal(t, req.PaymentType, winner.PaymentType)
		require.Equal(t, req.PaymentTradeNo, winner.PaymentTradeNo)
	}
	require.NotNil(t, winner)
	require.Equal(t, service.OrderStatusCompleted, winner.Status, "fulfillment error: %v", winner.FailedReason)
	require.True(t, service.IsManualPaymentOrder(winner))
	require.Nil(t, winner.ProviderInstanceID)
	require.Equal(t, 102.0, winner.PayAmount)
	require.Equal(t, 2.0, winner.BonusAmount)
	require.Equal(t, 22.0, winner.Amount)
	fee := service.ManualRechargeFeeAmount(winner)
	require.NotNil(t, fee)
	require.Equal(t, 2.0, *fee)

	// Re-entering the fulfillment path must not grant the credit again.
	require.NoError(t, svc.ExecuteBalanceFulfillment(ctx, winner.ID))
	for _, input := range inputs {
		u, err := client.User.Get(ctx, input.UserID)
		require.NoError(t, err)
		credit := 0.0
		if u.ID == winner.UserID {
			credit = 22
		}
		require.Equal(t, credit, u.Balance)
		require.Equal(t, credit, u.TotalRecharged)
	}
	code, err := client.RedeemCode.Query().Only(ctx)
	require.NoError(t, err)
	require.Equal(t, winner.RechargeCode, code.Code)
	require.Equal(t, service.StatusUsed, code.Status)
	require.Equal(t, &winner.UserID, code.UsedBy)
	require.Equal(t, winner.Amount, code.Value)
	audit, err := client.PaymentAuditLog.Query().Where(
		paymentauditlog.OrderIDEQ(strconv.FormatInt(winner.ID, 10)),
		paymentauditlog.ActionEQ("MANUAL_RECHARGE"),
	).Only(ctx)
	require.NoError(t, err)
	require.Equal(t, "admin:"+strconv.FormatInt(admin.ID, 10), audit.Operator)

	orders, count, err := svc.AdminListOrders(ctx, 0, service.OrderListParams{Keyword: "RECEIPT-123"})
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Len(t, orders, 1)
	require.Equal(t, winner.ID, orders[0].ID)
	content, err := svc.OrderContents(ctx, orders...)
	require.NoError(t, err)
	require.Equal(t, "测试充值", content[winner.ID])

	// Reports and invoices use the money collected, not the credited balance.
	stats, err := svc.GetDashboardStats(ctx, 30)
	require.NoError(t, err)
	require.Equal(t, 1, stats.TotalCount)
	require.Equal(t, 102.0, stats.TotalAmount["CNY"])
	require.Len(t, stats.PaymentMethods, 1)
	require.Equal(t, winner.PaymentType, stats.PaymentMethods[0].Type)
	invoice, err := svc.GetInvoiceBalance(ctx, winner.UserID)
	require.NoError(t, err)
	require.True(t, invoice.Enabled)
	require.Equal(t, int64(10200), invoice.AvailableFen)

	t.Run("simultaneous gateway callback", func(t *testing.T) {
		// A payment provider may report success at the same time that the
		// administrator records the customer's receipt.
		req := inputs[0]
		req.PaymentTradeNo = "second-receipt"
		before, err := users.GetByID(ctx, req.UserID)
		require.NoError(t, err)
		online, err := client.PaymentOrder.Create().
			SetUserID(req.UserID).SetUserEmail(before.Email).SetUserName(before.Username).
			SetPaymentType(req.PaymentType).SetProviderKey(req.PaymentType).
			SetOrderType(payment.OrderTypeBalance).SetStatus(service.OrderStatusPending).
			SetAmount(22).SetBonusAmount(2).SetPayAmount(102).SetFeeRate(2).
			SetOutTradeNo("sub2_online").SetPaymentTradeNo("").SetRechargeCode("PAY-ONLINE").
			SetExpiresAt(time.Now().Add(time.Hour)).SetClientIP(req.ClientIP).SetSrcHost(req.SrcHost).
			Save(ctx)
		require.NoError(t, err)
		n := &payment.PaymentNotification{
			OrderID: online.OutTradeNo, TradeNo: req.PaymentTradeNo,
			Amount: online.PayAmount, Status: payment.NotificationStatusSuccess,
		}
		callback := make(chan error, 1)
		go func() { callback <- svc.HandlePaymentNotification(ctx, n, req.PaymentType) }()
		manual, manualErr := svc.CreateManualRecharge(ctx, req)
		gatewayErr := <-callback
		online, err = client.PaymentOrder.Get(ctx, online.ID)
		require.NoError(t, err)
		if manualErr == nil {
			require.Equal(t, "DUPLICATE_TRADE_NO", infraerrors.Reason(gatewayErr))
			require.Equal(t, service.OrderStatusFailed, online.Status)
			require.Nil(t, online.PaidAt)
			require.ErrorIs(t, svc.HandlePaymentNotification(ctx, n, req.PaymentType), service.ErrManualRechargeConflict)
			require.Equal(t, service.OrderStatusCompleted, manual.Status)
		} else {
			require.Equal(t, "DUPLICATE_TRADE_NO", infraerrors.Reason(manualErr))
			require.NoError(t, gatewayErr)
			require.Equal(t, service.OrderStatusCompleted, online.Status)
		}
		after, err := users.GetByID(ctx, req.UserID)
		require.NoError(t, err)
		require.Equal(t, before.Balance+22, after.Balance)
	})

	t.Run("bank transfer without external receipt", func(t *testing.T) {
		req := inputs[1]
		req.PaymentType, req.PaymentTradeNo = "bank_transfer", ""
		req.IdempotencyKey = "bank-submit-no-reference"
		q, err := svc.QuoteManualRecharge(ctx, req)
		require.NoError(t, err)
		req.QuoteID = q.QuoteID
		before, err := client.User.Get(ctx, req.UserID)
		require.NoError(t, err)
		var orders [2]*dbent.PaymentOrder
		var failures [2]error
		var attempts sync.WaitGroup
		for i := range orders {
			attempts.Add(1)
			go func(i int) {
				defer attempts.Done()
				orders[i], failures[i] = svc.CreateManualRecharge(ctx, req)
			}(i)
		}
		attempts.Wait()
		for i := range orders {
			require.NoError(t, failures[i])
			require.NotNil(t, orders[i])
			require.Empty(t, orders[i].PaymentTradeNo)
			require.Contains(t, orders[i].OutTradeNo, "MD-")
		}
		require.Equal(t, orders[0].ID, orders[1].ID)
		after, err := client.User.Get(ctx, req.UserID)
		require.NoError(t, err)
		require.Equal(t, before.Balance+q.Amount, after.Balance)
		require.Equal(t, before.TotalRecharged+q.Amount, after.TotalRecharged)
	})
}
