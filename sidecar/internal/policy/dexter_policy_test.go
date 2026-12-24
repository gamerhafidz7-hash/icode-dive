package policy

import (
	"encoding/json"
	"testing"
)

func TestDexterActIsSideEffectAndDestructiveGuard(t *testing.T) {
	if !IsSideEffect("dexter_act") {
		t.Fatalf("expected dexter_act to be classified as side effect")
	}

	engine := New(Config{Mode: ModeAuto})

	cases := []struct {
		name string
		body string
		want DecisionKind
	}{
		{"safe click", `{"instruction":"Click the settings tab"}`, Allow},
		{"english destructive instruction", `{"instruction":"Click delete account button"}`, RequireApproval},
		{"english destructive expected_effect", `{"instruction":"Click confirm","expected_effect":"submit payment"}`, RequireApproval},
		{"indonesian destructive expected_effect", `{"instruction":"Click confirm","expected_effect":"hapus semua file"}`, RequireApproval},
		{"indonesian send/pay", `{"instruction":"Click button","expected_effect":"bayar pesanan"}`, RequireApproval},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := engine.Evaluate(Request{
				ToolName: "dexter_act",
				Input:    json.RawMessage(tc.body),
			})
			if dec.Kind != tc.want {
				t.Fatalf("Evaluate(%s) = %q (reason=%q), want %q", tc.body, dec.Kind, dec.Reason, tc.want)
			}
		})
	}
}
