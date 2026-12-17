package portal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/netcore-isp/netcore/internal/auth"
	"github.com/netcore-isp/netcore/internal/logger"
	"github.com/netcore-isp/netcore/internal/security"
	"github.com/netcore-isp/netcore/internal/vouchers"
)

var errRateLimited = errors.New("portal: rate limited")

// HandoffLimiter uses short-lived Redis counters. Handoff issuance fails
// closed if these counters are unavailable, so a Redis outage cannot remove
// the anti-abuse boundary from a public captive portal.
type HandoffLimiter interface {
	AllowSlidingWindow(ctx context.Context, key string, limit int64, window time.Duration) (bool, error)
}

// HTTP exposes authenticated account handoff plus the public bearer-voucher
// handoff. The latter is bound to the live HotSpot device and NAS context.
type HTTP struct {
	service             *Service
	replacement         *ReplacementService
	replacementEnabled  bool
	limiter             HandoffLimiter
	allowedOrigins      []string
	guestVoucherEnabled bool
	voucherRedeemer     GuestVoucherRedeemer
	guestTenantID       string
	clientIP            func(*http.Request) string
}

type GuestVoucherRedeemer interface {
	RedeemForDevice(ctx context.Context, tenantID, code, mac, nas, deviceName, deviceType string) (vouchers.Redemption, error)
}

func (h *HTTP) ConfigureReplacement(service *ReplacementService, enabled bool) {
	h.replacement = service
	h.replacementEnabled = enabled
}

func (h *HTTP) ConfigureGuestVoucher(redeemer GuestVoucherRedeemer, tenantID string, enabled bool) {
	h.voucherRedeemer = redeemer
	h.guestTenantID = tenantID
	h.guestVoucherEnabled = enabled
}

func NewHTTP(service *Service, limiter HandoffLimiter, allowedOrigins []string) (*HTTP, error) {
	if service == nil {
		return nil, errors.New("portal: service is required")
	}
	if limiter == nil {
		return nil, errors.New("portal: handoff limiter is required")
	}
	return &HTTP{
		service:        service,
		limiter:        limiter,
		allowedOrigins: slices.Clone(allowedOrigins),
		clientIP: func(r *http.Request) string {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				return ""
			}
			return host
		},
	}, nil
}

// Routes keeps ordinary account handoff authenticated. Voucher handoff is
// intentionally public because a voucher is a transferable bearer code.
func (h *HTTP) Routes(mux *http.ServeMux, sessions *auth.HTTP) error {
	if mux == nil || sessions == nil {
		return errors.New("portal: mux and session authentication are required")
	}
	h.clientIP = sessions.ClientIP
	mux.Handle(
		"POST /api/v1/portal/handoff",
		sessions.RequireAuth(http.HandlerFunc(h.issue)),
	)
	if h.guestVoucherEnabled {
		mux.Handle("POST /api/v1/portal/voucher-handoff", http.HandlerFunc(h.guestIssue))
	}
	mux.Handle("POST /api/v1/portal/device-replacement/request", sessions.RequireAuth(http.HandlerFunc(h.requestReplacement)))
	return nil
}

func (h *HTTP) replacementPrincipal(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	if !h.replacementEnabled || h.replacement == nil {
		security.WriteError(w, r, http.StatusNotFound, "NOT_FOUND", "Not found.")
		return auth.Principal{}, false
	}
	if origin := r.Header.Get("Origin"); origin != "" && !slices.Contains(h.allowedOrigins, origin) {
		security.WriteError(w, r, http.StatusForbidden, "CSRF_REJECTED", "Request origin is not allowed.")
		return auth.Principal{}, false
	}
	p, ok := auth.PrincipalFromContext(r.Context())
	if !ok || p.TenantID == "" || p.UserID == "" {
		security.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication is required.")
		return auth.Principal{}, false
	}
	return p, true
}

