package secrets

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func key(b byte) []byte { return bytes.Repeat([]byte{b}, KeySize) }

func TestSealOpenRoundTrip(t *testing.T) {
	box, err := New(key(1))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := box.Seal([]byte(`{"auth_token":"secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "secret") || !strings.HasPrefix(sealed, "v1.") {
		t.Fatalf("sealed value leaks or lacks prefix: %q", sealed)
	}
	plain, current, err := box.Open(sealed)
	if err != nil || !current || string(plain) != `{"auth_token":"secret"}` {
		t.Fatalf("Open = %q, %v, %v", plain, current, err)
	}
}

func TestSealUsesAFreshNonce(t *testing.T) {
	box, _ := New(key(1))
	a, _ := box.Seal([]byte("same"))
	b, _ := box.Seal([]byte("same"))
	if a == b {
		t.Fatal("two seals of the same value are identical")
	}
}

func TestOpenWithPreviousKeyAsksForReseal(t *testing.T) {
	old, _ := New(key(1))
	sealed, _ := old.Seal([]byte("v"))
	rotated, err := New(key(2), key(1))
	if err != nil {
		t.Fatal(err)
	}
	plain, current, err := rotated.Open(sealed)
	if err != nil || current || string(plain) != "v" {
		t.Fatalf("Open = %q, current=%v, %v; want v, false, nil", plain, current, err)
	}
}

func TestOpenRejectsUnknownKeyAndTampering(t *testing.T) {
	box, _ := New(key(1))
	other, _ := New(key(2))
	sealed, _ := box.Seal([]byte("v"))
	if _, _, err := other.Open(sealed); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("other key: err = %v, want ErrUnreadable", err)
	}
	tampered := sealed[:len(sealed)-2] + "AA"
	if _, _, err := box.Open(tampered); err == nil {
		t.Fatal("tampered value opened")
	}
	if _, _, err := box.Open("plain text"); err == nil {
		t.Fatal("unsealed value opened")
	}
}

func TestParseKey(t *testing.T) {
	good := base64.StdEncoding.EncodeToString(key(7))
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{"standard base64", good, false},
		{"url base64 without padding", base64.RawURLEncoding.EncodeToString(key(7)), false},
		{"surrounding space", "  " + good + "\n", false},
		{"too short", base64.StdEncoding.EncodeToString([]byte("short")), true},
		{"not base64", "%%%", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseKey(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && !bytes.Equal(got, key(7)) {
				t.Fatalf("key = %x", got)
			}
		})
	}
}
