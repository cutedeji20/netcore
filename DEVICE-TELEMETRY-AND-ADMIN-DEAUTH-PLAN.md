# Device telemetry and administrator de-authentication plan

Status: implementation in progress (2026-12-16)

Implemented so far: migrations `0079` through `0081`; registration and trusted
RADIUS telemetry; tenant-scoped device listing, telemetry history, session
binding, and audited de-authentication; portal display name; Devices dashboard
with telemetry and typed de-auth confirmation; durable Disconnect-Request queue,
RADIUS packet client, and worker retry processor. Automated Go and JavaScript
syntax checks pass. Production migration/deployment and MikroTik CoA acceptance
are still pending.

## Goal

Capture a privacy-minimised, auditable device identity and activity record when a
device is registered and when it authenticates. Give authorized administrators a
dashboard workflow to revoke a device's application sessions and network access,
without deleting the device record or destroying audit history.

The customer portal must also support purchasing multiple plans for the same
registered device, and show the authenticated customer's display name at the top
of the portal after email/password login.

## Current implementation findings

- `devices` already stores tenant, customer, raw/canonical MAC, label, type,
  status, and creation time. MACs are tenant-unique.
- Customer and staff device registration already exists in `internal/devices`.
- RADIUS MAC authorization is the network authorization boundary; accounting
  is durable through the detail spool and `radius_accounting_ingest`.
- `sessions` stores network sessions, while application operator sessions are
  separate auth sessions. They must not be conflated.
- The admin UI already has live adapters, team lifecycle actions, audit activity,
  and customer/device views. De-auth should be a new device action, not an
  implicit delete or customer disable operation.

## Non-goals

- Do not store passwords, OTP/TOTP codes, RADIUS shared secrets, payment data,
  full request headers, or unrestricted browser fingerprints.
- Do not use telemetry as a replacement for subscription/RADIUS authorization.
- Do not silently change existing device ownership or subscription binding.

## Data model

Add a migration with a tenant-scoped `device_telemetry_events` append-only table:

- `id uuid primary key`
- `tenant_id uuid not null`
- `device_id uuid not null`
- `customer_id uuid not null`
- `event_type text not null` (`REGISTERED`, `LOGIN_SEEN`, `AUTH_ACCEPTED`,
  `AUTH_REJECTED`, `DEAUTH_REQUESTED`, `DEAUTH_APPLIED`, `DEAUTH_FAILED`)
- `source text not null` (`PORTAL`, `RADIUS`, `ADMIN`)
- `occurred_at timestamptz not null`
- `ip_address inet` (only when operationally necessary)
- `user_agent text` (bounded and redacted, only for portal events)
- `device_metadata jsonb not null default '{}'` (allow-listed fields only)
- `request_id text`
- `actor_type`/`actor_id` for administrator actions
- `created_at timestamptz not null default now()`

Use the existing current device state fields in `devices` where available:

- retain and extend existing `last_seen_at`/`last_ip` rather than adding
  duplicate columns;
- add `last_seen_source text` and bounded `last_user_agent text` only if absent;
- add `blocked_at timestamptz`, `blocked_by uuid`, and `blocked_reason text` if
  the existing device lifecycle does not already record them.
- `telemetry_version int not null default 1`

Use RLS and tenant indexes. Keep the event table append-only for normal API
roles; corrections are new events. Add indexes on `(tenant_id, device_id,
occurred_at desc)`, `(tenant_id, event_type, occurred_at desc)`, and active
device lookup fields.

The current device lifecycle uses `ACTIVE`, `BLOCKED`, and `REMOVED`. Use
`BLOCKED` for administrator de-authentication unless a separately reviewed
`REVOKED` state is introduced by migration with all RADIUS and UI transitions.
Do not introduce `DISABLED` in application code without first updating the
constraint, queries, and operational runbook.

Every telemetry foreign key must include tenant consistency (or be enforced by
composite tenant/device and tenant/customer keys), and actor types must use the
same constrained vocabulary as `audit_logs`.

## Telemetry collection

### Registration

