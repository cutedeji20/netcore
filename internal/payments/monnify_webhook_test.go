package payments

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMonnifyWebhookRejectsMissingAndTamperedSignatures(t *testing.T) {
	resolver := &monnifyResolverStub{mode: "TEST"}
	gateway, err := NewTenantMonnifyGateway(resolver, "tenant-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"eventType":"SUCCESSFUL_TRANSACTION","eventData":{"paymentReference":"pay-0123456789abcdef0123456789ab","transactionReference":"MNFY|123"}}`)
	if err := gateway.VerifyWebhookSignature(context.Background(), raw, ""); err == nil {
		t.Fatal("unsigned request accepted")
	}
	mac := hmac.New(sha512.New, []byte("secret"))
	mac.Write(raw)
	signature := hex.EncodeToString(mac.Sum(nil))
	if err := gateway.VerifyWebhookSignature(context.Background(), raw, signature); err != nil {
		t.Fatal(err)
	}
	if err := gateway.VerifyWebhookSignature(context.Background(), append(raw, ' '), signature); err == nil {
		t.Fatal("tampered body accepted")
	}
	event, err := gateway.ParseWebhook(raw)
	if err != nil || event.Provider != "monnify" || event.Reference != "pay-0123456789abcdef0123456789ab" {
		t.Fatalf("event=%+v err=%v", event, err)
	}
	receipt, err := NewWebhookReceipt(event, raw)
	if err != nil || len(receipt.PayloadHash) != 32 || !isChargeSuccess(receipt.Provider, receipt.EventType) {
		t.Fatalf("receipt was not accepted for durable verification: %v", err)
	}
	if _, err := gateway.ParseWebhook(append(raw, []byte(`{}`)...)); err == nil {
		t.Fatal("multiple JSON documents accepted")
	}
}

func TestMonnifyWebhookParsesSingleJSONStringWrapper(t *testing.T) {
	resolver := &monnifyResolverStub{mode: "TEST"}
	gateway, err := NewTenantMonnifyGateway(resolver, "tenant-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	inner := `{"eventData":{"transactionReference":"MNFY|75|20261212111208|325281","paymentReference":"pay-e9eed4e9062e1dd91cd38e340b73"},"eventType":"SUCCESSFUL_TRANSACTION"}`
	raw, err := json.Marshal(inner)
	if err != nil {
		t.Fatal(err)
	}
	event, err := gateway.ParseWebhook(raw)
	if err != nil || event.Reference != "pay-e9eed4e9062e1dd91cd38e340b73" {
		t.Fatalf("event=%+v err=%v", event, err)
	}
}

func TestMonnifyWebhookHTTPAndServerVerification(t *testing.T) {
	const reference = "pay-0123456789abcdef0123456789ab"
	raw := `{"eventType":"SUCCESSFUL_TRANSACTION","eventData":{"paymentReference":"` + reference + `","transactionReference":"MNFY|123"}}`
	for _, tc := range []struct {
		name, status, amount string
		wantActivation       int
	}{
		{"paid matching amount", "PAID", "12.34", 1},
		{"paid incorrect amount", "PAID", "12.35", 0},
		{"still pending", "PENDING", "0.00", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/auth/login" {
					_, _ = w.Write([]byte(`{"requestSuccessful":true,"responseBody":{"accessToken":"token"}}`))
					return
				}
				_, _ = w.Write([]byte(`{"requestSuccessful":true,"responseBody":{"paymentReference":"` + reference + `","paymentStatus":"` + tc.status + `","amountPaid":` + tc.amount + `,"currencyCode":"NGN","paidOn":"2026-01-01T10:30:00.000+0000"}}`))
			}))
			defer server.Close()
			client := server.Client()
			client.Timeout = 5 * time.Second
			provider, err := NewMonnifyGateway("api", "secret", "contract", "TEST", client)
			if err != nil {
				t.Fatal(err)
			}
			provider.baseURL = server.URL
			paymentStore := &memoryPaymentStore{payment: Payment{Gateway: "monnify", Reference: reference, AmountMinor: 1234, Currency: "NGN", Status: StatusPending}}
			service, err := NewService(paymentStore, provider)
			if err != nil {
				t.Fatal(err)
			}
			queue := &memoryWebhookStore{owner: WebhookPaymentOwner{TenantID: paymentTestTenant, UserID: paymentTestUser}, hasOwner: true}
			webhook, err := NewTenantMonnifyGateway(&monnifyResolverStub{mode: "TEST"}, "tenant-a", nil)
			if err != nil {
				t.Fatal(err)
			}
			handler, err := NewWebhookHTTP(webhook, queue, 4096)
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, "/webhooks/monnify", strings.NewReader(raw))
			response := httptest.NewRecorder()
			handler.receive(response, request)
			if response.Code != http.StatusUnauthorized || len(queue.recorded) != 0 {
				t.Fatal("unsigned callback accepted")
			}
			mac := hmac.New(sha512.New, []byte("secret"))
			_, _ = mac.Write([]byte(raw))
			request = httptest.NewRequest(http.MethodPost, "/webhooks/monnify", strings.NewReader(raw))
			request.Header.Set("monnify-signature", hex.EncodeToString(mac.Sum(nil)))
			response = httptest.NewRecorder()
			handler.receive(response, request)
			if response.Code != http.StatusOK || len(queue.recorded) != 1 {
				t.Fatalf("signed callback status=%d records=%d", response.Code, len(queue.recorded))
			}
			queue.next = QueuedWebhook{ID: "11111111-1111-4111-8111-111111111111", Provider: "monnify", EventType: monnifyChargeSuccess, Reference: reference, Attempts: 1}
			queue.hasNext = true
			processor, err := NewWebhookProcessor(queue, service, "monnify", 8)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := processor.ProcessOne(context.Background()); err != nil {
				t.Fatal(err)
			}
			if paymentStore.activateCalls != tc.wantActivation {
				t.Fatalf("activation calls=%d want %d", paymentStore.activateCalls, tc.wantActivation)
			}
		})
	}
}

