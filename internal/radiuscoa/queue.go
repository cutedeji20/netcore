package radiuscoa

import (
	"context"
	"fmt"
	"time"
)

type SecretResolver interface {
	Resolve(context.Context, string) (string, error)
}

type QueueItem struct {
	ID         string
	Address    string
	SecretRef  string
	Attributes Attributes
}

type QueueStore interface {
	Claim(context.Context, time.Time) (*QueueItem, error)
	MarkSent(context.Context, string, time.Time) error
	MarkFailed(context.Context, string, time.Time, string) error
}

type Processor struct {
	Store   QueueStore
	Secrets SecretResolver
	Client  Client
	Retry   time.Duration
}

func (p *Processor) ProcessOne(ctx context.Context) (bool, error) {
	if p == nil || p.Store == nil || p.Secrets == nil {
		return false, fmt.Errorf("radiuscoa: queue processor is not configured")
	}
	item, err := p.Store.Claim(ctx, time.Now())
	if err != nil || item == nil {
		return false, err
	}
	secret, err := p.Secrets.Resolve(ctx, item.SecretRef)
	if err == nil {
		err = p.Client.Disconnect(ctx, item.Address, []byte(secret), item.Attributes)
	}
	if err == nil {
		return true, p.Store.MarkSent(ctx, item.ID, time.Now())
	}
	next := time.Now().Add(p.Retry)
	if p.Retry <= 0 {
		next = time.Now().Add(30 * time.Second)
	}
	return true, p.Store.MarkFailed(ctx, item.ID, next, err.Error())
}
