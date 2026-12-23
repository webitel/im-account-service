package crypto

import (
	"fmt"
	"log/slog"

	"github.com/webitel/crypto/cryptostore/schema"
)

// AppUnit is the schema unit of the `im_account.app` table.
const AppUnit = "im_account.app"

// DefaultCodec builds the process-wide schema codec; key sources are resolved by webitel/crypto.
func DefaultCodec() (*schema.Codec, error) {
	codec, err := schema.NewCodec(schema.DefaultOptions())
	if err != nil {
		return nil, fmt.Errorf("crypto: build cipher codec: %w", err)
	}

	// Without a registered baseline the codec encrypts nothing.
	if codec.Schema().Units[AppUnit] == nil {
		slog.Warn("crypto: schema has no " + AppUnit + " unit, app secrets are stored in plaintext")
	}

	return codec, nil
}
