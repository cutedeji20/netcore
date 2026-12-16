package portal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortalDeploymentTemplatesPreserveHandoffBoundaries(t *testing.T) {
	read := func(parts ...string) string {
		t.Helper()
		body, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	routerOS := read("routeros", "hotspot", "provision-hotspot.rsc.tmpl")
	if !strings.Contains(routerOS, "login-by=http-pap,mac") || strings.Contains(routerOS, "login-by=http-pap,mac-cookie") || !strings.Contains(routerOS, "mac-auth-password=$macAuthPassword") || !strings.Contains(routerOS, "add-mac-cookie=no") || !strings.Contains(routerOS, "radius-accounting=yes") || !strings.Contains(routerOS, "radius-interim-update=received") || !strings.Contains(routerOS, "html-directory-override=$hotspotHtmlDir") || !strings.Contains(routerOS, "/ip hotspot user profile set") || !strings.Contains(routerOS, "__RADIUS_SHARED_SECRET__") || !strings.Contains(routerOS, "__HOTSPOT_HTML_DIR__") || !strings.Contains(routerOS, "__COA_SOURCE_ADDRESS__") || !strings.Contains(routerOS, "/radius incoming set accept=yes port=3799") || !strings.Contains(routerOS, "netcore-coa-drop") {
		t.Fatal("RouterOS template lost RADIUS-backed MAC reconnect, PAP handoff, accounting, CoA restriction, local HTML, or a secret placeholder")
	}

	login := read("routeros", "hotspot", "login.html.tmpl")
	for _, want := range []string{"client_mac", "nas_address", "hotspot_login_url", "new URL(\"http://$(server-address)\")", "hotspotServer.hostname", "__PORTAL_ORIGIN__"} {
		if !strings.Contains(login, want) {
			t.Fatalf("RouterOS login template missing %q", want)
		}
	}
	if strings.Contains(login, "tenant=") {
		t.Fatal("RouterOS login template must not accept a tenant from the browser")
	}
	for _, template := range []string{"flogin.html.tmpl", "error.html.tmpl", "maintenance.html.tmpl"} {
		body := read("routeros", "hotspot", template)
		if !strings.Contains(body, "local router") && template == "maintenance.html.tmpl" {
			t.Fatalf("RouterOS maintenance template %q must state that it is local", template)
		}
		if strings.Contains(body, "__PORTAL_ORIGIN__") {
			t.Fatalf("RouterOS fallback template %q must remain locally served", template)
		}
	}

	policy := read("freeradius", "policy.d", "netcore_portal")
	if strings.Count(policy, "FROM radius_portal_handoff_authorize") != 1 || strings.Contains(policy, "FROM radius_portal_handoff_consume") {
		t.Fatal("RADIUS policy must use exactly one atomic handoff authorization query")
	}
	if !strings.Contains(policy, "Mikrotik-Total-Limit-Gigawords") || !strings.Contains(policy, "^[A-Za-z0-9_-]{43}$") || !strings.Contains(policy, "concat_ws(',',") || !strings.Contains(policy, "Tmp-String-0 := \"%{control:Tmp-String-0}\"") || !strings.Contains(policy, "if (&Tmp-String-0 !~ /^([^,]+),([^,]+)") {
		t.Fatal("RADIUS policy lost gigawords or nonce-shape enforcement")
	}

	accounting := read("freeradius", "policy.d", "netcore_accounting")
	if !strings.Contains(accounting, "radius_accounting_ingest") || !strings.Contains(accounting, "%{integer:&Event-Timestamp}") || !strings.Contains(accounting, "%{integer:&Acct-Input-Gigawords}") {
		t.Fatal("RADIUS accounting policy lost the narrow ingestion call or 64-bit counter inputs")
	}
	if strings.Contains(accounting, "#}") {
		t.Fatal("RADIUS accounting policy must not use attribute-count syntax as an integer conversion")
	}
	if !strings.Contains(accounting, `if (&control:Tmp-String-1 == "")`) || !strings.Contains(accounting, "} else {\n\t\tok") || strings.Contains(accounting, "\n\t\treject\n") {
		t.Fatal("RADIUS accounting policy must advance terminal SQL outcomes and retry only empty results")
	}

	server := read("freeradius", "sites-enabled", "netcore-hotspot")
	if !strings.Contains(server, "acct_unique") || !strings.Contains(server, "netcore_accounting") {
		t.Fatal("HotSpot server template lost accounting id generation or ingestion")
	}

	limits := read("db", "migrations", "0043_radius_plan_access_limits.up.sql")
	for _, want := range []string{
		"CREATE TABLE radius_access_reservations",
		"max_devices",
		"max_concurrent_sessions",
		"pg_advisory_xact_lock",
		"status <> 'CLOSED'",
		"INSERT INTO devices",
		"sessions_release_radius_access_reservation",
	} {
		if !strings.Contains(limits, want) {
			t.Fatalf("RADIUS plan-limit migration missing %q", want)
		}
	}

	correctedLimits := read("db", "migrations", "0047_fix_radius_plan_authorization_sql.up.sql")
	for _, want := range []string{
		"session_row.subscription_id = v_subscription_id",
		"reservation.subscription_id = v_subscription_id",
		"radius_access_reservations.subscription_id = v_subscription_id",
	} {
		if !strings.Contains(correctedLimits, want) {
			t.Fatalf("corrected RADIUS authorization migration missing qualified %q", want)
		}
	}

	deviceBoundLimits := read("db", "migrations", "0051_radius_device_bound_subscriptions.up.sql")
	for name, want := range map[string]string{
		"bound matching device":       "subscription.device_id IS NOT NULL",
		"bound device identity":       "device_row.id = v_subscription_device_id",
		"bound device MAC":            "device_row.normalized_mac = v_mac",
		"bound device ownership":      "device_row.customer_id = v_customer_id",
		"bound device is active":      "device_row.status = 'ACTIVE'",
		"legacy unbound subscription": "IF v_subscription_device_id IS NOT NULL THEN",
		"RouterOS MAC normalization":  "regexp_replace(COALESCE(p_client_mac, ''), '[^0-9A-Fa-f]', '', 'g')",
	} {
		if !strings.Contains(deviceBoundLimits, want) {
			t.Fatalf("RADIUS device-bound authorization missing %s: %q", name, want)
		}
	}

	autoReconnect := read("db", "migrations", "0068_radius_device_reconnect.up.sql")
	for name, want := range map[string]string{
		"same device excluded from session limit": "active_session.device_id IS DISTINCT FROM v_device_id",
		"other MAC reservations still count":       "reservation.normalized_mac <> v_mac",
		"retry retains bounded reservation":         "ON CONFLICT (subscription_id, normalized_mac) DO NOTHING",
		"active device remains required":            "subscription.device_id = device_row.id",
	} {
		if !strings.Contains(autoReconnect, want) {
			t.Fatalf("automatic reconnect migration missing %s: %q", name, want)
		}
	}

	telemetry := read("db", "migrations", "0080_radius_device_telemetry.up.sql")
	for name, want := range map[string]string{
		"trusted RADIUS event": "'AUTH_ACCEPTED', 'RADIUS'",
		"RADIUS source marker": "last_seen_source = 'RADIUS'",
		"NAS metadata":         "'nas_address', p_nas::text",
	} {
		if !strings.Contains(telemetry, want) {
			t.Fatalf("device telemetry authorization migration missing %s", name)
		}
	}

	accountingPolicy := read("freeradius", "policy.d", "netcore_accounting")
	for name, want := range map[string]string{
		"hex Class decode": "convert_from(decode(substr('%{Class}', 3), 'hex'), 'UTF8')",
		"plain Class compatibility": "ELSE '%{Class}' END",
	} {
		if !strings.Contains(accountingPolicy, want) {
			t.Fatalf("RADIUS accounting policy missing %s: %q", name, want)
		}
	}

	deauthCloseReason := read("db", "migrations", "0082_device_deauth_close_reason.up.sql")
	if !strings.Contains(deauthCloseReason, "'DEVICE_DEAUTH'") {
		t.Fatalf("device de-authentication close reason is not allowed: %q", deauthCloseReason)
	}
}
