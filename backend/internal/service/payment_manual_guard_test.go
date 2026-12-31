//go:build unit

package service

import (
	"context"
	"strconv"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestManualPaymentOrderBlocksGatewayLookupAndCallbacks(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createCompletedRefundableOrderForTest(t, ctx, client, "manual-callback")
	order, err := order.Update().
		SetPaymentType(payment.TypeAlipay).
		SetProviderKey(ManualPaymentProviderKey).
		ClearProviderInstanceID().
		SetStatus(OrderStatusFailed).
		Save(ctx)
	require.NoError(t, err)

	registry := payment.NewRegistry()
	provider := &paymentOrderLifecycleQueryProvider{}
	registry.Register(provider)
	svc := &PaymentService{entClient: client, registry: registry, providersLoaded: true}
	got, err := svc.VerifyOrderByOutTradeNo(ctx, order.OutTradeNo, order.UserID)
	require.NoError(t, err)
	require.True(t, IsManualPaymentOrder(got))
	require.Empty(t, svc.checkPaid(ctx, order))
	require.Zero(t, provider.queryCalls)
	require.Zero(t, provider.cancelCalls)
	for _, key := range []string{payment.TypeAlipay, payment.TypeWxpay} {
		providers, err := svc.GetWebhookProviders(ctx, key, order.OutTradeNo)
		require.ErrorIs(t, err, errManualPaymentGateway)
		require.Empty(t, providers)
	}

	// A verified callback can also arrive without a known provider binding,
	// or address this receipt by its old-style sub2_<database ID> alias.
	calls := 0
	confirmer := paymentConfirmTestProvider{
		paymentFulfillmentTestProvider: paymentFulfillmentTestProvider{key: payment.TypeEasyPay},
		calls:                          &calls,
	}
	for _, ref := range []string{order.OutTradeNo, orderIDPrefix + strconv.FormatInt(order.ID, 10)} {
		n := &payment.PaymentNotification{OrderID: ref, TradeNo: "unexpected", Amount: order.PayAmount, Status: payment.NotificationStatusSuccess}
		require.NoError(t, svc.ConfirmNotificationUpstream(ctx, confirmer, n))
		require.Zero(t, calls)
		for _, key := range []string{payment.TypeAlipay, "", ManualPaymentProviderKey} {
			require.ErrorIs(t, svc.HandlePaymentNotification(ctx, n, key), ErrOrderNotFound)
		}
	}
	stored, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusFailed, stored.Status)
	require.Equal(t, order.PaymentTradeNo, stored.PaymentTradeNo)
}

func TestManualPaymentOrderBlocksRefundBeforeDeduction(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createCompletedRefundableOrderForTest(t, ctx, client, "manual-refund")
	wallet := &refundHoldWallet{balance: order.Amount}
	svc := &PaymentService{entClient: client, userRepo: wallet.repo(order.UserID)}

	// The exact same channel normally permits refunds. Even stale instance
	// metadata must not override the manual receipt marker.
	instID, err := strconv.ParseInt(*order.ProviderInstanceID, 10, 64)
	require.NoError(t, err)
	require.NoError(t, client.PaymentProviderInstance.UpdateOneID(instID).SetAllowUserRefund(true).Exec(ctx))
	_, err = svc.validateRefundRequest(ctx, order.ID, order.UserID)
	require.NoError(t, err)
	onlinePlan, _, err := svc.PrepareRefund(ctx, order.ID, 0, "", false, true)
	require.NoError(t, err)
	require.NotNil(t, onlinePlan)
	order, err = order.Update().SetProviderKey(ManualPaymentProviderKey).Save(ctx)
	require.NoError(t, err)
	require.Equal(t, "FORBIDDEN", infraerrors.Reason(svc.RequestRefund(ctx, order.ID, order.UserID+1, "")))
	require.Equal(t, "USER_REFUND_DISABLED", infraerrors.Reason(svc.RequestRefund(ctx, order.ID, order.UserID, "")))
	plan, _, err := svc.PrepareRefund(ctx, order.ID, 0, "", true, true)
	require.Equal(t, "REFUND_DISABLED", infraerrors.Reason(err))
	require.Nil(t, plan)
	_, err = svc.ExecuteRefund(ctx, onlinePlan)
	require.Equal(t, "CONFLICT", infraerrors.Reason(err))
	onlinePlan.Order = order
	_, err = svc.ExecuteRefund(ctx, onlinePlan)
	require.Equal(t, "REFUND_DISABLED", infraerrors.Reason(err))
	require.Zero(t, wallet.deductCalls)
	require.Zero(t, wallet.restoreCalls)
	require.Equal(t, order.Amount, wallet.balance)
	stored, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusCompleted, stored.Status)
}
