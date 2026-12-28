package httpapi_test

import (
	"fmt"
	"strings"
	"testing"
)

// channelState reads one channel's enabled and has_provider flags from
// GET /admin/config.
func channelState(t *testing.T, env *testEnv, query, channel string) (enabled, hasProvider bool) {
	t.Helper()
	code, body := doReq(t, env, "GET", "/admin/config?"+query, nil)
	if code != 200 {
		t.Fatalf("GET /admin/config?%s: %d %v", query, code, body)
	}
	channels, _ := body["channels"].([]any)
	for _, c := range channels {
		m, _ := c.(map[string]any)
		if m["channel"] == channel {
			enabled, _ = m["enabled"].(bool)
			hasProvider, _ = m["has_provider"].(bool)
			return enabled, hasProvider
		}
	}
	t.Fatalf("channel %s missing from %v", channel, body)
	return false, false
}

func wantState(t *testing.T, env *testEnv, query, channel string, enabled, hasProvider bool) {
	t.Helper()
	gotOn, gotHas := channelState(t, env, query, channel)
	if gotOn != enabled || gotHas != hasProvider {
		t.Fatalf("%s %s: want enabled=%v has_provider=%v, got enabled=%v has_provider=%v",
			query, channel, enabled, hasProvider, gotOn, gotHas)
	}
}

func putChannel(t *testing.T, env *testEnv, channel string, body map[string]any) int {
	t.Helper()
	code, _ := doReq(t, env, "PUT", "/admin/channels/"+channel, body)
	return code
}

// addGlobalPushProfile stores an enabled global FCM profile and returns its id.
func addGlobalPushProfile(t *testing.T, env *testEnv) string {
	t.Helper()
	code, body := doReq(t, env, "POST", "/admin/profiles", map[string]any{
		"scope": "global", "channel": "push", "provider": "fcm", "name": "test" + uid(), "enabled": true,
		"config": map[string]string{"project_id": "p", "client_email": "c@example.com", "credentials_json": "{}"},
	})
	if code != 200 {
		t.Fatalf("save profile: %d %v", code, body)
	}
	id, _ := body["id"].(string)
	t.Cleanup(func() { doReq(t, env, "DELETE", "/admin/profiles/"+id+"?scope=global", nil) })
	return id
}

func deleteGlobalProfile(t *testing.T, env *testEnv, id string) {
	t.Helper()
	if code, body := doReq(t, env, "DELETE", "/admin/profiles/"+id+"?scope=global", nil); code != 200 {
		t.Fatalf("delete profile: %d %v", code, body)
	}
}

// A channel turns on only once a provider can send it, and only when asked;
// losing its last provider turns it off for good.
func TestIntegration_ChannelNeedsProvider(t *testing.T) {
	env := setupTestEnv(t) // no providers in the environment
	const global = "scope=global"
	on := map[string]any{"scope": "global", "enabled": true}
	off := map[string]any{"scope": "global", "enabled": false}
	t.Cleanup(func() { putChannel(t, env, "push", off) })

	if code := putChannel(t, env, "push", on); code != 409 {
		t.Fatalf("turning push on with no provider: want 409, got %d", code)
	}
	wantState(t, env, global, "push", false, false)

	id := addGlobalPushProfile(t, env)
	wantState(t, env, global, "push", false, true) // a provider alone does not turn it on

	for _, body := range []map[string]any{on, off, on} {
		if code := putChannel(t, env, "push", body); code != 200 {
			t.Fatalf("PUT push %v: want 200, got %d", body, code)
		}
		wantState(t, env, global, "push", body["enabled"].(bool), true)
	}

	deleteGlobalProfile(t, env, id)
	wantState(t, env, global, "push", false, false)

	addGlobalPushProfile(t, env)
	wantState(t, env, global, "push", false, true) // still off until turned on again
}

func TestIntegration_TenantChannelUsesGlobalProvider(t *testing.T) {
	env := setupTestEnv(t)
	tenant := fmt.Sprintf("t%s", uid())
	query := "scope=tenant&tenant_id=" + tenant
	on := map[string]any{"scope": "tenant", "tenant_id": tenant, "enabled": true}

	if code := putChannel(t, env, "push", on); code != 409 {
		t.Fatalf("tenant push on with no provider: want 409, got %d", code)
	}

	addGlobalPushProfile(t, env)
	if code := putChannel(t, env, "push", on); code != 200 {
		t.Fatalf("tenant push on with a global provider: want 200, got %d", code)
	}
	wantState(t, env, query, "push", true, true)

	if code := putChannel(t, env, "push", map[string]any{"scope": "tenant", "tenant_id": tenant, "enabled": false}); code != 200 {
		t.Fatalf("tenant push off: want 200, got %d", code)
	}
	wantState(t, env, query, "push", false, true)
}

