package admin

import (
	"context"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Never bind the actor, source IP, credited balance, fee or bonus from JSON.
type manualRechargeRequest struct {
	UserID         int64   `json:"user_id" binding:"gt=0"`
	Amount         float64 `json:"amount" binding:"gt=0"`
	PaymentType    string  `json:"payment_type" binding:"oneof=alipay wxpay bank_transfer"`
	PaymentTradeNo string  `json:"payment_trade_no"`
	QuoteID        string  `json:"quote_id"`
}

func bindManualRecharge(c *gin.Context, submit bool) (*manualRechargeRequest, bool) {
	// The legacy shared admin key impersonates the first administrator. A
	// financial entry must instead be attributed to the signed-in operator.
	role, ok := middleware.GetUserRoleFromContext(c)
	if !ok || role != service.RoleAdmin || c.GetString("auth_method") != service.AuditAuthMethodJWT || getAdminIDFromContext(c) <= 0 {
		response.Forbidden(c, "请先以管理员身份登录")
		return nil, false
	}
	var req manualRechargeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请检查充值用户、金额和支付方式")
		return nil, false
	}
	if submit {
		req.PaymentTradeNo = strings.TrimSpace(req.PaymentTradeNo)
		req.QuoteID = strings.TrimSpace(req.QuoteID)
		if req.PaymentTradeNo == "" {
			response.BadRequest(c, "请填写支付流水号")
			return nil, false
		}
		if req.QuoteID == "" {
			response.BadRequest(c, "请先确认充值明细")
			return nil, false
		}
	} else {
		req.PaymentTradeNo, req.QuoteID = "", ""
	}
	return &req, true
}

func (req *manualRechargeRequest) input(c *gin.Context) service.ManualRechargeInput {
	return service.ManualRechargeInput{
		UserID: req.UserID, ActorID: getAdminIDFromContext(c),
		Amount: req.Amount, PaymentType: req.PaymentType,
		PaymentTradeNo: req.PaymentTradeNo, QuoteID: req.QuoteID,
		ClientIP: middleware.SecurityClientIP(c), SrcHost: c.Request.Host,
	}
}

func (h *PaymentHandler) QuoteManualRecharge(c *gin.Context) {
	req, ok := bindManualRecharge(c, false)
	if !ok {
		return
	}
	quote, err := h.paymentService.QuoteManualRecharge(c.Request.Context(), req.input(c))
	if !response.ErrorFrom(c, err) {
		response.Success(c, quote)
	}
}

func (h *PaymentHandler) CreateManualRecharge(c *gin.Context) {
	req, ok := bindManualRecharge(c, true)
	if !ok {
		return
	}
	// Require a key even when global idempotency is in observe-only mode.
	if strings.TrimSpace(c.GetHeader("Idempotency-Key")) == "" {
		response.ErrorFrom(c, service.ErrIdempotencyKeyRequired)
		return
	}
	input := req.input(c)
	var created *dbent.PaymentOrder
	// Store only the ID, never the operator's receipt or user details. On
	// replay read the latest state, including any successful fulfillment retry.
	result, err := executeAdminIdempotentWithTimeout(c, "admin.payment.manual.create", req, service.DefaultWriteIdempotencyTTL(), time.Minute, func(ctx context.Context) (any, error) {
		order, err := h.paymentService.CreateManualRecharge(ctx, input)
		if err != nil {
			return nil, err
		}
		created = order
		return strconv.FormatInt(order.ID, 10), nil
	})
	if err != nil {
		if delay := service.RetryAfterSecondsFromError(err); delay > 0 {
			c.Header("Retry-After", strconv.Itoa(delay))
		}
		response.ErrorFrom(c, err)
		return
	}
	ctx := c.Request.Context()
	if result.Replayed {
		c.Header("X-Idempotency-Replayed", "true")
		rawID, _ := result.Data.(string)
		id, parseErr := strconv.ParseInt(rawID, 10, 64)
		if parseErr != nil || id <= 0 {
			response.ErrorFrom(c, service.ErrIdempotencyStoreUnavail)
			return
		}
		created, err = h.paymentService.GetOrderByID(ctx, id)
		if response.ErrorFrom(c, err) {
			return
		}
	}
	out := sanitizeAdminPaymentOrderForResponse(created)
	// A display-name lookup must never turn a committed receipt into a
	// failed submission. The order list will load the name again.
	if contents, lookupErr := h.paymentService.OrderContents(ctx, created); lookupErr == nil {
		out.OrderContent = contents[created.ID]
	}
	response.Success(c, out)
}
