package config

import "testing"

func TestSMTPConnection(t *testing.T) {
	tests := []struct {
		security, port string
		wantMode       string
		wantPort       int
	}{
		{"", "", SMTPStartTLS, 587},
		{"starttls", "", SMTPStartTLS, 587},
		{"TLS", "", SMTPStartTLS, 587},
		{"ssl", "", SMTPImplicitTLS, 465},
		{"Implicit", "", SMTPImplicitTLS, 465},
		{"", "465", SMTPImplicitTLS, 465},
		{"", "587", SMTPStartTLS, 587},
		{"", "25", SMTPStartTLS, 25},
		{"ssl", "2465", SMTPImplicitTLS, 2465},
		{"starttls", "465", SMTPStartTLS, 465},
		{" ssl ", " 465 ", SMTPImplicitTLS, 465},
	}
	for _, tt := range tests {
		mode, port, err := SMTPConnection(tt.security, tt.port)
		if err != nil || mode != tt.wantMode || port != tt.wantPort {
			t.Errorf("SMTPConnection(%q, %q) = %q, %d, %v; want %q, %d", tt.security, tt.port, mode, port, err, tt.wantMode, tt.wantPort)
		}
	}
	for _, bad := range [][2]string{{"none", ""}, {"", "abc"}, {"", "0"}, {"ssl", "70000"}} {
		if _, _, err := SMTPConnection(bad[0], bad[1]); err == nil {
			t.Errorf("SMTPConnection(%q, %q): want an error", bad[0], bad[1])
		}
	}
}

func TestLoadSMTPSecurity(t *testing.T) {
	base := map[string]string{"SMTP_HOST": "mail.example.com", "SMTP_USERNAME": "u", "SMTP_PASSWORD": "p"}
	load := func(extra map[string]string) (SMTPConfig, []string) {
		env := map[string]string{}
		for k, v := range base {
			env[k] = v
		}
		for k, v := range extra {
			env[k] = v
		}
		var errs []string
		return loadSMTP(func(k string) string { return env[k] }, &errs), errs
	}
	if cfg, errs := load(nil); len(errs) > 0 || cfg.Port != 587 || cfg.Security != SMTPStartTLS {
		t.Errorf("no port or security: got port %d security %q errs %v; want 587 starttls", cfg.Port, cfg.Security, errs)
	}
	if cfg, errs := load(map[string]string{"SMTP_SECURITY": "ssl"}); len(errs) > 0 || cfg.Port != 465 || cfg.Security != SMTPImplicitTLS {
		t.Errorf("SMTP_SECURITY=ssl: got port %d security %q errs %v; want 465 ssl", cfg.Port, cfg.Security, errs)
	}
	if _, errs := load(map[string]string{"SMTP_SECURITY": "plain"}); len(errs) == 0 {
		t.Error("SMTP_SECURITY=plain: want a configuration error")
	}
}
