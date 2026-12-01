package main

import (
	"errors"
	"os"
	"strings"

	"github.com/netcore-isp/netcore/internal/config"
	"github.com/netcore-isp/netcore/internal/integrations"
	"github.com/netcore-isp/netcore/pkg/crypto/envelope"
)

func configuredMFAKeyWrapper(legacy envelope.KeyWrapper) (envelope.KeyWrapper, error) {
	path := os.Getenv("NETCORE_MFA_LOCAL_KEY_FILE")
	id := os.Getenv("NETCORE_MFA_LOCAL_KEY_ID")
	if path == "" && id == "" {
		return legacy, nil
	}
	if path == "" || !strings.HasPrefix(id, "hostinger-mfa:") || strings.TrimSpace(id) != id || len(id) <= len("hostinger-mfa:") {
		return nil, errors.New("MFA local key requires a file and a hostinger-mfa: key identifier")
	}
	local, err := envelope.NewLocalWrapper(path, id)
	if err != nil {
		return nil, err
	}
	return envelope.MigratingWrapper{Current: local, Legacy: legacy}, nil
}

func configuredIntegrationKeyWrapper(cfg *config.Config) (integrations.KeyWrapper, error) {
	if cfg == nil {
		return nil, errors.New("integration configuration is required")
	}
	switch cfg.IntegrationCrypto.Backend {
	case "disabled":
		return integrations.ConfigureLocalCredentialWrites(integrations.NewUnavailableKeyWrapper())
	case "azure-key-vault":
		legacy, err := integrations.NewManagedIdentityKeyWrapper(cfg.IntegrationCrypto.KEKID)
		if err != nil {
			return nil, err
		}
		return integrations.ConfigureLocalCredentialWrites(legacy)
	default:
		return nil, errors.New("integration crypto backend is invalid")
	}
}

func configuredVoucherKeyWrapper(cfg *config.Config) (integrations.KeyWrapper, error) {
	if cfg == nil {
		return nil, errors.New("voucher configuration is required")
	}
	switch cfg.VoucherCrypto.Backend {
	case "disabled":
		return integrations.NewUnavailableKeyWrapper(), nil
	case "azure-key-vault":
		legacy, err := integrations.NewManagedIdentityKeyWrapper(cfg.VoucherCrypto.KEKID)
		if err != nil {
			return nil, err
		}
		wrapper, _, err := integrations.ConfigureLocalVoucherWrites(legacy, cfg.VoucherCrypto.KEKID)
		return wrapper, err
	default:
		return nil, errors.New("voucher crypto backend is invalid")
	}
}
