-- Read-only production audit for device automatic-login readiness.
-- Run as netcore_bootstrap. This script does not modify data.

\echo '=== Active entitlement summary ==='
SELECT
  count(*) FILTER (WHERE s.status = 'ACTIVE'
                    AND s.starts_at <= now()
                    AND s.expires_at > now()) AS active_entitlements,
  count(*) FILTER (WHERE s.status = 'ACTIVE'
                    AND s.starts_at <= now()
                    AND s.expires_at > now()
                    AND s.device_id IS NOT NULL) AS active_bound_entitlements,
  count(*) FILTER (WHERE s.status = 'ACTIVE'
                    AND s.starts_at <= now()
                    AND s.expires_at > now()
                    AND s.device_id IS NULL) AS active_unbound_entitlements
FROM subscriptions s;

\echo '=== Active bound entitlement integrity ==='
SELECT
  count(*) FILTER (WHERE d.id IS NULL) AS missing_device,
  count(*) FILTER (WHERE d.status <> 'ACTIVE') AS inactive_device,
  count(*) FILTER (WHERE c.status <> 'ACTIVE') AS inactive_customer,
  count(*) FILTER (WHERE p.status NOT IN ('ACTIVE', 'RETIRED')) AS unusable_plan,
  count(*) FILTER (WHERE d.normalized_mac IS NULL OR d.normalized_mac !~ '^[0-9a-f]{12}$') AS invalid_mac
FROM subscriptions s
LEFT JOIN devices d ON d.id = s.device_id AND d.tenant_id = s.tenant_id
LEFT JOIN customers c ON c.id = s.customer_id AND c.tenant_id = s.tenant_id
LEFT JOIN plans p ON p.id = s.plan_id AND p.tenant_id = s.tenant_id
WHERE s.status = 'ACTIVE'
  AND s.starts_at <= now()
  AND s.expires_at > now()
  AND s.device_id IS NOT NULL;

\echo '=== Duplicate active device entitlements ==='
SELECT tenant_id, device_id, count(*) AS active_entitlements
FROM subscriptions
WHERE status = 'ACTIVE'
  AND starts_at <= now()
  AND expires_at > now()
  AND device_id IS NOT NULL
GROUP BY tenant_id, device_id
HAVING count(*) > 1
ORDER BY active_entitlements DESC;

\echo '=== Active NAS configuration ==='
SELECT tenant_id, nasname, hotspot_address, status
FROM nas
WHERE status = 'ACTIVE'
ORDER BY tenant_id, nasname;

\echo '=== Latest schema and reconnect function ==='
SELECT version
FROM netcore_schema_migrations
ORDER BY version DESC
LIMIT 1;

SELECT has_function_privilege(
  'netcore_radius',
  'public.radius_device_mac_authorize(inet,text,timestamptz)',
  'EXECUTE'
) AS radius_can_execute_mac_authorize;
