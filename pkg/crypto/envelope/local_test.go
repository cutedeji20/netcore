package envelope

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type legacyTestWrapper struct{}

func (legacyTestWrapper) Wrap(context.Context, []byte) (WrappedKey, error) {
	return WrappedKey{}, errors.New("unexpected legacy wrap")
}
func (legacyTestWrapper) Unwrap(_ context.Context, _ []byte, id string) ([]byte, error) {
	if id != "legacy-key" {
		return nil, errors.New("wrong legacy key")
	}
	return []byte("legacy"), nil
}

func TestLocalEnvelopeRoundTripAndKeyIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte("01234567890123456789012345678901"), 0600); err != nil {
		t.Fatal(err)
	}
	w, err := NewLocalWrapper(path, "hostinger-mfa-v1")
	if err != nil {
		t.Fatal(err)
	}
	record, err := Seal(context.Background(), w, []byte("tenant:user"), []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := Open(context.Background(), w, []byte("tenant:user"), record)
	if err != nil || string(plain) != "secret" {
		t.Fatalf("round trip: %v", err)
	}
	if _, err := Open(context.Background(), w, []byte("other"), record); err == nil {
		t.Fatal("wrong subject accepted")
	}
	record.KEKKeyID = "wrong-key"
	if _, err := Open(context.Background(), w, []byte("tenant:user"), record); err == nil {
		t.Fatal("wrong key id accepted")
	}
}

func TestMigratingWrapperUsesCurrentForWritesAndLegacyForExistingRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte("01234567890123456789012345678901"), 0600); err != nil {
		t.Fatal(err)
	}
	local, err := NewLocalWrapper(path, "hostinger-mfa:v1")
	if err != nil {
		t.Fatal(err)
	}
	w := MigratingWrapper{Current: local, Legacy: legacyTestWrapper{}}
	wrapped, err := w.Wrap(context.Background(), []byte("new"))
	if err != nil || wrapped.KeyID != "hostinger-mfa:v1" {
		t.Fatalf("new key: %v", err)
	}
	plain, err := w.Unwrap(context.Background(), wrapped.Ciphertext, wrapped.KeyID)
	if err != nil || string(plain) != "new" {
		t.Fatalf("local unwrap: %v", err)
	}
	plain, err = w.Unwrap(context.Background(), []byte("old"), "legacy-key")
	if err != nil || string(plain) != "legacy" {
		t.Fatalf("legacy unwrap: %v", err)
	}
}
