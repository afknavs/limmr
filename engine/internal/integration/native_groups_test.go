package integration_test

import (
	"context"
	"errors"
	"limmr/internal/model"
	"limmr/internal/wa"
	"testing"
)

const designClub = "120363000000000001@g.us"
const bookSwap = "120363000000000002@g.us"
const leoPhone = "15550102@s.whatsapp.net"
const ivyPhone = "15550103@s.whatsapp.net"

func nativeRig(t *testing.T) *rig {
	r := newRig(t)
	r.fake.AccountJID = syntheticOwner
	r.fake.Messages = r.m
	r.fake.InviteRequired = map[string]bool{ivyPhone: true}
	r.fake.NotOnWhatsApp = map[string]bool{"15550199@s.whatsapp.net": true}
	r.fake.Groups = map[string]wa.GroupSnapshot{designClub: {ID: designClub, Name: "Design Club", Roles: map[string]string{syntheticOwner: "admin", leoPhone: "member"}}, bookSwap: {ID: bookSwap, Name: "Book Swap", Roles: map[string]string{syntheticOwner: "member"}}}
	must(t, r.p.PutPerson(model.Person{ID: "sam", Name: "Sam Owner", JIDs: []string{syntheticOwner}}))
	maya := "15550101@s.whatsapp.net"
	must(t, r.m.PutChat(model.Chat{JID: maya, Name: "Maya Rao"}))
	must(t, r.p.PutPerson(model.Person{ID: "maya", Name: "Maya Rao", JIDs: []string{maya, chatA}}))
	for _, g := range r.fake.Groups {
		must(t, r.m.PutChat(model.Chat{JID: g.ID, Name: g.Name, IsGroup: true}))
		must(t, r.p.PutGroup(model.Group{JID: g.ID, Name: g.Name}))
	}
	for _, p := range []model.Person{{ID: "leo", Name: "Leo Park", JIDs: []string{leoPhone}}, {ID: "ivy", Name: "Ivy Chen", JIDs: []string{ivyPhone}}} {
		must(t, r.p.PutPerson(p))
		group := designClub
		if p.ID == "ivy" {
			group = bookSwap
			r.fake.Groups[bookSwap].Roles[ivyPhone] = "member"
		}
		must(t, r.p.PutMembership(model.Membership{Group: group, Person: p.ID}))
	}
	return r
}
func TestNativeGroupReview(t *testing.T) {
	r := nativeRig(t)
	ctx := context.Background()
	call := func(args map[string]any) model.Draft {
		v, e := r.call(t, "group", args)
		must(t, e)
		d := v.(model.Draft)
		if d.Lifecycle != "pending_approval" {
			t.Fatal("missing group review")
		}
		return d
	}
	d := call(map[string]any{"action": "create", "name": "Sketch club", "members": []string{"leo", "ivy"}})
	a, e := r.h.Decide(ctx, d.ID, true, nil, "")
	must(t, e)
	if len(a.MemberResults) != 2 || a.MemberResults[1].Status != "invite_required" || len(r.fake.Sent) != 1 {
		t.Fatal("wrong creation outcome")
	}
	group := a.Action["group"].(string)
	d = call(map[string]any{"action": "invite", "group": group, "member": "ivy"})
	if !d.FirstContact {
		t.Fatal("missing first contact")
	}
	_, e = r.h.Decide(ctx, d.ID, false, nil, "")
	must(t, e)
	d = call(map[string]any{"action": "add", "group": designClub, "members": []string{"leo"}})
	a, e = r.h.Decide(ctx, d.ID, true, nil, "")
	must(t, e)
	if a.MemberResults[0].Status != "already_member" {
		t.Fatal("missing participant conflict")
	}
	for _, mode := range []string{"not_admin", "registration", "duplicate", "is_owner", "superadmin", "unsupported", "no_invite"} {
		args := map[string]any{"action": "add", "group": designClub, "members": []string{"leo"}}
		switch mode {
		case "not_admin":
			args["group"] = bookSwap
		case "registration":
			args["members"] = []string{"leo", "+1 555 0199"}
		case "duplicate":
			args["members"] = []string{"leo", leoPhone}
		case "is_owner":
			args["members"] = []string{syntheticOwner}
		case "superadmin":
			args["action"] = "remove"
			r.fake.Groups[designClub].Roles[leoPhone] = "superadmin"
		case "unsupported":
			r.fake.Unsupported = map[string]bool{"group_add": true}
		case "no_invite":
			args = map[string]any{"action": "invite", "group": designClub, "member": "ivy"}
		}
		_, err := r.call(t, "group", args)
		var failure *model.NativeError
		if !errors.As(err, &failure) {
			t.Fatal("missing typed refusal", mode, err)
		}
	}
	if len(r.fake.Sent) != 2 {
		t.Fatal("refused group action executed")
	}
}
