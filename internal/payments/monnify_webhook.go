package payments

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/netcore-isp/netcore/internal/integrations"
)

// Unsigned requests, including unsigned sandbox callbacks, fail closed.
func (*TenantMonnifyGateway) SignatureHeader() string { return "monnify-signature" }
func (g *TenantMonnifyGateway) VerifyWebhookSignature(ctx context.Context, raw []byte, signature string) error {
	if !g.Available() || len(raw) == 0 || len(raw) > 65536 {
		return ErrWebhookInvalid
	}
	supplied, err := hex.DecodeString(strings.TrimSpace(signature))
	if err != nil || len(supplied) != sha512.Size {
		return ErrWebhookInvalid
	}
	credential, _, err := g.resolver.Resolve(ctx, g.tenantID, integrations.ProviderMonnify)
	if err != nil {
		return ErrGatewayUnavailable
	}
	defer clear(credential)
	decoded, err := integrations.DecodeMonnifyCredential(credential)
	if err != nil {
		return ErrGatewayUnavailable
	}
	mac := hmac.New(sha512.New, []byte(decoded.SecretKey))
	_, _ = mac.Write(raw)
	if !hmac.Equal(mac.Sum(nil), supplied) {
		return ErrWebhookInvalid
	}
	return nil
}
func (*TenantMonnifyGateway) ParseWebhook(raw []byte) (GatewayWebhook, error) {
	var payload struct {
		EventType string `json:"eventType"`
		EventData struct {
			PaymentReference     string `json:"paymentReference"`
			TransactionReference string `json:"transactionReference"`
		} `json:"eventData"`
	}
	// Some relays deliver the webhook as a JSON string containing the original
	// JSON document. Normalize exactly one wrapper after signature validation.
	normalized := bytes.TrimSpace(raw)
	if len(normalized) > 0 && normalized[0] == '"' {
		var wrapped string
		if err := json.Unmarshal(normalized, &wrapped); err != nil || len(wrapped) == 0 || len(wrapped) > 65536 {
			return GatewayWebhook{}, ErrWebhookInvalid
		}
		normalized = []byte(wrapped)
	}
	decoder := json.NewDecoder(bytes.NewReader(normalized))
	if err := decoder.Decode(&payload); err != nil {
		return GatewayWebhook{}, ErrWebhookInvalid
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return GatewayWebhook{}, ErrWebhookInvalid
	}
	event := strings.TrimSpace(payload.EventType)
	ref := strings.TrimSpace(payload.EventData.PaymentReference)
	transaction := strings.TrimSpace(payload.EventData.TransactionReference)
	if event != "SUCCESSFUL_TRANSACTION" || !validReference(ref) || transaction == "" || len(transaction) > 180 || strings.ContainsAny(transaction, "\r\n\x00") {
		return GatewayWebhook{}, ErrWebhookInvalid
	}
	return GatewayWebhook{Provider: "monnify", EventID: event + ":" + transaction, EventType: event, Reference: ref}, nil
}
