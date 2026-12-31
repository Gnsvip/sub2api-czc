package service

import (
	"fmt"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
)

// ManualPaymentProviderKey identifies receipts recorded outside the gateway.
// PaymentType still describes how the customer paid (e.g. Alipay or WeChat).
const ManualPaymentProviderKey = "manual"

// A manual receipt has no online order. Treat callbacks as terminal so the
// gateway cannot retry fulfillment, even for a failed manual credit.
var errManualPaymentGateway = fmt.Errorf("%w: manual receipt has no gateway order", ErrOrderNotFound)

// IsManualPaymentOrder checks the origin of a receipt independently of its payment method.
func IsManualPaymentOrder(o *dbent.PaymentOrder) bool {
	return o != nil && strings.EqualFold(strings.TrimSpace(psStringValue(o.ProviderKey)), ManualPaymentProviderKey)
}
