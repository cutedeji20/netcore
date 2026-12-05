package payments

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type failingMonnifyBody struct{}

func (failingMonnifyBody) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (failingMonnifyBody) Close() error             { return nil }

type monnifyTestTransport func(*http.Request) (*http.Response, error)

func TestMonnifyDiagnosticClasses(t *testing.T) {
	if monnifyContentType("text/html; charset=utf-8") != "html" || monnifyContentType("sensitive@example.test") != "other_or_missing" {
		t.Fatal("content type classification")
	}
	if monnifyBodyPrefix([]byte("  <html>secret")) != "markup_like" || monnifyBodyPrefix([]byte("  {\"secret\":1")) != "json_like" {
		t.Fatal("body classification")
	}
	if monnifyRejectionClass([]byte(`{"responseMessage":"Payment reference already exists"}`)) != "possible_duplicate_reference" {
		t.Fatal("duplicate classification")
	}
	if monnifyRejectionClass([]byte(`{"responseMessage":"private@example.test"}`)) != "unclassified" {
		t.Fatal("unrecognized rejection")
	}
}

func (f monnifyTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMonnifyResponseFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     io.ReadCloser
		expected string
	}{
		{"read error", failingMonnifyBody{}, `"reason":"response_read","error_class":"unexpected_eof"`},
		{"oversized", io.NopCloser(strings.NewReader(strings.Repeat("x", monnifyResponseLimit+1))), `"reason":"response_too_large"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			defer slog.SetDefault(previous)
			client := &http.Client{Timeout: time.Second, Transport: monnifyTestTransport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: tc.body, Header: make(http.Header)}, nil
			})}
			g, err := NewMonnifyGateway("key", "secret", "contract", "TEST", client)
			if err != nil {
				t.Fatal(err)
			}
			req, _ := http.NewRequest(http.MethodPost, "https://example.test/api/v1/merchant/transactions/init-transaction", nil)
			if err := g.read(req, &struct{}{}); err == nil {
				t.Fatal("expected failure")
			}
			if !strings.Contains(logs.String(), tc.expected) {
				t.Fatalf("unexpected diagnostic: %s", logs.String())
			}
		})
	}
}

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

func TestMonnifyFailureDiagnosticsDoNotLogResponseSecrets(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"secret":"sensitive-response"}`))
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = time.Second
	g, err := NewMonnifyGateway("api", "sensitive-key", "contract", "TEST", client)
	if err != nil {
		t.Fatal(err)
	}
	g.baseURL = server.URL
	_, err = g.Initialize(context.Background(), GatewayInitialization{Reference: "pay-0123456789abcdef0123456789ab", AmountMinor: 1234, Currency: "NGN", CustomerEmail: "private@example.test", CallbackURL: "https://example.com/portal"})
	if err == nil {
		t.Fatal("rejected request succeeded")
	}
	output := logs.String()
	if !strings.Contains(output, `"phase":"authentication"`) || !strings.Contains(output, `"http_status":401`) {
		t.Fatalf("missing safe status fields: %s", output)
	}
	for _, secret := range []string{"sensitive-response", "sensitive-key", "private@example.test"} {
		if strings.Contains(output, secret) {
			t.Fatal("sensitive value logged")
		}
	}
}

func TestMonnifyRejectsInvalidProviderResponses(t *testing.T) {
	for _, tc := range []struct {
		name, response string
	}{
		{"missing reference", `{"requestSuccessful":true,"responseBody":{"checkoutUrl":"https://checkout.example/abc"}}`},
		{"wrong reference", `{"requestSuccessful":true,"responseBody":{"checkoutUrl":"https://checkout.example/abc","paymentReference":"other"}}`},
		{"trailing JSON", `{"requestSuccessful":true,"responseBody":{"checkoutUrl":"https://checkout.example/abc","paymentReference":"pay-0123456789abcdef0123456789ab"}} {}`},
		{"oversized", `{"requestSuccessful":true,"responseBody":{"checkoutUrl":"https://checkout.example/abc","paymentReference":"pay-0123456789abcdef0123456789ab"}}` + strings.Repeat(" ", monnifyResponseLimit+1)},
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
