package devices

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/netcore-isp/netcore/internal/auth"
	"github.com/netcore-isp/netcore/internal/security"
)

type HTTP struct{ service *Service }

func NewHTTP(service *Service) (*HTTP, error) {
	if service == nil {
		return nil, errors.New("devices: service is required")
	}
	return &HTTP{service: service}, nil
}
func (h *HTTP) Routes(mux *http.ServeMux, sessions *auth.HTTP) error {
	if mux == nil || sessions == nil {
		return errors.New("devices: mux and session authentication are required")
	}
	mux.Handle("GET /api/v1/portal/devices", sessions.RequireAuth(http.HandlerFunc(h.list)))
	mux.Handle("POST /api/v1/portal/devices/{id}/bind", sessions.RequireAuth(sessions.RequireAllowedOrigin(http.HandlerFunc(h.bind))))
	mux.Handle("POST /api/v1/portal/devices", sessions.RequireAuth(sessions.RequireAllowedOrigin(http.HandlerFunc(h.register))))
	mux.Handle("POST /api/v1/customers/{id}/devices", sessions.RequireAuth(sessions.RequireAllowedOrigin(auth.RequirePermission("customer.write", http.HandlerFunc(h.registerForCustomer)))))
	mux.Handle("POST /api/v1/customers/{id}/pos-devices", sessions.RequireAuth(sessions.RequireAllowedOrigin(auth.RequirePermission("customer.pos_device.write", http.HandlerFunc(h.registerPOSForCustomer)))))
	mux.Handle("GET /api/v1/customers/{id}/devices", sessions.RequireAuth(auth.RequirePermission("customer.read", http.HandlerFunc(h.listForCustomer))))
	mux.Handle("GET /api/v1/devices", sessions.RequireAuth(auth.RequirePermission("customer.read", http.HandlerFunc(h.listAdmin))))
	mux.Handle("GET /api/v1/devices/{id}/telemetry", sessions.RequireAuth(auth.RequirePermission("customer.read", http.HandlerFunc(h.telemetry))))
	mux.Handle("POST /api/v1/devices/{id}/deauth", sessions.RequireAuth(sessions.RequireAllowedOrigin(auth.RequirePermission("customer.write", http.HandlerFunc(h.deauth)))))
	mux.Handle("POST /api/v1/devices/{id}/reactivate", sessions.RequireAuth(sessions.RequireAllowedOrigin(auth.RequirePermission("customer.write", http.HandlerFunc(h.reactivate)))))
	return nil
}

