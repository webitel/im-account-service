package crypto_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/webitel/im-account-service/internal/crypto"
)

const testKeyring = "correct-horse-battery-staple!"

func TestFromKeyring_RoundTrip(t *testing.T) {
	codec, err := crypto.FromKeyring(testKeyring)
	if err != nil {
		t.Fatalf("FromKeyring() error = %v", err)
	}

	secret := []byte("vapid-private-key")

	text, err := codec.EncryptText(context.Background(), secret)
	if err != nil {
		t.Fatalf("EncryptText() error = %v", err)
	}

	if !strings.HasPrefix(text, "cbox:") {
		t.Errorf("EncryptText() = %q, want cbox: prefix", text)
	}

	got, encrypted, err := codec.DecryptText(context.Background(), text)
	if err != nil || !encrypted {
		t.Fatalf("DecryptText() encrypted = %v, error = %v", encrypted, err)
	}

	if !bytes.Equal(got, secret) {
		t.Errorf("DecryptText() = %q, want %q", got, secret)
	}
}

func TestFromKeyring_Empty(t *testing.T) {
	_, err := crypto.FromKeyring("")
	if err == nil || !strings.Contains(err.Error(), "CRYPTO_CIPHER_KEYRING") {
		t.Errorf("FromKeyring(\"\") error = %v, want one naming CRYPTO_CIPHER_KEYRING", err)
	}
}
