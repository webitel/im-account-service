package model

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"time"

	adminpb "github.com/webitel/im-account-service/proto/gen/im/service/admin/v1"
)

// GenerateVAPID creates a P-256 key pair; private_key is plaintext base64url,
// the store encrypts it.
func GenerateVAPID() (*adminpb.PushWebPushClient, error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}

	return &adminpb.PushWebPushClient{
		PublicKey:  base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
		PrivateKey: base64.RawURLEncoding.EncodeToString(key.Bytes()),
		CreatedAt:  time.Now().UnixMilli(),
	}, nil
}
