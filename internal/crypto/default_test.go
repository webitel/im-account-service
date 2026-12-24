package crypto_test

import (
	"testing"

	"github.com/webitel/im-account-service/internal/crypto"
)

func TestDefaultCodec_NoKeyring(t *testing.T) {
	t.Setenv("CRYPTO_CIPHER_KEYRING", "")

	codec, err := crypto.DefaultCodec()
	if err == nil {
		t.Error("AC-S12-5: DefaultCodec() error = nil, want a startup error without a keyring")
	}

	if codec != nil {
		t.Error("AC-S12-5: DefaultCodec() returned a codec without a keyring")
	}
}
