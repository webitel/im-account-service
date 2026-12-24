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
	if _, sealed := dropSealed(codec, plain); sealed {
		return nil, fmt.Errorf("%w: cannot decrypt config", store.ErrSecretCodec)
	}

	return plain, nil
}

// openConfig decrypts config for reading. Leaves that cannot be decrypted are dropped and logged:
// a broken secret must not take down the whole application (login, SearchApps).
func (c *AppStore) openConfig(ctx context.Context, appID string, config []byte) ([]byte, error) {
	plain, err := decodeConfig(ctx, c.codec, config)
	if err == nil {
		return plain, nil
	}

	usable, dropped := dropSealed(c.codec, config)
	if !dropped {
		return nil, err
	}

	c.logger.ErrorContext(ctx, "app config: secret dropped", "app_id", appID, "error", err)

	return usable, nil
}

// dropSealed removes the managed leaves that are still ciphertext and reports whether there were any.
func dropSealed(codec *cryptoschema.Codec, config []byte) ([]byte, bool) {
	unit := codec.Schema().Units[crypto.AppUnit]
	if unit == nil || unit.Fields["config"] == nil {
		return config, false
	}

	var doc map[string]any
	if json.Unmarshal(config, &doc) != nil {
		return config, false
	}

	dropped := false

	for _, attr := range unit.Fields["config"].Nested {
		keys, err := attr.Segments()
		if err == nil && dropLeaf(doc, keys) {
			dropped = true
		}
	}

	if !dropped {
		return config, false
	}

	usable, err := json.Marshal(doc)
	if err != nil {
		return config, false
	}

	return usable, true
}

func dropLeaf(object map[string]any, keys []string) bool {
	if len(keys) == 0 {
		return false
	}

	last := len(keys) - 1
	for _, key := range keys[:last] {
		child, ok := object[key].(map[string]any)
		if !ok {
			return false
		}

		object = child
	}

	text, ok := object[keys[last]].(string)
	if !ok {
		return false
	}

	if _, sealed := cryptostore.UnframeText(text); !sealed {
		return false
	}

	delete(object, keys[last])

	return true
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
