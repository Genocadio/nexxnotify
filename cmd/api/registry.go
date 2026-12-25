package main

import (
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/nexxserve/nexxnotify/internal/config"
	"github.com/nexxserve/nexxnotify/internal/provider"
)

func buildRegistry(cfg *config.Config) (*provider.Registry, error) {
	overrides := map[provider.Channel]string{}
	for ch, name := range map[provider.Channel]string{
		provider.Email:    cfg.Defaults.Email,
		provider.SMS:      cfg.Defaults.SMS,
		provider.WhatsApp: cfg.Defaults.WhatsApp,
		provider.Push:     cfg.Defaults.Push,
	} {
		if name != "" {
			overrides[ch] = name
		}
	}

	reg := provider.NewRegistry([]provider.Provider{
		provider.NewSMTP(cfg.SMTP),
		provider.NewResend(cfg.Resend),
		provider.NewSES(cfg.SES),
		provider.NewTwilio(cfg.Twilio),
		provider.NewInfobip(cfg.Infobip),
		provider.NewFCM(cfg.FCM),
	}, overrides)

	var errs []string
	for _, ch := range provider.AllChannels {
		name, hasOverride := overrides[ch]
		if !hasOverride {
			continue
		}
		p, ok := reg.ByName(name)
		if !ok {
			errs = append(errs, fmt.Sprintf("DEFAULT_%s_PROVIDER=%q: unknown provider (known: smtp, resend, ses, twilio, infobip, fcm)", strings.ToUpper(string(ch)), name))
			continue
		}
		st, ok := provider.StatusFor(p, ch)
		if !ok || !st.Configured {
			errs = append(errs, fmt.Sprintf("DEFAULT_%s_PROVIDER=%q: provider %q is not configured for channel %q", strings.ToUpper(string(ch)), name, name, ch))
		}
	}
	if len(errs) > 0 {
		sort.Strings(errs)
		return nil, fmt.Errorf("invalid default provider config:\n  - %s", strings.Join(errs, "\n  - "))
	}
	return reg, nil
}

func logProviders(logger *slog.Logger, reg *provider.Registry) {
	for _, p := range reg.Providers() {
		for _, cs := range p.Channels() {
			base := []any{"provider", p.Name(), "channel", string(cs.Channel)}
			if !cs.Configured {
				logger.Info("provider channel not configured", base...)
				continue
			}
			base = append(base, "is_default", reg.IsDefault(p.Name(), cs.Channel))
			for _, k := range sortedKeys(cs.Settings) {
				base = append(base, k, cs.Settings[k])
			}
			logger.Info("provider channel ready", base...)
		}
	}
	for _, ch := range provider.AllChannels {
		if name, ok := reg.Default(ch); ok {
			logger.Info("default provider resolved", "channel", string(ch), "provider", name)
		} else {
			logger.Warn("no default provider", "channel", string(ch))
		}
	}
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
