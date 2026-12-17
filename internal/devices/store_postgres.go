package devices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/netcore-isp/netcore/internal/database"
)

type PostgresStore struct{ db *database.Pool }

func NewPostgresStore(db *database.Pool) (*PostgresStore, error) {
	if db == nil {
		return nil, errors.New("devices: database pool is required")
	}
	return &PostgresStore{db: db}, nil
}
func (s *PostgresStore) List(ctx context.Context, tenantID, userID string) (devices []Device, err error) {
	err = s.db.InTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT d.id::text, d.normalized_mac, COALESCE(d.hostname, ''), COALESCE(d.device_type, ''), d.status, d.created_at FROM devices d JOIN customers c ON c.id = d.customer_id AND c.tenant_id = d.tenant_id WHERE d.tenant_id = $1 AND c.user_id = $2 AND c.status = 'ACTIVE' ORDER BY d.created_at DESC, d.id DESC`, tenantID, userID)
		if err != nil {
			return fmt.Errorf("devices: list: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var device Device
			if err := rows.Scan(&device.ID, &device.NormalizedMAC, &device.Label, &device.DeviceType, &device.Status, &device.CreatedAt); err != nil {
				return fmt.Errorf("devices: scan: %w", err)
			}
			devices = append(devices, device)
		}
		return rows.Err()
	})
	return devices, err
}
func (s *PostgresStore) ListForCustomer(ctx context.Context, tenantID, customerID string) (devices []Device, err error) {
	err = s.db.InTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text, normalized_mac, COALESCE(hostname,''), COALESCE(device_type,''), status, created_at FROM devices WHERE tenant_id=$1 AND customer_id=$2::uuid ORDER BY created_at DESC,id DESC`, tenantID, customerID)
		if err != nil {
			return fmt.Errorf("devices: list customer: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d Device
			if err := rows.Scan(&d.ID, &d.NormalizedMAC, &d.Label, &d.DeviceType, &d.Status, &d.CreatedAt); err != nil {
				return fmt.Errorf("devices: scan customer: %w", err)
			}
			devices = append(devices, d)
		}
		return rows.Err()
	})
	return devices, err
}

func (s *PostgresStore) ListAdmin(ctx context.Context, tenantID, query string) (devices []AdminDevice, err error) {
	err = s.db.InTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT d.id::text,d.normalized_mac,COALESCE(d.hostname,''),COALESCE(d.device_type,''),d.status,d.created_at,c.id::text,c.customer_number,trim(concat_ws(' ',c.first_name,c.last_name)),COALESCE(d.last_ip::text,''),d.last_seen_at FROM devices d JOIN customers c ON c.id=d.customer_id AND c.tenant_id=d.tenant_id WHERE d.tenant_id=$1::uuid AND d.status <> 'REMOVED' AND ($2='' OR d.normalized_mac ILIKE '%'||$2||'%' OR c.customer_number ILIKE '%'||$2||'%' OR c.first_name ILIKE '%'||$2||'%' OR c.last_name ILIKE '%'||$2||'%') ORDER BY d.last_seen_at DESC NULLS LAST,d.created_at DESC,d.id DESC LIMIT 200`, tenantID, query)
		if err != nil {
			return fmt.Errorf("devices: admin list: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d AdminDevice
			if err := rows.Scan(&d.ID, &d.NormalizedMAC, &d.Label, &d.DeviceType, &d.Status, &d.CreatedAt, &d.CustomerID, &d.CustomerNumber, &d.CustomerName, &d.LastIP, &d.LastSeenAt); err != nil {
				return fmt.Errorf("devices: admin scan: %w", err)
			}
			devices = append(devices, d)
		}
		return rows.Err()
	})
	return devices, err
}

func (s *PostgresStore) ListTelemetry(ctx context.Context, tenantID, deviceID string) (events []TelemetryEvent, err error) {
	err = s.db.InTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text,event_type,source,occurred_at,COALESCE(ip_address::text,''),COALESCE(user_agent,''),device_metadata,COALESCE(actor_type,''),COALESCE(actor_id::text,'') FROM device_telemetry_events WHERE tenant_id=$1::uuid AND device_id=$2::uuid ORDER BY occurred_at DESC,id DESC LIMIT 200`, tenantID, deviceID)
		if err != nil {
			return fmt.Errorf("devices: telemetry list: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var event TelemetryEvent
			if err := rows.Scan(&event.ID, &event.EventType, &event.Source, &event.OccurredAt, &event.IPAddress, &event.UserAgent, &event.DeviceMetadata, &event.ActorType, &event.ActorID); err != nil {
				return fmt.Errorf("devices: telemetry scan: %w", err)
			}
			if len(event.DeviceMetadata) == 0 {
				event.DeviceMetadata = json.RawMessage(`{}`)
			}
			events = append(events, event)
		}
		return rows.Err()
	})
	return events, err
}

