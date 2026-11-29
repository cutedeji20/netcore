package integrations

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/netcore-isp/netcore/internal/auth"
)

var (
	ErrStepUpFailed      = errors.New("integrations: step-up verification failed")
	ErrInvalidSettings   = errors.New("integrations: invalid provider settings")
	ErrStoreUnavailable  = errors.New("integrations: configuration store unavailable")
	ErrStorePrecondition = errors.New("integrations: configuration record is incomplete")
	ErrStoreUpsert       = errors.New("integrations: provider configuration write failed")
	ErrStoreAudit        = errors.New("integrations: provider configuration audit write failed")
	ErrStoreTxSetup      = errors.New("integrations: configuration transaction setup failed")
	ErrStoreTxCommit     = errors.New("integrations: configuration transaction commit failed")
)

const (
	StatusDisconnected = "DISCONNECTED"
	StatusDisabled     = "DISABLED"
	StatusActive       = "ACTIVE"
)

// Record is the persistence representation of a configured provider. The
// Envelope is database-safe ciphertext; provider plaintext is never a field.
type Record struct {
	TenantID          string
	Provider          Provider
	Status            string
	Envelope          CredentialEnvelope
	SenderEmail       string
	PaystackMode      string
	SquadMode         string
	PalmPayMode       string
	PaymentDefault    bool
	LastTestedAt      time.Time
	LastTestSucceeded bool
	ActivatedAt       time.Time
	UpdatedAt         time.Time
	UpdatedBy         string
}

// Store owns tenant-scoped persistence. Its PostgreSQL implementation is added
// separately so service policy remains testable without a database.
type Store interface {
	Save(context.Context, Record) error
	List(context.Context, string) ([]Record, error)
	Disable(context.Context, string, Provider, string, time.Time) error
	Disconnect(context.Context, string, Provider, string, time.Time) error
}

type paymentGatewaySelectionStore interface {
	SetActivePaymentGateway(context.Context, string, Provider, string, time.Time) error
}

