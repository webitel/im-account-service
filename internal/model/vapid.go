package model

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"time"

	"github.com/webitel/im-account-service/internal/crypto"
	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

// GenerateVAPID creates a P-256 key pair; the private key is stored encrypted.
func GenerateVAPID(ctx context.Context, enc crypto.Encrypter) (*adminpb.PushWebPushClient, error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}

	sealed, err := enc.EncryptText(ctx, key.Bytes())
	if err != nil {
		return nil, err
	}

	return &adminpb.PushWebPushClient{
		PublicKey:  base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
		PrivateKey: sealed,
		CreatedAt:  time.Now().UnixMilli(),
	}, nil
}
