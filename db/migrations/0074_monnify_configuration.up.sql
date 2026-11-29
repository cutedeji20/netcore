BEGIN;
ALTER TABLE integration_providers DROP CONSTRAINT integration_providers_provider_check;
ALTER TABLE integration_providers ADD CONSTRAINT integration_providers_provider_check CHECK (provider IN ('resend','paystack','squad','palmpay','monnify'));
ALTER TABLE integration_providers DROP CONSTRAINT integration_providers_provider_metadata_coherent;
ALTER TABLE integration_providers ADD CONSTRAINT integration_providers_provider_metadata_coherent CHECK ((provider='resend' AND sender_email IS NOT NULL AND paystack_mode IS NULL) OR (provider IN ('paystack','squad','palmpay','monnify') AND sender_email IS NULL AND paystack_mode IS NOT NULL));
COMMIT;
