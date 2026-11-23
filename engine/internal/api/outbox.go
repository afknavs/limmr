package api

import (
	"limmr/internal/model"
	"net/http"
	"strings"
)

func (s *Server) outboxRoutes(add func(string, string, route)) {
	add("GET /v1/first-contact/optins", "admin", func(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
		xs, err := s.Hub.Optins()
		// The Mac needs the linked account to tell active keys from keys bound to an earlier number.
		return map[string]any{"optins": xs, "account_jid": s.Hub.LinkedAccount()}, err
	})
	add("POST /v1/first-contact/optins", "admin", func(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
		var b struct {
			Agent  string `json:"agent_id"`
			Kid    string `json:"key_id"`
			Public string `json:"public_key"`
			Label  string `json:"label"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return s.Hub.RegisterOptin(b.Agent, b.Kid, b.Public, b.Label)
	})
	add("POST /v1/first-contact/optins/{id}/revoke", "admin", func(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
		return s.Hub.RevokeOptin(r.PathValue("id"))
	})
	add("GET /v1/groups/{id}/members", "admin", func(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
		g, err := s.Hub.GroupMembers(r.Context(), nil, r.PathValue("id"))
		return map[string]any{"group": g}, err
	})
	add("GET /v1/outbox", "admin", func(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
		limit := integer(r, "limit", 50)
		if limit < 1 || limit > 500 {
			return nil, model.ErrInvalid
		}
		var states []string
		if val := r.URL.Query().Get("lifecycle"); val != "" {
			states = strings.Split(val, ",")
		}
		items, _, err := s.Hub.Outbox(states, limit)
		return map[string]any{"items": items}, err
	})
	add("GET /v1/outbox/counts", "admin", func(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
		_, counts, err := s.Hub.Outbox(nil, 0)
		return counts, err
	})
	add("POST /v1/outbox/{id}/cancel", "admin", func(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
		d, err := s.Hub.CancelSend(nil, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		xs, _, err := s.Hub.Outbox(nil, 1<<30)
		for _, x := range xs {
			if x.ID == d.ID {
				return x, nil
			}
		}
		return nil, err
	})
}
