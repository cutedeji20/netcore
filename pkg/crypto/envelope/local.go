package envelope

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
	"os"
)

// LocalWrapper wraps keys using a 32-byte key read from a protected file.
type LocalWrapper struct {
	key []byte
	id  string
}

func NewLocalWrapper(path, id string) (*LocalWrapper, error) {
	if path == "" || id == "" {
		return nil, ErrKeyUnavailable
	}
	key, err := os.ReadFile(path)
	if err != nil || len(key) != 32 {
		return nil, ErrKeyUnavailable
	}
	return &LocalWrapper{key: key, id: id}, nil
}

func (w *LocalWrapper) Wrap(ctx context.Context, plaintext []byte) (WrappedKey, error) {
	if err := ctx.Err(); err != nil {
		return WrappedKey{}, err
	}
	block, err := aes.NewCipher(w.key)
	if err != nil {
		return WrappedKey{}, ErrKeyUnavailable
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return WrappedKey{}, ErrKeyUnavailable
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return WrappedKey{}, ErrKeyUnavailable
	}
	return WrappedKey{Ciphertext: gcm.Seal(nonce, nonce, plaintext, []byte(w.id)), KeyID: w.id}, nil
}

func (w *LocalWrapper) Unwrap(ctx context.Context, wrapped []byte, id string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if w == nil || id != w.id {
		return nil, ErrKeyUnavailable
	}
	block, err := aes.NewCipher(w.key)
	if err != nil {
		return nil, ErrKeyUnavailable
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(wrapped) < gcm.NonceSize() {
		return nil, ErrKeyUnavailable
	}
	plain, err := gcm.Open(nil, wrapped[:gcm.NonceSize()], wrapped[gcm.NonceSize():], []byte(w.id))
	if err != nil {
		return nil, errors.New("local key unwrap failed")
	}
	return plain, nil
}

// MigratingWrapper writes with the new key and reads legacy records with the
// previous wrapper. It does not re-encrypt existing records.
type MigratingWrapper struct {
	Current *LocalWrapper
	Legacy  KeyWrapper
}

func (w MigratingWrapper) Wrap(ctx context.Context, data []byte) (WrappedKey, error) {
	return w.Current.Wrap(ctx, data)
}
func (w MigratingWrapper) Unwrap(ctx context.Context, data []byte, id string) ([]byte, error) {
	if w.Current != nil && id == w.Current.id {
		return w.Current.Unwrap(ctx, data, id)
	}
	if w.Legacy == nil {
		return nil, ErrKeyUnavailable
	}
	return w.Legacy.Unwrap(ctx, data, id)
}