At customer/self-service or staff registration, emit `REGISTERED` in the same
transaction as the device insert. Record source, device type, normalized MAC,
bounded label, request ID, and actor/customer identity. Never accept a client
supplied tenant or actor identity.

### Login and network authorization

At portal login/device discovery, update `last_seen_*` and emit a deduplicated
`LOGIN_SEEN` event with a short time bucket/idempotency key. At RADIUS MAC
authorization, update last-seen state only after the atomic authorization
function confirms the device and active entitlement. Emit `AUTH_ACCEPTED` or a
privacy-safe aggregate `AUTH_REJECTED` reason code; never store credentials.

Accounting events remain the source for network session usage. Link them to the
device and subscription using the existing Class/session identity.

## Multiple plans per device

Treat a device as an identity and subscriptions as separate entitlements. A
device may own multiple paid subscriptions, including overlapping plans, subject
to explicit product policy. The current “device already registered” message must
not block checkout for the same customer's existing device.

Required behavior:

- Reuse an already-owned device by tenant/customer/normalized MAC; never create
  a duplicate device row.
- If the MAC belongs to another customer in the same tenant, return a generic
  ownership conflict and do not reveal that customer's identity or telemetry.
- Create one payment/order/subscription per successful purchase with its own
  provider reference, idempotency key, plan, dates, and audit trail.
- Define stacking rules before implementation: additive time versus latest expiry,
  quota aggregation versus separate quotas, speed precedence, and whether a new
  purchase starts immediately or queues after the current entitlement.
- RADIUS authorization must select the effective entitlement deterministically,
  while accounting remains linked to the exact subscription returned in Class.
- A failed, abandoned, duplicate, or replayed webhook must not create a second
  active subscription.
- Device details must show active, queued, expired, cancelled, and pending
  subscriptions grouped under the device.
- De-authentication revokes access across all active subscriptions without
  deleting purchase history.

Device identity and application sessions are separate today: `auth_sessions`
does not carry a device ID. Add a nullable `device_id` with tenant-safe foreign
key/index, or create a dedicated `device_sessions` association, and bind it at
portal login. Only then can an administrator revoke sessions for one device
without signing the customer out everywhere.

API and test requirements include an idempotent `get-or-create-device` operation,
an explicit effective-plan response, concurrent checkout tests, duplicate webhook
tests, overlapping-expiry tests, and de-authentication tests.

## Authenticated customer identity in the portal

After successful email/password login and required verification, return only the
minimum customer identity needed by the portal: `display_name` and stable
customer ID. Keep it in in-memory authenticated state and show `Hi, {name}` (or
a safe fallback) in the portal header with a sign-out control.

- Derive identity from the authenticated session, never query parameters or local
  storage.
- Render with `textContent`/escaped output to prevent display-name XSS.
- Clear the name immediately on logout or session expiry.
- Add mobile coverage for long names, missing names, and the supplied layout.
- Do not log display names, raw MACs, passwords, or session tokens.

## De-authentication semantics

Implement an explicit administrator action:

1. Lock the device row with tenant scope.
2. Set `status='BLOCKED'`; introduce `REVOKED` only through a separately
   reviewed migration and complete lifecycle update.
3. Set de-auth metadata and append `DEAUTH_REQUESTED`/`DEAUTH_APPLIED`.
4. Revoke application sessions associated with the device, if any.
5. Close active network sessions for the device through the existing session
   release path.
6. Ensure the RADIUS authorization function rejects the device immediately.
7. Attempt RouterOS CoA/Disconnect-Message when configured; treat failure as a
   visible partial result, not as permission to keep access.

De-auth must be idempotent. Repeating it returns the existing revocation state,
does not duplicate active sessions, and writes an audit event only when a new
operator action occurred. Reactivation is a separate, audited action and must
not restore old RADIUS sessions automatically.

## API surface

Add administrator-only endpoints with tenant context derived from the operator:

