package integration_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"limmr/internal/hub"
	"limmr/internal/model"
)

func TestNativePayloadBoundaries(t *testing.T) {
	r := nativeRig(t)
	ctx := context.Background()
	base := map[string]any{"title": "Sketches", "start": "2026-11-27T12:00:00Z", "timezone": "Asia/Kolkata"}
	for _, test := range []struct {
		k   string
		val any
	}{{"title", " "}, {"title", strings.Repeat("界", 256)}, {"start", "12:00"}, {"end", "2026-11-27T12:00:00Z"}, {"timezone", "Mars/Club"}, {"link", "http://example.invalid"}, {"link", "https://"}, {"link", "https://example.invalid/" + strings.Repeat("a", 501)}, {"description", strings.Repeat("a", 2049)}, {"location", strings.Repeat("a", 256)}} {
		ev := map[string]any{}
		for k, v := range base {
			ev[k] = v
		}
		ev[test.k] = test.val
		if _, e := r.call(t, "send", map[string]any{"recipient": designClub, "event": ev}); e == nil {
			t.Fatal("invalid event field", test.k)
		}
	}
	for _, q := range []map[string]any{{"question": "", "options": []string{"a", "b"}}, {"question": strings.Repeat("a", 256), "options": []string{"a", "b"}}, {"question": "Day?", "options": []string{"a"}}, {"question": "Day?", "options": []string{"a", "a"}}, {"question": "Day?", "options": []string{"a", strings.Repeat("界", 101)}}, {"question": "Day?", "options": make([]string, 13)}} {
		if _, err := r.call(t, "send", map[string]any{"recipient": designClub, "poll": q}); err == nil {
			t.Fatal("invalid poll")
		}
	}
	ds, err := hub.List[model.Draft](r.h.Repo, "drafts")
	must(t, err)
	if len(ds) != 0 || len(r.fake.Sent) != 0 {
		t.Fatal("invalid payload persisted")
	}
	v, err := r.call(t, "send", map[string]any{"recipient": designClub, "event": base, "owner_instruction": "Schedule this."})
	must(t, err)
	id := v.(model.Draft).MessageID
	r.fake.Unsupported = map[string]bool{"event_cancel": true}
	edit := map[string]any{"recipient": designClub, "event_cancel": map[string]any{"message_id": id}}
	_, err = r.call(t, "send", edit)
	var unsupported *model.NativeError
	if !errors.As(err, &unsupported) || unsupported.Code != "event_edit_unsupported" {
		t.Fatal("unsupported edit lost reason")
	}
	_, err = r.m.DB.Exec("UPDATE messages SET is_from_me=0 WHERE chat_jid=? AND id=?", designClub, id)
	must(t, err)
	_, err = r.call(t, "send", edit)
	if !errors.As(err, &unsupported) || unsupported.Code != "not_creator" {
		t.Fatal("non-creator edit")
	}
	d, err := r.h.RequestGroup(ctx, r.a, "group_add", designClub, "", "", "", []string{"leo"})
	must(t, err)
	r.fake.Groups[designClub].Roles[syntheticOwner] = "member"
	_, err = r.h.Decide(ctx, d.ID, true, nil, "")
	if !errors.As(err, &unsupported) || unsupported.Code != "not_admin" || len(r.fake.Sent) != 1 {
		t.Fatal("lost admin role allowed a change")
	}
}
func TestNativeRepeatWindowAndOwnership(t *testing.T) {
	r := nativeRig(t)
	ctx := context.Background()
	now := epoch
	r.h.Now = func() time.Time { return now }
	send := func(repeat bool) model.Draft {
		v, e := r.call(t, "send", map[string]any{"recipient": chatA, "text": "Friday", "owner_instruction": "Send Friday.", "allow_repeat": repeat})
		must(t, e)
		return v.(model.Draft)
	}
	first := send(false)
	if send(false).ID != first.ID {
		t.Fatal("missed repeat")
	}
	second := send(true)
	if second.ID == first.ID || len(r.fake.Sent) != 2 {
		t.Fatal("explicit repeat suppressed")
	}
	now = now.Add(10 * time.Minute)
	if send(false).Deduplicated || len(r.fake.Sent) != 3 {
		t.Fatal("window failed to close")
	}
	saved, e := r.h.DraftSendKey(ctx, r.a, "message", chatA, "saved", "", "", "", "", hub.SendOptions{DraftOnly: true})
	must(t, e)
	other, _, e := r.h.CreateAgent("Other assistant", "custom", "local")
	must(t, e)
	if _, e = r.h.CancelSend(&other, saved.ID); e != model.ErrNotFound {
		t.Fatal("cross-agent cancel")
	}
	if _, e = r.h.CancelSend(nil, first.ID); !errors.Is(e, model.ErrConflict) {
		t.Fatal("canceled acknowledged delivery")
	}
	d, e := r.h.CancelSend(nil, saved.ID)
	must(t, e)
	if d.Lifecycle != "canceled" {
		t.Fatal("owner cancel")
	}
}
func TestNativeInfoFallbackAndInviteExpiry(t *testing.T) {
	r := nativeRig(t)
	ctx := context.Background()
	r.fake.Unsupported = map[string]bool{"group_info": true}
	g, e := r.h.GroupMembers(ctx, &r.a, designClub)
	must(t, e)
	if g.Source != "stored" || g.MemberCount != 1 {
		t.Fatal("stored group fallback")
	}
	r.fake.Unsupported = nil
	d, e := r.h.RequestGroup(ctx, r.a, "group_add", designClub, "", "", "", []string{"ivy"})
	must(t, e)
	a, e := r.h.Decide(ctx, d.ID, true, nil, "")
	must(t, e)
	if a.MemberResults[0].Status != "invite_required" {
		t.Fatal("no privacy result")
	}
	d, e = r.h.RequestGroup(ctx, r.a, "group_invite", designClub, "", "", "", []string{"ivy"})
	must(t, e)
	if !d.FirstContact {
		t.Fatal("invite lost its DM boundary")
	}
	_, e = r.h.CancelSend(nil, d.ID)
	must(t, e)
	r.h.Now = func() time.Time { return epoch.Add(7 * 24 * time.Hour) }
	_, e = r.h.RequestGroup(ctx, r.a, "group_invite", designClub, "", "", "", []string{"ivy"})
	var unsupported *model.NativeError
	if !errors.As(e, &unsupported) || unsupported.Code != "invite_expired" || len(r.fake.Sent) != 1 {
		t.Fatal("stale invite")
	}
}

