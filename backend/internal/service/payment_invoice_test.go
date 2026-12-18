//go:build unit

package service

import (
	"context"
	"os"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPaymentInvoiceSwitchAndDetails(t *testing.T) {
	ctx := context.Background()
	cfg := NewPaymentConfigService(nil, &paymentConfigSettingRepoStub{}, nil)
	initial, err := cfg.GetPaymentConfig(ctx)
	require.NoError(t, err)
	require.False(t, initial.InvoiceEnabled)
	for _, enabled := range []bool{true, false} {
		require.NoError(t, cfg.UpdatePaymentConfig(ctx, UpdatePaymentConfigRequest{InvoiceEnabled: &enabled}))
		got, err := cfg.GetPaymentConfig(ctx)
		require.NoError(t, err)
		require.Equal(t, enabled, got.InvoiceEnabled)
	}
	r := InvoiceRequest{RequestID: uuid.NewString(), InvoiceDetails: InvoiceDetails{
		AmountFen: 49999, Email: "test@example.invalid", BuyerType: "company", InvoiceType: "special", Title: "Example", TaxID: "91330100123456789x",
	}}
	require.Error(t, r.validate())
	r.AmountFen = 50000
	require.NoError(t, r.validate())
	require.Equal(t, "91330100123456789X", r.TaxID)
	r.TaxID = ""
	require.Error(t, r.validate())
	r.BuyerType = "personal"
	require.Error(t, r.validate())
	r.InvoiceType = "ordinary"
	require.NoError(t, r.validate())
	r.Email = "Name <test@example.invalid>"
	require.Error(t, r.validate())
}

// Reuse the isolated PostgreSQL harness to exercise real locks, currency snapshots
// and the generated fee, which cannot be verified by SQLite unit tests.
func TestScopedInvoiceReservationsPostgres(t *testing.T) {
	_, db := scopedAdminAccountTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, q, args...)
		require.NoError(t, err)
	}
	for _, name := range []string{"092_payment_orders", "117_add_payment_order_provider_snapshot", "288_payment_invoices"} {
		sql, err := os.ReadFile("../../migrations/" + name + ".sql")
		require.NoError(t, err)
		exec(string(sql))
	}
	exec(`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
 INSERT INTO payment_orders (user_id,amount,pay_amount,refund_amount,status,provider_snapshot,expires_at) VALUES
 (1,900,450.13,0,'COMPLETED',NULL,now()),
 (1,200,100,100,'PARTIALLY_REFUNDED','{"currency":"CNY"}',now()),
 (1,1000,1000,0,'COMPLETED','{"currency":"USD"}',now()),
 (1,1000,1000,1000,'REFUNDED',NULL,now()),
 (1,1000,1000,0,'REFUND_PENDING',NULL,now()),
 (2,2000,2000,0,'COMPLETED',NULL,now())`)
	svc := &PaymentService{entClient: dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))}
	r := InvoiceRequest{RequestID: uuid.NewString(), InvoiceDetails: InvoiceDetails{
		AmountFen: 50013, Email: "test@example.invalid", BuyerType: "personal", InvoiceType: "ordinary", Title: "Example", Remark: "test",
	}}
	balance, err := svc.GetInvoiceBalance(ctx, 1)
	require.NoError(t, err)
	require.False(t, balance.Enabled)
	require.ErrorIs(t, svc.ApplyInvoice(ctx, 1, r), errInvoiceDisabled)
	exec("INSERT INTO settings VALUES ($1,'true')", SettingInvoiceEnabled)
	balance, err = svc.GetInvoiceBalance(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, int64(50013), balance.AvailableFen)
	require.NoError(t, svc.ApplyInvoice(ctx, 1, r))
	require.NoError(t, svc.ApplyInvoice(ctx, 1, r))
	list, err := svc.AdminInvoices(ctx, "pending", 1, 10)
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	require.Equal(t, int64(2001), list.Items[0].FeeFen)
	other, err := svc.MyInvoices(ctx, 2, 1, 10)
	require.NoError(t, err)
	require.Empty(t, other.Items)
	id := list.Items[0].ID
	exec("UPDATE payment_orders SET status='REFUNDED' WHERE user_id=1 AND status='PARTIALLY_REFUNDED'")
	require.ErrorIs(t, svc.ReviewInvoice(ctx, id, "issued", ""), errInvoiceInsufficient)
	require.NoError(t, svc.ReviewInvoice(ctx, id, "rejected", "Order refunded"))
	require.ErrorIs(t, svc.ReviewInvoice(ctx, id, "issued", ""), errInvoiceChanged)
	exec("UPDATE payment_orders SET status='PARTIALLY_REFUNDED' WHERE user_id=1 AND amount=200")
	r.AmountFen = 50000
	results := make(chan error, 2)
	for range 2 {
		go func(req InvoiceRequest) {
			req.RequestID = uuid.NewString()
			results <- svc.ApplyInvoice(ctx, 1, req)
		}(r)
	}
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	require.NoError(t, a)
	require.ErrorIs(t, b, errInvoiceInsufficient)
	mine, err := svc.MyInvoices(ctx, 1, 1, 1)
	require.NoError(t, err)
	require.Len(t, mine.Items, 1)
	require.True(t, mine.HasMore)
	require.Equal(t, int64(2000), mine.Items[0].FeeFen)
	exec("UPDATE settings SET value='false'")
	_, err = svc.MyInvoices(ctx, 1, 1, 10)
	require.ErrorIs(t, err, errInvoiceDisabled)
	_, err = svc.MyInvoiceTitles(ctx, 1)
	require.ErrorIs(t, err, errInvoiceDisabled)
	require.NoError(t, svc.ReviewInvoice(ctx, mine.Items[0].ID, "issued", ""))
	exec("UPDATE settings SET value='true'")
	balance, err = svc.GetInvoiceBalance(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, int64(13), balance.AvailableFen)

	// Buyer types and users must stay separate even when titles are identical.
	titles, err := svc.MyInvoiceTitles(ctx, 2)
	require.NoError(t, err)
	require.Empty(t, titles)
	for _, taxID := range []string{"91330100123456789A", "91330100123456789B", "91330100123456789C"} {
		r.RequestID = uuid.NewString()
		r.BuyerType, r.TaxID = "company", taxID
		require.NoError(t, svc.ApplyInvoice(ctx, 2, r))
	}
	r.RequestID = uuid.NewString()
	r.BuyerType, r.TaxID = "personal", ""
	require.NoError(t, svc.ApplyInvoice(ctx, 2, r))
	recent, err := svc.MyInvoices(ctx, 2, 1, 2)
	require.NoError(t, err)
	require.Len(t, recent.Items, 2)
	require.NoError(t, svc.ReviewInvoice(ctx, recent.Items[1].ID, "rejected", "Wrong tax ID"))
	titles, err = svc.MyInvoiceTitles(ctx, 2)
	require.NoError(t, err)
	require.Equal(t, []InvoiceTitle{
		{BuyerType: "personal", Title: "Example"},
		{BuyerType: "company", Title: "Example", TaxID: "91330100123456789B"},
	}, titles)
	titles, err = svc.MyInvoiceTitles(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, []InvoiceTitle{{BuyerType: "personal", Title: "Example"}}, titles)
}
