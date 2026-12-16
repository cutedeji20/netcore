package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/netcore-isp/netcore/internal/auth"
)

const testTenant = "11111111-1111-4111-8111-111111111111"
const testUser = "22222222-2222-4222-8222-222222222222"

type memoryStore struct {
	tenantID, userID string
	registered       Registration
	values           []Device
	err              error
	telemetry        []TelemetryEvent
	telemetryDevice  string
	boundSession     string
	boundDevice      string
}

func (s *memoryStore) List(_ context.Context, tenantID, userID string) ([]Device, error) {
	s.tenantID, s.userID = tenantID, userID
	return s.values, s.err
}
func (s *memoryStore) Register(_ context.Context, tenantID, userID string, input Registration) (Device, error) {
	s.tenantID, s.userID, s.registered = tenantID, userID, input
	if s.err != nil {
		return Device{}, s.err
	}
	return Device{ID: "44444444-4444-4444-8444-444444444444", NormalizedMAC: input.NormalizedMAC, Label: input.Label, DeviceType: input.DeviceType, Status: "ACTIVE"}, nil
}
func (s *memoryStore) RegisterForCustomer(_ context.Context, tenantID, actorID, customerID string, input Registration) (Device, error) {
	s.tenantID, s.userID, s.registered = tenantID, actorID, input
	if s.err != nil {
		return Device{}, s.err
	}
	return Device{ID: "44444444-4444-4444-8444-444444444444", NormalizedMAC: input.NormalizedMAC, Label: input.Label, DeviceType: input.DeviceType, Status: "ACTIVE"}, nil
}
func (s *memoryStore) ListForCustomer(_ context.Context, tenantID, customerID string) ([]Device, error) {
	s.tenantID, s.userID = tenantID, customerID
	return s.values, s.err
}
func (s *memoryStore) ListAdmin(_ context.Context, tenantID, query string) ([]AdminDevice, error) {
	s.tenantID, s.userID = tenantID, query
	return nil, s.err
}
func (s *memoryStore) ListTelemetry(_ context.Context, tenantID, deviceID string) ([]TelemetryEvent, error) {
	s.tenantID, s.telemetryDevice = tenantID, deviceID
	return s.telemetry, s.err
}
func (s *memoryStore) Deauthenticate(context.Context, string, string, string, string) (int64, error) {
	return 0, s.err
}
func (s *memoryStore) Reactivate(context.Context, string, string, string, string) error { return s.err }
func (s *memoryStore) BindSessionToDevice(_ context.Context, tenantID, sessionID, deviceID string) (bool, error) {
	s.tenantID, s.boundSession, s.boundDevice = tenantID, sessionID, deviceID
	return s.err == nil, s.err
}

func TestDeviceHTTPTelemetryIsTenantAndDeviceScoped(t *testing.T) {
	store := &memoryStore{telemetry: []TelemetryEvent{{ID: "event", EventType: "AUTH_ACCEPTED", Source: "RADIUS", OccurredAt: time.Unix(10, 0).UTC()}}}
	service, err := NewService(store)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHTTP(service)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/devices/44444444-4444-4444-8444-444444444444/telemetry", nil)
	request.SetPathValue("id", "44444444-4444-4444-8444-444444444444")
	request = request.WithContext(auth.ContextWithPrincipal(request.Context(), auth.Principal{TenantID: testTenant, UserID: testUser}))
	response := httptest.NewRecorder()
	h.telemetry(response, request)
	if response.Code != http.StatusOK || store.tenantID != testTenant || store.telemetryDevice != "44444444-4444-4444-8444-444444444444" {
		t.Fatalf("status=%d tenant=%q device=%q", response.Code, store.tenantID, store.telemetryDevice)
	}
	if !strings.Contains(response.Body.String(), `"event_type":"AUTH_ACCEPTED"`) || strings.Contains(response.Body.String(), `"ID"`) {
		t.Fatalf("unsafe telemetry JSON projection: %s", response.Body.String())
	}
}

