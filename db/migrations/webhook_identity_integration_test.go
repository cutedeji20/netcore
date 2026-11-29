package migrations

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// This test requires an explicitly designated disposable database. It never
// runs against the application's database or replaces an existing table.
func TestRestoreWebhookIdentityPostgres(t *testing.T) {
	dsn := os.Getenv("NETCORE_WEBHOOK_MIGRATION_TEST_DSN")
	if dsn == "" {
		t.Skip("set NETCORE_WEBHOOK_MIGRATION_TEST_DSN to a disposable database named netcore_webhook_migration_test")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.Database != "netcore_webhook_migration_test" {
		t.Fatal("DSN must point to the dedicated netcore_webhook_migration_test database")
	}
	ctx := context.Background()
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var existing bool
	if err := conn.QueryRow(ctx, `SELECT to_regclass('public.webhook_events') IS NOT NULL`).Scan(&existing); err != nil || existing {
		t.Fatal("test database must not contain public.webhook_events")
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE public.webhook_events (id uuid NOT NULL, provider text NOT NULL, event_id text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, `DROP TABLE public.webhook_events`)
	migration, err := os.ReadFile("0075_restore_webhook_identity.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	apply := func() error { _, err := conn.Exec(ctx, string(migration)); return err }
	if _, err := conn.Exec(ctx, `INSERT INTO public.webhook_events VALUES ('00000000-0000-0000-0000-000000000001','monnify','event'), ('00000000-0000-0000-0000-000000000002','monnify','event')`); err != nil {
		t.Fatal(err)
	}
	if err := apply(); err == nil || !strings.Contains(err.Error(), "duplicate webhook event identities") {
		t.Fatalf("expected duplicate rejection: %v", err)
	}
	// A failed migration has an open aborted transaction; reset it before the next case.
	if _, err := conn.Exec(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM public.webhook_events WHERE id = '00000000-0000-0000-0000-000000000002'`); err != nil {
		t.Fatal(err)
	}
	if err := apply(); err != nil {
		t.Fatalf("repair: %v", err)
	}
	if err := apply(); err != nil {
		t.Fatalf("repeat repair: %v", err)
	}
	result, err := conn.Exec(ctx, `INSERT INTO public.webhook_events VALUES ('00000000-0000-0000-0000-000000000003','monnify','event') ON CONFLICT (provider, event_id) DO NOTHING`)
	if err != nil || result.RowsAffected() != 0 {
		t.Fatalf("webhook retry was not deduplicated: %v", err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO public.webhook_events VALUES ('00000000-0000-0000-0000-000000000003','monnify','event')`); err == nil {
		t.Fatal("duplicate event accepted after repair")
	}
	if _, err := conn.Exec(ctx, `INSERT INTO public.webhook_events VALUES ('00000000-0000-0000-0000-000000000001','monnify','another')`); err == nil {
		t.Fatal("duplicate row ID accepted after repair")
	}
}

func TestMonnifyProviderMigrationPostgres(t *testing.T) {
	dsn := os.Getenv("NETCORE_WEBHOOK_MIGRATION_TEST_DSN")
	if dsn == "" {
		t.Skip("set NETCORE_WEBHOOK_MIGRATION_TEST_DSN to the disposable test database")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.Database != "netcore_webhook_migration_test" {
		t.Fatal("DSN must point to the dedicated netcore_webhook_migration_test database")
	}
	ctx := context.Background()
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var existing bool
	if err := conn.QueryRow(ctx, `SELECT to_regclass('public.integration_providers') IS NOT NULL`).Scan(&existing); err != nil || existing {
		t.Fatal("test database must not contain public.integration_providers")
	}
	_, err = conn.Exec(ctx, `CREATE TABLE public.integration_providers (
	 provider text NOT NULL, sender_email text, paystack_mode text,
	 CONSTRAINT integration_providers_provider_check CHECK (provider IN ('resend','paystack','squad','palmpay')),
	 CONSTRAINT integration_providers_provider_metadata_coherent CHECK ((provider='resend' AND sender_email IS NOT NULL AND paystack_mode IS NULL) OR (provider IN ('paystack','squad','palmpay') AND sender_email IS NULL AND paystack_mode IS NOT NULL)))`)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, `DROP TABLE public.integration_providers`)
	if _, err := conn.Exec(ctx, `INSERT INTO public.integration_providers VALUES ('resend','test@example.com',NULL),('paystack',NULL,'LIVE'),('squad',NULL,'TEST'),('palmpay',NULL,'LIVE')`); err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("0074_monnify_configuration.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO public.integration_providers VALUES ('monnify',NULL,'TEST')`); err != nil {
		t.Fatalf("Monnify rejected: %v", err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO public.integration_providers VALUES ('monnify','invalid@example.com','TEST')`); err == nil {
		t.Fatal("invalid Monnify metadata accepted")
	}
	if _, err := conn.Exec(ctx, `INSERT INTO public.integration_providers VALUES ('unknown',NULL,'TEST')`); err == nil {
		t.Fatal("unknown provider accepted")
	}
}

func TestRestorePaymentIdentityPostgres(t *testing.T) {
	dsn := os.Getenv("NETCORE_WEBHOOK_MIGRATION_TEST_DSN")
	if dsn == "" {
		t.Skip("set NETCORE_WEBHOOK_MIGRATION_TEST_DSN to the disposable test database")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.Database != "netcore_webhook_migration_test" {
		t.Fatal("DSN must point to the dedicated netcore_webhook_migration_test database")
	}
	ctx := context.Background()
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var existing bool
	if err := conn.QueryRow(ctx, `SELECT to_regclass('public.payments') IS NOT NULL`).Scan(&existing); err != nil || existing {
		t.Fatal("test database must not contain public.payments")
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE public.payments (id uuid NOT NULL, gateway text NOT NULL, provider_reference text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, `DROP TABLE public.payments`)
	migration, err := os.ReadFile("0076_restore_payment_identity.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	apply := func() error { _, err := conn.Exec(ctx, string(migration)); return err }
	if _, err := conn.Exec(ctx, `INSERT INTO public.payments VALUES ('00000000-0000-0000-0000-000000000001','monnify','ref'),('00000000-0000-0000-0000-000000000002','monnify','ref')`); err != nil {
		t.Fatal(err)
	}
	if err := apply(); err == nil || !strings.Contains(err.Error(), "duplicate payment references") {
		t.Fatalf("expected duplicate rejection: %v", err)
	}
	if _, err := conn.Exec(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM public.payments WHERE id = '00000000-0000-0000-0000-000000000002'`); err != nil {
		t.Fatal(err)
	}
	if err := apply(); err != nil {
		t.Fatalf("repair: %v", err)
	}
	if err := apply(); err != nil {
		t.Fatalf("repeat repair: %v", err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO public.payments VALUES ('00000000-0000-0000-0000-000000000003','monnify','ref')`); err == nil {
		t.Fatal("duplicate payment reference accepted")
	}
	if _, err := conn.Exec(ctx, `INSERT INTO public.payments VALUES ('00000000-0000-0000-0000-000000000001','monnify','other')`); err == nil {
		t.Fatal("duplicate payment ID accepted")
	}
}

func TestRestoreGatewaySelectionIdentityPostgres(t *testing.T) {
	dsn := os.Getenv("NETCORE_WEBHOOK_MIGRATION_TEST_DSN")
	if dsn == "" {
		t.Skip("set NETCORE_WEBHOOK_MIGRATION_TEST_DSN to the disposable test database")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.Database != "netcore_webhook_migration_test" {
		t.Fatal("DSN must point to the dedicated netcore_webhook_migration_test database")
	}
	ctx := context.Background()
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var existing bool
	if err := conn.QueryRow(ctx, `SELECT to_regclass('public.integration_providers') IS NOT NULL`).Scan(&existing); err != nil || existing {
		t.Fatal("test database must not contain public.integration_providers")
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE public.integration_providers (tenant_id uuid NOT NULL, provider text NOT NULL, is_payment_default boolean NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, `DROP TABLE public.integration_providers`)
	migration, err := os.ReadFile("0077_restore_gateway_selection_identity.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	apply := func() error { _, err := conn.Exec(ctx, string(migration)); return err }
	if _, err := conn.Exec(ctx, `INSERT INTO public.integration_providers VALUES ('00000000-0000-0000-0000-000000000001','monnify',true),('00000000-0000-0000-0000-000000000001','squad',true)`); err != nil {
		t.Fatal(err)
	}
	if err := apply(); err == nil || !strings.Contains(err.Error(), "multiple default payment gateways") {
		t.Fatalf("expected duplicate rejection: %v", err)
	}
	if _, err := conn.Exec(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `UPDATE public.integration_providers SET is_payment_default = false WHERE provider = 'squad'`); err != nil {
		t.Fatal(err)
	}
	if err := apply(); err != nil {
		t.Fatalf("repair: %v", err)
	}
	if err := apply(); err != nil {
		t.Fatalf("repeat repair: %v", err)
	}
	if _, err := conn.Exec(ctx, `UPDATE public.integration_providers SET is_payment_default = true WHERE provider = 'squad'`); err == nil {
		t.Fatal("two selected gateways accepted")
	}
}
