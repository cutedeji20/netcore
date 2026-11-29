package payments

import (
	"context"
	"testing"

	"github.com/netcore-isp/netcore/internal/integrations"
)

type monnifyResolverStub struct {
	mode   string
	tenant string
	secret string
}

func (s *monnifyResolverStub) Resolve(_ context.Context, tenant string, provider integrations.Provider) ([]byte, integrations.CredentialMetadata, error) {
	s.tenant = tenant
	if provider != integrations.ProviderMonnify {
		return nil, integrations.CredentialMetadata{}, ErrGatewayUnavailable
	}
	secret := s.secret
	if secret == "" {
		secret = "secret"
	}
	raw, err := integrations.EncodeMonnifyCredential(integrations.MonnifyCredential{APIKey: "api", SecretKey: secret, ContractCode: "contract", Mode: "TEST"})
	return raw, integrations.CredentialMetadata{PaystackMode: s.mode}, err
}
func TestTenantMonnifyRequiresMatchingMode(t *testing.T) {
	resolver := &monnifyResolverStub{mode: "LIVE"}
	gateway, err := NewTenantMonnifyGateway(resolver, "tenant-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = gateway.Check(context.Background()); err == nil {
		t.Fatal("mismatched mode accepted")
	}
	resolver.mode = "TEST"
	if err = gateway.Check(context.Background()); err == nil || resolver.tenant != "tenant-a" {
		t.Fatalf("sandbox credentials allowed for customer checkout: %v", err)
	}
	if _, err = gateway.Verify(context.Background(), "pay-0123456789abcdef0123456789ab"); err == nil {
		t.Fatal("sandbox verification allowed for customer payment")
	}
}
