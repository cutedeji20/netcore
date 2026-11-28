# Hostinger MFA key transition (pre-deployment)

This feature is not a replacement for Azure-encrypted provider credentials or vouchers. Existing Azure MFA records remain dependent on their original key until users re-enroll. Preserve the Azure key IDs and ciphertext.

The API reads a 32-byte binary key from the existing read-only `/run/netcore/runtime` mount. `NETCORE_MFA_LOCAL_KEY_FILE` and `NETCORE_MFA_LOCAL_KEY_ID` must both be set; the ID must start with `hostinger-mfa:` and identify a single immutable key version. Never overwrite the key or reuse its ID for different key bytes.

Before enabling it, prepare a new key in a protected directory, back it up encrypted off-site separately from the application database, and verify a restore to an isolated path with a checksum comparison. Store the Restic password and recovery credentials separately from the VPS. A lost key means all MFA secrets encrypted under it require recovery; a compromised key requires re-enrollment and rotation.

The staff MFA recovery workflow sends a link using the active tenant Resend credential. If that credential is wrapped by inaccessible Azure keys, delivery fails and the existing device must not be disabled. First restore a working tenant email integration through an authorized workflow, then test a recovery for a noncritical account. Do not generate or reveal a staff recovery link manually through logs or SQL.

Activation requires explicitly setting the key file and key ID in the production environment and recreating the API after testing the backup. After deployment, test a new enrollment, recovery, login, old-key routing, and email delivery. Do not claim Azure-independent recovery until all of these pass.

## Key preparation

Use independent, randomly generated 32-byte binary keys for MFA and provider credentials. The following refuses to overwrite an existing key. Run as root only after the release is available on the VPS:

```bash
install -d -o 65532 -g 65532 -m 0750 /srv/netcore/runtime/app
umask 077
for name in mfa-key-v1 provider-key-v1; do
  path="/srv/netcore/runtime/app/$name"
  ( set -o noclobber; openssl rand 32 > "$path" ) || { echo "Key creation failed; stop"; exit 1; }
  chown 65532:65532 "$path"
  chmod 0400 "$path"
done
```

If the second creation fails, preserve the first key and investigate; do not rerun blindly. Do not print the key files. Their cryptographic identifiers are public version labels, not key material.

Back up both keys to the encrypted Restic repository before activation. Snapshot paths contain the keys; treat repository credentials and password as highly sensitive. Restore the exact snapshot to a new root-only temporary directory and compare each restored file to its source with `cmp -s`. Never overwrite live keys from a restore. Preserve a separate offline copy of the repository password and R2 access recovery information.

Set these values in the existing deployment environment only after the backup and restore comparison succeeds:

```text
NETCORE_MFA_LOCAL_KEY_FILE=/run/netcore/runtime/mfa-key-v1
NETCORE_MFA_LOCAL_KEY_ID=hostinger-mfa:v1
NETCORE_PROVIDER_LOCAL_KEY_FILE=/run/netcore/runtime/provider-key-v1
NETCORE_PROVIDER_LOCAL_KEY_ID=hostinger-provider:v1
```

Recreate API and worker together after deploying. Existing provider credentials still require Azure until individually re-entered via the administrator integration screen. Test the replacement Resend credential and send a test message before attempting staff recovery. Admin password reset also replaces the staff password and disables the previous MFA device after successful email submission; the recovery link must be completed before staff can sign in. Communicate the new password using a separate secure channel.

The existing daily backup does not automatically cover these new keys or the NetCore Docker database. Establish and restore-test ongoing backups for both before relying on them; do not rely on the bootstrap snapshot alone.
