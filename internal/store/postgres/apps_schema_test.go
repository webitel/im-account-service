package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/webitel/im-account-service/internal/crypto"
)

func TestDefaultCodec_SealsPrivateKey(t *testing.T) {
	t.Setenv("CRYPTO_CIPHER_KEYRING", "correct-horse-battery-staple!")

	codec, err := crypto.DefaultCodec()
	if err != nil {
		t.Fatalf("DefaultCodec() error = %v", err)
	}

	config, private := newConfig(t)

	stored, err := encodeConfig(context.Background(), codec, config)
	if err != nil {
		t.Fatalf("encodeConfig() error = %v", err)
	}

	if !strings.HasPrefix(leaf(t, stored), "cbox:") || strings.Contains(string(stored), private) {
		t.Error("AC-S12-7: private_key is stored in plaintext")
	}

	opened, err := decodeConfig(context.Background(), codec, stored)
	if err != nil || leaf(t, opened) != private {
		t.Errorf("AC-S12-7: decoded private_key differs from the original, err = %v", err)
	}
}