func (h *HTTP) requestReplacement(w http.ResponseWriter, r *http.Request) {
	p, ok := h.replacementPrincipal(w, r)
	if !ok {
		return
	}
	var input struct {
		SubscriptionID string `json:"subscription_id"`
		ClientMAC      string `json:"client_mac"`
		NASAddress     string `json:"nas_address"`
		Password       string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	defer r.Body.Close()
	if decodeJSON(r, &input) != nil || !validUUID(input.SubscriptionID) {
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Connection details are invalid.")
		return
	}
	mac, valid := security.NormalizeMAC(input.ClientMAC)
	nas, err := netip.ParseAddr(strings.TrimSpace(input.NASAddress))
	if !valid || err != nil {
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Connection details are invalid.")
		return
	}
	if err = h.limitReplacement(r.Context(), p.TenantID, p.UserID, mac); err != nil {
		security.WriteError(w, r, http.StatusTooManyRequests, "REPLACEMENT_UNAVAILABLE", "Please wait and try again.")
		return
	}
	err = h.replacement.Begin(r.Context(), p, input.Password, input.SubscriptionID, mac, nas.String())
	if errors.Is(err, auth.ErrInvalidCredentials) {
		security.WriteError(w, r, http.StatusUnauthorized, "INVALID_PASSWORD", "Your current login password is incorrect.")
		return
	}
	if errors.Is(err, ErrReplacementNotEligible) {
		security.WriteError(w, r, http.StatusConflict, "REPLACEMENT_NOT_ELIGIBLE", "This plan cannot be moved yet. Disconnect the old device or contact support.")
		return
	}
	if err != nil {
		security.WriteError(w, r, http.StatusServiceUnavailable, "REPLACEMENT_UNAVAILABLE", "Device replacement is temporarily unavailable.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *HTTP) limitReplacement(ctx context.Context, tenantID, userID, mac string) error {
	for _, key := range []string{rateLimitKey("portal:replacement:account", tenantID, userID), rateLimitKey("portal:replacement:mac", tenantID, mac)} {
		allowed, err := h.limiter.AllowSlidingWindow(ctx, key, 3, 15*time.Minute)
		if err != nil {
			return err
		}
		if !allowed {
			return errRateLimited
		}
	}
	return nil
}

func (h *HTTP) issue(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); origin != "" && !slices.Contains(h.allowedOrigins, origin) {
		security.WriteError(w, r, http.StatusForbidden, "CSRF_REJECTED", "Request origin is not allowed.")
		return
	}

	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.TenantID == "" || principal.UserID == "" {
		security.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication is required.")
		return
	}

	var input struct {
		ClientMAC       string `json:"client_mac"`
		NASAddress      string `json:"nas_address"`
		HotspotLoginURL string `json:"hotspot_login_url"`
		DeviceName      string `json:"device_name"`
		DeviceType      string `json:"device_type"`
	}
	if err := decodeJSON(r, &input); err != nil {
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Connection details are invalid.")
		return
	}
	normalizedMAC, validMAC := security.NormalizeMAC(input.ClientMAC)
	nas, nasErr := netip.ParseAddr(strings.TrimSpace(input.NASAddress))
	if !validMAC || nasErr != nil {
		security.WriteError(w, r, http.StatusBadRequest, "PORTAL_CONTEXT_INVALID", "Unable to continue this connection.")
		return
	}
	if err := h.limitIssue(r.Context(), principal.TenantID, principal.UserID, normalizedMAC, nas.String()); err != nil {
		if errors.Is(err, errRateLimited) {
			security.WriteError(w, r, http.StatusTooManyRequests, "TOO_MANY_REQUESTS", "Please wait a moment and try again.")
			return
		}
		security.WriteError(w, r, http.StatusServiceUnavailable, "PORTAL_UNAVAILABLE", "We cannot continue sign-in right now. Please try again shortly.")
		return
	}

	handoff, err := h.service.Issue(r.Context(), principal.TenantID, principal.UserID, normalizedMAC, nas.String(), input.HotspotLoginURL)
	switch {
	case errors.Is(err, ErrNoActivePlan):
		security.WriteError(w, r, http.StatusConflict, "NO_ACTIVE_PLAN", "No active internet plan was found. Choose a plan or sign in with another account.")
	case errors.Is(err, ErrDeviceMismatch):
		if h.replacementEnabled {
			security.WriteError(w, r, http.StatusConflict, "PLAN_DEVICE_MISMATCH", "Your active plan is linked to a different Wi-Fi device. Move the existing plan from your account; do not buy another one.")
		} else {
			security.WriteError(w, r, http.StatusConflict, "PLAN_DEVICE_MISMATCH", "Your active plan is linked to a different Wi-Fi device. Contact support to move this plan; do not buy another one.")
		}
	case errors.Is(err, ErrInvalidContext):
		security.WriteError(w, r, http.StatusBadRequest, "PORTAL_CONTEXT_INVALID", "Unable to continue this connection.")
	case err != nil:
		security.WriteError(w, r, http.StatusServiceUnavailable, "PORTAL_UNAVAILABLE", "We cannot continue sign-in right now. Please try again shortly.")
	default:
		writeJSON(w, http.StatusCreated, handoffResponse{RedirectURL: handoff.RedirectURL, ExpiresAt: handoff.ExpiresAt})
	}
}

func (h *HTTP) guestIssue(w http.ResponseWriter, r *http.Request) {
	if !h.guestVoucherEnabled || h.voucherRedeemer == nil || h.guestTenantID == "" {
		security.WriteError(w, r, http.StatusNotFound, "NOT_FOUND", "Not found.")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && !slices.Contains(h.allowedOrigins, origin) {
		security.WriteError(w, r, http.StatusForbidden, "CSRF_REJECTED", "Request origin is not allowed.")
		return
	}

	var input struct {
		Code            string `json:"code"`
		ClientMAC       string `json:"client_mac"`
		NASAddress      string `json:"nas_address"`
		HotspotLoginURL string `json:"hotspot_login_url"`
		DeviceName      string `json:"device_name"`
		DeviceType      string `json:"device_type"`
	}
	if err := decodeJSON(r, &input); err != nil || strings.TrimSpace(input.Code) == "" {
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Voucher code is required.")
		return
	}
	normalizedMAC, validMAC := security.NormalizeMAC(input.ClientMAC)
	nas, nasErr := netip.ParseAddr(strings.TrimSpace(input.NASAddress))
	if !validMAC || nasErr != nil {
		security.WriteError(w, r, http.StatusBadRequest, "PORTAL_CONTEXT_INVALID", "Unable to continue this connection.")
		return
	}
	ip := ""
	if h.clientIP != nil {
		ip = h.clientIP(r)
	}
	if ip == "" {
		security.WriteError(w, r, http.StatusBadRequest, "PORTAL_CONTEXT_INVALID", "Unable to continue this connection.")
		return
	}
	if err := h.limitGuestIssue(r.Context(), h.guestTenantID, ip, normalizedMAC, input.Code); err != nil {
		if errors.Is(err, errRateLimited) {
			logger.FromContext(r.Context(), slog.Default()).Warn("guest voucher request limited", slog.String("failure_stage", "rate_limited"))
			security.WriteError(w, r, http.StatusTooManyRequests, "TOO_MANY_REQUESTS", "Please wait a moment and try again.")
			return
		}
		logger.FromContext(r.Context(), slog.Default()).Error("guest voucher request failed", slog.String("failure_stage", "rate_limiter_unavailable"))
		security.WriteError(w, r, http.StatusServiceUnavailable, "PORTAL_UNAVAILABLE", "We cannot continue sign-in right now. Please try again shortly.")
		return
	}

	redemption, err := h.voucherRedeemer.RedeemForDevice(r.Context(), h.guestTenantID, input.Code, normalizedMAC, nas.String(), input.DeviceName, input.DeviceType)
	switch {
	case err != nil:
		h.logGuestVoucherFailure(r, "redemption", voucherRedemptionFailureStage(err), err)
		h.writeVoucherRedemptionError(w, r, err)
	case redemption.SubscriptionID == "":
		h.logGuestVoucherFailure(r, "redemption", "empty_subscription", nil)
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_VOUCHER", "This voucher cannot be used right now.")
	case redemption.Queued:
		writeJSON(w, http.StatusAccepted, struct {
			Status    string    `json:"status"`
			StartsAt  time.Time `json:"starts_at"`
			ExpiresAt time.Time `json:"expires_at"`
		}{"QUEUED", redemption.StartsAt, redemption.ExpiresAt})
	default:
		handoff, issueErr := h.service.IssueVoucher(r.Context(), h.guestTenantID, redemption.SubscriptionID, normalizedMAC, nas.String(), input.HotspotLoginURL)
		switch {
		case errors.Is(issueErr, ErrInvalidContext):
			h.logGuestVoucherFailure(r, "handoff", "invalid_connection_context", issueErr)
			security.WriteError(w, r, http.StatusBadRequest, "PORTAL_CONTEXT_INVALID", "Unable to continue this connection.")
		case errors.Is(issueErr, ErrNoActivePlan), errors.Is(issueErr, ErrDeviceMismatch):
			h.logGuestVoucherFailure(r, "handoff", voucherHandoffFailureStage(issueErr), issueErr)
			security.WriteError(w, r, http.StatusBadRequest, "INVALID_VOUCHER", "This voucher cannot be used right now.")
		case issueErr != nil:
			h.logGuestVoucherFailure(r, "handoff", "unavailable", issueErr)
			security.WriteError(w, r, http.StatusServiceUnavailable, "PORTAL_UNAVAILABLE", "We cannot continue sign-in right now. Please try again shortly.")
		default:
			writeJSON(w, http.StatusCreated, handoffResponse{RedirectURL: handoff.RedirectURL, ExpiresAt: handoff.ExpiresAt})
		}
	}
}

// logGuestVoucherFailure records a small, non-sensitive diagnostic breadcrumb.
// Voucher codes, MAC addresses, IP addresses, and database-driver messages are
// intentionally excluded. The request-scoped logger links the event to the
// request ID returned to the portal.
func (h *HTTP) logGuestVoucherFailure(r *http.Request, boundary, stage string, err error) {
	attributes := []any{
		slog.String("failure_boundary", boundary),
		slog.String("failure_stage", stage),
	}
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) {
		attributes = append(attributes, slog.String("postgres_code", postgresError.Code))
		if postgresError.ConstraintName != "" {
			attributes = append(attributes, slog.String("postgres_constraint", postgresError.ConstraintName))
		}
	}
	logger.FromContext(r.Context(), slog.Default()).Warn("guest voucher handoff failed", attributes...)
}

func voucherRedemptionFailureStage(err error) string {
	switch {
	case errors.Is(err, vouchers.ErrVoucherNotFound):
		return "voucher_not_found"
	case errors.Is(err, vouchers.ErrVoucherAlreadyRedeemed):
		return "voucher_already_redeemed"
	case errors.Is(err, vouchers.ErrVoucherExpired):
		return "voucher_expired"
	case errors.Is(err, vouchers.ErrVoucherRevoked):
		return "voucher_revoked"
	case errors.Is(err, vouchers.ErrVoucherPlanUnavailable):
		return "plan_unavailable"
	case errors.Is(err, vouchers.ErrVoucherHotspotUnavailable):
		return "hotspot_unavailable"
	case strings.Contains(err.Error(), "resolve active hotspot"):
		return "hotspot_lookup"
	case strings.Contains(err.Error(), "lock voucher"):
		return "voucher_lock"
	case strings.Contains(err.Error(), "resolve device"):
		return "device_lookup"
	case strings.Contains(err.Error(), "create guest customer"):
		return "guest_customer_create"
	case strings.Contains(err.Error(), "create device"):
		return "device_create"
	case strings.Contains(err.Error(), "create entitlement"):
		return voucherEntitlementFailureStage(err)
	default:
		return "store_or_redemption_failure"
	}
}

func voucherEntitlementFailureStage(err error) string {
	message := err.Error()
	switch {
	case strings.Contains(message, "load active plan"):
		return "entitlement_plan_lookup"
	case strings.Contains(message, "create subscription"):
		return "subscription_create"
	case strings.Contains(message, "mark voucher redeemed"):
		return "voucher_mark_redeemed"
	case strings.Contains(message, "create usage counter"):
		return "usage_counter_create"
	case strings.Contains(message, "enqueue activation event"):
		return "activation_event_enqueue"
	case strings.Contains(message, "record subscription event"):
		return "subscription_event_record"
	case strings.Contains(message, "record audit event"):
		return "audit_event_record"
	default:
		return "entitlement_create"
	}
}

func voucherHandoffFailureStage(err error) string {
	switch {
	case errors.Is(err, ErrNoActivePlan):
		return "subscription_not_active"
	case errors.Is(err, ErrDeviceMismatch):
		return "device_mismatch"
	default:
		return "unavailable"
	}
}

// writeVoucherRedemptionError exposes only the customer-actionable voucher
// state. It never includes voucher material, database details, or network
// identifiers in a response or log.
func (h *HTTP) writeVoucherRedemptionError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, vouchers.ErrVoucherNotFound):
		security.WriteError(w, r, http.StatusBadRequest, "VOUCHER_NOT_FOUND", "Voucher code was not found. Check the code and try again.")
	case errors.Is(err, vouchers.ErrVoucherAlreadyRedeemed):
		security.WriteError(w, r, http.StatusConflict, "VOUCHER_ALREADY_USED", "This voucher has already been used on another device.")
	case errors.Is(err, vouchers.ErrVoucherExpired):
		security.WriteError(w, r, http.StatusConflict, "VOUCHER_EXPIRED", "This voucher has expired and can no longer be used.")
	case errors.Is(err, vouchers.ErrVoucherRevoked):
		security.WriteError(w, r, http.StatusConflict, "VOUCHER_REVOKED", "This voucher has been revoked. Contact the seller for help.")
	case errors.Is(err, vouchers.ErrVoucherPlanUnavailable):
		security.WriteError(w, r, http.StatusConflict, "VOUCHER_PLAN_UNAVAILABLE", "This voucher's plan is no longer available. Contact the seller for help.")
	case errors.Is(err, vouchers.ErrVoucherHotspotUnavailable):
		security.WriteError(w, r, http.StatusServiceUnavailable, "HOTSPOT_UNAVAILABLE", "This Wi-Fi access point is temporarily unavailable. Please try again shortly.")
	default:
		security.WriteError(w, r, http.StatusBadRequest, "INVALID_VOUCHER", "Voucher code is invalid or cannot be used right now.")
	}
}

