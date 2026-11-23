package integration_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"limmr/internal/dbutil"
	"limmr/internal/hub"
	"limmr/internal/model"
	"strings"
	"testing"
	"time"
)

const syntheticOwner = "15550100@s.whatsapp.net"

func signProof(t *testing.T, r *rig, recipient, body string, change func(map[string]any), other bool) (string, model.FirstContactOptin) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	agent := r.a
	if other {
		agent, _, err = r.h.CreateAgent("Other assistant", "custom", "local")
		must(t, err)
	}
	r.fake.AccountJID = syntheticOwner
	o, err := r.h.RegisterOptin(agent.ID, "fixture-key", base64.StdEncoding.EncodeToString(pub), "Demo host")
	must(t, err)
	p := map[string]any{"v": 1, "kid": o.KeyID, "agent_id": agent.ID, "account": o.Account, "recipient": recipient, "kind": "message", "text_sha256": dbutil.Digest(body), "nonce": "fixture-" + dbutil.ID(), "iat": epoch.Unix(), "exp": epoch.Add(time.Minute).Unix()}
	if change != nil {
		change(p)
	}
	raw, err := json.Marshal(p)
	must(t, err)
	b := base64.RawURLEncoding
	return "v1." + b.EncodeToString(raw) + "." + b.EncodeToString(ed25519.Sign(key, raw)), o
}
func TestVerifiedOwnerFirstContact(t *testing.T) {
	for _, mode := range []string{"accepted", "bad_signature", "wrong_agent", "wrong_account", "wrong_text", "wrong_recipient", "expired", "revoked", "replayed", "incoming", "existing", "limit", "relink_before_delivery", "revoke_before_delivery"} {
		t.Run(mode, func(t *testing.T) {
			r := firstContactRig(t)
			body := "Meet at six."
			token, o := signProof(t, r, newNumber, body, func(p map[string]any) {
				switch mode {
				case "expired":
					p["exp"] = epoch.Unix()
				case "wrong_recipient":
					p["recipient"] = chatB
				}
			}, mode == "wrong_agent")
			args := map[string]any{"recipient": "new-member", "text": body, "owner_authorization": token}
			switch mode {
			case "bad_signature":
				args["owner_authorization"] = token[:len(token)-86] + base64.RawURLEncoding.EncodeToString(make([]byte, 64))
			case "wrong_text":
				args["text"] = body + "!"
			case "revoked":
				_, err := r.h.RevokeOptin(o.ID)
				must(t, err)
			case "wrong_account":
				r.fake.AccountJID = "15550109@s.whatsapp.net"
			case "incoming":
				must(t, r.m.PutMessage(model.Message{ID: "inbound", ChatJID: groupA, Content: token, Sender: chatA, Timestamp: epoch}))
				delete(args, "owner_authorization")
			case "existing":
				args["recipient"] = groupA
			case "replayed", "relink_before_delivery", "revoke_before_delivery":
				args["draft_only"] = true
			case "limit":
				v := r.h.Settings()
				zero := 0
				v.FirstContactLimit = &zero
				must(t, r.h.SetSettings(v))
			}
			d, err := contactSend(t, r, args)
			if mode == "limit" {
				if err == nil || len(r.fake.Sent) != 0 {
					t.Fatal("limit bypass")
				}
				return
			}
			must(t, err)
			switch mode {
			case "accepted":
				if d.State != "sent" || d.ConfirmedVia != "owner_authorization" || !d.OwnerAuthorization.Accepted || len(r.fake.Sent) != 1 {
					t.Fatal("authorization failed")
				}
				return
			case "replayed":
				delete(args, "draft_only")
				d, err = contactSend(t, r, args)
				must(t, err)
			case "relink_before_delivery", "revoke_before_delivery":
				if mode == "relink_before_delivery" {
					r.fake.AccountJID = "15550109@s.whatsapp.net"
				} else {
					_, err = r.h.RevokeOptin(o.ID)
					must(t, err)
				}
				d, err = r.h.SendDraft(context.Background(), r.a, d.ID)
				must(t, err)
				if d.State != "pending" || len(r.fake.Sent) != 0 {
					t.Fatal("stale authorization delivered")
				}
				return
			case "existing":
				if d.OwnerAuthorization == nil || d.OwnerAuthorization.Reason != "not_first_contact" {
					t.Fatal("proof on existing chat")
				}
				return
			}
			if d.State != "pending" || len(r.fake.Sent) != 0 {
				t.Fatal("unverified send escaped approval")
			}
			if mode != "incoming" && (d.OwnerAuthorization == nil || d.OwnerAuthorization.Reason != mode) {
				t.Fatal("incorrect rejection reason", mode)
			}
		})
	}
	r := newRig(t)
	_, err := r.call(t, "more", map[string]any{"action": "first_contact_optin_create"})
	if err == nil {
		t.Fatal("MCP registered an owner key")
	}
}

