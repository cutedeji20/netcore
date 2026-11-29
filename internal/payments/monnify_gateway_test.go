package payments

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMonnifyCheckoutAndVerification(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/login":
			a, b, ok := r.BasicAuth()
			if !ok || a != "test-api" || b != "test-secret" {
				t.Error("invalid authentication")
			}
			w.Write([]byte(`{"requestSuccessful":true,"responseBody":{"accessToken":"token"}}`))
		case "/api/v1/merchant/transactions/init-transaction":
			var body map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if string(body["amount"]) != "12.34" {
				t.Errorf("wrong amount: %s", body["amount"])
			}
			w.Write([]byte(`{"requestSuccessful":true,"responseBody":{"checkoutUrl":"https://checkout.example/abc","paymentReference":"pay-0123456789abcdef0123456789ab"}}`))
		case "/api/v2/merchant/transactions/query":
			if r.URL.Query().Get("paymentReference") != "pay-0123456789abcdef0123456789ab" {
				t.Error("wrong reference")
			}
			w.Write([]byte(`{"requestSuccessful":true,"responseBody":{"paymentReference":"pay-0123456789abcdef0123456789ab","paymentStatus":"PAID","amountPaid":12.34,"currencyCode":"NGN","paidOn":"2026-01-01T10:30:00.000+0000"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 5 * time.Second
	g, err := NewMonnifyGateway("test-api", "test-secret", "contract", "TEST", client)
	if err != nil {
		t.Fatal(err)
	}
	g.baseURL = server.URL
	checkout, err := g.Initialize(context.Background(), GatewayInitialization{Reference: "pay-0123456789abcdef0123456789ab", AmountMinor: 1234, Currency: "NGN", CustomerEmail: "test@example.com", CallbackURL: "https://example.com/portal"})
	if err != nil || checkout.AuthorizationURL == "" {
		t.Fatalf("checkout: %v", err)
	}
	result, err := g.Verify(context.Background(), "pay-0123456789abcdef0123456789ab")
	if err != nil || result.Status != StatusSuccess || result.AmountMinor != 1234 {
		t.Fatalf("verification: %+v %v", result, err)
	}
}

func TestMonnifyRejectsInvalidProviderResponses(t *testing.T) {
	for _, tc := range []struct {
		name, response string
	}{
		{"missing reference", `{"requestSuccessful":true,"responseBody":{"checkoutUrl":"https://checkout.example/abc"}}`},
		{"wrong reference", `{"requestSuccessful":true,"responseBody":{"checkoutUrl":"https://checkout.example/abc","paymentReference":"other"}}`},
		{"trailing JSON", `{"requestSuccessful":true,"responseBody":{"checkoutUrl":"https://checkout.example/abc","paymentReference":"pay-0123456789abcdef0123456789ab"}} {}`},
		{"oversized", `{"requestSuccessful":true,"responseBody":{"checkoutUrl":"https://checkout.example/abc","paymentReference":"pay-0123456789abcdef0123456789ab"}}` + strings.Repeat(" ", 65537)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/auth/login" {
					_, _ = w.Write([]byte(`{"requestSuccessful":true,"responseBody":{"accessToken":"token"}}`))
					return
				}
				_, _ = w.Write([]byte(tc.response))
			}))
			defer server.Close()
			client := server.Client()
			client.Timeout = 5 * time.Second
			g, err := NewMonnifyGateway("key", "secret", "contract", "TEST", client)
			if err != nil {
				t.Fatal(err)
			}
			g.baseURL = server.URL
			_, err = g.Initialize(context.Background(), GatewayInitialization{Reference: "pay-0123456789abcdef0123456789ab", AmountMinor: 1234, Currency: "NGN", CustomerEmail: "test@example.com", CallbackURL: "https://example.com/portal"})
			if err == nil {
				t.Fatal("accepted invalid provider response")
			}
		})
	}
}
