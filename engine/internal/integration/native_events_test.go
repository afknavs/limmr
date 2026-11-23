package integration_test

import (
	"context"
	"limmr/internal/model"
	"testing"
)

func TestNativeEventResponsesAndEdits(t *testing.T) {
	r := nativeRig(t)
	ev := map[string]any{"title": "Meetup", "start": "2026-11-28T18:00:00+05:30", "timezone": "Asia/Kolkata", "location": "Atrium"}
	v, err := r.call(t, "send", map[string]any{"recipient": designClub, "event": ev, "owner_instruction": "Schedule the meetup."})
	must(t, err)
	d := v.(model.Draft)
	id := d.MessageID
	must(t, r.fake.InjectRSVP(designClub, id, leoPhone, "Leo Park", "going", epoch))
	v, err = r.call(t, "get", map[string]any{"id": id})
	must(t, err)
	m := v.(model.Message)
	if m.TimezoneSource != "limmr" || m.Timezone != "Asia/Kolkata" || len(m.RSVPs["going"]) != 1 {
		t.Fatal("event readback")
	}
	for _, kind := range []string{"event_update", "event_cancel"} {
		obj := map[string]any{"message_id": id}
		if kind == "event_update" {
			obj["title"] = "New title"
		}
		v, err = r.call(t, "send", map[string]any{"recipient": designClub, kind: obj, "owner_instruction": "Make the change."})
		must(t, err)
		d = v.(model.Draft)
		if d.Lifecycle != "pending_approval" {
			t.Fatal("edit skipped review")
		}
		_, err = r.h.Decide(context.Background(), d.ID, true, nil, "")
		must(t, err)
	}
	v, err = r.call(t, "get", map[string]any{"id": id})
	must(t, err)
	m = v.(model.Message)
	if !m.Canceled || m.Title != "New title" {
		t.Fatal("missing approved edit")
	}
}
