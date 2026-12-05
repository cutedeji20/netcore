// Package payments owns customer payment initiation, independent gateway
// verification, and the activation boundary.  A browser can ask to begin or
// check a payment; it can never submit an amount or mark access as paid.
package payments

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

var (
	ErrInvalidRequest       = errors.New("payments: invalid request")
	ErrGatewayUnavailable   = errors.New("payments: gateway unavailable")
	ErrGatewayRejected      = errors.New("payments: gateway rejected payment")
	ErrPaymentNotFound      = errors.New("payments: payment not found")
	ErrPaymentNotPending    = errors.New("payments: payment is not pending")
	ErrIdempotencyConflict  = errors.New("payments: idempotency key reused with a different request")
	ErrVerificationMismatch = errors.New("payments: verification does not match pending payment")
	ErrWebhookInvalid       = errors.New("payments: invalid webhook")
	ErrWebhookReplay        = errors.New("payments: webhook replay payload mismatch")
)

const (
	StatusPending = "PENDING"
	StatusSuccess = "SUCCESS"
)

// Gateway only accepts a server-generated reference and server-frozen money
// values. Implementations must make both calls over TLS and set bounded
// timeouts; neither method is ever called inside a database transaction.
type Gateway interface {
	Name() string
	Available() bool
	Initialize(context.Context, GatewayInitialization) (GatewayCheckout, error)
	Verify(context.Context, string) (GatewayVerification, error)
}

// GatewayProbe is implemented by gateways whose credentials are fetched at
// request time. It lets Service reject an unavailable provider before it
// creates a pending payment or subscription record.
type GatewayProbe interface {
	Check(context.Context) error
}

// ActiveGatewaySelector returns the tenant's operator-selected provider for
// new checkout attempts. It contains no credentials.
type ActiveGatewaySelector interface {
	ActivePaymentGateway(context.Context, string) (string, bool, error)
}

type GatewayInitialization struct {
	Reference     string
	AmountMinor   int64
	Currency      string
	CustomerEmail string
	CustomerName  string
	CallbackURL   string
}

type GatewayCheckout struct {
	AuthorizationURL string
}

type GatewayVerification struct {
	Reference   string
	Status      string
	AmountMinor int64
	Currency    string
	VerifiedAt  time.Time
}

// Store is deliberately narrow: it owns all tenant SQL while Service owns
// validation and makes the gateway call outside the database transaction.
type Store interface {
	PrepareInitiation(context.Context, Initiation) (PendingPayment, *Checkout, error)
	SaveCheckout(context.Context, string, string, Checkout) error
	PaymentForVerification(context.Context, string, string, string) (Payment, error)
	ActivateVerified(context.Context, Activation) (ActivationResult, error)
}

type PlanQuoteStore interface {
	QuotePlan(context.Context, string, string, string) (PlanQuote, error)
}

type PlanQuote struct {
	PlanID              string `json:"plan_id"`
	BasePlanMinor       int64  `json:"base_plan_minor"`
	DiscountBasisPoints int    `json:"discount_basis_points"`
	DiscountMinor       int64  `json:"discount_minor"`
	NetPlanMinor        int64  `json:"net_plan_minor"`
	BankChargeMinor     int64  `json:"bank_charge_minor"`
	TotalMinor          int64  `json:"total_minor"`
	Currency            string `json:"currency"`
	Reseller            bool   `json:"reseller"`
}

type Initiation struct {
	TenantID       string
	UserID         string
	PlanID         string
	DeviceID       string
	Gateway        string
	Reference      string
	IdempotencyKey string
	RequestHash    []byte
}

type PendingPayment struct {
	ID                          string
	SubscriptionID              string
	Reference                   string
	AmountMinor                 int64
	BasePlanAmountMinor         int64
	ResellerDiscountBasisPoints int
	ResellerDiscountMinor       int64
	ResellerAtInitiation        bool
	PlanAmountMinor             int64
	BankChargeMinor             int64
	Currency                    string
	CustomerEmail               string
}

func paymentCustomerName(email string) string {
	name := strings.TrimSpace(strings.SplitN(email, "@", 2)[0])
	if name == "" {
		return "NetCore customer"
	}
	return name
}