// Snapshot is safe to return to a privileged browser. It deliberately omits
// every envelope field and every Key Vault identifier.
type Snapshot struct {
	Provider          Provider   `json:"provider"`
	Status            string     `json:"status"`
	SenderEmail       string     `json:"sender_email,omitempty"`
	PaystackMode      string     `json:"paystack_mode,omitempty"`
	SquadMode         string     `json:"squad_mode,omitempty"`
	PalmPayMode       string     `json:"palmpay_mode,omitempty"`
	PaymentDefault    bool       `json:"payment_default"`
	LastTestedAt      *time.Time `json:"last_tested_at,omitempty"`
	LastTestSucceeded *bool      `json:"last_test_succeeded,omitempty"`
	ActivatedAt       time.Time  `json:"activated_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// StepUpVerifier is fulfilled by auth.Service without making the integrations
// package depend on session storage or TOTP-secret storage details.
type StepUpVerifier interface {
	VerifyStepUp(context.Context, auth.StepUpInput) error
}

// ProviderValidator proves a submitted credential is usable before the
// envelope becomes active. Implementations must not log or retain it.
type ProviderValidator interface {
	Validate(context.Context, ConfigureInput) error
}

type acceptingProviderValidator struct{}

func (acceptingProviderValidator) Validate(context.Context, ConfigureInput) error { return nil }

type ConfigureInput struct {
	Principal    auth.Principal
	Password     string
	MFACode      string
	Provider     Provider
	Credential   []byte
	SenderEmail  string
	PaystackMode string
	SquadMode    string
	PalmPayMode  string
}

type Service struct {
	store     Store
	wrapper   KeyWrapper
	stepUp    StepUpVerifier
	validator ProviderValidator
	now       func() time.Time
}

func NewService(store Store, wrapper KeyWrapper, stepUp StepUpVerifier, validators ...ProviderValidator) (*Service, error) {
	if store == nil {
		return nil, errors.New("integrations: store is required")
	}
	if wrapper == nil {
		return nil, errors.New("integrations: key wrapper is required")
	}
	if stepUp == nil {
		return nil, errors.New("integrations: step-up verifier is required")
	}
	if len(validators) > 1 || (len(validators) == 1 && validators[0] == nil) {
		return nil, errors.New("integrations: provider validator is invalid")
	}
	validator := ProviderValidator(acceptingProviderValidator{})
	if len(validators) == 1 {
		validator = validators[0]
	}
	return &Service{store: store, wrapper: wrapper, stepUp: stepUp, validator: validator, now: time.Now}, nil
}

// Configure validates provider metadata, verifies fresh staff credentials, and
// persists only a newly encrypted credential envelope. Squad credentials are
// intentionally stored without a provider-side preflight: Squad key formats
// have changed, and the first real checkout/verification remains authoritative.
func (s *Service) Configure(ctx context.Context, input ConfigureInput) error {
	if s == nil || s.store == nil || s.wrapper == nil || s.stepUp == nil || s.validator == nil {
		return ErrStoreUnavailable
	}
	if !input.Provider.Valid() || !validTenantID(input.Principal.TenantID) || strings.TrimSpace(input.Principal.UserID) == "" || !validProviderSettings(input) {
		return ErrInvalidSettings
	}
	if err := s.stepUp.VerifyStepUp(ctx, auth.StepUpInput{Principal: input.Principal, Password: input.Password, MFACode: input.MFACode}); err != nil {
		return ErrStepUpFailed
	}
	validated := input.Provider != ProviderSquad && input.Provider != ProviderPalmPay && input.Provider != ProviderMonnify
	if validated || input.Provider == ProviderMonnify {
		// The permissive default exists for legacy test callers. Never let it
		// silently claim Monnify credentials passed an authentication check.
		if input.Provider == ProviderMonnify {
			if _, permissive := s.validator.(acceptingProviderValidator); permissive {
				return ErrCredentialInvalid
			}
		}
		if err := s.validator.Validate(ctx, input); err != nil {
			return ErrCredentialInvalid
		}
	}
	envelope, err := EncryptCredential(ctx, s.wrapper, input.Principal.TenantID, input.Provider, input.Credential)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	paystackMode := strings.ToUpper(strings.TrimSpace(input.PaystackMode))
	squadMode := strings.ToUpper(strings.TrimSpace(input.SquadMode))
	palmpayMode := strings.ToUpper(strings.TrimSpace(input.PalmPayMode))
	if input.Provider == ProviderSquad {
		// The existing column is retained for migration compatibility; the
		// public snapshot uses the provider-neutral Squad field.
		paystackMode = squadMode
	} else if input.Provider == ProviderPalmPay {
		// The historical column stores the provider mode for payment providers.
		// The public API exposes a provider-specific field and never leaks this
		// storage compatibility detail.
		paystackMode = palmpayMode
	}
	record := Record{
		TenantID: input.Principal.TenantID, Provider: input.Provider, Status: StatusActive,
		Envelope: envelope, SenderEmail: strings.TrimSpace(input.SenderEmail),
		PaystackMode: paystackMode,
		SquadMode:    squadMode, PalmPayMode: palmpayMode, LastTestedAt: now, LastTestSucceeded: validated, ActivatedAt: now, UpdatedAt: now, UpdatedBy: input.Principal.UserID,
	}
	if err := s.store.Save(ctx, record); err != nil {
		return fmt.Errorf("%w: %w", ErrStoreUnavailable, err)
	}
	return nil
}

func (s *Service) List(ctx context.Context, tenantID string) ([]Snapshot, error) {
	if s == nil || s.store == nil || !validTenantID(tenantID) {
		return nil, ErrStoreUnavailable
	}
	records, err := s.store.List(ctx, tenantID)
	if err != nil {
		return nil, ErrStoreUnavailable
	}
	out := make([]Snapshot, 0, len(records))
	for _, record := range records {
		if record.TenantID != tenantID || !record.Provider.Valid() {
			return nil, ErrStoreUnavailable
		}
		snapshot := Snapshot{Provider: record.Provider, Status: record.Status, SenderEmail: record.SenderEmail, PaystackMode: record.PaystackMode, SquadMode: record.SquadMode, PalmPayMode: record.PalmPayMode, PaymentDefault: record.PaymentDefault, ActivatedAt: record.ActivatedAt, UpdatedAt: record.UpdatedAt}
		if !record.LastTestedAt.IsZero() {
			result := record.LastTestSucceeded
			testedAt := record.LastTestedAt
			snapshot.LastTestedAt = &testedAt
			snapshot.LastTestSucceeded = &result
		}
		out = append(out, snapshot)
	}
	return out, nil
}

// SelectPaymentGateway changes only the provider used for new attempts.
// Existing payments remain pinned to the gateway stored on their payment row.
func (s *Service) SelectPaymentGateway(ctx context.Context, principal auth.Principal, password, mfaCode string, provider Provider) error {
	if s == nil || s.store == nil || s.stepUp == nil || !paymentProvider(provider) || !validTenantID(principal.TenantID) || strings.TrimSpace(principal.UserID) == "" {
		return ErrInvalidSettings
	}
	if err := s.stepUp.VerifyStepUp(ctx, auth.StepUpInput{Principal: principal, Password: password, MFACode: mfaCode}); err != nil {
		return ErrStepUpFailed
	}
	store, ok := s.store.(paymentGatewaySelectionStore)
	if !ok {
		return ErrStoreUnavailable
	}
	if err := store.SetActivePaymentGateway(ctx, principal.TenantID, provider, principal.UserID, s.now().UTC()); err != nil {
		if errors.Is(err, ErrInvalidSettings) {
			return ErrInvalidSettings
		}
		return ErrStoreUnavailable
	}
	return nil
}

func (s *Service) Disable(ctx context.Context, principal auth.Principal, password, mfaCode string, provider Provider) error {
	return s.changeStatus(ctx, principal, password, mfaCode, provider, false)
}

func (s *Service) Disconnect(ctx context.Context, principal auth.Principal, password, mfaCode string, provider Provider) error {
	return s.changeStatus(ctx, principal, password, mfaCode, provider, true)
}

func (s *Service) changeStatus(ctx context.Context, principal auth.Principal, password, mfaCode string, provider Provider, disconnect bool) error {
	if s == nil || s.store == nil || s.stepUp == nil || !provider.Valid() || !validTenantID(principal.TenantID) || strings.TrimSpace(principal.UserID) == "" {
		return ErrInvalidSettings
	}
	if err := s.stepUp.VerifyStepUp(ctx, auth.StepUpInput{Principal: principal, Password: password, MFACode: mfaCode}); err != nil {
		return ErrStepUpFailed
	}
	at := s.now().UTC()
	var err error
	if disconnect {
		err = s.store.Disconnect(ctx, principal.TenantID, provider, principal.UserID, at)
	} else {
		err = s.store.Disable(ctx, principal.TenantID, provider, principal.UserID, at)
	}
	if err != nil {
		return ErrStoreUnavailable
	}
	return nil
}

func validProviderSettings(input ConfigureInput) bool {
	switch input.Provider {
	case ProviderResend:
		parsed, err := mail.ParseAddress(strings.TrimSpace(input.SenderEmail))
		return err == nil && parsed.Address != "" && strings.TrimSpace(input.PaystackMode) == ""
	case ProviderPaystack:
		return strings.TrimSpace(input.SenderEmail) == "" && (strings.EqualFold(strings.TrimSpace(input.PaystackMode), "TEST") || strings.EqualFold(strings.TrimSpace(input.PaystackMode), "LIVE"))
	case ProviderSquad:
		return strings.TrimSpace(input.SenderEmail) == "" && (strings.EqualFold(strings.TrimSpace(input.SquadMode), "TEST") || strings.EqualFold(strings.TrimSpace(input.SquadMode), "LIVE"))
	case ProviderPalmPay:
		return strings.TrimSpace(input.SenderEmail) == "" && (strings.EqualFold(strings.TrimSpace(input.PalmPayMode), "TEST") || strings.EqualFold(strings.TrimSpace(input.PalmPayMode), "LIVE")) && validPalmPayCredential(input.Credential)
	case ProviderMonnify:
		credential, err := DecodeMonnifyCredential(input.Credential)
		return err == nil && strings.TrimSpace(input.SenderEmail) == "" && credential.Mode == strings.ToUpper(strings.TrimSpace(input.PaystackMode))
	default:
		return false
	}
}

func validPalmPayCredential(raw []byte) bool {
	var credential struct {
		Authorization      string `json:"authorization"`
		MerchantPrivateKey string `json:"merchant_private_key"`
		PalmPayPublicKey   string `json:"palmpay_public_key"`
		CountryCode        string `json:"country_code"`
	}
	if json.Unmarshal(raw, &credential) != nil || strings.TrimSpace(credential.Authorization) == "" || !strings.EqualFold(strings.TrimSpace(credential.CountryCode), "NG") {
		return false
	}
	privateDER, ok := integrationKeyBytes(credential.MerchantPrivateKey)
	if !ok {
		return false
	}
	privateKey, err := x509.ParsePKCS8PrivateKey(privateDER)
	if err != nil {
		if key, parseErr := x509.ParsePKCS1PrivateKey(privateDER); parseErr != nil || key.Validate() != nil {
			return false
		}
	} else if key, valid := privateKey.(*rsa.PrivateKey); !valid || key.Validate() != nil {
		return false
	}
	publicDER, ok := integrationKeyBytes(credential.PalmPayPublicKey)
	if !ok {
		return false
	}
	if parsed, err := x509.ParsePKIXPublicKey(publicDER); err == nil {
		_, ok = parsed.(*rsa.PublicKey)
		return ok
	}
	_, err = x509.ParsePKCS1PublicKey(publicDER)
	return err == nil
}

func integrationKeyBytes(value string) ([]byte, bool) {
	trimmed := strings.TrimSpace(value)
	if block, _ := pem.Decode([]byte(trimmed)); block != nil {
		return block.Bytes, true
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(trimmed), ""))
	return decoded, err == nil && len(decoded) > 0
}