func TestOwnerOptinHTTPBoundary(t *testing.T) {
	r := nativeRig(t)
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	key := base64.StdEncoding.EncodeToString(pub)
	body := map[string]any{"agent_id": r.a.ID, "key_id": "fixture-host", "public_key": key, "label": "Demo host"}
	path := "/v1/first-contact/optins"
	status(t, r.request(t, "POST", path, r.token, body, nil), 403)
	r.fake.AccountJID = ""
	status(t, r.request(t, "POST", path, r.api.ControlToken, body, nil), 409)
	r.fake.AccountJID = syntheticOwner
	w := r.request(t, "POST", path, r.api.ControlToken, body, nil)
	status(t, w, 200)
	var o model.FirstContactOptin
	must(t, json.Unmarshal(w.Body.Bytes(), &o))
	if o.Account != syntheticOwner || o.AgentID != r.a.ID || o.ID == "" {
		t.Fatal("opt-in binding")
	}
	status(t, r.request(t, "POST", path+"/"+o.ID+"/revoke", r.token, nil, nil), 403)
	status(t, r.request(t, "POST", path+"/"+o.ID+"/revoke", r.api.ControlToken, nil, nil), 200)
	os, err := r.h.Optins()
	must(t, err)
	if len(os) != 1 || os[0].RevokedAt == nil {
		t.Fatal("opt-in not revoked")
	}
	acts, err := r.h.Activity(nil, hub.ActivityFilter{})
	must(t, err)
	if strings.Contains(encode(acts), key) {
		t.Fatal("public key in audit")
	}
}
func TestSignedMismatchBurnsNonce(t *testing.T) {
	r := firstContactRig(t)
	token, _ := signProof(t, r, newNumber, "Hi.", nil, false)
	args := map[string]any{"recipient": "new-member", "text": "Hi!", "owner_authorization": token}
	d, err := contactSend(t, r, args)
	must(t, err)
	if d.OwnerAuthorization.Reason != "wrong_text" {
		t.Fatal("wrong text accepted")
	}
	args["text"] = "Hi."
	d, err = contactSend(t, r, args)
	must(t, err)
	if d.OwnerAuthorization.Reason != "replayed" || len(r.fake.Sent) != 0 {
		t.Fatal("signed mismatch did not consume nonce")
	}
	var n int
	must(t, r.h.Repo.DB.QueryRow("SELECT count(*) FROM objects WHERE bucket='first_contact_nonces'").Scan(&n))
	if n != 1 {
		t.Fatal("replay barrier not persisted")
	}
	r.h.Now = func() time.Time { return epoch.Add(24 * time.Hour) }
	must(t, r.h.Expire())
	must(t, r.h.Repo.DB.QueryRow("SELECT count(*) FROM objects WHERE bucket='first_contact_nonces'").Scan(&n))
	if n != 0 {
		t.Fatal("expired nonce retained")
	}
}

// A token that fails verification must not make an unquoted bare number
// reachable: no draft, no review card, nothing sent.
func TestRejectedProofDoesNotOpenBareNumbers(t *testing.T) {
	for _, preset := range []string{"own", "given"} {
		t.Run(preset, func(t *testing.T) {
			r := firstContactRig(t)
			r.a.Preset = preset
			must(t, r.h.UpdateAgent(r.a))
			before, err := r.h.Approvals()
			must(t, err)
			_, err = contactSend(t, r, map[string]any{"recipient": "+1 555 0177 321", "text": "Hello there.", "owner_authorization": "v1.not-a-token.at-all"})
			if err == nil {
				t.Fatal("garbage proof opened an unquoted bare number")
			}
			after, err := r.h.Approvals()
			must(t, err)
			if len(after) != len(before) || len(r.fake.Sent) != 0 {
				t.Fatal("rejected proof queued or sent a first contact")
			}
		})
	}
}