// Checkout is safe to return to a browser. It contains no gateway secret,
// account record, MAC address, or customer information.
type Checkout struct {
	Reference        string `json:"reference"`
	AuthorizationURL string `json:"authorization_url"`
}

type Payment struct {
	ID                          string
	VoucherOrderID              string
	SubscriptionID              string
	Gateway                     string
	Reference                   string
	AmountMinor                 int64
	BasePlanAmountMinor         int64
	ResellerDiscountBasisPoints int
	ResellerDiscountMinor       int64
	ResellerAtInitiation        bool
	PlanAmountMinor             int64
	BankChargeMinor             int64
	Currency                    string
	Status                      string
}

type Activation struct {
	TenantID    string
	UserID      string
	Gateway     string
	Reference   string
	AmountMinor int64
	Currency    string
	VerifiedAt  time.Time
}

type ActivationResult struct {
	PaymentID        string
	VoucherOrderID   string
	SubscriptionID   string
	Status           string
	StartsAt         time.Time
	ExpiresAt        time.Time
	AlreadyActivated bool
}

// Service deliberately does not trust any browser success redirect.  The
// only path to ActivateVerified follows Gateway.Verify.
type Service struct {
	store         Store
	gateway       Gateway
	gateways      map[string]Gateway
	selector      ActiveGatewaySelector
	callbackURL   string
	voucherOrders VoucherOrderStore
	voucherIssuer VoucherIssuer
}

// ConfigureGatewaySelector enables runtime provider changes without an API or
// worker restart. The configured gateway remains the safe fallback until an
// administrator explicitly selects a provider.
func (s *Service) ConfigureGatewaySelector(selector ActiveGatewaySelector) error {
	if s == nil || selector == nil {
		return errors.New("payments: gateway selector is required")
	}
	s.selector = selector
	return nil
}

func (s *Service) activeGateway(ctx context.Context, tenantID string) (Gateway, error) {
	if s == nil || s.gateway == nil {
		return nil, ErrGatewayUnavailable
	}
	if s.selector == nil {
		return s.gateway, nil
	}
	provider, found, err := s.selector.ActivePaymentGateway(ctx, tenantID)
	if err != nil {
		return nil, ErrGatewayUnavailable
	}
	if !found {
		return s.gateway, nil
	}
	gateway := s.gateways[strings.ToLower(strings.TrimSpace(provider))]
	if gateway == nil {
		return nil, ErrGatewayUnavailable
	}
	return gateway, nil
}

func NewService(store Store, gateway Gateway, callbackURLs ...string) (*Service, error) {
	if store == nil || gateway == nil {
		return nil, errors.New("payments: store and gateway are required")
	}
	if strings.TrimSpace(gateway.Name()) == "" {
		return nil, errors.New("payments: gateway name is required")
	}
	if len(callbackURLs) > 1 || (len(callbackURLs) == 1 && strings.TrimSpace(callbackURLs[0]) != "" && !validPaymentCallbackURL(callbackURLs[0])) {
		return nil, errors.New("payments: callback URL must be a valid HTTPS URL")
	}
	callbackURL := ""
	if len(callbackURLs) == 1 {
		callbackURL = strings.TrimSpace(callbackURLs[0])
	}
	return &Service{store: store, gateway: gateway, gateways: map[string]Gateway{strings.ToLower(strings.TrimSpace(gateway.Name())): gateway}, callbackURL: callbackURL}, nil
}

// ConfigureGateways registers providers that may own historical or concurrent
// payment attempts. The active gateway still controls new checkout creation;
// verification always resolves the provider frozen on the payment row.
func (s *Service) ConfigureGateways(gateways ...Gateway) error {
	if s == nil || s.gateway == nil {
		return errors.New("payments: service is unavailable")
	}
	if s.gateways == nil {
		s.gateways = make(map[string]Gateway)
	}
	for _, gateway := range gateways {
		if gateway == nil || strings.TrimSpace(gateway.Name()) == "" {
			return errors.New("payments: registered gateway is invalid")
		}
		name := strings.ToLower(strings.TrimSpace(gateway.Name()))
		if existing, found := s.gateways[name]; found && existing != gateway {
			return fmt.Errorf("payments: duplicate gateway %q", name)
		}
		s.gateways[name] = gateway
	}
	return nil
}

