// Package notifyconfig stores which channels are on and which provider
// credentials send them, globally and per tenant. Credentials are kept
// encrypted and only ever returned masked.
package notifyconfig

import (
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// Channels are the channels a setting or profile can name.
var channels = []string{"email", "sms", "whatsapp", "push"}

// ErrNotFound means no profile with that id exists in the given scope.
var ErrNotFound = errors.New("profile not found")

// ErrInvalid wraps validation failures the caller can fix.
var ErrInvalid = errors.New("invalid request")

// Scope is the global configuration (TenantID "") or one tenant's.
type Scope struct {
	TenantID string
}

// Name is "global" or "tenant", as stored.
func (s Scope) Name() string {
	if s.TenantID == "" {
		return "global"
	}
	return "tenant"
}

func (s Scope) tenant() pgtype.Text {
	return pgtype.Text{String: s.TenantID, Valid: s.TenantID != ""}
}

// ParseScope reads the scope and tenant id a request names.
func ParseScope(scope, tenantID string) (Scope, error) {
	tenantID = strings.TrimSpace(tenantID)
	if strings.EqualFold(strings.TrimSpace(scope), "tenant") {
		if tenantID == "" {
			return Scope{}, errors.Join(ErrInvalid, errors.New("tenant_id is required for tenant scope"))
		}
		return Scope{TenantID: tenantID}, nil
	}
	return Scope{}, nil
}

// ValidChannel reports whether channel is one this service knows.
func ValidChannel(channel string) bool {
	return slices.Contains(channels, channel)
}

// ChannelSetting says whether a channel is on in a scope, and whether
// anything could send it. A channel can be on with no provider: its sends then
// fail, so the console warns about it.
type ChannelSetting struct {
	Channel     string `json:"channel"`
	Enabled     bool   `json:"enabled"`
	HasProvider bool   `json:"has_provider"`
}

// Policy says whether a tenant may manage its own provider credentials.
type Policy struct {
	TenantID        string `json:"tenant_id"`
	AllowTenantEnvs bool   `json:"allow_tenant_envs"`
}

// Profile is a stored set of provider credentials, with secrets masked.
type Profile struct {
	ID        string            `json:"id"`
	Scope     string            `json:"scope"`
	TenantID  *string           `json:"tenant_id,omitempty"`
	Channel   string            `json:"channel"`
	Provider  string            `json:"provider"`
	Name      string            `json:"name"`
	Config    map[string]string `json:"config"`
	Enabled   bool              `json:"enabled"`
	IsDefault bool              `json:"is_default"`
}

// ProfileInput creates or replaces a profile. Config values left empty or
// still masked ("ab****yz") keep the stored value.
type ProfileInput struct {
	ID        string
	Scope     Scope
	Channel   string
	Provider  string
	Name      string
	Config    map[string]string
	Enabled   bool
	IsDefault bool
}

// Resolved is the profile a send uses, with its credentials in clear.
type Resolved struct {
	ID       uuid.UUID
	Provider string
	Config   map[string]string
}
