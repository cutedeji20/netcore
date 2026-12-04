-- Restore the database guarantee used by checkout retry handling.
BEGIN;
SET LOCAL lock_timeout = '5s';
LOCK TABLE public.idempotency_keys IN SHARE ROW EXCLUSIVE MODE;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM public.idempotency_keys WHERE id IS NULL OR tenant_id IS NULL OR key IS NULL OR endpoint IS NULL) THEN
    RAISE EXCEPTION 'idempotency identity contains nulls; investigate before repair';
  END IF;
  IF EXISTS (SELECT 1 FROM public.idempotency_keys GROUP BY id HAVING count(*) > 1)
     OR EXISTS (SELECT 1 FROM public.idempotency_keys GROUP BY tenant_id, key, endpoint HAVING count(*) > 1) THEN
    RAISE EXCEPTION 'duplicate idempotency identities; investigate before repair';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'public.idempotency_keys'::regclass AND contype = 'p') THEN
    ALTER TABLE public.idempotency_keys ADD CONSTRAINT idempotency_keys_pkey PRIMARY KEY (id);
  ELSIF NOT EXISTS (
    SELECT 1 FROM pg_constraint WHERE conrelid = 'public.idempotency_keys'::regclass AND contype = 'p'
      AND conkey = ARRAY[(SELECT attnum FROM pg_attribute WHERE attrelid = 'public.idempotency_keys'::regclass AND attname = 'id')]::smallint[]
  ) THEN
    RAISE EXCEPTION 'unexpected idempotency primary key; investigate before repair';
  END IF;
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint WHERE conrelid = 'public.idempotency_keys'::regclass
      AND conname = 'idempotency_keys_tenant_id_key_endpoint_key' AND contype = 'u'
      AND conkey = ARRAY[
        (SELECT attnum FROM pg_attribute WHERE attrelid = 'public.idempotency_keys'::regclass AND attname = 'tenant_id'),
        (SELECT attnum FROM pg_attribute WHERE attrelid = 'public.idempotency_keys'::regclass AND attname = 'key'),
        (SELECT attnum FROM pg_attribute WHERE attrelid = 'public.idempotency_keys'::regclass AND attname = 'endpoint')
      ]::smallint[]
  ) THEN
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'public.idempotency_keys'::regclass AND conname = 'idempotency_keys_tenant_id_key_endpoint_key') THEN
      RAISE EXCEPTION 'unexpected named idempotency constraint; investigate before repair';
    END IF;
    ALTER TABLE public.idempotency_keys ADD CONSTRAINT idempotency_keys_tenant_id_key_endpoint_key UNIQUE (tenant_id, key, endpoint);
  END IF;
END $$;
COMMIT;