func (s *Service) Quote(ctx context.Context, tenantID, userID, planID string) (PlanQuote, error) {
	if s == nil || !validUUID(tenantID) || !validUUID(userID) || !validUUID(planID) {
		return PlanQuote{}, ErrInvalidRequest
	}
	store, ok := s.store.(PlanQuoteStore)
	if !ok {
		return PlanQuote{}, ErrGatewayUnavailable
	}
	return store.QuotePlan(ctx, tenantID, userID, planID)
}

// Initiate freezes the plan price in a PENDING payment, then begins checkout.
// The key binds a customer retry to exactly one frozen payment.
func (s *Service) Initiate(ctx context.Context, tenantID, userID, planID, deviceID, idempotencyKey string) (Checkout, error) {
	if s == nil || s.store == nil || s.gateway == nil || !validUUID(tenantID) || !validUUID(userID) || !validUUID(planID) || !validUUID(deviceID) || !validIdempotencyKey(idempotencyKey) {
		return Checkout{}, ErrInvalidRequest
	}
	gateway, err := s.activeGateway(ctx, tenantID)
	if err != nil || !gateway.Available() {
		return Checkout{}, voucherFailure("gateway_selection", ErrGatewayUnavailable)
	}
	if probe, ok := gateway.(GatewayProbe); ok {
		if err := probe.Check(ctx); err != nil {
			return Checkout{}, voucherFailure("gateway_credentials", ErrGatewayUnavailable)
		}
	}
	reference, err := newReference()
	if err != nil {
		return Checkout{}, voucherFailure("reference_generation", ErrGatewayUnavailable)
	}
	requestHash := initiationHash(planID, deviceID)
	pending, replay, err := s.store.PrepareInitiation(ctx, Initiation{
		TenantID: tenantID, UserID: userID, PlanID: planID, DeviceID: deviceID, Gateway: gateway.Name(),
		Reference: reference, IdempotencyKey: idempotencyKey, RequestHash: requestHash,
	})
	if err != nil {
		return Checkout{}, voucherFailure("payment_prepare", err)
	}
	if replay != nil {
		return *replay, nil
	}

	gatewayCheckout, err := gateway.Initialize(ctx, GatewayInitialization{
		Reference: pending.Reference, AmountMinor: pending.AmountMinor,
		Currency: pending.Currency, CustomerEmail: pending.CustomerEmail, CustomerName: paymentCustomerName(pending.CustomerEmail), CallbackURL: s.callbackURL,
	})
	if err != nil {
		return Checkout{}, voucherFailure("gateway_initialize", fmt.Errorf("%w: %v", ErrGatewayUnavailable, err))
	}
	checkout := Checkout{Reference: pending.Reference, AuthorizationURL: strings.TrimSpace(gatewayCheckout.AuthorizationURL)}
	if !validCheckoutURL(checkout.AuthorizationURL) {
		return Checkout{}, voucherFailure("checkout_url", ErrGatewayUnavailable)
	}
	if err := s.store.SaveCheckout(ctx, tenantID, idempotencyKey, checkout); err != nil {
		return Checkout{}, voucherFailure("checkout_save", err)
	}
	return checkout, nil
}