func (h *HTTP) reactivate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var input struct {
		Reason string `json:"reason"`
	}
	d := json.NewDecoder(io.LimitReader(r.Body, 8<<10))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || input.Reason == "" {
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_REACTIVATION", "A reactivation reason is required.")
		return
	}
	if err := h.service.Reactivate(r.Context(), p.TenantID, p.UserID, r.PathValue("id"), input.Reason); err != nil {
		if errors.Is(err, ErrInvalidRegistration) {
			security.WriteError(w, r, http.StatusBadRequest, "INVALID_REACTIVATION", "The device cannot be reactivated.")
			return
		}
		security.WriteError(w, r, http.StatusServiceUnavailable, "DEVICE_REACTIVATION_UNAVAILABLE", "The device could not be reactivated.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *HTTP) bind(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	if err := h.service.BindSessionToDevice(r.Context(), p.TenantID, p.SessionID, r.PathValue("id")); err != nil {
		if errors.Is(err, ErrInvalidRegistration) {
			security.WriteError(w, r, http.StatusForbidden, "DEVICE_BINDING_DENIED", "This device is not available to the current account.")
			return
		}
		security.WriteError(w, r, http.StatusServiceUnavailable, "DEVICE_BINDING_UNAVAILABLE", "The device session could not be bound.")
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

func (h *HTTP) telemetry(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	events, err := h.service.ListTelemetry(r.Context(), p.TenantID, r.PathValue("id"))
	if err != nil {
		security.WriteError(w, r, http.StatusServiceUnavailable, "DEVICE_TELEMETRY_UNAVAILABLE", "Device telemetry is temporarily unavailable.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Data []TelemetryEvent `json:"data"`
	}{events})
}

func (h *HTTP) listAdmin(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	values, err := h.service.ListAdmin(r.Context(), p.TenantID, r.URL.Query().Get("q"))
	if err != nil {
		security.WriteError(w, r, http.StatusServiceUnavailable, "DEVICES_UNAVAILABLE", "Devices are temporarily unavailable.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Data []AdminDevice `json:"data"`
	}{values})
}

func (h *HTTP) deauth(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var input struct {
		Reason string `json:"reason"`
	}
	d := json.NewDecoder(io.LimitReader(r.Body, 8<<10))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || input.Reason == "" {
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_DEAUTH", "A de-authentication reason is required.")
		return
	}
	closed, err := h.service.Deauthenticate(r.Context(), p.TenantID, p.UserID, r.PathValue("id"), input.Reason)
	if errors.Is(err, ErrInvalidRegistration) {
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_DEAUTH", "A de-authentication reason is invalid.")
		return
	}
	if err != nil {
		slog.Error("device de-authentication failed", "device_id", r.PathValue("id"), "error", err)
		security.WriteError(w, r, http.StatusServiceUnavailable, "DEVICE_DEAUTH_UNAVAILABLE", "The device could not be de-authenticated.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Data struct {
			SessionsClosed int64 `json:"sessions_closed"`
		} `json:"data"`
	}{Data: struct {
		SessionsClosed int64 `json:"sessions_closed"`
	}{closed}})
}
func (h *HTTP) listForCustomer(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	values, err := h.service.ListForCustomer(r.Context(), p.TenantID, r.PathValue("id"))
	if err != nil {
		security.WriteError(w, r, http.StatusServiceUnavailable, "DEVICES_UNAVAILABLE", "Devices are temporarily unavailable.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Data []Device `json:"data"`
	}{values})
}
func (h *HTTP) registerForCustomer(w http.ResponseWriter, r *http.Request) {
	h.registerCustomerDevice(w, r, false)
}
func (h *HTTP) registerPOSForCustomer(w http.ResponseWriter, r *http.Request) {
	h.registerCustomerDevice(w, r, true)
}
func (h *HTTP) registerCustomerDevice(w http.ResponseWriter, r *http.Request, pos bool) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var input struct {
		MAC        string `json:"mac"`
		Label      string `json:"label"`
		DeviceType string `json:"device_type"`
	}
	d := json.NewDecoder(io.LimitReader(r.Body, 32<<10))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || d.Decode(&struct{}{}) != io.EOF {
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_DEVICE", "Device details are invalid.")
		return
	}
	var device Device
	var err error
	if pos {
		device, err = h.service.RegisterPOSForCustomer(r.Context(), p.TenantID, p.UserID, r.PathValue("id"), input.MAC, input.Label)
	} else {
		device, err = h.service.RegisterForCustomer(r.Context(), p.TenantID, p.UserID, r.PathValue("id"), input.MAC, input.Label)
	}
	if errors.Is(err, ErrInvalidRegistration) {
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_DEVICE", "Device details are invalid.")
		return
	}
	if errors.Is(err, ErrDuplicateMAC) {
		security.WriteError(w, r, http.StatusConflict, "DEVICE_ALREADY_REGISTERED", "This device is already registered.")
		return
	}
	if err != nil {
		security.WriteError(w, r, http.StatusServiceUnavailable, "DEVICES_UNAVAILABLE", "Device registration is temporarily unavailable.")
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		Data Device `json:"data"`
	}{device})
}
func (h *HTTP) principal(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, ok := auth.PrincipalFromContext(r.Context())
	if !ok || !validUUID(p.TenantID) || !validUUID(p.UserID) {
		security.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication is required.")
		return auth.Principal{}, false
	}
	return p, true
}
func (h *HTTP) list(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	values, err := h.service.List(r.Context(), p.TenantID, p.UserID)
	if err != nil {
		security.WriteError(w, r, http.StatusServiceUnavailable, "DEVICES_UNAVAILABLE", "Your devices are temporarily unavailable. Please try again shortly.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Data []Device `json:"data"`
	}{Data: values})
}
func (h *HTTP) register(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var input struct {
		MAC        string `json:"mac"`
		Label      string `json:"label"`
		DeviceType string `json:"device_type"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&input); err != nil {
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_DEVICE", "Device details are invalid.")
		return
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_DEVICE", "Device details are invalid.")
		return
	}
	device, err := h.service.RegisterPortal(r.Context(), p.TenantID, p.UserID, input.MAC, input.Label, input.DeviceType)
	switch {
	case errors.Is(err, ErrInvalidRegistration):
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_DEVICE", "Device details are invalid.")
	case errors.Is(err, ErrDuplicateMAC):
		security.WriteError(w, r, http.StatusConflict, "DEVICE_ALREADY_REGISTERED", "This device is already registered.")
	case err != nil:
		security.WriteError(w, r, http.StatusServiceUnavailable, "DEVICES_UNAVAILABLE", "Your devices are temporarily unavailable. Please try again shortly.")
	default:
		writeJSON(w, http.StatusCreated, struct {
			Data Device `json:"data"`
		}{Data: device})
	}
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
