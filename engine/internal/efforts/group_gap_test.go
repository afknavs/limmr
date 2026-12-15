package efforts

import (
	"testing"
	"time"

	"limmr/internal/model"
	"limmr/internal/testkit"
)

func TestOldGroupContinuity(t *testing.T) {
	const day = 24 * time.Hour
	for _, tc := range []struct {
		name             string
		gap              time.Duration
		chat, file, link string
		want             int
	}{
		{"same words in a new group", 14*day + time.Second, "other@g.us", "", "", 2},
		{"boundary", 14 * day, "other@g.us", "", "", 1},
		{"same group", 40 * day, testkit.Group, "", "", 1},
		{"direct followup", 40 * day, testkit.Phone, "", "", 1},
		{"shared file", 40 * day, "other@g.us", "Estuary-Survey.xlsx", "", 1},
		{"shared link", 40 * day, "other@g.us", "", "https://example.org/estuary", 1},
		{"different file", 40 * day, "other@g.us", "Estuary-Survey.xlsx", "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := model.Message{ID: "a", ChatJID: testkit.Group, Sender: testkit.Phone, Timestamp: testkit.Epoch, Content: "Please review the estuary survey measurements " + tc.link}
			if tc.file != "" {
				m.MediaType, m.Filename = "document", tc.file
			}
			next := m
			next.ID, next.ChatJID, next.Timestamp = "b", tc.chat, m.Timestamp.Add(tc.gap)
			if tc.name == "different file" {
				next.Filename = "Estuary-Survey-v2.xlsx"
			}
			ms := []model.Message{m, next}
			g := newGrouper()
			g.add(ms[:1])
			g.add(ms[1:])
			for name, cs := range map[string][]*cluster{
				"cold":         group(ms),
				"incremental":  g.cs,
				"consolidated": dedupeClusters(append(group(ms[:1]), group(ms[1:])...)),
			} {
				if len(cs) != tc.want {
					t.Errorf("%s got %d clusters, want %d", name, len(cs), tc.want)
				}
			}
		})
	}
}
