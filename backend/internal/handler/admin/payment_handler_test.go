package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestManualRechargeRequiresAdminSessionAndIdempotencyKey(t *testing.T) {
	const body = `{"user_id":7,"amount":25,"payment_type":"bank_transfer","payment_trade_no":"  receipt-1  ","quote_id":"quote","actor_id":12,"client_ip":"untrusted","src_host":"untrusted"}`
	newRequest := func(method, role string, actor int64) (*gin.Context, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "https://panel.example.com/api/v1/admin/payment/orders/manual", strings.NewReader(body))
		c.Set("auth_method", method)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: actor})
		c.Set(string(middleware.ContextKeyUserRole), role)
		return c, w
	}
	h := new(PaymentHandler)
	for _, action := range []gin.HandlerFunc{h.QuoteManualRecharge, h.CreateManualRecharge} {
		for _, tc := range []struct {
			method, role string
			actor        int64
		}{
			{service.AuditAuthMethodAdminAPIKey, service.RoleAdmin, 3},
			{service.AuditAuthMethodJWT, service.RoleUser, 3},
			{service.AuditAuthMethodJWT, service.RoleAdmin, 0},
		} {
			c, w := newRequest(tc.method, tc.role, tc.actor)
			action(c)
			require.Equal(t, http.StatusForbidden, w.Code)
		}
	}
	c, w := newRequest(service.AuditAuthMethodJWT, service.RoleAdmin, 3)
	h.CreateManualRecharge(c)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "IDEMPOTENCY_KEY_REQUIRED")
	require.NotContains(t, w.Body.String(), "receipt-1")

	c, _ = newRequest(service.AuditAuthMethodJWT, service.RoleAdmin, 3)
	req, ok := bindManualRecharge(c, true)
	require.True(t, ok)
	input := req.input(c)
	require.Equal(t, int64(3), input.ActorID)
	require.Equal(t, int64(7), input.UserID)
	require.Equal(t, "receipt-1", input.PaymentTradeNo)
	require.Equal(t, "panel.example.com", input.SrcHost)
	require.NotEqual(t, "untrusted", input.ClientIP)
	c, _ = newRequest(service.AuditAuthMethodJWT, service.RoleAdmin, 3)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/payment/orders/manual", strings.NewReader(`{"user_id":7,"amount":25,"payment_type":"bank_transfer","quote_id":"quote"}`))
	c.Request.Header.Set("Idempotency-Key", "local-receipt")
	req, ok = bindManualRecharge(c, true)
	require.True(t, ok)
	require.Empty(t, req.input(c).PaymentTradeNo)
	require.Equal(t, "local-receipt", req.input(c).IdempotencyKey)
}

func TestManualRechargeAdminReceipt(t *testing.T) {
	provider := service.ManualPaymentProviderKey
	got := sanitizeAdminPaymentOrderForResponse(&dbent.PaymentOrder{
		ProviderKey: &provider, PaymentType: "wxpay", PaymentTradeNo: "receipt-1",
		ProviderSnapshot: map[string]any{"fee_amount": 0.0},
	})
	require.True(t, got.Manual)
	require.Equal(t, "receipt-1", got.PaymentTradeNo)
	require.NotNil(t, got.FeeAmount)
	require.Zero(t, *got.FeeAmount)
}

func TestSanitizeAdminPaymentOrderForResponseAddsCurrency(t *testing.T) {
	now := time.Now()
	order := &dbent.PaymentOrder{
		ID:          1,
		UserID:      2,
		Amount:      100,
		PayAmount:   108,
		FeeRate:     8,
		OutTradeNo:  "sub2_202606250001",
		PaymentType: "stripe",
		OrderType:   "subscription",
		Status:      "COMPLETED",
		ExpiresAt:   now,
		CreatedAt:   now,
		UpdatedAt:   now,
		ProviderSnapshot: map[string]any{
			"schema_version": 2,
			"currency":       "USD",
		},
	}

	got := sanitizeAdminPaymentOrderForResponse(order)
	if got == nil {
		t.Fatal("expected sanitized order")
	}
	if got.Currency != "USD" {
		t.Fatalf("expected currency USD, got %q", got.Currency)
	}

	body, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal sanitized order: %v", err)
	}
	if strings.Contains(string(body), "provider_snapshot") {
		t.Fatalf("expected provider_snapshot to be omitted, got %s", string(body))
	}
}

func TestAdminSubscriptionPlansForResponseIncludesCompositeGroupInfo(t *testing.T) {
	weekly := 25.0
	now := time.Now()
	plans := []*dbent.SubscriptionPlan{
		{
			ID:           11,
			GroupID:      7,
			Name:         "All models",
			Description:  "Composite access",
			Price:        19.99,
			Currency:     "CNY",
			ValidityDays: 30,
			ValidityUnit: "days",
			Features:     "OpenAI\nClaude\nGemini\nGrok",
			ProductName:  "Sub2API",
			ForSale:      true,
			SortOrder:    1,
			CreatedAt:    now,
			UpdatedAt:    now,
		},
	}
	groupInfo := map[int64]service.PlanGroupInfo{
		7: {
			Platform:       service.PlatformComposite,
			Name:           "Bucket 2 composite",
			RateMultiplier: 1.5,
			WeeklyLimitUSD: &weekly,
			ModelScopes:    []string{"openai", "claude", "gemini", "grok"},
		},
	}

	got := adminSubscriptionPlansForResponse(plans, groupInfo)

	if len(got) != 1 {
		t.Fatalf("expected one plan, got %d", len(got))
	}
	if got[0].GroupPlatform != service.PlatformComposite {
		t.Fatalf("expected composite group platform, got %q", got[0].GroupPlatform)
	}
	if got[0].GroupName != "Bucket 2 composite" {
		t.Fatalf("expected group name to be included, got %q", got[0].GroupName)
	}
	if got[0].WeeklyLimitUSD == nil || *got[0].WeeklyLimitUSD != weekly {
		t.Fatalf("expected weekly limit to be included, got %#v", got[0].WeeklyLimitUSD)
	}
	if strings.Join(got[0].ModelScopes, ",") != "openai,claude,gemini,grok" {
		t.Fatalf("expected model scopes to be preserved, got %#v", got[0].ModelScopes)
	}
	// 投影必须保留 ent 原始响应的全部套餐字段：currency 丢失曾导致编辑保存时
	// 静默清空套餐货币（PlanEditDialog 回传空串 → SetCurrency("")）。
	if got[0].Currency != "CNY" {
		t.Fatalf("expected currency to be preserved, got %q", got[0].Currency)
	}
	if !got[0].CreatedAt.Equal(now) || !got[0].UpdatedAt.Equal(now) {
		t.Fatalf("expected created_at/updated_at to be preserved, got %v / %v", got[0].CreatedAt, got[0].UpdatedAt)
	}
}
