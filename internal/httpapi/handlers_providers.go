package httpapi

import (
	"net/http"

	"github.com/nexxserve/nexxnotify/internal/provider"
)

type channelView struct {
	Channel    provider.Channel  `json:"channel"`
	Configured bool              `json:"configured"`
	IsDefault  bool              `json:"is_default"`
	Settings   map[string]string `json:"settings,omitempty"`
}

type providerView struct {
	Name     string        `json:"name"`
	Channels []channelView `json:"channels"`
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleProviders(w http.ResponseWriter, _ *http.Request) {
	views := make([]providerView, 0, len(s.registry.Providers()))
	for _, p := range s.registry.Providers() {
		pv := providerView{Name: p.Name(), Channels: []channelView{}}
		for _, cs := range p.Channels() {
			pv.Channels = append(pv.Channels, channelView{
				Channel:    cs.Channel,
				Configured: cs.Configured,
				IsDefault:  cs.Configured && s.registry.IsDefault(p.Name(), cs.Channel),
				Settings:   cs.Settings,
			})
		}
		views = append(views, pv)
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": views})
}
