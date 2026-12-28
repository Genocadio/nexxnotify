package notifyconfig

import "strings"

// secretMarkers are substrings of config keys whose values are secret.
var secretMarkers = []string{"secret", "password", "token", "key", "credentials"}

const maskMarker = "****"

// IsSecretKey reports whether a profile config key holds a secret value.
func IsSecretKey(key string) bool {
	lower := strings.ToLower(key)
	for _, marker := range secretMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// maskConfig hides secret values, keeping two characters at each end of a
// long one so an admin can tell which credential is stored.
func maskConfig(cfg map[string]string) map[string]string {
	out := make(map[string]string, len(cfg))
	for k, v := range cfg {
		switch {
		case v == "" || !IsSecretKey(k):
			out[k] = v
		case len(v) <= 8:
			out[k] = maskMarker
		default:
			out[k] = v[:2] + maskMarker + v[len(v)-2:]
		}
	}
	return out
}

// mergeConfig keeps the stored value for each field the caller left empty or
// sent back masked, so editing a profile does not require re-entering secrets.
func mergeConfig(incoming, stored map[string]string) map[string]string {
	out := make(map[string]string, len(incoming))
	for k, v := range incoming {
		if old, ok := stored[k]; ok && (v == "" || strings.Contains(v, maskMarker)) {
			v = old
		}
		out[k] = v
	}
	return out
}
