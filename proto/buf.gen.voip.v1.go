package buf

//go:generate go run github.com/bufbuild/buf/cmd/buf@v1.63.0 generate --template buf.gen.voip.v1.yaml --path ../../protos/im/service/voip/v1/service_identity.proto --path ../../protos/im/service/voip/v1/peer.proto
