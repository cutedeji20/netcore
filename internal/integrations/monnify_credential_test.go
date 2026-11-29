package integrations

import "testing"

func TestMonnifyCredentialRoundTripAndValidation(t *testing.T) {
	raw, err := EncodeMonnifyCredential(MonnifyCredential{APIKey: "test-api", SecretKey: "test-secret", ContractCode: "contract", Mode: "test"})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeMonnifyCredential(raw)
	if err != nil || decoded.Mode != "TEST" || decoded.SecretKey != "test-secret" {
		t.Fatalf("round trip failed: %v", err)
	}
	for _, bad := range []string{`{"api_key":"a","secret_key":"b","contract_code":"c","mode":"LIVE","unknown":true}`, `{"api_key":"a","secret_key":"b","contract_code":"c","mode":"LIVE"}{}`, `{"api_key":"a","secret_key":"","contract_code":"c","mode":"TEST"}`} {
		if _, err := DecodeMonnifyCredential([]byte(bad)); err == nil {
			t.Error("invalid credential accepted")
		}
	}
}
