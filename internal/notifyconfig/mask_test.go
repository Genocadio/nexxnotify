package notifyconfig

import (
	"errors"
	"reflect"
	"testing"
)

func TestMaskConfig(t *testing.T) {
	got := maskConfig(map[string]string{
		"auth_token":  "abcdefghijkl",
		"api_key":     "short",
		"password":    "",
		"account_sid": "AC123",
		"from":        "+250788000000",
	})
	want := map[string]string{
		"auth_token":  "ab****kl",
		"api_key":     "****",
		"password":    "",
		"account_sid": "AC123",
		"from":        "+250788000000",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("maskConfig = %v, want %v", got, want)
	}
}

func TestMergeConfigKeepsStoredSecrets(t *testing.T) {
	stored := map[string]string{"auth_token": "real-token", "sms_from": "+1", "api_key": "k"}
	got := mergeConfig(map[string]string{"auth_token": "re****en", "sms_from": "+2", "api_key": ""}, stored)
	want := map[string]string{"auth_token": "real-token", "sms_from": "+2", "api_key": "k"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeConfig = %v, want %v", got, want)
	}
}

func TestParseScope(t *testing.T) {
	tests := []struct {
		scope, tenant string
		want          Scope
		wantErr       bool
	}{
		{"", "", Scope{}, false},
		{"global", "42", Scope{}, false},
		{"tenant", "42", Scope{TenantID: "42"}, false},
		{"TENANT", " 42 ", Scope{TenantID: "42"}, false},
		{"tenant", "", Scope{}, true},
	}
	for _, tt := range tests {
		got, err := ParseScope(tt.scope, tt.tenant)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("ParseScope(%q, %q) = %v, %v", tt.scope, tt.tenant, got, err)
		}
		if err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("error %v is not ErrInvalid", err)
		}
	}
}

func TestValidateProfile(t *testing.T) {
	tests := []struct {
		name    string
		in      ProfileInput
		wantErr bool
	}{
		{"twilio sms", ProfileInput{Channel: "SMS", Provider: "Twilio", Name: "main"}, false},
		{"provider that cannot send the channel", ProfileInput{Channel: "email", Provider: "twilio", Name: "x"}, true},
		{"provider that cannot send yet", ProfileInput{Channel: "email", Provider: "ses", Name: "x"}, true},
		{"missing name", ProfileInput{Channel: "sms", Provider: "twilio"}, true},
		{"bad id", ProfileInput{ID: "nope", Channel: "sms", Provider: "twilio", Name: "x"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validateProfile(&tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
