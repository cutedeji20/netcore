-- Repair payment identities without changing or discarding financial records.
BEGIN;
SET LOCAL lock_timeout = '5s';
LOCK TABLE public.payments IN SHARE ROW EXCLUSIVE MODE;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM public.payments WHERE id IS NULL OR gateway IS NULL OR provider_reference IS NULL) THEN
    RAISE EXCEPTION 'payment identity contains nulls; investigate before repair';
  END IF;
  IF EXISTS (SELECT 1 FROM public.payments GROUP BY id HAVING count(*) > 1) THEN
    RAISE EXCEPTION 'duplicate payment IDs; investigate before repair';
  END IF;
  IF EXISTS (SELECT 1 FROM public.payments GROUP BY gateway, provider_reference HAVING count(*) > 1) THEN
    RAISE EXCEPTION 'duplicate payment references; investigate before repair';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'public.payments'::regclass AND contype = 'p') THEN
    ALTER TABLE public.payments ADD CONSTRAINT payments_pkey PRIMARY KEY (id);
  ELSIF NOT EXISTS (
    SELECT 1 FROM pg_constraint WHERE conrelid = 'public.payments'::regclass AND contype = 'p'
      AND conkey = ARRAY[(SELECT attnum FROM pg_attribute WHERE attrelid = 'public.payments'::regclass AND attname = 'id')]::smallint[]
  ) THEN
    RAISE EXCEPTION 'unexpected payment primary key; investigate before proceeding';
  END IF;
  IF NOT EXISTS (
    SELECT 1 FROM pg_index i WHERE i.indrelid = 'public.payments'::regclass
      AND i.indisunique AND i.indisvalid AND i.indisready
      AND i.indpred IS NULL AND i.indexprs IS NULL AND i.indnkeyatts = 2
      AND i.indkey[0] = (SELECT attnum FROM pg_attribute WHERE attrelid = i.indrelid AND attname = 'gateway')
      AND i.indkey[1] = (SELECT attnum FROM pg_attribute WHERE attrelid = i.indrelid AND attname = 'provider_reference')
  ) THEN
    ALTER TABLE public.payments ADD CONSTRAINT payments_provider_key UNIQUE (gateway, provider_reference);
  END IF;
END $$;
COMMIT;
