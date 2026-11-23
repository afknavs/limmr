package integration_test

import (
	"context"
	"limmr/internal/model"
	"testing"
	"time"
)

func TestNativePollVotes(t *testing.T) {
	for _, available := range []bool{true, false} {
		r := nativeRig(t)
		r.fake.Unsupported = map[string]bool{"poll_votes": !available}
		v, err := r.call(t, "send", map[string]any{"recipient": designClub, "poll": map[string]any{"question": "Which day?", "options": []string{"Friday", "Saturday"}, "multiple": true}, "queue_for_approval": true})
		must(t, err)
		ap, err := r.h.Decide(context.Background(), v.(model.Draft).ID, true, nil, "")
		must(t, err)
		if ap.State != "sent" {
			t.Fatal("poll not sent")
		}
		for i, options := range [][]string{{"Friday"}, {"Saturday"}, {"Friday", "Saturday"}} {
			voter := leoPhone
			if i == 2 {
				voter = ivyPhone
			}
			must(t, r.fake.InjectPollVote(designClub, ap.MessageID, voter, "Fixture member", options, epoch.Add(time.Duration(i)*time.Second)))
		}
		v, err = r.call(t, "get", map[string]any{"id": ap.MessageID, "chat": designClub})
		must(t, err)
		m := v.(model.Message)
		if m.Type != "poll" || m.SelectableCount != 0 || m.VotersAvailable != available {
			t.Fatal("poll projection")
		}
		if available {
			if *m.TotalVoters != 2 || *m.Options[0].Votes != 1 || *m.Options[1].Votes != 2 {
				t.Fatal("latest vote aggregation")
			}
		} else if m.TotalVoters != nil || m.Options[0].Votes != nil {
			t.Fatal("invented count")
		}
	}
}
