package wa

import (
	"context"
	"fmt"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
	"limmr/internal/model"
	"time"
)

// These adapter records stay inside the engine. Only a masked projection is returned by the hub.
type GroupSnapshot struct {
	ID, Name string
	Roles    map[string]string
}
type Invite struct {
	Account        string
	Code           string
	Expiry, Issued time.Time
}
type ParticipantResult struct {
	Address, Status string
	Invite          *Invite
}
type GroupClient interface {
	Supports(string) bool
	GroupSnapshot(context.Context, string) (GroupSnapshot, error)
	ChangeGroup(context.Context, string, string, string, []string) (string, []ParticipantResult, error)
	PrivateInvite(context.Context, string, string, string, Invite, string) (string, error)
}

func (l *Live) Supports(kind string) bool { return kind != "event_update" && kind != "event_cancel" }
func (f *Fake) Supports(kind string) bool { return !f.Unsupported[kind] }
func (l *Live) GroupSnapshot(ctx context.Context, id string) (GroupSnapshot, error) {
	var g GroupSnapshot
	if !l.Connected() {
		return g, model.Unsupported("offline", "Reconnect WhatsApp to check the group.")
	}
	j, err := types.ParseJID(id)
	if err != nil {
		return g, err
	}
	info, err := l.Client.GetGroupInfo(ctx, j)
	if err != nil {
		return g, model.Unsupported("whatsapp_error", "Could not refresh group members.")
	}
	g = GroupSnapshot{ID: id, Name: info.Name, Roles: map[string]string{}}
	for _, p := range info.Participants {
		role := "member"
		if p.IsSuperAdmin {
			role = "superadmin"
		} else if p.IsAdmin {
			role = "admin"
		}
		g.Roles[l.resolve(ctx, p.JID, p.PhoneNumber).String()] = role
	}
	return g, nil
}
func (l *Live) ChangeGroup(ctx context.Context, kind, id, name string, addresses []string) (string, []ParticipantResult, error) {
	if !l.Connected() {
		return "", nil, model.Unsupported("offline", "Reconnect WhatsApp.")
	}
	js := make([]types.JID, 0, len(addresses))
	for _, addr := range addresses {
		j, e := types.ParseJID(addr)
		if e != nil {
			return "", nil, e
		}
		js = append(js, j)
	}
	var ps []types.GroupParticipant
	if kind == "group_create" {
		g, err := l.Client.CreateGroup(ctx, whatsmeow.ReqCreateGroup{Name: name, Participants: js})
		if err != nil {
			return "", nil, model.Unsupported("whatsapp_error", "WhatsApp could not create the group.")
		}
		id = g.JID.String()
		ps = g.Participants
	} else {
		j, e := types.ParseJID(id)
		if e != nil {
			return "", nil, e
		}
		action := whatsmeow.ParticipantChangeAdd
		if kind == "group_remove" {
			action = whatsmeow.ParticipantChangeRemove
		}
		ps, e = l.Client.UpdateGroupParticipants(ctx, j, js, action)
		if e != nil {
			return "", nil, model.Unsupported("whatsapp_error", "WhatsApp could not change group membership.")
		}
	}
	out := []ParticipantResult{}
	for _, p := range ps {
		r := ParticipantResult{Address: l.resolve(ctx, p.JID, p.PhoneNumber).String(), Status: "failed"}
		switch p.Error {
		case 0:
			r.Status = "added"
			if kind == "group_remove" {
				r.Status = "removed"
			}
		case 409:
			r.Status = "already_member"
		case 404:
			r.Status = "not_on_whatsapp"
			if kind == "group_remove" {
				r.Status = "not_member"
			}
		case 403:
			if p.AddRequest != nil && p.AddRequest.Code != "" {
				r.Status = "invite_required"
				r.Invite = &Invite{Code: p.AddRequest.Code, Expiry: p.AddRequest.Expiration}
			}
		}
		out = append(out, r)
	}
	return id, out, nil
}
func (l *Live) PrivateInvite(ctx context.Context, group, name, address string, inv Invite, id string) (string, error) {
	if !l.Connected() {
		return "", model.Unsupported("offline", "Reconnect WhatsApp.")
	}
	j, e := types.ParseJID(address)
	if e != nil {
		return "", e
	}
	msg := &waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{GroupJID: &group, GroupName: &name, InviteCode: &inv.Code, InviteExpiration: proto.Int64(inv.Expiry.Unix())}}
	r, e := l.Client.SendMessage(ctx, j, msg, whatsmeow.SendRequestExtra{ID: id})
	return r.ID, e
}
func (f *Fake) GroupSnapshot(ctx context.Context, id string) (GroupSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g, ok := f.Groups[id]
	if !ok || !f.Supports("group_info") {
		return g, model.Unsupported("unsupported_by_client", "Group membership is unavailable.")
	}
	cp := map[string]string{}
	for k, v := range g.Roles {
		cp[k] = v
	}
	g.Roles = cp
	return g, ctx.Err()
}
func (f *Fake) ChangeGroup(ctx context.Context, kind, id, name string, addresses []string) (string, []ParticipantResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if !f.Supports(kind) {
		return "", nil, model.Unsupported("unsupported_by_client", "Group changes are unavailable.")
	}
	if f.Groups == nil {
		f.Groups = map[string]GroupSnapshot{}
	}
	if kind == "group_create" {
		id = fmt.Sprintf("120363900%09d@g.us", len(f.Groups)+1)
		f.Groups[id] = GroupSnapshot{ID: id, Name: name, Roles: map[string]string{f.AccountJID: "superadmin"}}
	}
	g, ok := f.Groups[id]
	if !ok {
		return "", nil, model.ErrNotFound
	}
	out := []ParticipantResult{}
	for _, a := range addresses {
		r := ParticipantResult{Address: a, Status: "added"}
		switch {
		case kind == "group_remove":
			r.Status = "not_member"
			if g.Roles[a] != "" {
				delete(g.Roles, a)
				r.Status = "removed"
			}
		case g.Roles[a] != "":
			r.Status = "already_member"
		case f.InviteRequired[a]:
			r.Status = "invite_required"
			r.Invite = &Invite{Code: "synthetic-private-invite", Expiry: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)}
		default:
			g.Roles[a] = "member"
		}
		out = append(out, r)
	}
	f.Sent = append(f.Sent, model.Approval{Kind: kind, ChatJID: id, Text: name, SendInfo: model.SendInfo{Action: map[string]any{"members": append([]string(nil), addresses...)}}})
	return id, out, nil
}
func (f *Fake) PrivateInvite(ctx context.Context, group, name, address string, inv Invite, id string) (string, error) {
	return f.Send(ctx, model.Approval{Kind: "group_invite", ChatJID: address, MessageID: id, SendInfo: model.SendInfo{Action: map[string]any{"group": group}}})
}
