// Command worker is the NetCore background-process entry point.
//
// The job queue is added with the business workflows in later phases. This
// process is intentionally separate from the HTTP API now, so it has the
// correct lifecycle, dependency ownership, and container entry point before
// those jobs arrive.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/netcore-isp/netcore/internal/cache"
	"github.com/netcore-isp/netcore/internal/config"
	"github.com/netcore-isp/netcore/internal/database"
	"github.com/netcore-isp/netcore/internal/integrations"
	"github.com/netcore-isp/netcore/internal/logger"
	"github.com/netcore-isp/netcore/internal/notify"
	"github.com/netcore-isp/netcore/internal/payments"
	"github.com/netcore-isp/netcore/internal/radiuscoa"
	"github.com/netcore-isp/netcore/internal/routertelemetry"
	"github.com/netcore-isp/netcore/internal/secrets"
	"github.com/netcore-isp/netcore/internal/subscriptions"
	"github.com/netcore-isp/netcore/internal/vouchers"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	log := logger.New(os.Stdout, logger.Options{
		Level:       slog.LevelInfo,
		ServiceName: cfg.ServiceName,
		Env:         string(cfg.Env),
	})
	slog.SetDefault(log)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), cfg.Database.ConnectTimeout)
	defer cancelStartup()
	postgres, err := database.Open(startupCtx, cfg.Database)
	if err != nil {
		return err
	}
	defer postgres.Close()

	redisClient := cache.New(cfg.Redis)
	defer func() {
		if err := redisClient.Close(); err != nil {
			log.Warn("redis client close failed", slog.String("error", err.Error()))
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tenant, found, err := postgres.ResolveActiveTenant(startupCtx, cfg.Portal.TenantSlug)
	if err != nil {
		return fmt.Errorf("resolve expiry portal tenant: %w", err)
	}
	if !found || tenant.ID == "" {
		return fmt.Errorf("expiry portal tenant is not active")
	}
	var telemetry *routertelemetry.Collector
	if configFile := os.Getenv("NETCORE_ROUTER_TELEMETRY_CONFIG_FILE"); configFile != "" {
		telemetry, err = routertelemetry.NewCollector(postgres, configFile)
		if err != nil {
			return fmt.Errorf("configure router telemetry: %w", err)
		}
	}
	coaProcessor, err := configuredCoAProcessor(cfg, postgres, tenant.ID)
	if err != nil {
		return err
	}

	webhookProcessors, err := configuredWebhookProcessors(startupCtx, cfg, postgres)
	if err != nil {
		return err
	}
	receiptProcessor, err := configuredReceiptProcessor(startupCtx, cfg, postgres)
	if err != nil {
		return err
	}
	expiryStore, err := subscriptions.NewPostgresStore(postgres)
	if err != nil {
		return err
	}
	expiryProcessor, err := subscriptions.NewExpiryProcessor(expiryStore)
	if err != nil {
		return err
	}
	voucherStore, err := vouchers.NewPostgresStore(postgres)
	if err != nil {
		return err
	}
	voucherActivationProcessor, err := vouchers.NewActivationProcessor(voucherStore)
	if err != nil {
		return err
	}
	log.Info("worker started", slog.Bool("webhooks_enabled", len(webhookProcessors) > 0), slog.Bool("receipts_enabled", receiptProcessor != nil), slog.Bool("expiry_enforcement_enabled", true), slog.Bool("voucher_activation_enabled", true), slog.Bool("router_telemetry_enabled", telemetry != nil), slog.Bool("device_disconnect_enabled", coaProcessor != nil))
	ticker := time.NewTicker(cfg.Payments.WebhookPollInterval)
	defer ticker.Stop()
	nextExpiry := time.Time{}
	nextTelemetry := time.Time{}
	for {
		worked := false
		if telemetry != nil && (nextTelemetry.IsZero() || !time.Now().Before(nextTelemetry)) {
			pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			if err := telemetry.Poll(pollCtx, tenant.ID); err != nil {
				log.Error("router telemetry polling failed", slog.String("error", err.Error()))
			}
			cancel()
			nextTelemetry = time.Now().Add(time.Minute)
		}
		if nextExpiry.IsZero() || !time.Now().Before(nextExpiry) {
			expired, err := expiryProcessor.Process(ctx, tenant.ID)
			if err != nil {
				log.Error("subscription expiry processing failed", slog.String("error", err.Error()))
			} else if expired > 0 {
				log.Info("subscriptions expired", slog.Int("count", expired))
			}
			activated, activationErr := voucherActivationProcessor.Process(ctx, tenant.ID)
			if activationErr != nil {
				log.Error("queued voucher activation failed", slog.String("error", activationErr.Error()))
			} else if activated > 0 {
				log.Info("queued vouchers activated", slog.Int("count", activated))
			}
			nextExpiry = time.Now().Add(time.Minute)
		}
		if coaProcessor != nil {
			coaCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			if _, err := coaProcessor.ProcessOne(coaCtx); err != nil {
				log.Error("device disconnect processing failed", slog.String("error", err.Error()))
			}
			cancel()
		}
		for _, webhookProcessor := range webhookProcessors {
			webhookWorked, err := webhookProcessor.ProcessOne(ctx)
			if err != nil {
				log.Error("payment webhook processing failed", slog.String("error", err.Error()))
			} else if webhookWorked {
				worked = true
			}
		}
		if receiptProcessor != nil {
			receiptWorked, err := receiptProcessor.ProcessOne(ctx)
			if err != nil {
				log.Error("payment receipt processing failed", slog.String("error", err.Error()))
			} else if receiptWorked {
				worked = true
			}
		}
		if worked {
			continue
		}
		select {
		case <-ctx.Done():
			log.Info("worker shutdown signal received")
			return nil
		case <-ticker.C:
		}
	}
}

func configuredCoAProcessor(cfg *config.Config, db *database.Pool, tenantID string) (*radiuscoa.Processor, error) {
	if cfg == nil || db == nil || tenantID == "" {
		return nil, fmt.Errorf("device disconnect configuration is required")
	}
	if strings.TrimSpace(cfg.Secrets.Ref) == "" || strings.ToLower(strings.TrimSpace(cfg.Secrets.Backend)) != "sops" {
		return nil, nil
	}
	secretStore, err := secrets.NewSOPSFileStore(cfg.Secrets.Ref)
	if err != nil {
		return nil, fmt.Errorf("configure device disconnect secrets: %w", err)
	}
	queue, err := radiuscoa.NewPostgresQueueStore(db, tenantID)
	if err != nil {
		return nil, err
	}
	return &radiuscoa.Processor{Store: queue, Secrets: secretStore, Client: radiuscoa.Client{Network: "udp", Timeout: 5 * time.Second}, Retry: time.Minute}, nil
}

func configuredWebhookProcessors(ctx context.Context, cfg *config.Config, db *database.Pool) ([]*payments.WebhookProcessor, error) {
	if cfg == nil || db == nil {
		return nil, fmt.Errorf("payment worker configuration is required")
	}
	tenant, found, err := db.ResolveActiveTenant(ctx, cfg.Portal.TenantSlug)
	if err != nil {
		return nil, fmt.Errorf("resolve webhook portal tenant: %w", err)
	}
	if !found || tenant.ID == "" {
		return nil, fmt.Errorf("webhook portal tenant is not active")
	}
	store, err := integrations.NewPostgresStore(db)
	if err != nil {
		return nil, err
	}
	wrapper, err := configuredIntegrationKeyWrapper(cfg)
	if err != nil {
		return nil, err
	}
	credentials, err := integrations.NewCredentialResolver(store, wrapper)
	if err != nil {
		return nil, err
	}
	squad, err := payments.NewTenantSquadGateway(credentials, tenant.ID, nil)
	if err != nil {
		return nil, err
	}
	paystack, err := payments.NewTenantPaystackGateway(credentials, tenant.ID, nil)
	if err != nil {
		return nil, err
	}
	palmpay, err := payments.NewTenantPalmPayGateway(credentials, tenant.ID, nil)
	if err != nil {
		return nil, err
	}
	monnify, err := payments.NewTenantMonnifyGateway(credentials, tenant.ID, nil)
	if err != nil {
		return nil, err
	}
	gateways := []payments.Gateway{squad, paystack, palmpay, monnify}
	var gateway payments.Gateway
	switch strings.ToLower(strings.TrimSpace(cfg.Payments.Gateway)) {
	case "disabled", "squad", "":
		gateway = squad
	case "paystack":
		gateway = paystack
	case "palmpay":
		gateway = palmpay
	default:
		return nil, fmt.Errorf("unsupported payment gateway %q", cfg.Payments.Gateway)
	}
	paymentStore, err := payments.NewPostgresStore(db, true)
	if err != nil {
		return nil, err
	}
	service, err := payments.NewService(paymentStore, gateway)
	if err != nil {
		return nil, err
	}
	if err := service.ConfigureGateways(gateways...); err != nil {
		return nil, err
	}
	if err := service.ConfigureGatewaySelector(credentials); err != nil {
		return nil, err
	}
	if cfg.VoucherCrypto.Backend == "azure-key-vault" {
		voucherStore, err := vouchers.NewPostgresStore(db)
		if err != nil {
			return nil, err
		}
		voucherWrapper, err := configuredVoucherKeyWrapper(cfg)
		if err != nil {
			return nil, err
		}
		_, voucherKeyID, keyErr := integrations.ConfigureLocalVoucherWrites(voucherWrapper, cfg.VoucherCrypto.KEKID)
		if keyErr != nil {
			return nil, keyErr
		}
		issuer, err := vouchers.NewIssuer(voucherStore, voucherWrapper, voucherKeyID)
		if err != nil {
			return nil, err
		}
		if err := service.ConfigureVoucherOrders(paymentStore, issuer); err != nil {
			return nil, err
		}
	}
	processors := make([]*payments.WebhookProcessor, 0, len(gateways))
	for _, registered := range gateways {
		processor, err := payments.NewWebhookProcessor(paymentStore, service, registered.Name(), cfg.Payments.WebhookMaxAttempts)
		if err != nil {
			return nil, err
		}
		processors = append(processors, processor)
	}
	return processors, nil
}

func configuredReceiptProcessor(ctx context.Context, cfg *config.Config, db *database.Pool) (*payments.ReceiptProcessor, error) {
	if cfg == nil || db == nil {
		return nil, fmt.Errorf("payment worker configuration is required")
	}
	tenant, found, err := db.ResolveActiveTenant(ctx, cfg.Portal.TenantSlug)
	if err != nil {
		return nil, fmt.Errorf("resolve receipt portal tenant: %w", err)
	}
	if !found || tenant.ID == "" {
		return nil, fmt.Errorf("receipt portal tenant is not active")
	}
	store, err := integrations.NewPostgresStore(db)
	if err != nil {
		return nil, err
	}
	wrapper, err := configuredIntegrationKeyWrapper(cfg)
	if err != nil {
		return nil, err
	}
	credentials, err := integrations.NewCredentialResolver(store, wrapper)
	if err != nil {
		return nil, err
	}
	return configuredReceiptProcessorWithCredentialResolver(cfg, db, tenant.ID, credentials)
}

func configuredReceiptProcessorWithCredentialResolver(cfg *config.Config, db *database.Pool, tenantID string, resolver notify.TenantResendCredentialResolver) (*payments.ReceiptProcessor, error) {
	if cfg == nil || db == nil || tenantID == "" || resolver == nil {
		return nil, fmt.Errorf("payment worker configuration is required")
	}
	notifier, err := notify.NewTenantResendNotifier(resolver, tenantID, nil)
	if err != nil {
		return nil, err
	}
	paymentStore, err := payments.NewPostgresStore(db, true)
	if err != nil {
		return nil, err
	}
	return payments.NewReceiptProcessor(paymentStore, notifier, cfg.Payments.WebhookMaxAttempts)
}
