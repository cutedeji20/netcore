// Package devices owns customer-managed device registrations for portal checkout.
package devices

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/netcore-isp/netcore/internal/security"
)

var (
	ErrInvalidRegistration = errors.New("devices: invalid registration")
	ErrDuplicateMAC        = errors.New("devices: MAC address is already registered")
	ErrUnavailable         = errors.New("devices: unavailable")
)

type Registration struct{ NormalizedMAC, Label, DeviceType string }
type Device struct {
	ID            string    `json:"id"`
	NormalizedMAC string    `json:"normalized_mac"`
	Label         string    `json:"label,omitempty"`
	DeviceType    string    `json:"device_type,omitempty"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
}

type AdminDevice struct {
	Device
	CustomerID     string     `json:"customer_id"`
	CustomerNumber string     `json:"customer_number"`
	CustomerName   string     `json:"customer_name,omitempty"`
	LastIP         string     `json:"last_ip,omitempty"`
	LastSeenAt     *time.Time `json:"last_seen_at,omitempty"`
}

type TelemetryEvent struct {
	ID             string          `json:"id"`
	EventType      string          `json:"event_type"`
	Source         string          `json:"source"`
	OccurredAt     time.Time       `json:"occurred_at"`
	IPAddress      string          `json:"ip_address,omitempty"`
	UserAgent      string          `json:"user_agent,omitempty"`
	DeviceMetadata json.RawMessage `json:"device_metadata"`
	ActorType      string          `json:"actor_type,omitempty"`
	ActorID        string          `json:"actor_id,omitempty"`
}

type AdminStore interface {
	ListAdmin(context.Context, string, string) ([]AdminDevice, error)
	ListTelemetry(context.Context, string, string) ([]TelemetryEvent, error)
	Deauthenticate(context.Context, string, string, string, string) (int64, error)
	Reactivate(context.Context, string, string, string, string) error
}

func (s *Service) Reactivate(ctx context.Context, tenantID, actorID, deviceID, reason string) error {
	admin, ok := s.store.(AdminStore)
	if !ok || s == nil || !validUUID(tenantID) || !validUUID(actorID) || !validUUID(deviceID) {
		return ErrUnavailable
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 || strings.IndexFunc(reason, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return ErrInvalidRegistration
	}
	return admin.Reactivate(ctx, tenantID, actorID, deviceID, reason)
}

type SessionBinder interface {
	BindSessionToDevice(context.Context, string, string, string) (bool, error)
}

func NewRegistration(mac, label string) (Registration, error) {
	normalized, ok := security.NormalizeMAC(mac)
	label = strings.TrimSpace(label)
	if !ok || len(label) > 120 || strings.IndexFunc(label, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return Registration{}, ErrInvalidRegistration
	}
	return Registration{NormalizedMAC: normalized, Label: label}, nil
}

func NewPortalRegistration(mac, label, deviceType string) (Registration, error) {
	input, err := NewRegistration(mac, label)
	if err != nil {
		return Registration{}, err
	}
	deviceType = strings.TrimSpace(deviceType)
	if len(deviceType) > 64 || strings.IndexFunc(deviceType, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return Registration{}, ErrInvalidRegistration
	}
	input.DeviceType = deviceType
	return input, nil
}

// NewPOSRegistration validates a staff-enrolled payment terminal. Unlike a
// customer portal device, a POS label is required so the audited record can be
// identified without relying on a browser hostname.
func NewPOSRegistration(mac, label string) (Registration, error) {
	input, err := NewRegistration(mac, label)
	if err != nil || input.Label == "" {
		return Registration{}, ErrInvalidRegistration
	}
	input.DeviceType = "POS"
	return input, nil
}

type Store interface {
	List(context.Context, string, string) ([]Device, error)
	Register(context.Context, string, string, Registration) (Device, error)
	RegisterForCustomer(context.Context, string, string, string, Registration) (Device, error)
	ListForCustomer(context.Context, string, string) ([]Device, error)
}

func (s *Service) ListForCustomer(ctx context.Context, tenantID, customerID string) ([]Device, error) {
	if s == nil || s.store == nil || !validUUID(tenantID) || !validUUID(customerID) {
		return nil, ErrUnavailable
	}
	return s.store.ListForCustomer(ctx, tenantID, customerID)
}

func (s *Service) RegisterForCustomer(ctx context.Context, tenantID, actorID, customerID, mac, label string) (Device, error) {
	if s == nil || s.store == nil || !validUUID(tenantID) || !validUUID(actorID) || !validUUID(customerID) {
		return Device{}, ErrUnavailable
	}
	input, err := NewRegistration(mac, label)
	if err != nil {
		return Device{}, err
	}
	return s.store.RegisterForCustomer(ctx, tenantID, actorID, customerID, input)
}

// RegisterPOSForCustomer is an administrator-driven enrollment path for
// terminals that cannot open a captive-portal browser.
func (s *Service) RegisterPOSForCustomer(ctx context.Context, tenantID, actorID, customerID, mac, label string) (Device, error) {
	if s == nil || s.store == nil || !validUUID(tenantID) || !validUUID(actorID) || !validUUID(customerID) {
		return Device{}, ErrUnavailable
	}
	input, err := NewPOSRegistration(mac, label)
	if err != nil {
		return Device{}, err
	}
	return s.store.RegisterForCustomer(ctx, tenantID, actorID, customerID, input)
}

type Service struct{ store Store }

func NewService(store Store) (*Service, error) {
	if store == nil {
		return nil, errors.New("devices: store is required")
	}
	return &Service{store: store}, nil
}
func (s *Service) List(ctx context.Context, tenantID, userID string) ([]Device, error) {
	if s == nil || s.store == nil || !validUUID(tenantID) || !validUUID(userID) {
		return nil, ErrUnavailable
	}
	return s.store.List(ctx, tenantID, userID)
}

func (s *Service) ListAdmin(ctx context.Context, tenantID, query string) ([]AdminDevice, error) {
	admin, ok := s.store.(AdminStore)
	if !ok || s == nil || !validUUID(tenantID) {
		return nil, ErrUnavailable
	}
	return admin.ListAdmin(ctx, tenantID, strings.TrimSpace(query))
}

func (s *Service) Deauthenticate(ctx context.Context, tenantID, actorID, deviceID, reason string) (int64, error) {
	admin, ok := s.store.(AdminStore)
	if !ok || s == nil || !validUUID(tenantID) || !validUUID(actorID) || !validUUID(deviceID) {
		return 0, ErrUnavailable
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 || strings.IndexFunc(reason, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return 0, ErrInvalidRegistration
	}
	return admin.Deauthenticate(ctx, tenantID, actorID, deviceID, reason)
}
func (s *Service) ListTelemetry(ctx context.Context, tenantID, deviceID string) ([]TelemetryEvent, error) {
	admin, ok := s.store.(AdminStore)
	if !ok || s == nil || !validUUID(tenantID) || !validUUID(deviceID) {
		return nil, ErrUnavailable
	}
	return admin.ListTelemetry(ctx, tenantID, deviceID)
}

func (s *Service) BindSessionToDevice(ctx context.Context, tenantID, sessionID, deviceID string) error {
	binder, ok := s.store.(SessionBinder)
	if !ok || s == nil || !validUUID(tenantID) || !validUUID(sessionID) || !validUUID(deviceID) {
		return ErrUnavailable
	}
	bound, err := binder.BindSessionToDevice(ctx, tenantID, sessionID, deviceID)
	if err != nil {
		return err
	}
	if !bound {
		return ErrInvalidRegistration
	}
	return nil
}
func (s *Service) Register(ctx context.Context, tenantID, userID, mac, label string) (Device, error) {
	if s == nil || s.store == nil || !validUUID(tenantID) || !validUUID(userID) {
		return Device{}, ErrUnavailable
	}
	input, err := NewRegistration(mac, label)
	if err != nil {
		return Device{}, err
	}
	return s.store.Register(ctx, tenantID, userID, input)
}
func (s *Service) RegisterPortal(ctx context.Context, tenantID, userID, mac, label, deviceType string) (Device, error) {
	if s == nil || s.store == nil || !validUUID(tenantID) || !validUUID(userID) {
		return Device{}, ErrUnavailable
	}
	input, err := NewPortalRegistration(mac, label, deviceType)
	if err != nil {
		return Device{}, err
	}
	return s.store.Register(ctx, tenantID, userID, input)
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