// A provider can be tested as soon as it is saved: before the channel is on,
// and even while the profile itself is disabled.
func TestIntegration_TestSendThroughProfile(t *testing.T) {
	env := setupTestEnv(t)
	const password = "hunter2-secret"
	code, body := doReq(t, env, "POST", "/admin/profiles", map[string]any{
		"scope": "global", "channel": "email", "provider": "smtp", "name": "test" + uid(), "enabled": false,
		// Port 1 on loopback refuses at once: the send fails at the provider,
		// which proves the test went through this profile.
		"config": map[string]string{"host": "127.0.0.1", "port": "1", "username": "u", "password": password, "from": "a@example.com"},
	})
	if code != 200 {
		t.Fatalf("save profile: %d %v", code, body)
	}
	id, _ := body["id"].(string)
	t.Cleanup(func() { doReq(t, env, "DELETE", "/admin/profiles/"+id+"?scope=global", nil) })

	code, body = doReq(t, env, "POST", "/admin/test-send", map[string]any{"profile_id": id, "to": "b@example.com"})
	if code != 200 || body["status"] != "failed" || body["provider"] != "smtp" || body["channel"] != "email" {
		t.Fatalf("test through a disabled profile: want 200 failed via smtp on email, got %d %v", code, body)
	}
	detail, _ := body["detail"].(string)
	if detail == "" || strings.Contains(detail, password) {
		t.Fatalf("want the provider's error as detail, without the password; got %q", detail)
	}

	code, body = doReq(t, env, "POST", "/admin/test-send", map[string]any{"profile_id": id, "channel": "sms", "to": "+250700000000"})
	if code != 400 {
		t.Fatalf("profile sends email, asked for sms: want 400, got %d %v", code, body)
	}
	code, body = doReq(t, env, "POST", "/admin/test-send", map[string]any{"profile_id": id, "tenant_id": "other" + uid(), "to": "b@example.com"})
	if code != 404 {
		t.Fatalf("global profile tested from a tenant scope: want 404, got %d %v", code, body)
	}
	code, body = doReq(t, env, "POST", "/admin/test-send", map[string]any{"channel": "push", "to": "token"})
	if code != 409 {
		t.Fatalf("channel test with no provider: want 409, got %d %v", code, body)
	}
}

func TestIntegration_SMTPProfileSecurityValidated(t *testing.T) {
	env := setupTestEnv(t)
	save := func(security, port string) (int, map[string]any) {
		return doReq(t, env, "POST", "/admin/profiles", map[string]any{
			"scope": "global", "channel": "email", "provider": "smtp", "name": "test" + uid(), "enabled": false,
			"config": map[string]string{"host": "127.0.0.1", "port": port, "security": security, "username": "u", "password": "p"},
		})
	}
	if code, body := save("plain", ""); code != 400 {
		t.Fatalf("security=plain: want 400, got %d %v", code, body)
	}
	if code, body := save("", "abc"); code != 400 {
		t.Fatalf("port=abc: want 400, got %d %v", code, body)
	}
	code, body := save("ssl", "") // port left empty: defaults to 465
	if code != 200 {
		t.Fatalf("security=ssl, no port: want 200, got %d %v", code, body)
	}
	id, _ := body["id"].(string)
	doReq(t, env, "DELETE", "/admin/profiles/"+id+"?scope=global", nil)
}

// A tenant that never set a channel follows the global switch, as its sends do;
// its own setting then wins.
func TestIntegration_TenantInheritsGlobalSwitch(t *testing.T) {
	env := setupTestEnv(t)
	tenant := fmt.Sprintf("t%s", uid())
	query := "scope=tenant&tenant_id=" + tenant
	addGlobalPushProfile(t, env)
	t.Cleanup(func() { putChannel(t, env, "push", map[string]any{"scope": "global", "enabled": false}) })

	if code := putChannel(t, env, "push", map[string]any{"scope": "global", "enabled": true}); code != 200 {
		t.Fatalf("global push on: %d", code)
	}
	wantState(t, env, query, "push", true, true)

	if code := putChannel(t, env, "push", map[string]any{"scope": "tenant", "tenant_id": tenant, "enabled": false}); code != 200 {
		t.Fatalf("tenant push off: %d", code)
	}
	wantState(t, env, query, "push", false, true)
	wantState(t, env, "scope=global", "push", true, true)
}