func (h *HTTP) limitGuestIssue(ctx context.Context, tenantID, ip, normalizedMAC, code string) error {
	limits := []struct {
		key   string
		count int64
	}{
		{rateLimitKey("portal:voucher:ip", tenantID, ip), 30},
		{rateLimitKey("portal:voucher:code", tenantID, strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))), 5},
		{rateLimitKey("portal:voucher:device", tenantID, normalizedMAC), 10},
	}
	for _, limit := range limits {
		allowed, err := h.limiter.AllowSlidingWindow(ctx, limit.key, limit.count, 15*time.Minute)
		if err != nil {
			return err
		}
		if !allowed {
			return errRateLimited
		}
	}
	return nil
}

func (h *HTTP) limitIssue(ctx context.Context, tenantID, userID, normalizedMAC, nasAddress string) error {
	accountKey := rateLimitKey("portal:handoff:account", tenantID, userID)
	allowed, err := h.limiter.AllowSlidingWindow(ctx, accountKey, 10, time.Minute)
	if err != nil {
		return err
	}
	if !allowed {
		return errRateLimited
	}
	deviceKey := rateLimitKey("portal:handoff:device", tenantID, nasAddress, normalizedMAC)
	allowed, err = h.limiter.AllowSlidingWindow(ctx, deviceKey, 10, time.Minute)
	if err != nil {
		return err
	}
	if !allowed {
		return errRateLimited
	}
	return nil
}

func rateLimitKey(namespace string, values ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(values, "\x00")))
	return namespace + ":" + hex.EncodeToString(sum[:])
}

// handoffResponse contains the one token that may appear in a URL: the
// short-lived RouterOS login handoff. It deliberately omits the subscription,
// account, MAC, NAS, and nonce digest.
type handoffResponse struct {
	RedirectURL string    `json:"redirect_url"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func decodeJSON(r *http.Request, destination any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("additional JSON values")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
