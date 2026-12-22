package service

import (
	"slices"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// headerStream captures the response headers set by the handler.
type headerStream struct {
	grpc.ServerTransportStream

	header metadata.MD
}

func (s *headerStream) SetHeader(md metadata.MD) error {
	s.header = metadata.Join(s.header, md)

	return nil
}

// fakeScheme accepts any credentials and, like the JWT scheme, may set the verified payload.
type fakeScheme struct{ payload string }

func (fakeScheme) String() string { return "fake" }

func (s fakeScheme) Authenticate(rpc *Context, _ bool) (any, error) {
	if s.payload != "" {
		rpc.Header.Set(XJwtPayloadHeader, s.payload)
	}

	return true, nil
}

func TestAuthenticate_ResponseHeaders(t *testing.T) {
	tests := []struct {
		name   string
		scheme fakeScheme
		want   []string
	}{
		{name: "scheme without payload"},
		{
			name:   "scheme with payload",
			scheme: fakeScheme{payload: "from-scheme"},
			want:   []string{"from-scheme"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stream := &headerStream{}
			ctx := grpc.NewContextWithServerTransportStream(t.Context(), stream)
			ctx = metadata.NewIncomingContext(ctx, metadata.Pairs(
				XJwtPayloadHeader, "from-request",
				"x-webitel-access", "token",
			))

			rpc, err := NewContext(ctx)
			if err != nil {
				t.Fatalf("NewContext: %v", err)
			}

			// no contact is resolved, so the result itself is not under test
			_ = Authenticate{Schemes: []AuthenticationScheme{tt.scheme}}.Do(rpc)

			if got := stream.header.Get(XJwtPayloadHeader); !slices.Equal(got, tt.want) {
				t.Errorf("response payload = %v, want %v", got, tt.want)
			}

			if got := stream.header.Get("x-webitel-access"); len(got) != 0 {
				t.Errorf("response access = %v, want none", got)
			}
		})
	}
}
