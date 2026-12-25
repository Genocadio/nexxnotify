package provider

import (
	"crypto/hmac"
	"crypto/sha1" // #nosec G505 -- Twilio signs requests with HMAC-SHA1; we only verify.
	"encoding/base64"
	"net/url"
	"sort"
	"strings"
)

// ValidTwilioSignature checks X-Twilio-Signature on a form POST: base64
// HMAC-SHA1, keyed with the account's auth token, of the full URL Twilio was
// given followed by every form field name and value, sorted by name.
func ValidTwilioSignature(authToken, fullURL string, form url.Values, signature string) bool {
	if authToken == "" || signature == "" {
		return false
	}
	keys := make([]string, 0, len(form))
	for k := range form {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(fullURL)
	for _, k := range keys {
		values := append([]string(nil), form[k]...)
		sort.Strings(values)
		for _, v := range values {
			b.WriteString(k)
			b.WriteString(v)
		}
	}
	mac := hmac.New(sha1.New, []byte(authToken))
	mac.Write([]byte(b.String()))
	want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(signature))
}
