package model

import "testing"

func TestValidateAppIDp(t *testing.T) {
	for _, tc := range []struct {
		name string
		idp  map[string]string
		ok   bool
	}{
		{"nil", nil, true},
		{"default type", map[string]string{"https://example.com": ""}, true},
		{"friendly type", map[string]string{"https://example.com": "portal"}, true},
		{"reserved issuer", map[string]string{"webitel": ""}, false},
		{"reserved gate issuer", map[string]string{"Telegram_Bot": ""}, false},
		{"reserved gate type", map[string]string{"https://example.com": "viber_bm"}, false},
		{"reserved type case", map[string]string{"https://example.com": "CUSTOM"}, false},
		{"reserved bot type", map[string]string{"https://example.com": "bot"}, false},
		{"reserved webitel type", map[string]string{"https://example.com": "webitel"}, false},
	} {
		if err := ValidateAppIDp(tc.idp); (err == nil) != tc.ok {
			t.Errorf("%s: ValidateAppIDp(%v) = %v ; want ok=%v", tc.name, tc.idp, err, tc.ok)
		}
	}
	for _, gate := range GateContactTypes {
		if !IsGateContactType(gate) {
			t.Errorf("IsGateContactType(%s) = false", gate)
		}
	}
}
