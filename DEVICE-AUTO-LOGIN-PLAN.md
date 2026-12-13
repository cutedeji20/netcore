# Device automatic-login plan

## Status

Planning and source review only. No code, migration, router, or production configuration was changed for this review.

## Current findings

The core path already exists. RouterOS is provisioned with `login-by=http-pap,mac` and RADIUS. FreeRADIUS routes MAC-shaped usernames to `netcore_device_mac_auto`, which calls `radius_device_mac_authorize(...)`. Migration `0068_radius_device_reconnect` reauthorizes an exact active device after a coverage break. The database checks active NAS, customer, device, exact normalized MAC, subscription dates, plan policy, quota, and session capacity. Replies include rate, session timeout, quota, and accounting attributes. Router-local MAC cookies are intentionally disabled so entitlement is rechecked.

## Boundary

An active plan on a customer account does not authorize an arbitrary device. Automatic access requires a bound subscription and exact MAC match: `subscriptions.device_id = devices.id` and `devices.normalized_mac = Calling-Station-Id`. Unbound plans, different MACs, randomized phone MACs, expired plans, and inactive devices require enrollment, portal handoff, or replacement.

## Implementation plan

1. Verify production wiring: FreeRADIUS policy loading, router `login-by=http-pap,mac`, RADIUS/accounting/interim settings, MAC-auth password, NAS-to-tenant mapping, and absence of stale router-only cookies.
2. Make device binding atomic for plan purchase, staff grant, voucher redemption, and renewal. Validate customer/device/tenant together, reject inactive or cross-customer devices, make retries idempotent, and audit the binding.
3. Audit active subscriptions with no `device_id`; classify them as safely recoverable, awaiting device selection, or conflicting. Never bulk-bind arbitrary devices.
4. Add observable rejection reasons for wrong NAS/MAC, inactive device, expired plan, quota exhaustion, and session-limit rejection. Retain bounded reservations and stale-session protection. Use CoA/Disconnect for suspension, expiry, and replacement where supported.
5. Provide authenticated enrollment/replacement for Android/iOS private MACs with tenant device limits. Never authorize an arbitrary new MAC because the account has a plan.

## Acceptance matrix

Test on a non-production router: reconnect after Wi-Fi loss and router restart; expired, suspended, wrong-NAS, and wrong-MAC rejection; unbound-plan portal fallback; quota and concurrent-session limits; duplicate-request safety; approved replacement; accounting Start/Interim/Stop; and fail-closed behavior during RADIUS outage.

## Rollout and next task

Roll out one router and one test device behind an allowlist or feature flag. Observe Access-Accept/Reject, accounting, reconnect, quota, and expiry metrics. Roll back by disabling MAC authorization and restoring portal-only login; do not delete entitlement data.

Next task: run the production wiring audit and produce counts for active subscriptions with and without `device_id`. Do not change production until reviewed.
