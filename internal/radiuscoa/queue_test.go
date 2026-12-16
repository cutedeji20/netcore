package radiuscoa

import (
	"context"
	"testing"
	"time"
)

type queueStub struct {
	item   *QueueItem
	sent   bool
	failed bool
}

func (s *queueStub) Claim(context.Context, time.Time) (*QueueItem, error) { return s.item, nil }
func (s *queueStub) MarkSent(context.Context, string, time.Time) error    { s.sent = true; return nil }
func (s *queueStub) MarkFailed(context.Context, string, time.Time, string) error {
	s.failed = true
	return nil
}

type secretStub struct{}

func (secretStub) Resolve(context.Context, string) (string, error) { return "secret", nil }

func TestProcessorMarksInvalidQueueItemFailed(t *testing.T) {
	store := &queueStub{item: &QueueItem{ID: "q", Address: "127.0.0.1:1", SecretRef: "nas.secret"}}
	p := Processor{Store: store, Secrets: secretStub{}, Client: Client{Timeout: time.Millisecond}}
	worked, err := p.ProcessOne(context.Background())
	if err != nil || !worked || !store.failed || store.sent {
		t.Fatalf("worked=%v err=%v sent=%v failed=%v", worked, err, store.sent, store.failed)
	}
}
