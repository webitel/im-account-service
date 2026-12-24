package crypto

import (
	"fmt"

	"github.com/webitel/crypto/cryptostore/schema"
	wcrypto "github.com/webitel/webitel-cryptoctl/schema"
)

// AppUnit is the schema unit of the `im_account.app` table.
const AppUnit = "im_account.app"

// DefaultCodec builds the process-wide schema codec; key sources are resolved by webitel/crypto.
func DefaultCodec() (*schema.Codec, error) {
	schema.Register(wcrypto.IMAccount)

	codec, err := schema.NewCodec(schema.DefaultOptions())
	if err != nil {
		return nil, fmt.Errorf("crypto: build cipher codec: %w", err)
	}

	return codec, nil
}