- `GET /api/v1/devices?status=&customer_id=&q=&page=`
- `GET /api/v1/devices/{id}/telemetry?from=&to=&event_type=&page=`
- `POST /api/v1/devices/{id}/deauth` with `{reason, disconnect_network:true}`
- `POST /api/v1/devices/{id}/reactivate` only for an explicit reactivation flow

Customer portal additions:

- `GET /api/v1/portal/me` returns the authenticated customer's display name and
  stable customer ID.
- `POST /api/v1/portal/devices` is idempotent for an already-owned MAC and
  returns the existing device instead of a registration error.
- Checkout responses include the selected device and resulting subscription
  summary, supporting repeated purchases for that device.

`/portal/me` must resolve the customer through the authenticated session and
tenant, not through a client-supplied customer ID. Login responses should expose
the same minimal identity or the UI should fetch it immediately after login.

Responses must omit secrets and use stable reason codes. Enforce permission
checks (administrator/operations policy), CSRF/session protections, rate limits,
request IDs, and audit records. Return `202`/partial status if CoA is queued.

## Dashboard UX

Add a Devices/Security page or device detail drawer containing:

- customer, label, type, masked MAC by default, status, last seen time/source;
- active entitlement and current network session summary;
- recent telemetry timeline with filters and clear reason labels;
- “De-authenticate device” destructive action with typed confirmation,
  mandatory reason, affected-session count, and CoA result;
- disabled/revoked state and a separate audited “Reactivate” action.

Do not expose raw IP/user-agent data to roles that do not need it. Show Lagos
local time while retaining UTC in APIs. Every mutation must show a visible
success/failure result and request ID.

## Security and privacy controls

- Allow-list and length-limit metadata; normalize MACs and bound user-agent/IP.
- Apply tenant RLS to both current state and events.
- Redact telemetry from application logs and exports by default.
- Use retention: detailed telemetry 90 days, aggregate last-seen state retained
  while the device exists, with a documented purge job.
- Audit all reads of detailed telemetry if the existing security model requires
  it; always audit de-auth/reactivation.
- Avoid fingerprinting or device tracking beyond the stated operational purpose.

## Delivery slices

1. [x] Schema/RLS/indexes and append-only event writer.
2. [x] Registration and RADIUS/login telemetry hooks with idempotency tests.
3. [x] Device list/detail/de-auth service and API, including session/network close.
4. [~] Dashboard page, typed confirmation, filtering, and accessibility tests.
5. [~] CoA integration/queue and operational metrics; fail closed if CoA is down.
6. Retention, export redaction, runbook, migration rehearsal, and production
   verification.

## Verification gates

- Unit tests for metadata allow-listing, event idempotency, tenant isolation,
  permissions, and de-auth idempotency.
- Integration tests proving an active device authorizes, de-auth immediately
  rejects it, closes sessions, and does not reactivate old sessions.
- Acceptance tests for same-customer repeated device checkout, concurrent
  checkout/idempotency, cross-customer MAC conflict, stacked/overlapping plans,
  device-bound application-session revocation, and customer-name rendering.
- RADIUS replay tests for accepted, stale, malformed, and duplicate packets.
- Browser tests for masked telemetry, typed confirmation, error handling, and
  keyboard accessibility.
- Production read-only audit before migration; backup and rollback plan before
  schema changes; post-deploy checks for RLS, event counts, and no secret leakage.

## CoA acceptance boundary

The queue and worker are implemented, but no production Disconnect-Request has
been sent yet. After migrations `0079`–`0081` are applied, test one blocked
device on a non-production or maintenance-window NAS: verify a queued row,
authenticated UDP/3799 delivery, a `Disconnect-ACK`, `SENT` status, and that a
failed/timeout attempt becomes `FAILED` with a future retry time. Confirm the
device remains RADIUS-blocked in both success and failure cases.

## Open decisions

- Whether the existing `BLOCKED` state is sufficient or a distinct `REVOKED`
  state is required.
- Exact telemetry retention and administrator roles allowed to view IP/user-agent.
- Whether CoA is available on every NAS and what queued retry policy is needed.
- Whether customer-facing devices should see a “signed out/de-authorized” notice.
