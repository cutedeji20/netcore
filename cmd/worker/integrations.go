package main

import (
	"errors"

	"github.com/netcore-isp/netcore/internal/config"
	"github.com/netcore-isp/netcore/internal/integrations"
)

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