func TestDeviceHTTPBindsOnlyTheAuthenticatedSession(t *testing.T) {
	store := &memoryStore{}
	service, err := NewService(store)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHTTP(service)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/portal/devices/44444444-4444-4444-8444-444444444444/bind", nil)
	request.SetPathValue("id", "44444444-4444-4444-8444-444444444444")
	request = request.WithContext(auth.ContextWithPrincipal(request.Context(), auth.Principal{TenantID: testTenant, UserID: testUser, SessionID: "55555555-5555-4555-8555-555555555555"}))
	response := httptest.NewRecorder()
	h.bind(response, request)
	if response.Code != http.StatusNoContent || store.boundSession != "55555555-5555-4555-8555-555555555555" || store.boundDevice != "44444444-4444-4444-8444-444444444444" {
		t.Fatalf("status=%d tenant=%q session=%q device=%q", response.Code, store.tenantID, store.boundSession, store.boundDevice)
	}
}

func TestDeviceHTTPRegistersOnlyForAuthenticatedCustomer(t *testing.T) {
	store := &memoryStore{}
	service, err := NewService(store)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHTTP(service)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/portal/devices", strings.NewReader(`{"mac":"AA:BB:CC:DD:EE:FF","label":"Laptop","customer_id":"attacker"}`))
	request = request.WithContext(auth.ContextWithPrincipal(request.Context(), auth.Principal{TenantID: testTenant, UserID: testUser}))
	response := httptest.NewRecorder()
	h.register(response, request)
	if response.Code != http.StatusBadRequest || store.tenantID != "" {
		t.Fatalf("status=%d scope=%q/%q", response.Code, store.tenantID, store.userID)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/portal/devices", strings.NewReader(`{"mac":"AA:BB:CC:DD:EE:FF","label":"Laptop"}`))
	request = request.WithContext(auth.ContextWithPrincipal(request.Context(), auth.Principal{TenantID: testTenant, UserID: testUser}))
	response = httptest.NewRecorder()
	h.register(response, request)
	if response.Code != http.StatusCreated || store.tenantID != testTenant || store.userID != testUser || store.registered.NormalizedMAC != "aabbccddeeff" {
		t.Fatalf("status=%d scope=%q/%q registration=%+v", response.Code, store.tenantID, store.userID, store.registered)
	}
	raw := response.Body.String()
	if !strings.Contains(raw, `"normalized_mac":"aabbccddeeff"`) || strings.Contains(raw, `"NormalizedMAC"`) {
		t.Fatalf("unsafe device JSON projection: %s", raw)
	}
	var body struct {
		Data Device `json:"data"`
	}
	if err := json.NewDecoder(strings.NewReader(raw)).Decode(&body); err != nil || body.Data.ID == "" || body.Data.NormalizedMAC != "aabbccddeeff" {
		t.Fatalf("response=%s decoded=%+v err=%v", raw, body, err)
	}
}

func TestDeviceHTTPRegistersNamedPOSForStaffCustomer(t *testing.T) {
	store := &memoryStore{}
	service, err := NewService(store)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHTTP(service)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/customers/33333333-3333-4333-8333-333333333333/pos-devices", strings.NewReader(`{"mac":"AA:BB:CC:DD:EE:FF","label":"Counter 1"}`))
	request.SetPathValue("id", "33333333-3333-4333-8333-333333333333")
	request = request.WithContext(auth.ContextWithPrincipal(request.Context(), auth.Principal{TenantID: testTenant, UserID: testUser}))
	response := httptest.NewRecorder()
	h.registerPOSForCustomer(response, request)
	if response.Code != http.StatusCreated || store.registered.DeviceType != "POS" || store.registered.Label != "Counter 1" {
		t.Fatalf("status=%d registration=%+v body=%s", response.Code, store.registered, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"device_type":"POS"`) {
		t.Fatalf("POS projection missing: %s", response.Body.String())
	}
}
