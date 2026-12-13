# NetCore VPS production runbook

## Scope

Handover for the Hostinger VPS running NetCore beside other applications. This covers inspection, deployment, migrations, health checks, backups, rollback, and incident evidence. It does not authorize destructive cleanup or unreviewed changes.

## Important paths

`/srv/netcore/src` is the source checkout. `/srv/netcore/hostinger.cutover.env` contains deployment configuration and secret references. `/srv/netcore/runtime/` contains protected local keys. `/srv/netcore/radius-spool/` may contain durable accounting data. `/var/backups/netcore/` is local backup staging. Never print these secrets or use broad cleanup against unrelated applications.

## Deployment gates

Record `git status --short` and the current commit. Pull only with `git pull --ff-only origin main` after checking local work. Create and verify a custom-format `pg_dump` backup. Run migrations with `ON_ERROR_STOP`, then verify migration version and relevant constraints. Build affected images, recreate only affected services, check `ps`, readiness, startup logs, and the exact user-facing flow.

Commit, push, migration, restart, and acceptance are separate evidence gates.

## Health checks

Use the production Compose files and env file from `/srv/netcore/src`. Check Compose service status, `http://127.0.0.1:18080/health/ready`, and recent API/worker logs. After restart, wait for healthy status before testing the portal.

## Database and incident safety

Before migrations use a mode-0600 custom-format dump and verify it with `pg_restore --list`. Restore only to a separate target. For pending payments collect request IDs, payment/provider references, live `webhook_events` columns, provider status, and signed webhook evidence; do not trust a browser redirect alone. Never expose voucher plaintext or encryption keys.

For RADIUS incidents check router configuration, FreeRADIUS policy loading, NAS identity, MAC normalization, device binding, subscription dates, quota, and accounting. An active account plan without a bound device is not sufficient for automatic MAC authorization.

## Rollback and storage

For an application regression preserve logs and recreate the previous known-good image/commit. For migration regressions confirm data impact before a down migration or restore. Never use `git reset --hard` on an unknown worktree.

Inspect storage with `df -h /`, `du -xhd1 /var /home /srv`, `docker system df`, and `journalctl --disk-usage`. Prefer bounded retention changes, build-cache pruning, and removal of identified old artifacts. Protect the active release, shared links, recovery dumps, keys, and unverified backups. Record every material deletion and recovery status.

## Handover template

Date/time UTC; operator; current commit; services and health; symptom; request IDs/provider references; database evidence; logs; change; verification; rollback point; next safe task.

## Next task

After each substantial production change, update this file with the exact commit, migration version, restart, verification result, and remaining acceptance boundary. Never record secrets.
