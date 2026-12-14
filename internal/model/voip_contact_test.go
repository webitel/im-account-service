package model

import (
	"testing"

	"github.com/google/uuid"
)

func TestParseVoipUserId(t *testing.T) {
	id := uuid.MustParse("019fcc4c-b239-7cbc-a57a-1c60ee13cad4")
	aor := VoipUserId(id.String())

	for _, tc := range []struct {
		in   string
		want uuid.UUID
		ok   bool
	}{
		{aor, id, true},
		{" " + aor + " ", id, true},
		{id.String(), id, true},
		{"019fcc4cb2397cbca57a1c60ee13cad4", id, true},
		{"", uuid.Nil, false},
		{"1000", uuid.Nil, false},
		{"AAAAAAAAAAAAAAAAAAAAAA", uuid.Nil, false}, // uuid.Nil
		{aor[:21] + "!", uuid.Nil, false},
	} {
		got, ok := ParseVoipUserId(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("ParseVoipUserId(%q) = %v, %v ; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
