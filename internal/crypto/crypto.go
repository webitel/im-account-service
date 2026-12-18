package crypto

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/webitel/crypto/cryptobox"
	"github.com/webitel/crypto/cryptostore"
)

// Encrypter seals a value into a `cbox:` text frame.
type Encrypter interface {
	EncryptText(ctx context.Context, data []byte) (string, error)
}

// Default builds the process-wide encrypter from the CRYPTO_CIPHER_* environment.
func Default() (Encrypter, error) {
	codec, err := cryptostore.Default()
	if err != nil {
		if os.Getenv("CRYPTO_CIPHER_KEYRING") == "" {
			return nil, fmt.Errorf("crypto: CRYPTO_CIPHER_KEYRING is required: %w", err)
		}

		return nil, fmt.Errorf("crypto: invalid cipher configuration: %w", err)
	}

	return codec, nil
}

// FromKeyring builds a codec from a CRYPTO_CIPHER_KEYRING value.
func FromKeyring(keyring string) (*cryptostore.Codec, error) {
	if keyring == "" {
		return nil, errors.New("crypto: CRYPTO_CIPHER_KEYRING is empty")
	}

	ring, err := cryptobox.ParseKeyring(keyring)
	if err != nil {
		return nil, fmt.Errorf("crypto: CRYPTO_CIPHER_KEYRING: %w", err)
	}

	return cryptostore.NewCodec(cryptobox.NewBox(nil, ring), nil)
}
