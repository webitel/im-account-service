package crypto

import (
	"errors"
	"fmt"

	"github.com/webitel/crypto/cryptobox"
	"github.com/webitel/crypto/cryptostore"
)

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
