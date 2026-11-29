BEGIN;
SET LOCAL lock_timeout = '5s';
LOCK TABLE public.integration_providers IN SHARE ROW EXCLUSIVE MODE;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM public.integration_providers WHERE is_payment_default GROUP BY tenant_id HAVING count(*) > 1) THEN
    RAISE EXCEPTION 'multiple default payment gateways; investigate before repair';
  END IF;
  IF to_regclass('public.integration_providers_one_payment_default_idx') IS NOT NULL THEN
    IF NOT EXISTS (
      SELECT 1 FROM pg_index i
      WHERE i.indexrelid = 'public.integration_providers_one_payment_default_idx'::regclass
        AND i.indrelid = 'public.integration_providers'::regclass
        AND i.indisunique AND i.indisvalid AND i.indisready
        AND i.indexprs IS NULL AND i.indnkeyatts = 1
        AND i.indkey[0] = (SELECT attnum FROM pg_attribute WHERE attrelid = i.indrelid AND attname = 'tenant_id')
        AND pg_get_expr(i.indpred, i.indrelid) = 'is_payment_default'
    ) THEN
      RAISE EXCEPTION 'unexpected default gateway index; investigate before repair';
    END IF;
  ELSE
    CREATE UNIQUE INDEX integration_providers_one_payment_default_idx
      ON public.integration_providers (tenant_id) WHERE is_payment_default;
  END IF;
END $$;
COMMIT;