func TestNativeGroupRemovalAndApprovedInvite(t *testing.T) {
	r := nativeRig(t)
	ctx := context.Background()
	change := func(kind string, members ...string) model.Approval {
		t.Helper()
		d, err := r.h.RequestGroup(ctx, r.a, "group_"+kind, designClub, "", "", "", members)
		must(t, err)
		a, err := r.h.Decide(ctx, d.ID, true, nil, "")
		must(t, err)
		return a
	}
	if got := change("remove", "leo"); got.MemberResults[0].Status != "removed" {
		t.Fatal("remove result")
	}
	got := change("add", "ivy")
	if got.MemberResults[0].Status != "invite_required" || len(r.fake.Sent) != 2 {
		t.Fatal("unexpected automatic invite")
	}
	got = change("invite", "ivy")
	if got.Lifecycle != "sent" || !got.FirstContact || len(r.fake.Sent) != 3 || r.fake.Sent[2].Kind != "group_invite" || r.fake.Sent[2].ChatJID != ivyPhone {
		t.Fatal("private invite delivery")
	}
	_, err := r.h.RequestGroup(ctx, r.a, "group_invite", designClub, "", "", "", []string{"ivy"})
	var noInvite *model.NativeError
	if !errors.As(err, &noInvite) || noInvite.Code != "no_invite" {
		t.Fatal("invite code reused")
	}
}
func TestNativeGroupInputLimits(t *testing.T) {
	r := nativeRig(t)
	for _, tc := range []struct {
		kind, id, name string
		members        []string
	}{{"group_create", "", strings.Repeat("a", 101), []string{"leo"}}, {"group_create", "", "Club", nil}, {"group_create", "", "Club", make([]string, 51)}, {"group_add", designClub, "", make([]string, 21)}, {"group_remove", designClub, "", []string{"everyone"}}, {"group_add", designClub, "", []string{"*"}}} {
		_, err := r.h.RequestGroup(context.Background(), r.a, tc.kind, tc.id, tc.name, "", "", tc.members)
		if err == nil {
			t.Fatal("invalid group request accepted", tc.kind)
		}
	}
	ds, err := hub.List[model.Draft](r.h.Repo, "drafts")
	must(t, err)
	if len(ds) != 0 || len(r.fake.Sent) != 0 {
		t.Fatal("group validation created work")
	}
}
