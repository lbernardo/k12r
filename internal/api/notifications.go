package api

import (
	"errors"
	"net/http"
	"net/url"
	"slices"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/notify"
)

func (s *Server) notifyRoutes() {
	s.mux.HandleFunc("GET /api/v1/notifications/channels", s.admin(s.handleListChannels))
	s.mux.HandleFunc("POST /api/v1/notifications/channels", s.admin(s.handleSaveChannel(true)))
	s.mux.HandleFunc("PUT /api/v1/notifications/channels/{id}", s.admin(s.handleSaveChannel(false)))
	s.mux.HandleFunc("DELETE /api/v1/notifications/channels/{id}", s.admin(s.handleDeleteChannel))
	s.mux.HandleFunc("POST /api/v1/notifications/channels/{id}/test", s.admin(s.handleTestChannel))
}

func (s *Server) channelDTO(ch notify.Channel) apitypes.NotificationChannel {
	d := apitypes.NotificationChannel{
		ID: ch.ID, Name: ch.Name, Kind: string(ch.Kind), Enabled: ch.Enabled, AllowPrivate: ch.Config.AllowPrivate,
		Events: []string{}, SecretsSet: []string{}, CreatedAt: ch.CreatedAt,
		LastAttemptAt: ch.Status.LastAttemptAt, LastOK: ch.Status.LastOK, LastError: ch.Status.LastError, LastEvent: ch.Status.LastEvent,
		URL: ch.Config.URL, Host: ch.Config.Host, Port: ch.Config.Port, TLS: ch.Config.TLS,
		Username: ch.Config.Username, From: ch.Config.From, To: ch.Config.To,
	}
	for _, e := range ch.Events {
		d.Events = append(d.Events, string(e))
	}
	for k := range s.cfg.Notifier.SecretsSet(ch) {
		d.SecretsSet = append(d.SecretsSet, k)
	}
	slices.Sort(d.SecretsSet)
	if len(ch.Sealed) > 0 && len(d.SecretsSet) == 0 {
		d.SecretsSet = append(d.SecretsSet, "unreadable") // the key changed: the admin must re-enter the secrets
	}
	if ch.Kind == notify.KindSlack || ch.Kind == notify.KindTeams || ch.Kind == notify.KindDiscord {
		if opened, err := s.cfg.Notifier.Reveal(ch); err == nil {
			if u, err := url.Parse(opened.Secrets.URL); err == nil {
				d.Target = u.Host
			}
		}
	}
	return d
}

func (s *Server) notifier(w http.ResponseWriter) bool {
	if s.cfg.Notifier == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "notifications are not enabled on this server")
		return false
	}
	return true
}

func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	if !s.notifier(w) {
		return
	}
	chs, err := s.cfg.Notifier.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not list notification channels")
		return
	}
	out := apitypes.NotificationChannelList{Items: []apitypes.NotificationChannel{}, Events: []string{}}
	for _, e := range notify.AllEvents {
		out.Events = append(out.Events, string(e))
	}
	for _, ch := range chs {
		out.Items = append(out.Items, s.channelDTO(ch))
	}
	writeJSON(w, http.StatusOK, out)
}

// writeNotifyError maps package errors to HTTP answers; a validation error
// names the field so the form can show it next to the input.
func writeNotifyError(w http.ResponseWriter, err error) {
	var ve *notify.ValidationError
	switch {
	case errors.As(err, &ve):
		writeJSON(w, http.StatusUnprocessableEntity, apitypes.Error{
			Code: "invalid", Message: ve.Message,
			Details: map[string]any{"causes": []map[string]string{{"field": ve.Field, "message": ve.Message}}},
		})
	case errors.Is(err, notify.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "notification channel not found")
	default:
		writeError(w, http.StatusInternalServerError, "internal", "could not save the notification channel")
	}
}

func (s *Server) recordChannel(r *http.Request, id *auth.Identity, typ string, ch notify.Channel, status int, extra map[string]any) {
	d := map[string]any{"method": string(id.Method), "channel": ch.ID, "kind": string(ch.Kind)}
	for k, v := range extra {
		d[k] = v
	}
	s.cfg.Audit.Record(audit.Event{
		Time: s.cfg.Now(), Type: typ, Username: id.User.Name, Resource: "notifications", Name: ch.Name,
		StatusCode: status, SourceIP: audit.SourceIP(r), UserAgent: r.UserAgent(), Details: d,
	})
}

func (s *Server) handleSaveChannel(create bool) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		if !s.notifier(w) {
			return
		}
		var in apitypes.NotificationChannelInput
		if !readJSON(w, r, &in) {
			return
		}
		input := notify.Input{
			Name: in.Name, Kind: notify.Kind(in.Kind), Enabled: in.Enabled, RotateSecret: in.RotateSecret,
			Config:  notify.Config{AllowPrivate: in.AllowPrivate, Host: in.Host, Port: in.Port, TLS: in.TLS, Username: in.Username, From: in.From, To: in.To},
			Secrets: notify.Secrets{Secret: in.Secret, Password: in.Password},
		}
		switch input.Kind {
		case notify.KindWebhook:
			input.Config.URL = in.URL
		default:
			input.Secrets.URL = in.URL
		}
		for _, e := range in.Events {
			input.Events = append(input.Events, notify.EventType(e))
		}
		var (
			saved notify.Saved
			err   error
		)
		typ := audit.TypeNotifyChannelCreate
		if create {
			saved, err = s.cfg.Notifier.Create(r.Context(), input)
		} else {
			typ = audit.TypeNotifyChannelUpdate
			saved, err = s.cfg.Notifier.Update(r.Context(), r.PathValue("id"), input)
		}
		if err != nil {
			writeNotifyError(w, err)
			return
		}
		s.recordChannel(r, id, typ, saved.Channel, http.StatusOK, map[string]any{"events": in.Events, "enabled": in.Enabled})
		status := http.StatusOK
		if create {
			status = http.StatusCreated
		}
		writeJSON(w, status, apitypes.NotificationChannelSaved{NotificationChannel: s.channelDTO(saved.Channel), GeneratedSecret: saved.GeneratedSecret})
	}
}

func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !s.notifier(w) {
		return
	}
	ch, err := s.cfg.Notifier.Get(r.Context(), r.PathValue("id"))
	if err == nil {
		err = s.cfg.Notifier.Delete(r.Context(), ch.ID)
	}
	if err != nil {
		writeNotifyError(w, err)
		return
	}
	s.recordChannel(r, id, audit.TypeNotifyChannelDelete, ch, http.StatusNoContent, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestChannel(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !s.notifier(w) {
		return
	}
	var in apitypes.NotificationTest
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	if in.To == "" {
		in.To = id.User.Spec.Email
	}
	ch, err := s.cfg.Notifier.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeNotifyError(w, err)
		return
	}
	testErr := s.cfg.Notifier.Test(r.Context(), ch.ID, in.To)
	status := http.StatusOK
	extra := map[string]any{"ok": testErr == nil}
	if testErr != nil {
		status = http.StatusBadGateway
		extra["error"] = testErr.Error()
	}
	s.recordChannel(r, id, audit.TypeNotifyTest, ch, status, extra)
	if testErr != nil {
		writeError(w, http.StatusBadGateway, "delivery_failed", testErr.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