// The compact JSON, sample key and digest come from Monnify's public webhook
// documentation. This verifies a provider-published vector, not live delivery.
func TestMonnifyPublishedWebhookSignatureVector(t *testing.T) {
	resolver := &monnifyResolverStub{mode: "TEST", secret: "91MUDL9N6U3BQRXBQ2PJ9M0PW4J22M1Y"}
	gateway, err := NewTenantMonnifyGateway(resolver, "tenant-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"eventData":{"product":{"reference":"111222333","type":"OFFLINE_PAYMENT_AGENT"},"transactionReference":"MNFY|76|20211117154810|000001","paymentReference":"0.01462001097368737","paidOn":"17/11/2021 3:48:10 PM","paymentDescription":"Mockaroo Jesse","metaData":{},"destinationAccountInformation":{},"paymentSourceInformation":{},"amountPaid":78000,"totalPayable":78000,"offlineProductInformation":{"code":"41470","type":"DYNAMIC"},"cardDetails":{},"paymentMethod":"CASH","currency":"NGN","settlementAmount":77600,"paymentStatus":"PAID","customer":{"name":"Mockaroo Jesse","email":"111222333@ZZAMZ4WT4Y3E.monnify"}},"eventType":"SUCCESSFUL_TRANSACTION"}`)
	const signature = "f04fb635e04d71648bd3cc7999003da6861483342c856d05ddfa9b2dafacb873b0de1d0f8f67405d0010b4348b721c49fa171d317972618debba6b638aedcd3c"
	if err := gateway.VerifyWebhookSignature(context.Background(), raw, signature); err != nil {
		t.Fatalf("published signature rejected: %v", err)
	}
	if err := gateway.VerifyWebhookSignature(context.Background(), append(raw, ' '), signature); err == nil {
		t.Fatal("modified published payload accepted")
	}
}
