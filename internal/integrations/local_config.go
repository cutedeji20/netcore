package integrations

import (
	"errors"
	"os"
	"strings"

	"github.com/netcore-isp/netcore/pkg/crypto/envelope"
)

// ConfigureLocalCredentialWrites switches new provider envelopes to a local
// versioned key, while retaining the legacy wrapper for existing records.
func ConfigureLocalCredentialWrites(legacy KeyWrapper) (KeyWrapper, error) {
	path, id := os.Getenv("NETCORE_PROVIDER_LOCAL_KEY_FILE"), os.Getenv("NETCORE_PROVIDER_LOCAL_KEY_ID")
	if path == "" && id == "" {
		return legacy, nil
	}
	if path == "" || !strings.HasPrefix(id, "hostinger-provider:") || strings.TrimSpace(id) != id || len(id) <= len("hostinger-provider:") {
		return nil, errors.New("invalid local provider key configuration")
	}
	key, err := envelope.NewLocalWrapper(path, id)
	if err != nil {
		return nil, err
	}
	return envelope.MigratingWrapper{Current: key, Legacy: legacy}, nil
}
