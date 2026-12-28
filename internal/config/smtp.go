package config

import (
	"fmt"
	"strconv"
	"strings"
)

// How an SMTP connection is encrypted.
const (
	// SMTPStartTLS connects in plain text and upgrades with STARTTLS before
	// logging in; providers often call it "TLS". Its usual port is 587.
	SMTPStartTLS = "starttls"
	// SMTPImplicitTLS is encrypted from the first byte; providers often call
	// it "SSL". Its usual port is 465.
	SMTPImplicitTLS = "ssl"
)

// SMTPConnection settles the security mode and port of an SMTP account from
// what was configured, either of which may be empty:
//   - both set: both are used as given (SSL on 2465 is fine);
//   - only security: its usual port (starttls 587, ssl 465);
//   - only port: 465 means ssl, any other port starttls;
//   - neither: starttls on 587.
//
// security accepts starttls or tls, and ssl or implicit, in any case.
func SMTPConnection(security, port string) (string, int, error) {
	mode, err := smtpSecurity(security)
	if err != nil {
		return "", 0, err
	}
	port = strings.TrimSpace(port)
	if port == "" {
		if mode == SMTPImplicitTLS {
			return mode, 465, nil
		}
		return SMTPStartTLS, 587, nil
	}
	n, err := strconv.Atoi(port)
	if err != nil || n <= 0 || n > 65535 {
		return "", 0, fmt.Errorf("smtp: port %q is not a valid port", port)
	}
	if mode == "" {
		mode = SMTPStartTLS
		if n == 465 {
			mode = SMTPImplicitTLS
		}
	}
	return mode, n, nil
}

// smtpSecurity names a configured security mode, "" when none is set.
func smtpSecurity(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case "starttls", "tls":
		return SMTPStartTLS, nil
	case "ssl", "implicit", "implicit_tls", "ssl/tls":
		return SMTPImplicitTLS, nil
	}
	return "", fmt.Errorf("smtp: security %q is not one of starttls or ssl", raw)
}
