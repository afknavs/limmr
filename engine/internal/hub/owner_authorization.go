package hub

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"limmr/internal/dbutil"
	"limmr/internal/model"
)

const optinsBucket = "first_contact_optins"

func (s *Service) linkedAccount() string {
	type identity interface{ LinkedAccount() string }
	if provider, ok := s.Recipients.(identity); ok {
		return provider.LinkedAccount()
	}
	if provider, ok := s.Messenger.(identity); ok {
		return provider.LinkedAccount()
	}
	return ""
}
// LinkedAccount is the currently linked WhatsApp account, or "" when none is linked.
func (s *Service) LinkedAccount() string { return s.linkedAccount() }
func (s *Service) Optins() ([]model.FirstContactOptin, error) {
	return List[model.FirstContactOptin](s.Repo, optinsBucket)
}
func (s *Service) RegisterOptin(agent, kid, pub, label string) (model.FirstContactOptin, error) {
	s.shared().mu.Lock()
	defer s.shared().mu.Unlock()
	var o model.FirstContactOptin
	key, err := base64.StdEncoding.DecodeString(pub)
	if err != nil || len(key) != ed25519.PublicKeySize || strings.TrimSpace(kid) == "" || len(kid) > 128 || len(label) > 256 {
		return o, model.ErrInvalid
	}
	a, err := s.Agent(agent)
	if err != nil {
		return o, err
	}
	if !a.Enabled || !a.Permissions.RequestSend {
		return o, model.ErrForbidden
	}
	account := s.linkedAccount()
	if account == "" {
		return o, model.ErrConflict
	}
	os, err := s.Optins()
	if err != nil {
		return o, err
	}
	for _, x := range os {
		if x.Account == account && x.AgentID == agent && x.KeyID == kid {
			return o, model.ErrConflict
		}
	}
	o = model.FirstContactOptin{ID: dbutil.ID(), AgentID: agent, Account: account, KeyID: kid, PublicKey: pub, Label: label, CreatedAt: s.Now().UTC()}
	if err = s.Repo.Put(optinsBucket, o.ID, o); err != nil {
		return o, err
	}
	return o, s.authActivity(o, agent, "first_contact_optin_created", "", "")
}
func (s *Service) RevokeOptin(id string) (model.FirstContactOptin, error) {
	s.shared().mu.Lock()
	defer s.shared().mu.Unlock()
	var o model.FirstContactOptin
	if err := s.Repo.Get(optinsBucket, id, &o); err != nil {
		return o, err
	}
	if o.RevokedAt != nil {
		return o, nil
	}
	t := s.Now().UTC()
	o.RevokedAt = &t
	if err := s.Repo.Put(optinsBucket, id, o); err != nil {
		return o, err
	}
	return o, s.authActivity(o, o.AgentID, "first_contact_optin_revoked", "", "")
}
func (s *Service) authActivity(o model.FirstContactOptin, agent, kind, reason, nonceDigest string) error {
	return s.recordUnlocked(model.Activity{AgentID: agent, Tool: "first_contact", Kind: kind, OptinID: o.ID, KeyID: o.KeyID, Reason: reason, NonceSHA256: nonceDigest})
}

type ownerProof struct {
	V                        int
	Kid                      string
	Agent                    string `json:"agent_id"`
	Account, Recipient, Kind string
	TextHash                 string `json:"text_sha256"`
	Nonce                    string
	Iat, Exp                 int64
}

func (s *Service) authorize(d *model.Draft, token string) error {
	if token == "" {
		return nil
	}
	var o model.FirstContactOptin
	digest := ""
	set := func(reason string) error {
		auth := &model.OwnerAuthorization{Reason: reason}
		kind := "owner_authorization_rejected"
		if reason == "" {
			t := s.Now().UTC()
			auth.Accepted = true
			auth.OptinID = o.ID
			auth.KeyID = o.KeyID
			auth.VerifiedAt = &t
			kind = "owner_authorization_accepted"
		}
		d.OwnerAuthorization = auth
		return s.authActivity(o, d.AgentID, kind, reason, digest)
	}
	if !d.FirstContact {
		return set("not_first_contact")
	}
	if len(token) > 4096 {
		return set("malformed")
	}
	parts := strings.SplitN(token, ".", 4)
	if len(parts) != 3 || parts[0] != "v1" {
		return set("malformed")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return set("malformed")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return set("malformed")
	}
	var p ownerProof
	if json.Unmarshal(raw, &p) != nil || p.Kid == "" {
		return set("malformed")
	}
	os, err := s.Optins()
	if err != nil {
		return err
	}
	// Locate the signing key, including revoked keys, before burning its nonce.
	found := false
	for _, candidate := range os {
		if candidate.KeyID != p.Kid {
			continue
		}
		found = true
		pub, e := base64.StdEncoding.DecodeString(candidate.PublicKey)
		if e == nil && len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, raw, sig) {
			o = candidate
			if candidate.AgentID == p.Agent && candidate.Account == p.Account {
				break
			}
		}
	}
	if !found {
		return set("no_optin")
	}
	if o.ID == "" {
		return set("bad_signature")
	}
	digest = dbutil.Digest(p.Nonce)
	// A unique SQLite row is the replay barrier across requests and restarts.
	res, err := s.Repo.DB.Exec("INSERT OR IGNORE INTO objects(bucket,id,data) VALUES('first_contact_nonces',?,?)", digest, s.Now().Unix())
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return set("replayed")
	}
	now := s.Now().Unix()
	switch {
	case o.AgentID != d.AgentID || p.Agent != d.AgentID:
		return set("wrong_agent")
	case o.Account != s.linkedAccount() || p.Account != o.Account:
		return set("wrong_account")
	case o.RevokedAt != nil:
		return set("revoked")
	case p.V != 1 || p.Kind != "message" || d.Kind != "message" || len(p.Nonce) < 16 || len(p.Nonce) > 64:
		return set("malformed")
	case p.Exp <= now || p.Iat > now+60 || p.Iat < now-900 || p.Exp <= p.Iat || p.Exp-p.Iat > 900:
		return set("expired")
	case p.Recipient != d.ChatJID:
		return set("wrong_recipient")
	case p.TextHash != dbutil.Digest(d.FinalText):
		return set("wrong_text")
	}
	return set("")
}
func (s *Service) recheckProof(d *model.Draft) error {
	auth := d.OwnerAuthorization
	if auth == nil || !auth.Accepted {
		return nil
	}
	var o model.FirstContactOptin
	if err := s.Repo.Get(optinsBucket, auth.OptinID, &o); err != nil {
		return err
	}
	reason := ""
	if o.RevokedAt != nil {
		reason = "revoked"
	} else if o.Account != s.linkedAccount() {
		reason = "wrong_account"
	} else if o.AgentID != d.AgentID {
		reason = "wrong_agent"
	}
	if reason != "" {
		d.OwnerAuthorization = &model.OwnerAuthorization{Reason: reason}
		return s.authActivity(o, d.AgentID, "owner_authorization_rejected", reason, "")
	}
	return nil
}
func (s *Service) pruneNonces() error {
	_, err := s.Repo.DB.Exec("DELETE FROM objects WHERE bucket='first_contact_nonces' AND CAST(data AS INTEGER) <= ?", s.Now().Add(-24*time.Hour).Unix())
	return err
}
