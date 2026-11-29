package integrations

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/netcore-isp/netcore/internal/auth"
)

func TestHTTPProviderValidatorSendsResendConfirmationToAuthenticatedAdministrator(t *testing.T) {
	var request struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/emails" || r.Header.Get("Authorization") != "Bearer re_test_dashboard_key" {
			t.Fatalf("request = %s %s %q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = time.Second
	validator, err := NewHTTPProviderValidator(client)
	if err != nil {
		t.Fatal(err)
	}
	validator.resendBaseURL = server.URL
	err = validator.Validate(context.Background(), ConfigureInput{
		Principal: auth.Principal{TenantID: "tenant-a", UserID: "staff-a", Email: "administrator@example.test"},
		Provider:  ProviderResend, Credential: []byte("re_test_dashboard_key"), SenderEmail: "NetCore <access@example.test>",
	})
	if err != nil || request.From != "NetCore <access@example.test>" || request.To != "administrator@example.test" {
		t.Fatalf("Validate error=%v request=%#v", err, request)
	}
}

func TestHTTPProviderValidatorChecksPaystackBalance(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/balance" || r.Header.Get("Authorization") != "Bearer sk_test_dashboard_key" {
			t.Fatalf("request = %s %s %q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"status":true,"data":[{"currency":"NGN","balance":0}]}`))
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = time.Second
	validator, err := NewHTTPProviderValidator(client)
	if err != nil {
		t.Fatal(err)
	}
	validator.paystackBaseURL = server.URL
	err = validator.Validate(context.Background(), ConfigureInput{
		Principal: auth.Principal{TenantID: "tenant-a", UserID: "staff-a", Email: "administrator@example.test"},
		Provider:  ProviderPaystack, Credential: []byte("sk_test_dashboard_key"), PaystackMode: "TEST",
	})
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestHTTPProviderValidatorChecksSquadTransactions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/transaction" || r.Header.Get("Authorization") != "Bearer sk_test_squad_key" {
			t.Fatalf("request = %s %s %q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		query := r.URL.Query()
		if query.Get("page") != "1" || query.Get("perpage") != "1" || query.Get("start_date") == "" || query.Get("end_date") == "" {
			t.Fatalf("unexpected transaction query: %v", query)
		}
		_, _ = w.Write([]byte(`{"success":true,"data":[]}`))
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = time.Second
	validator, err := NewHTTPProviderValidator(client)
	if err != nil {
		t.Fatal(err)
	}
	validator.squadSandboxBaseURL = server.URL
	err = validator.Validate(context.Background(), ConfigureInput{
		Principal: auth.Principal{TenantID: "tenant-a", UserID: "staff-a", Email: "administrator@example.test"},
		Provider:  ProviderSquad, Credential: []byte("sk_test_squad_key"), SquadMode: "TEST",
	})
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestMonnifyAuthenticationValidation(t *testing.T) {
	for _, tc := range []struct {
		name, mode, response string
		status               int
		wantOK               bool
	}{
		{"valid", "TEST", `{"requestSuccessful":true,"responseBody":{"accessToken":"token"}}`, 200, true},
		{"provider rejected", "TEST", `{"requestSuccessful":false}`, 200, false},
		{"missing token", "TEST", `{"requestSuccessful":true,"responseBody":{}}`, 200, false},
		{"wrong mode", "LIVE", `{"requestSuccessful":true,"responseBody":{"accessToken":"token"}}`, 200, false},
		{"redirect", "TEST", ``, 302, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				key, secret, ok := r.BasicAuth()
				if r.URL.Path != "/api/v1/auth/login" || r.Method != http.MethodPost || !ok || key != "api" || secret != "secret" {
					t.Error("incorrect authentication request")
				}
				if tc.status == 302 {
					w.Header().Set("Location", "/redirected")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.response))
			}))
			defer server.Close()
			client := server.Client()
			client.Timeout = time.Second
			validator, err := NewHTTPProviderValidator(client)
			if err != nil {
				t.Fatal(err)
			}
			validator.monnifyTestBaseURL = server.URL
			credential, err := EncodeMonnifyCredential(MonnifyCredential{APIKey: "api", SecretKey: "secret", ContractCode: "contract", Mode: "TEST"})
			if err != nil {
				t.Fatal(err)
			}
			err = validator.Validate(context.Background(), ConfigureInput{Provider: ProviderMonnify, Credential: credential, PaystackMode: tc.mode})
			if (err == nil) != tc.wantOK {
				t.Fatalf("validation error=%v", err)
			}
		})
	}
}
