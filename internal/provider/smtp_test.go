package provider

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/nexxserve/nexxnotify/internal/config"
)

// fakeSMTP answers one session with plain SMTP (no TLS, no auth). rcptReply
// answers RCPT TO; with dropQuit the connection closes instead of answering QUIT.
func fakeSMTP(t *testing.T, rcptReply string, dropQuit bool) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("close listener: %v", err)
		}
	})
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return // the listener closed: the test is over
		}
		defer func() {
			if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				t.Errorf("close conn: %v", err)
			}
		}()
		serveSMTP(conn, rcptReply, dropQuit)
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func serveSMTP(conn net.Conn, rcptReply string, dropQuit bool) {
	r := bufio.NewReader(conn)
	reply := func(line string) bool {
		_, err := conn.Write([]byte(line + "\r\n"))
		return err == nil
	}
	if !reply("220 fake ESMTP") {
		return
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"), strings.HasPrefix(cmd, "MAIL"):
			reply("250 ok")
		case strings.HasPrefix(cmd, "RCPT"):
			reply(rcptReply)
		case cmd == "DATA":
			reply("354 go ahead")
			for {
				body, err := r.ReadString('\n')
				if err != nil || body == ".\r\n" {
					break
				}
			}
			reply("250 queued")
		case cmd == "QUIT":
			if !dropQuit {
				reply("221 bye")
			}
			return
		default:
			reply("502 not implemented")
		}
	}
}

func sendTestEmail(t *testing.T, port int) (SendResult, error) {
	t.Helper()
	p := NewSMTP(config.SMTPConfig{Host: "127.0.0.1", Port: port, From: "noreply@example.com"})
	return p.SendEmail(context.Background(), EmailMessage{To: "ada@example.com", Subject: "Hi", TextBody: "Hello"})
}

func TestSMTPSendSucceeds(t *testing.T) {
	if _, err := sendTestEmail(t, fakeSMTP(t, "250 ok", false)); err != nil {
		t.Fatalf("send: %v", err)
	}
}

// Once DATA is accepted the message is on its way; a lost QUIT must not turn
// that into a failure, or the caller would send it a second time.
func TestSMTPQuitFailureAfterAcceptanceStillSucceeds(t *testing.T) {
	res, err := sendTestEmail(t, fakeSMTP(t, "250 ok", true))
	if err != nil || !res.OK {
		t.Fatalf("send = %+v, %v; want success", res, err)
	}
}

func TestSMTPRefusedMailboxIsInvalidRecipient(t *testing.T) {
	_, err := sendTestEmail(t, fakeSMTP(t, "550 no such user", false))
	if code, _ := Classify(err); code != InvalidRecipient {
		t.Fatalf("code = %q (%v), want invalid_recipient", code, err)
	}
}

// Security, not the port, picks the mode: ssl on any port opens with a TLS
// handshake, which a plain-text server cannot answer, while starttls on the
// same kind of server sends.
func TestSMTPSecuritySSLOnAnyPortUsesImplicitTLS(t *testing.T) {
	send := func(security string) error {
		p := NewSMTP(config.SMTPConfig{Host: "127.0.0.1", Port: fakeSMTP(t, "250 OK", false), Security: security, From: "noreply@example.com"})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := p.SendEmail(ctx, EmailMessage{To: "a@example.com", Subject: "s", TextBody: "b"})
		return err
	}
	if err := send(config.SMTPImplicitTLS); err == nil {
		t.Fatal("ssl against a plain-text server: want a TLS failure, got success")
	}
	if err := send(config.SMTPStartTLS); err != nil {
		t.Fatalf("starttls against a plain-text server: %v", err)
	}
}
