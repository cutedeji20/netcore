package payments

import (
	"context"
	"net/http"
	"strings"

	"github.com/netcore-isp/netcore/internal/integrations"
)

// TenantMonnifyGateway resolves the current encrypted credential for each
// operation. Customer payment operations require live credentials.
type TenantMonnifyGateway struct {
	resolver TenantPaystackCredentialResolver
	tenantID string
	client   *http.Client
}

func NewTenantMonnifyGateway(resolver TenantPaystackCredentialResolver, tenantID string, client *http.Client) (*TenantMonnifyGateway, error) {
	if resolver == nil || strings.TrimSpace(tenantID) == "" || (client != nil && client.Timeout <= 0) {
		return nil, ErrGatewayUnavailable
	}
	return &TenantMonnifyGateway{resolver: resolver, tenantID: strings.TrimSpace(tenantID), client: client}, nil
}
func (*TenantMonnifyGateway) Name() string { return "monnify" }
func (g *TenantMonnifyGateway) Available() bool {
	return g != nil && g.resolver != nil && g.tenantID != ""
}
func (g *TenantMonnifyGateway) gateway(ctx context.Context) (*MonnifyGateway, error) {
	if !g.Available() {
		return nil, ErrGatewayUnavailable
	}
	raw, metadata, err := g.resolver.Resolve(ctx, g.tenantID, integrations.ProviderMonnify)
	if err != nil {
		return nil, ErrGatewayUnavailable
	}
	defer clear(raw)
	credential, err := integrations.DecodeMonnifyCredential(raw)
	if err != nil || credential.Mode != metadata.PaystackMode {
		return nil, ErrGatewayUnavailable
	}
	return NewMonnifyGateway(credential.APIKey, credential.SecretKey, credential.ContractCode, credential.Mode, g.client)
}
func (g *TenantMonnifyGateway) Check(ctx context.Context) error {
	gateway, err := g.gateway(ctx)
	if err != nil || gateway.baseURL != "https://api.monnify.com" {
		return ErrGatewayUnavailable
	}
	return nil
}
func (g *TenantMonnifyGateway) Initialize(ctx context.Context, in GatewayInitialization) (GatewayCheckout, error) {
	gateway, err := g.gateway(ctx)
	if err != nil {
		return GatewayCheckout{}, err
	}
	// Sandbox transactions must not create real customer access.
	if gateway.baseURL != "https://api.monnify.com" {
		return GatewayCheckout{}, ErrGatewayUnavailable
	}
	return gateway.Initialize(ctx, in)
}
func (g *TenantMonnifyGateway) Verify(ctx context.Context, reference string) (GatewayVerification, error) {
	gateway, err := g.gateway(ctx)
	if err != nil {
		return GatewayVerification{}, err
	}
	if gateway.baseURL != "https://api.monnify.com" {
		return GatewayVerification{}, ErrGatewayUnavailable
	}
	return gateway.Verify(ctx, reference)
}
