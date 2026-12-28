package notifyconfig

// CatalogEntry describes a provider an admin can configure.
type CatalogEntry struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Channels []string `json:"channels"`
	Fields   []string `json:"fields"`
}

// Catalog lists the providers that can send from a stored profile. Amazon SES
// and Infobip are left out until they can send.
func Catalog() []CatalogEntry {
	return []CatalogEntry{
		{ID: "smtp", Name: "SMTP", Channels: []string{"email"}, Fields: []string{"host", "port", "security", "username", "password", "from"}},
		{ID: "resend", Name: "Resend", Channels: []string{"email"}, Fields: []string{"api_key", "from"}},
		{ID: "twilio", Name: "Twilio", Channels: []string{"sms", "whatsapp"}, Fields: []string{"account_sid", "auth_token", "sms_from", "whatsapp_from"}},
		{ID: "fcm", Name: "FCM", Channels: []string{"push"}, Fields: []string{"project_id", "client_email", "credentials_json"}},
	}
}

// supports reports whether provider can send channel from a profile.
func supports(provider, channel string) bool {
	for _, entry := range Catalog() {
		if entry.ID != provider {
			continue
		}
		for _, ch := range entry.Channels {
			if ch == channel {
				return true
			}
		}
	}
	return false
}
