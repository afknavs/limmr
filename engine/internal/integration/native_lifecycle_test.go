package integration_test

import (
	"context"
	"limmr/internal/model"
	"testing"
	"time"
)

func TestNativeLifecycle(t *testing.T) {
	for _, mode := range []string{"cancel", "expire", "approve"} {
		t.Run(mode, func(t *testing.T) {
			r := newRig(t)
			args := map[string]any{"recipient": chatA, "text": "Friday meeting", "queue_for_approval": true}
			result, err := r.call(t, "send", args)
			must(t, err)
			d := result.(model.Draft)
			if d.Lifecycle != "pending_approval" || d.Approval == nil || d.Approval.ID != d.ID {
				t.Fatal("missing review locator")
			}
			args["allow_repeat"] = true
			result, err = r.call(t, "send", args)
			must(t, err)
			if dup := result.(model.Draft); dup.ID != d.ID || !dup.Deduplicated {
				t.Fatal("duplicate pending request")
			}
			retryStatus, err := r.h.SendStatus(r.a, "", d.ID, "")
			must(t, err)
			if !retryStatus.Deduplicated {
				t.Fatal("retry missing from status")
			}
			switch mode {
			case "cancel":
				for i := 0; i < 2; i++ {
					result, err = r.call(t, "send", map[string]any{"cancel": d.ID})
					must(t, err)
					if result.(model.Draft).Lifecycle != "canceled" {
						t.Fatal("cancel")
					}
				}
			case "expire":
				r.h.Now = func() time.Time { return d.ExpiresAt }
				result, err = r.call(t, "send_status", map[string]any{"approval_id": d.ID})
				must(t, err)
				if result.(model.Draft).Lifecycle != "expired" {
					t.Fatal("expiry")
				}
			case "approve":
				_, err := r.h.Decide(context.Background(), d.ID, true, nil, "")
				must(t, err)
				delete(args, "allow_repeat")
				result, err = r.call(t, "send", args)
				must(t, err)
				if !result.(model.Draft).Deduplicated || len(r.fake.Sent) != 1 {
					t.Fatal("sent retry")
				}
				return
			}
			status(t, r.request(t, "POST", "/v1/approvals/"+d.ID+"/approve", r.api.ControlToken, map[string]any{}, nil), 409)
			if len(r.fake.Sent) != 0 {
				t.Fatal("terminal draft delivered")
			}
		})
	}
}