func (s *PostgresStore) BindSessionToDevice(ctx context.Context, tenantID, sessionID, deviceID string) (bound bool, err error) {
	err = s.db.InTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		command, err := tx.Exec(ctx, `UPDATE auth_sessions AS session_row SET device_id=$3::uuid FROM customers AS customer_row JOIN devices AS device_row ON device_row.tenant_id=customer_row.tenant_id AND device_row.customer_id=customer_row.id AND device_row.id=$3::uuid AND device_row.status='ACTIVE' WHERE session_row.tenant_id=$1::uuid AND session_row.id=$2::uuid AND session_row.invalidated_at IS NULL AND session_row.expires_at > now() AND customer_row.tenant_id=session_row.tenant_id AND customer_row.user_id=session_row.user_id AND customer_row.status='ACTIVE'`, tenantID, sessionID, deviceID)
		if err != nil {
			return fmt.Errorf("devices: bind session: %w", err)
		}
		bound = command.RowsAffected() == 1
		if bound {
			if _, err := tx.Exec(ctx, `UPDATE devices SET last_seen_at=now(),last_seen_source='PORTAL',updated_at=now() WHERE tenant_id=$1::uuid AND id=$2::uuid`, tenantID, deviceID); err != nil {
				return fmt.Errorf("devices: update portal last seen: %w", err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO device_telemetry_events (tenant_id,device_id,customer_id,event_type,source,occurred_at,device_metadata,actor_type) SELECT d.tenant_id,d.id,d.customer_id,'LOGIN_SEEN','PORTAL',now(),jsonb_build_object('session_bound',true),'CUSTOMER' FROM devices d JOIN auth_sessions s ON s.tenant_id=d.tenant_id AND s.device_id=d.id WHERE d.tenant_id=$1::uuid AND d.id=$2::uuid AND s.id=$3::uuid AND NOT EXISTS (SELECT 1 FROM device_telemetry_events prior WHERE prior.tenant_id=d.tenant_id AND prior.device_id=d.id AND prior.event_type='LOGIN_SEEN' AND prior.source='PORTAL' AND prior.occurred_at > now() - interval '5 minutes')`, tenantID, deviceID, sessionID); err != nil {
				return fmt.Errorf("devices: portal telemetry: %w", err)
			}
		}
		return nil
	})
	return bound, err
}

func (s *PostgresStore) Deauthenticate(ctx context.Context, tenantID, actorID, deviceID, reason string) (sessions int64, err error) {
	err = s.db.InTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM devices WHERE tenant_id=$1::uuid AND id=$2::uuid FOR UPDATE`, tenantID, deviceID).Scan(&status); err != nil {
			return fmt.Errorf("devices: deauth lookup: %w", err)
		}
		if status == "REMOVED" {
			return fmt.Errorf("devices: deauth removed device")
		}
		transition := status != "BLOCKED"
		if transition {
			if _, err := tx.Exec(ctx, `INSERT INTO device_telemetry_events (tenant_id,device_id,customer_id,event_type,source,actor_type,actor_id,device_metadata) SELECT d.tenant_id,d.id,d.customer_id,'DEAUTH_REQUESTED','ADMIN','ADMIN',$3::uuid,jsonb_build_object('reason',$4::text) FROM devices d WHERE d.tenant_id=$1::uuid AND d.id=$2::uuid`, tenantID, deviceID, actorID, reason); err != nil {
				return fmt.Errorf("devices: deauth request telemetry: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE devices SET status='BLOCKED',blocked_at=CASE WHEN status <> 'BLOCKED' THEN now() ELSE blocked_at END,blocked_by=CASE WHEN status <> 'BLOCKED' THEN $3::uuid ELSE blocked_by END,blocked_reason=CASE WHEN status <> 'BLOCKED' THEN $4 ELSE blocked_reason END,updated_at=now() WHERE tenant_id=$1::uuid AND id=$2::uuid`, tenantID, deviceID, actorID, reason); err != nil {
			return fmt.Errorf("devices: deauth device: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO device_disconnect_requests (tenant_id,device_id,session_id,nas_ip_address,acct_session_id,acct_unique_id) SELECT s.tenant_id,s.device_id,s.id,s.nas_ip_address,s.acct_session_id,s.acct_unique_id FROM sessions s WHERE s.tenant_id=$1::uuid AND s.device_id=$2::uuid AND s.status <> 'CLOSED' AND s.nas_ip_address IS NOT NULL ON CONFLICT (tenant_id,session_id) DO NOTHING`, tenantID, deviceID); err != nil {
			return fmt.Errorf("devices: queue disconnects: %w", err)
		}
		if err := tx.QueryRow(ctx, `WITH closed AS (UPDATE sessions SET status='CLOSED',ended_at=now(),close_reason='DEVICE_DEAUTH',updated_at=now() WHERE tenant_id=$1::uuid AND device_id=$2::uuid AND status <> 'CLOSED' RETURNING id) SELECT count(*) FROM closed`, tenantID, deviceID).Scan(&sessions); err != nil {
			return fmt.Errorf("devices: deauth sessions: %w", err)
		}
		if transition {
			if _, err := tx.Exec(ctx, `INSERT INTO device_telemetry_events (tenant_id,device_id,customer_id,event_type,source,actor_type,actor_id,device_metadata) SELECT d.tenant_id,d.id,d.customer_id,'DEAUTH_APPLIED','ADMIN','ADMIN',$3::uuid,jsonb_build_object('reason',$4::text,'sessions_closed',$5::bigint) FROM devices d WHERE d.tenant_id=$1::uuid AND d.id=$2::uuid`, tenantID, deviceID, actorID, reason, sessions); err != nil {
				return fmt.Errorf("devices: deauth telemetry: %w", err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO audit_logs(tenant_id,actor_type,actor_id,action,resource_type,resource_id,metadata) VALUES($1,'STAFF',$2::uuid,'DEVICE_DEAUTHENTICATED','device',$3::uuid,jsonb_build_object('reason',$4::text,'sessions_closed',$5::bigint))`, tenantID, actorID, deviceID, reason, sessions); err != nil {
				return fmt.Errorf("devices: deauth audit: %w", err)
			}
		}
		return nil
	})
	return sessions, err
}

func (s *PostgresStore) Reactivate(ctx context.Context, tenantID, actorID, deviceID, reason string) (err error) {
	err = s.db.InTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var changed bool
		if err := tx.QueryRow(ctx, `UPDATE devices SET status='ACTIVE',blocked_at=NULL,blocked_by=NULL,blocked_reason=NULL,updated_at=now() WHERE tenant_id=$1::uuid AND id=$2::uuid AND status='BLOCKED' RETURNING true`, tenantID, deviceID).Scan(&changed); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrInvalidRegistration
			}
			return fmt.Errorf("devices: reactivate: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO device_telemetry_events (tenant_id,device_id,customer_id,event_type,source,actor_type,actor_id,device_metadata) SELECT d.tenant_id,d.id,d.customer_id,'REACTIVATED','ADMIN','ADMIN',$3::uuid,jsonb_build_object('reason',$4::text) FROM devices d WHERE d.tenant_id=$1::uuid AND d.id=$2::uuid`, tenantID, deviceID, actorID, reason); err != nil {
			return fmt.Errorf("devices: reactivate telemetry: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_logs(tenant_id,actor_type,actor_id,action,resource_type,resource_id,metadata) VALUES($1,'STAFF',$2::uuid,'DEVICE_REACTIVATED','device',$3::uuid,jsonb_build_object('reason',$4::text))`, tenantID, actorID, deviceID, reason); err != nil {
			return fmt.Errorf("devices: reactivate audit: %w", err)
		}
		return nil
	})
	return err
}
func (s *PostgresStore) Register(ctx context.Context, tenantID, userID string, input Registration) (device Device, err error) {
	err = s.db.InTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var customerID string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM customers WHERE tenant_id = $1 AND user_id = $2 AND status = 'ACTIVE' FOR UPDATE`, tenantID, userID).Scan(&customerID); errors.Is(err, pgx.ErrNoRows) {
			return ErrUnavailable
		} else if err != nil {
			return fmt.Errorf("devices: customer: %w", err)
		}
		// Reusing an already-owned device is idempotent. A same-MAC device owned
		// by another customer is left to the unique index and remains a conflict.
		if err := tx.QueryRow(ctx, `SELECT id::text, normalized_mac, COALESCE(hostname, ''), COALESCE(device_type, ''), status, created_at FROM devices WHERE tenant_id=$1 AND customer_id=$2::uuid AND normalized_mac=$3 FOR UPDATE`, tenantID, customerID, input.NormalizedMAC).Scan(&device.ID, &device.NormalizedMAC, &device.Label, &device.DeviceType, &device.Status, &device.CreatedAt); err == nil {
			if input.Label != "" || input.DeviceType != "" {
				_, err := tx.Exec(ctx, `UPDATE devices SET hostname=CASE WHEN COALESCE(hostname,'')='' THEN NULLIF($4,'') ELSE hostname END,device_type=CASE WHEN COALESCE(device_type,'')='' THEN NULLIF($5,'') ELSE device_type END,last_seen_at=now(),last_seen_source='PORTAL',updated_at=now() WHERE tenant_id=$1 AND id=$2::uuid AND customer_id=$3::uuid`, tenantID, device.ID, customerID, input.Label, input.DeviceType)
				if err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO device_telemetry_events (tenant_id,device_id,customer_id,event_type,source,occurred_at,device_metadata,actor_type) VALUES ($1,$2::uuid,$3::uuid,'LOGIN_SEEN','PORTAL',now(),jsonb_build_object('device_type',NULLIF($4,''),'device_name',NULLIF($5,'')),'CUSTOMER')`, tenantID, device.ID, customerID, input.DeviceType, input.Label); err != nil {
				return err
			}
			return nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("devices: existing: %w", err)
		}
		err := tx.QueryRow(ctx, `INSERT INTO devices (tenant_id, customer_id, mac_address, normalized_mac, hostname, device_type) VALUES ($1, $2, $3, $3, NULLIF($4, ''), NULLIF($5, '')) RETURNING id::text, normalized_mac, COALESCE(hostname, ''), COALESCE(device_type, ''), status, created_at`, tenantID, customerID, input.NormalizedMAC, input.Label, input.DeviceType).Scan(&device.ID, &device.NormalizedMAC, &device.Label, &device.DeviceType, &device.Status, &device.CreatedAt)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return ErrDuplicateMAC
			}
			return fmt.Errorf("devices: register: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO device_telemetry_events (tenant_id, device_id, customer_id, event_type, source, actor_type, actor_id, device_metadata) VALUES ($1,$2::uuid,$3::uuid,'REGISTERED','PORTAL','CUSTOMER',$4::uuid,jsonb_build_object('device_type',NULLIF($5,''),'device_name',NULLIF($6,'')))`, tenantID, device.ID, customerID, userID, input.DeviceType, input.Label); err != nil {
			return fmt.Errorf("devices: registration telemetry: %w", err)
		}
		return nil
	})
	return device, err
}
func (s *PostgresStore) RegisterForCustomer(ctx context.Context, tenantID, actorID, customerID string, input Registration) (device Device, err error) {
	err = s.db.InTenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM customers WHERE tenant_id=$1 AND id=$2::uuid AND status='ACTIVE')`, tenantID, customerID).Scan(&exists); err != nil || !exists {
			return ErrUnavailable
		}
		if err := tx.QueryRow(ctx, `SELECT id::text, normalized_mac, COALESCE(hostname,''), COALESCE(device_type,''), status, created_at FROM devices WHERE tenant_id=$1 AND customer_id=$2::uuid AND normalized_mac=$3 FOR UPDATE`, tenantID, customerID, input.NormalizedMAC).Scan(&device.ID, &device.NormalizedMAC, &device.Label, &device.DeviceType, &device.Status, &device.CreatedAt); err == nil {
			return nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("devices: existing customer device: %w", err)
		}
		err := tx.QueryRow(ctx, `INSERT INTO devices (tenant_id, customer_id, mac_address, normalized_mac, hostname, device_type) VALUES ($1,$2::uuid,$3,$3,NULLIF($4,''),NULLIF($5,'')) RETURNING id::text, normalized_mac, COALESCE(hostname,''), COALESCE(device_type,''), status, created_at`, tenantID, customerID, input.NormalizedMAC, input.Label, input.DeviceType).Scan(&device.ID, &device.NormalizedMAC, &device.Label, &device.DeviceType, &device.Status, &device.CreatedAt)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return ErrDuplicateMAC
			}
			return fmt.Errorf("devices: staff register: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO device_telemetry_events (tenant_id, device_id, customer_id, event_type, source, actor_type, actor_id, device_metadata) VALUES ($1,$2::uuid,$3::uuid,'REGISTERED','ADMIN','ADMIN',$4::uuid,jsonb_build_object('device_type',NULLIF($5,'')))`, tenantID, device.ID, customerID, actorID, input.DeviceType); err != nil {
			return fmt.Errorf("devices: staff registration telemetry: %w", err)
		}
		action := "DEVICE_REGISTERED_BY_STAFF"
		if input.DeviceType == "POS" {
			action = "POS_DEVICE_REGISTERED_BY_STAFF"
		}
		_, err = tx.Exec(ctx, `INSERT INTO audit_logs (tenant_id,actor_type,actor_id,action,resource_type,resource_id,metadata) VALUES ($1,'USER',$2::uuid,$3,'device',$4::uuid,jsonb_build_object('customer_id',$5::uuid,'device_type',NULLIF($6,'')))`, tenantID, actorID, action, device.ID, customerID, input.DeviceType)
		return err
	})
	return device, err
}
