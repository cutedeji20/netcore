package integrations

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// MonnifyCredential is serialized into the tenant-bound encrypted provider
// envelope. It must never be returned in a dashboard snapshot or log.
type MonnifyCredential struct {
	APIKey       string `json:"api_key"`
	SecretKey    string `json:"secret_key"`
	ContractCode string `json:"contract_code"`
	Mode         string `json:"mode"`
}

func EncodeMonnifyCredential(value MonnifyCredential) ([]byte, error) {
	value.APIKey = strings.TrimSpace(value.APIKey)
	value.SecretKey = strings.TrimSpace(value.SecretKey)
	value.ContractCode = strings.TrimSpace(value.ContractCode)
	value.Mode = strings.ToUpper(strings.TrimSpace(value.Mode))
	if !validMonnifyCredential(value) {
		return nil, ErrInvalidCredential
	}
	return json.Marshal(value)
}

func DecodeMonnifyCredential(raw []byte) (MonnifyCredential, error) {
	var value MonnifyCredential
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil || !validMonnifyCredential(value) {
		return MonnifyCredential{}, ErrInvalidCredential
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return MonnifyCredential{}, ErrInvalidCredential
	}
	return value, nil
}

func validMonnifyCredential(value MonnifyCredential) bool {
	for _, s := range []string{value.APIKey, value.SecretKey, value.ContractCode} {
		if s == "" || len(s) > 512 || strings.TrimSpace(s) != s || strings.ContainsAny(s, "\r\n\x00") {
			return false
		}
	}
	return value.Mode == "TEST" || value.Mode == "LIVE"
}
