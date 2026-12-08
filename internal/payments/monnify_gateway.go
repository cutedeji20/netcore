package payments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MonnifyGateway provides checkout and server-side transaction verification.
type MonnifyGateway struct {
	apiKey, secret, contract, baseURL string
	client                            *http.Client
}

// Keep provider responses bounded while allowing investigation of the unusually
// large JSON returned by the live checkout endpoint.
const monnifyResponseLimit = 8 * 1024 * 1024

func NewMonnifyGateway(apiKey, secret, contract, mode string, client *http.Client) (*MonnifyGateway, error) {
	if strings.TrimSpace(apiKey) == "" || strings.TrimSpace(secret) == "" || strings.TrimSpace(contract) == "" {
		return nil, ErrGatewayUnavailable
	}
	base := ""
	switch mode {
	case "TEST":
		base = "https://sandbox.monnify.com"
	case "LIVE":
		base = "https://api.monnify.com"
	default:
		return nil, ErrGatewayUnavailable
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	if client.Timeout <= 0 {
		return nil, ErrGatewayUnavailable
	}
	// Provider redirects must not carry Basic or Bearer credentials to another
	// origin. Callers receive a failure and may retry the request explicitly.
	boundedClient := *client
	boundedClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &MonnifyGateway{apiKey: apiKey, secret: secret, contract: contract, baseURL: base, client: &boundedClient}, nil
}
func (*MonnifyGateway) Name() string { return "monnify" }
func (g *MonnifyGateway) Available() bool {
	return g != nil && g.client != nil && g.apiKey != "" && g.secret != "" && g.contract != ""
}
func (g *MonnifyGateway) token(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/api/v1/auth/login", nil)
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(g.apiKey, g.secret)
	var response struct {
		Success bool `json:"requestSuccessful"`
		Body    struct {
			Token string `json:"accessToken"`
		} `json:"responseBody"`
	}
	if err = g.read(req, &response); err != nil {
		return "", ErrGatewayUnavailable
	}
	if !response.Success || response.Body.Token == "" {
		slog.Warn("monnify request failed", "phase", "authentication", "reason", "unsuccessful_or_missing_token")
		return "", ErrGatewayUnavailable
	}
	return response.Body.Token, nil
}
func (g *MonnifyGateway) read(req *http.Request, target any) error {
	phase := "transaction_verify"
	switch req.URL.Path {
	case "/api/v1/auth/login":
		phase = "authentication"
	case "/api/v1/merchant/transactions/init-transaction":
		phase = "checkout_initialize"
	}
	resp, err := g.client.Do(req)
	if err != nil {
		slog.Warn("monnify request failed", "phase", phase, "reason", "transport")
		return ErrGatewayUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, monnifyResponseLimit+1))
		class := "unclassified"
		if readErr == nil && len(body) <= monnifyResponseLimit {
			class = monnifyRejectionClass(body)
		}
		slog.Warn("monnify request failed", "phase", phase, "reason", "http_status", "http_status", resp.StatusCode, "rejection_class", class)
		return ErrGatewayUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, monnifyResponseLimit+1))
	if err != nil {
		class := "other"
		var netErr net.Error
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			class = "deadline"
		case errors.Is(err, context.Canceled):
			class = "canceled"
		case errors.Is(err, io.ErrUnexpectedEOF):
			class = "unexpected_eof"
		case errors.As(err, &netErr) && netErr.Timeout():
			class = "timeout"
		}
		slog.Warn("monnify request failed", "phase", phase, "reason", "response_read", "error_class", class, "bytes_read", len(body))
		return ErrGatewayUnavailable
	}
	if len(body) > monnifyResponseLimit {
		slog.Warn("monnify request failed", "phase", phase, "reason", "response_too_large", "bytes_read", len(body), "content_type", monnifyContentType(resp.Header.Get("Content-Type")), "body_prefix", monnifyBodyPrefix(body))
		return ErrGatewayUnavailable
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		slog.Warn("monnify request failed", "phase", phase, "reason", "invalid_response")
		return ErrGatewayUnavailable
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		slog.Warn("monnify request failed", "phase", phase, "reason", "trailing_response")
		return ErrGatewayUnavailable
	}
	return nil
}

// Log only fixed classifications; provider responses can contain secrets and PII.
func monnifyContentType(value string) string {
	value = strings.ToLower(strings.TrimSpace(strings.SplitN(value, ";", 2)[0]))
	switch value {
	case "application/json":
		return "json"
	case "text/html":
		return "html"
	default:
		return "other_or_missing"
	}
}

func monnifyBodyPrefix(body []byte) string {
	value := bytes.TrimSpace(body)
	if len(value) == 0 {
		return "empty"
	}
	if value[0] == '{' || value[0] == '[' {
		return "json_like"
	}
	if value[0] == '<' {
		return "markup_like"
	}
	return "other"
}

