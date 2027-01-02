//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type registrationAuditCapture struct {
	service.AuditLogRepository
	entries []*service.AuditLog
}

func (r *registrationAuditCapture) BatchInsert(_ context.Context, logs []*service.AuditLog) (int64, error) {
	r.entries = append(r.entries, logs...)
	return int64(len(logs)), nil
}

func TestRegistrationFailureAuditAndRetryAfter(t *testing.T) {
	repo := &registrationAuditCapture{}
	logs := service.NewAuditLogService(repo, nil)
	logs.Start()
	router := gin.New()
	router.Use(gin.HandlerFunc(middleware.NewAuditLogMiddleware(logs)))
	router.POST(service.AuditSendVerifyCodePath, func(c *gin.Context) {
		registrationFailure(c, "user@example.com", service.ErrVerifyCodeTooFrequent.WithMetadata(map[string]string{"retry_after": "17"}))
	})
	router.POST(service.AuditRegisterPath, func(c *gin.Context) {
		if c.GetHeader("X-Test-Limit") != "" {
			c.Header("Retry-After", "23")
			c.AbortWithStatus(http.StatusTooManyRequests)
			return
		}
		(&AuthHandler{}).Register(c)
	})
	for i, path := range []string{service.AuditSendVerifyCodePath, service.AuditRegisterPath, service.AuditRegisterPath} {
		body := `{"email":"user@example.com","password":"x","verify_code":"123456","tencent_captcha_ticket":"sensitive"}`
		req := httptest.NewRequest(http.MethodPost, path+"?email=user@example.com", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if i == 2 {
			req.Header.Set("X-Test-Limit", "1")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if i == 0 {
			require.Equal(t, http.StatusTooManyRequests, w.Code)
			require.Equal(t, "17", w.Header().Get("Retry-After"))
			require.Contains(t, w.Body.String(), `"retry_after":"17"`)
		}
	}
	logs.Stop()
	require.Len(t, repo.entries, 3)
	require.Equal(t, "send_code", repo.entries[0].Extra["registration_stage"])
	require.Equal(t, "VERIFY_CODE_TOO_FREQUENT", repo.entries[0].Extra["registration_reason"])
	require.Equal(t, 17, repo.entries[0].Extra["retry_after"])
	require.Equal(t, "u***r@example.com", repo.entries[0].Extra["masked_email"])
	require.Equal(t, "register", repo.entries[1].Extra["registration_stage"])
	require.Equal(t, "INVALID_REQUEST", repo.entries[1].Extra["registration_reason"])
	require.Equal(t, "RATE_LIMITED", repo.entries[2].Extra["registration_reason"])
	require.Equal(t, 23, repo.entries[2].Extra["retry_after"])
	raw, err := json.Marshal(repo.entries)
	require.NoError(t, err)
	for _, secret := range []string{"user@example.com", "123456", "password", "sensitive"} {
		require.NotContains(t, string(raw), secret)
	}
}

func TestAuthRequestsBindTencentCaptchaProof(t *testing.T) {
	const payload = `{"email":"user@example.com","password":"secret-123","tencent_captcha_ticket":"ticket-value","tencent_captcha_randstr":"@rand-value"}`

	tests := []struct {
		name   string
		decode func([]byte) service.CaptchaProof
	}{
		{
			name: "登录",
			decode: func(raw []byte) service.CaptchaProof {
				var req LoginRequest
				require.NoError(t, json.Unmarshal(raw, &req))
				return captchaProof(req.TurnstileToken, req.TencentCaptchaTicket, req.TencentCaptchaRandstr)
			},
		},
		{
			name: "注册",
			decode: func(raw []byte) service.CaptchaProof {
				var req RegisterRequest
				require.NoError(t, json.Unmarshal(raw, &req))
				return captchaProof(req.TurnstileToken, req.TencentCaptchaTicket, req.TencentCaptchaRandstr)
			},
		},
		{
			name: "发送邮箱验证码",
			decode: func(raw []byte) service.CaptchaProof {
				var req SendVerifyCodeRequest
				require.NoError(t, json.Unmarshal(raw, &req))
				return captchaProof(req.TurnstileToken, req.TencentCaptchaTicket, req.TencentCaptchaRandstr)
			},
		},
		{
			name: "忘记密码",
			decode: func(raw []byte) service.CaptchaProof {
				var req ForgotPasswordRequest
				require.NoError(t, json.Unmarshal(raw, &req))
				return captchaProof(req.TurnstileToken, req.TencentCaptchaTicket, req.TencentCaptchaRandstr)
			},
		},
		{
			name: "OAuth启动",
			decode: func(raw []byte) service.CaptchaProof {
				var req oauthStartCaptchaRequest
				require.NoError(t, json.Unmarshal(raw, &req))
				return captchaProof(req.TurnstileToken, req.TencentCaptchaTicket, req.TencentCaptchaRandstr)
			},
		},
		{
			name: "Passkey登录",
			decode: func(raw []byte) service.CaptchaProof {
				var req passkeyBeginLoginRequest
				require.NoError(t, json.Unmarshal(raw, &req))
				return captchaProof(req.TurnstileToken, req.TencentCaptchaTicket, req.TencentCaptchaRandstr)
			},
		},
		{
			name: "OAuth待处理账号发送邮箱验证码",
			decode: func(raw []byte) service.CaptchaProof {
				var req sendPendingOAuthVerifyCodeRequest
				require.NoError(t, json.Unmarshal(raw, &req))
				return captchaProof(req.TurnstileToken, req.TencentCaptchaTicket, req.TencentCaptchaRandstr)
			},
		},
		{
			name: "OAuth待处理账号创建",
			decode: func(raw []byte) service.CaptchaProof {
				var req createPendingOAuthAccountRequest
				require.NoError(t, json.Unmarshal(raw, &req))
				return captchaProof(req.TurnstileToken, req.TencentCaptchaTicket, req.TencentCaptchaRandstr)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			proof := test.decode([]byte(payload))
			require.Equal(t, "ticket-value", proof.TencentTicket)
			require.Equal(t, "@rand-value", proof.TencentRandstr)
		})
	}
}

func TestRegisterRequestIgnoresLegacyPromoCodeField(t *testing.T) {
	const payload = `{"email":"user@example.com","password":"secret-123","promo_code":"LEGACY"}`

	var req RegisterRequest
	require.NoError(t, json.Unmarshal([]byte(payload), &req))
	require.Equal(t, "user@example.com", req.Email)
	require.Equal(t, "secret-123", req.Password)

	encoded, err := json.Marshal(req)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "promo_code")
}