// Verify obtains facts from the gateway itself before it can activate access.
// This method is suitable for a webhook worker or a customer status poll; in
// both cases the browser's claim is not treated as proof of payment.
func (s *Service) Verify(ctx context.Context, tenantID, userID, reference string) (ActivationResult, error) {
	if s == nil || s.store == nil || s.gateway == nil || !validUUID(tenantID) || !validUUID(userID) || !validReference(reference) {
		return ActivationResult{}, ErrInvalidRequest
	}
	payment, err := s.store.PaymentForVerification(ctx, tenantID, userID, reference)
	if err != nil {
		return ActivationResult{}, err
	}
	gateway := s.gateways[strings.ToLower(strings.TrimSpace(payment.Gateway))]
	if gateway == nil || !gateway.Available() {
		return ActivationResult{}, ErrGatewayUnavailable
	}
	if payment.Status == StatusSuccess {
		if payment.VoucherOrderID != "" {
			if s.voucherOrders == nil || s.voucherIssuer == nil {
				return ActivationResult{}, ErrGatewayUnavailable
			}
			return s.finishVoucherVerification(ctx, Activation{TenantID: tenantID, UserID: userID, Gateway: payment.Gateway, Reference: payment.Reference, AmountMinor: payment.AmountMinor, Currency: payment.Currency, VerifiedAt: time.Now().UTC()})
		}
		// The store returns the dates only from the successful activation path.
		return s.store.ActivateVerified(ctx, Activation{TenantID: tenantID, UserID: userID, Gateway: payment.Gateway, Reference: payment.Reference, AmountMinor: payment.AmountMinor, Currency: payment.Currency, VerifiedAt: time.Now().UTC()})
	}
	if payment.Status != StatusPending {
		return ActivationResult{}, ErrPaymentNotPending
	}
	verification, err := gateway.Verify(ctx, payment.Reference)
	if err != nil {
		return ActivationResult{}, fmt.Errorf("%w: %v", ErrGatewayUnavailable, err)
	}
	if verification.Status != StatusSuccess {
		return ActivationResult{}, ErrGatewayRejected
	}
	if verification.Reference != payment.Reference || verification.AmountMinor != payment.AmountMinor || !sameCurrency(verification.Currency, payment.Currency) || verification.VerifiedAt.IsZero() {
		return ActivationResult{}, ErrVerificationMismatch
	}
	activation := Activation{
		TenantID: tenantID, UserID: userID, Gateway: payment.Gateway,
		Reference: payment.Reference, AmountMinor: verification.AmountMinor,
		Currency: payment.Currency, VerifiedAt: verification.VerifiedAt.UTC(),
	}
	if payment.VoucherOrderID != "" {
		if s.voucherOrders == nil || s.voucherIssuer == nil {
			return ActivationResult{}, ErrGatewayUnavailable
		}
		return s.finishVoucherVerification(ctx, activation)
	}
	return s.store.ActivateVerified(ctx, activation)
}

func validCheckoutURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

func validPaymentCallbackURL(raw string) bool {
	u, err := url.ParseRequestURI(strings.TrimSpace(raw))
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.Fragment == ""
}

func sameCurrency(a, b string) bool {
	return strings.ToUpper(strings.TrimSpace(a)) == strings.ToUpper(strings.TrimSpace(b)) && len(strings.TrimSpace(a)) == 3
}

func initiationHash(planID, deviceID string) []byte {
	// The request has two mutable business inputs. Hashing their canonical values
	// lets the database distinguish a retry from a different purchase reused
	// under the same key.
	sum := sha256.Sum256([]byte("plan_id=" + strings.ToLower(planID) + "&device_id=" + strings.ToLower(deviceID)))
	return sum[:]
}

func newReference() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	// PalmPay caps merchant order IDs at 32 characters. Keep 112 random bits,
	// which is ample for collision resistance, and retain validation support
	// for previously-created 36-character Paystack/Squad references.
	return "pay-" + hex.EncodeToString(value[:14]), nil
}

func validIdempotencyKey(value string) bool {
	value = strings.TrimSpace(value)
	if len(value) < 16 || len(value) > 200 {
		return false
	}
	for _, c := range value {
		if c < 0x21 || c > 0x7e {
			return false
		}
	}
	return true
}

func validReference(value string) bool {
	value = strings.TrimSpace(value)
	if (len(value) != 32 && len(value) != 36) || (!strings.HasPrefix(value, "pay-") && !strings.HasPrefix(value, "pay_")) {
		return false
	}
	for _, char := range value[4:] {
		if !((char >= 'a' && char <= 'f') || (char >= '0' && char <= '9')) {
			return false
		}
	}
	return true
}

func validUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i := range value {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if value[i] != '-' {
				return false
			}
			continue
		}
		if !((value[i] >= '0' && value[i] <= '9') || (value[i] >= 'a' && value[i] <= 'f') || (value[i] >= 'A' && value[i] <= 'F')) {
			return false
		}
	}
	return true
}