func monnifyRejectionClass(body []byte) string {
	var payload struct {
		Message string `json:"responseMessage"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return "unclassified"
	}
	message := strings.ToLower(payload.Message)
	if strings.Contains(message, "reference") && (strings.Contains(message, "duplicate") || strings.Contains(message, "already exist") || strings.Contains(message, "already been")) {
		return "possible_duplicate_reference"
	}
	return "unclassified"
}
func (g *MonnifyGateway) Initialize(ctx context.Context, in GatewayInitialization) (GatewayCheckout, error) {
	if strings.TrimSpace(in.CustomerName) == "" {
		in.CustomerName = paymentCustomerName(in.CustomerEmail)
	}
	if !g.Available() || !validReference(in.Reference) || in.AmountMinor <= 0 || !strings.EqualFold(in.Currency, "NGN") || strings.TrimSpace(in.CustomerEmail) == "" || !validPaymentCustomerName(in.CustomerName) || !validPaymentCallbackURL(in.CallbackURL) {
		slog.Warn("monnify request failed", "phase", "checkout_initialize", "reason", "invalid_checkout_input")
		return GatewayCheckout{}, ErrGatewayUnavailable
	}
	token, err := g.token(ctx)
	if err != nil {
		return GatewayCheckout{}, err
	}
	amount := json.Number(strconv.FormatInt(in.AmountMinor/100, 10) + fmt.Sprintf(".%02d", in.AmountMinor%100))
	body, err := json.Marshal(map[string]any{"amount": amount, "customerEmail": in.CustomerEmail, "customerName": in.CustomerName, "paymentReference": in.Reference, "paymentDescription": "NetCore internet access", "currencyCode": "NGN", "contractCode": g.contract, "redirectUrl": in.CallbackURL})
	if err != nil {
		return GatewayCheckout{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/api/v1/merchant/transactions/init-transaction", bytes.NewReader(body))
	if err != nil {
		return GatewayCheckout{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	var response struct {
		Success bool `json:"requestSuccessful"`
		Body    struct {
			CheckoutURL      string `json:"checkoutUrl"`
			PaymentReference string `json:"paymentReference"`
		} `json:"responseBody"`
	}
	if err = g.read(req, &response); err != nil {
		return GatewayCheckout{}, ErrGatewayUnavailable
	}
	if !response.Success {
		slog.Warn("monnify request failed", "phase", "checkout_initialize", "reason", "provider_unsuccessful")
		return GatewayCheckout{}, ErrGatewayUnavailable
	}
	if !validCheckoutURL(response.Body.CheckoutURL) || response.Body.PaymentReference != in.Reference {
		slog.Warn("monnify request failed", "phase", "checkout_initialize", "reason", "invalid_checkout_response")
		return GatewayCheckout{}, ErrGatewayUnavailable
	}
	return GatewayCheckout{AuthorizationURL: response.Body.CheckoutURL}, nil
}

func validPaymentCustomerName(value string) bool {
	return len([]rune(strings.TrimSpace(value))) >= 1 && len([]rune(strings.TrimSpace(value))) <= 160
}
func (g *MonnifyGateway) Verify(ctx context.Context, reference string) (GatewayVerification, error) {
	if !g.Available() || !validReference(reference) {
		return GatewayVerification{}, ErrGatewayUnavailable
	}
	token, err := g.token(ctx)
	if err != nil {
		return GatewayVerification{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.baseURL+"/api/v2/merchant/transactions/query?paymentReference="+url.QueryEscape(reference), nil)
	if err != nil {
		return GatewayVerification{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	var response struct {
		Success bool `json:"requestSuccessful"`
		Body    struct {
			Reference string      `json:"paymentReference"`
			Status    string      `json:"paymentStatus"`
			Amount    json.Number `json:"amountPaid"`
			Currency  string      `json:"currencyCode"`
			PaidOn    string      `json:"paidOn"`
		} `json:"responseBody"`
	}
	if err = g.read(req, &response); err != nil || !response.Success || response.Body.Reference != reference {
		return GatewayVerification{}, errors.New("monnify: verification unavailable or reference mismatch")
	}
	result := GatewayVerification{Reference: reference, Status: StatusPending}
	if response.Body.Status != "PAID" {
		return result, nil
	}
	amount, err := monnifyAmountMinor(response.Body.Amount.String())
	if err != nil || amount <= 0 || !strings.EqualFold(response.Body.Currency, "NGN") {
		return GatewayVerification{}, errors.New("monnify: invalid verified amount or currency")
	}
	paid, err := time.Parse(time.RFC3339Nano, response.Body.PaidOn)
	if err != nil {
		paid, err = time.Parse("2006-01-02T15:04:05.999999999-0700", response.Body.PaidOn)
	}
	if err != nil {
		return GatewayVerification{}, errors.New("monnify: invalid payment time")
	}
	result.Status = StatusSuccess
	result.AmountMinor = amount
	result.Currency = "NGN"
	result.VerifiedAt = paid.UTC()
	return result, nil
}
