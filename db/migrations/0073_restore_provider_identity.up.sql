BEGIN;
SET LOCAL lock_timeout = '5s';
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM integration_providers GROUP BY tenant_id, provider HAVING count(*) > 1) THEN
    RAISE EXCEPTION 'duplicate provider identities; investigate before restoring constraint';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'public.integration_providers'::regclass AND conname = 'integration_providers_tenant_id_provider_key' AND contype = 'u') THEN
    ALTER TABLE public.integration_providers ADD CONSTRAINT integration_providers_tenant_id_provider_key UNIQUE (tenant_id, provider);
  END IF;
END $$;
COMMIT;
