package integrations

import (
	"errors"
	"os"
	"strings"

	"github.com/netcore-isp/netcore/pkg/crypto/envelope"
)

// ConfigureLocalVoucherWrites routes new voucher envelopes to the local key
// while retaining the legacy wrapper for old records.
func ConfigureLocalVoucherWrites(legacy KeyWrapper, legacyID string) (KeyWrapper, string, error) {
	path, id := os.Getenv("NETCORE_VOUCHER_LOCAL_KEY_FILE"), os.Getenv("NETCORE_VOUCHER_LOCAL_KEY_ID")
	if path == "" && id == "" {
		return legacy, legacyID, nil
	}
	if path == "" || !strings.HasPrefix(id, "hostinger-voucher:") || strings.TrimSpace(id) != id || len(id) <= len("hostinger-voucher:") {
		return nil, "", errors.New("invalid local voucher key configuration")
	}
	key, err := envelope.NewLocalWrapper(path, id)
	if err != nil {
		return nil, "", err
	}
	return envelope.MigratingWrapper{Current: key, Legacy: legacy}, id, nil
}
