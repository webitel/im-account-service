package crypto_test

import (
	"strings"
	"testing"

	"github.com/webitel/im-account-service/internal/crypto"
)

func TestDefaultCodec_NoKeyring(t *testing.T) {
	t.Setenv("CRYPTO_CIPHER_KEYRING", "")

	codec, err := crypto.DefaultCodec()
	if err == nil || !strings.Contains(err.Error(), "CRYPTO_CIPHER_KEYRING") {
		t.Errorf("AC-S12-5: DefaultCodec() error = %v, want one naming CRYPTO_CIPHER_KEYRING", err)
	}

	if codec != nil {
		t.Error("AC-S12-5: DefaultCodec() returned a codec without a keyring")
	}
}
