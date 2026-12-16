package radiuscoa

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/netcore-isp/netcore/internal/database"
)

type PostgresQueueStore struct {
	db       *database.Pool
	tenantID string
}

func NewPostgresQueueStore(db *database.Pool, tenantID string) (*PostgresQueueStore, error) {
	if db == nil || tenantID == "" {
		return nil, fmt.Errorf("radiuscoa: database and tenant are required")
	}
	return &PostgresQueueStore{db: db, tenantID: tenantID}, nil
}

func (s *PostgresQueueStore) Claim(ctx context.Context, at time.Time) (item *QueueItem, err error) {
	err = s.db.InTenantTx(ctx, s.tenantID, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `WITH next_request AS (SELECT q.id FROM device_disconnect_requests q WHERE q.tenant_id=$1::uuid AND q.status IN ('QUEUED','FAILED') AND q.next_attempt_at <= $2 ORDER BY q.next_attempt_at,q.created_at FOR UPDATE SKIP LOCKED LIMIT 1) UPDATE device_disconnect_requests q SET attempts=q.attempts+1,next_attempt_at=$2+interval '5 minutes',updated_at=now() FROM next_request n,nas WHERE q.id=n.id AND nas.tenant_id=q.tenant_id AND nas.nasname=q.nas_ip_address AND nas.status='ACTIVE' RETURNING q.id::text,host(q.nas_ip_address)||':'||nas.coa_port,nas.secret_ref,q.acct_session_id,q.acct_unique_id`, s.tenantID, at)
		var value QueueItem
		if err := row.Scan(&value.ID, &value.Address, &value.SecretRef, &value.Attributes.AcctSessionID, &value.Attributes.AcctUniqueID); err != nil {
			if err == pgx.ErrNoRows {
				return nil
			}
			return fmt.Errorf("radiuscoa: claim: %w", err)
		}
		item = &value
		return nil
	})
	return item, err
}

func (s *PostgresQueueStore) MarkSent(ctx context.Context, id string, at time.Time) error {
	return s.db.InTenantTx(ctx, s.tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE device_disconnect_requests SET status='SENT',sent_at=$3,updated_at=now(),last_error=NULL WHERE tenant_id=$1::uuid AND id=$2::uuid`, s.tenantID, id, at)
		return err
	})
}

func (s *PostgresQueueStore) MarkFailed(ctx context.Context, id string, at time.Time, reason string) error {
	return s.db.InTenantTx(ctx, s.tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE device_disconnect_requests SET status='FAILED',next_attempt_at=$3,last_error=left($4,1000),updated_at=now() WHERE tenant_id=$1::uuid AND id=$2::uuid`, s.tenantID, id, at, reason)
		return err
	})
}
