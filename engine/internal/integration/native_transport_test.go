package integration_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var updateNative = flag.Bool("update", false, "write synthetic WhatsApp-native handler fixtures")

func TestNativeHTTPContract(t *testing.T) {
	r := nativeRig(t)
	ctx, session, _ := sdkSession(t, r)
	api := func(method, path string, body any) map[string]any {
		t.Helper()
		w := r.request(t, method, path, r.api.ControlToken, body, nil)
		status(t, w, 200)
		var out map[string]any
		must(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	call := func(tool string, args map[string]any, rejected bool) map[string]any {
		t.Helper()
		v, e := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		must(t, e)
		if v.IsError != rejected {
			t.Fatalf("unexpected error state for %s", tool)
		}
		data, ok := v.StructuredContent.(map[string]any)
		if !ok {
			t.Fatal("missing structured result", tool)
		}
		return data["data"].(map[string]any)
	}
	fixtures := map[string]map[string]any{}
	card := func(name string, d map[string]any) string {
		t.Helper()
		id := d["draft_id"].(string)
		if d["lifecycle"] != "pending_approval" {
			t.Fatal("missing review", name)
		}
		fixtures["approval_"+name] = api("GET", "/v1/approvals/"+id, nil)
		return id
	}
	decide := func(id, action string) map[string]any {
		return api("POST", "/v1/approvals/"+id+"/"+action, map[string]any{})
	}
	fixtures["group_members"] = api("GET", "/v1/groups/"+designClub+"/members", nil)
	d := call("group", map[string]any{"action": "create", "name": "Sketch Club", "members": []string{"leo", "ivy"}}, false)
	a := decide(card("group_create", d), "approve")
	if a["member_results"].([]any)[1].(map[string]any)["status"] != "invite_required" {
		t.Fatal("missing invite result")
	}
	created := a["action"].(map[string]any)["group"]
	d = call("group", map[string]any{"action": "invite", "group": created, "member": "ivy"}, false)
	decide(card("group_invite", d), "deny")
	d = call("group", map[string]any{"action": "add", "group": designClub, "members": []string{"leo"}}, false)
	a = decide(card("group_add", d), "approve")
	if a["member_results"].([]any)[0].(map[string]any)["status"] != "already_member" {
		t.Fatal("lost member status")
	}
	failed := call("group", map[string]any{"action": "add", "group": bookSwap, "members": []string{"leo"}}, true)
	if failed["code"] != "not_admin" {
		t.Fatal("missing admin check")
	}
	poll := map[string]any{"recipient": designClub, "poll": map[string]any{"question": "Which day?", "options": []string{"Friday", "Saturday"}, "multiple": true}, "queue_for_approval": true}
	d = call("send", poll, false)
	dup := call("send", poll, false)
	if dup["deduplicated"] != true || dup["draft_id"] != d["draft_id"] {
		t.Fatal("duplicate queued")
	}
	fixtures["outbox"] = api("GET", "/v1/outbox?lifecycle=pending_approval", nil)
	fixtures["outbox_counts"] = api("GET", "/v1/outbox/counts", nil)
	a = decide(card("poll", d), "approve")
	id := a["message_id"].(string)
	must(t, r.fake.InjectPollVote(designClub, id, leoPhone, "Leo Park", []string{"Friday"}, epoch))
	read := call("get", map[string]any{"id": id, "chat": designClub}, false)
	if read["total_voters"] != float64(1) {
		t.Fatal("vote missing")
	}
	fixtures["poll_read"] = read
	d = call("send", map[string]any{"recipient": designClub, "event": map[string]any{"title": "Meetup", "start": "2026-11-28T18:00:00+05:30", "timezone": "Asia/Kolkata"}, "queue_for_approval": true}, false)
	a = decide(card("event", d), "approve")
	id = a["message_id"].(string)
	must(t, r.fake.InjectRSVP(designClub, id, leoPhone, "Leo Park", "going", epoch))
	fixtures["event_read"] = call("get", map[string]any{"id": id}, false)
	d = call("send", map[string]any{"recipient": designClub, "event_cancel": map[string]any{"message_id": id}}, false)
	decide(card("event_cancel", d), "approve")
	if call("get", map[string]any{"id": id}, false)["canceled"] != true {
		t.Fatal("event still active")
	}
	for _, state := range []string{"canceled", "expired"} {
		d = call("send", map[string]any{"recipient": designClub, "text": state, "queue_for_approval": true}, false)
		id = d["draft_id"].(string)
		if state == "canceled" {
			call("send", map[string]any{"cancel": id}, false)
		} else {
			r.h.Now = func() time.Time { return epoch.Add(time.Hour) }
		}
		if call("send_status", map[string]any{"approval_id": id}, false)["lifecycle"] != state {
			t.Fatal("wrong lifecycle", state)
		}
	}
	r.h.Now = func() time.Time { return epoch }
	token, _ := signProof(t, r, leoPhone, "Meet at six.", nil, false)
	fixtures["optins"] = api("GET", "/v1/first-contact/optins", nil)
	n := len(r.fake.Sent)
	args := map[string]any{"recipient": "leo", "text": "Meet at six.", "owner_authorization": token}
	d = call("send", args, false)
	if d["confirmed_via"] != "owner_authorization" || len(r.fake.Sent) != n+1 {
		t.Fatal("verified first contact failed")
	}
	fixtures["draft_first_contact_authorized"] = d
	// Reuse the consumed nonce for another first contact. Its signature passes and replay wins over recipient mismatch.
	args["recipient"] = "ivy"
	d = call("send", args, false)
	if d["lifecycle"] != "pending_approval" || d["owner_authorization"].(map[string]any)["reason"] != "replayed" || len(r.fake.Sent) != n+1 {
		t.Fatal("replayed authorization")
	}
	dir := filepath.Join("..", "api", "testdata", "wa_native")
	if *updateNative {
		must(t, os.MkdirAll(dir, 0755))
	}
	for name, v := range fixtures {
		path := filepath.Join(dir, name+".json")
		b, e := json.MarshalIndent(v, "", "  ")
		must(t, e)
		if bytes.Contains(b, []byte(token)) || bytes.Contains(b, []byte("synthetic-private-invite")) {
			t.Fatal("private material in fixture", name)
		}
		if *updateNative {
			must(t, os.WriteFile(path, append(b, '\n'), 0644))
		}
		stored, e := os.ReadFile(path)
		must(t, e)
		var want map[string]any
		must(t, json.Unmarshal(stored, &want))
		for k := range want {
			if _, ok := v[k]; !ok {
				t.Fatal(name, "missing response field", k)
			}
		}
		for k := range v {
			if _, ok := want[k]; !ok {
				t.Fatal(name, "new response field", k)
			}
		}
	}
}
