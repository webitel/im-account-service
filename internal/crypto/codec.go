package crypto

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/webitel/crypto/cryptostore/schema"
)

// AppUnit is the schema unit of the `im_account.app` table.
const AppUnit = "im_account.app"

// DefaultCodec builds the process-wide schema codec from the CRYPTO_CIPHER_* environment.
func DefaultCodec() (*schema.Codec, error) {
	codec, err := schema.NewCodec(schema.DefaultOptions())
	if err != nil {
		if os.Getenv("CRYPTO_CIPHER_KEYRING") == "" {
			return nil, fmt.Errorf("crypto: CRYPTO_CIPHER_KEYRING is required: %w", err)
		}

		return nil, fmt.Errorf("crypto: invalid cipher configuration: %w", err)
	}

	// Without a registered baseline the codec encrypts nothing.
	if codec.Schema().Units[AppUnit] == nil {
		slog.Warn("crypto: schema has no " + AppUnit + " unit, app secrets are stored in plaintext")
	}

	return codec, nil
}
