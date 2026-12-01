package integrations

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalVoucherWrapperWritesAndReadsLocalAndLegacy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "voucher-key")
	if err := os.WriteFile(path, bytes.Repeat([]byte{7}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NETCORE_VOUCHER_LOCAL_KEY_FILE", path)
	t.Setenv("NETCORE_VOUCHER_LOCAL_KEY_ID", "hostinger-voucher:v1")
	legacy := testKeyWrapper{keyID: "legacy-voucher"}
	legacyValue, err := legacy.Wrap(context.Background(), []byte("old"))
	if err != nil {
		t.Fatal(err)
	}
	wrapper, id, err := ConfigureLocalVoucherWrites(legacy, "legacy-voucher")
	if err != nil {
		t.Fatal(err)
	}
	if id != "hostinger-voucher:v1" {
		t.Fatal("wrong write key ID")
	}
	local, err := wrapper.Wrap(context.Background(), []byte("new"))
	if err != nil || local.KeyID != id {
		t.Fatalf("local wrap: %v", err)
	}
	for _, tc := range []struct {
		value    []byte
		id, want string
	}{{local.Ciphertext, local.KeyID, "new"}, {legacyValue.Ciphertext, legacyValue.KeyID, "old"}} {
		got, err := wrapper.Unwrap(context.Background(), tc.value, tc.id)
		if err != nil || string(got) != tc.want {
			t.Fatalf("unwrap %s: %v", tc.id, err)
		}
	}
}

func TestLocalVoucherWrapperRejectsPartialConfiguration(t *testing.T) {
	t.Setenv("NETCORE_VOUCHER_LOCAL_KEY_FILE", "")
	t.Setenv("NETCORE_VOUCHER_LOCAL_KEY_ID", "hostinger-voucher:v1")
	if _, _, err := ConfigureLocalVoucherWrites(testKeyWrapper{}, "legacy"); err == nil {
		t.Fatal("accepted partial configuration")
	}
}
