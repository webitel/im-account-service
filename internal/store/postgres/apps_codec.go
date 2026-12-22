package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/webitel/crypto/cryptostore"
	cryptoschema "github.com/webitel/crypto/cryptostore/schema"

	"github.com/webitel/im-account-service/internal/crypto"
	"github.com/webitel/im-account-service/internal/store"
)

// encodeConfig encrypts the managed leaves of an `im_account.app.config` document.
func encodeConfig(ctx context.Context, codec *cryptoschema.Codec, config []byte) ([]byte, error) {
	return transformConfig(config, func(rows []cryptoschema.Record) error {
		return codec.EncodeRecords(ctx, crypto.AppUnit, rows)
	})
}

// decodeConfig decrypts the managed leaves of an `im_account.app.config` document.
func decodeConfig(ctx context.Context, codec *cryptoschema.Codec, config []byte) ([]byte, error) {
	plain, err := transformConfig(config, func(rows []cryptoschema.Record) error {
		return codec.DecodeRecords(ctx, crypto.AppUnit, rows)
	})
	if err != nil {
		return nil, err
	}

	// The library leaves a leaf it cannot open (wrong key, corrupt blob) as ciphertext.
	if sealedLeaf(codec, plain) {
		return nil, fmt.Errorf("%w: cannot decrypt config", store.ErrSecretCodec)
	}

	return plain, nil
}

func sealedLeaf(codec *cryptoschema.Codec, config []byte) bool {
	unit := codec.Schema().Units[crypto.AppUnit]
	if unit == nil || unit.Fields["config"] == nil {
		return false
	}

	var doc map[string]any
	if json.Unmarshal(config, &doc) != nil {
		return false
	}

	for _, attr := range unit.Fields["config"].Nested {
		keys, err := attr.Segments()
		if err != nil {
			continue
		}

		var node any = doc
		for _, key := range keys {
			object, ok := node.(map[string]any)
			if !ok {
				break
			}

			node = object[key]
		}

		text, ok := node.(string)
		if !ok {
			continue
		}

		if _, sealed := cryptostore.UnframeText(text); sealed {
			return true
		}
	}

	return false
}

func transformConfig(config []byte, apply func([]cryptoschema.Record) error) ([]byte, error) {
	if !json.Valid(config) {
		return nil, fmt.Errorf("%w: config is not valid JSON", store.ErrSecretCodec)
	}

	rec := cryptoschema.Record{"config": json.RawMessage(config)}
	if err := apply([]cryptoschema.Record{rec}); err != nil {
		return nil, fmt.Errorf("%w: %w", store.ErrSecretCodec, err)
	}

	switch out := rec["config"].(type) {
	case []byte:
		return out, nil
	case json.RawMessage:
		return out, nil
	case string:
		return []byte(out), nil
	default:
		return nil, fmt.Errorf("%w: unexpected config type %T", store.ErrSecretCodec, out)
	}
}
