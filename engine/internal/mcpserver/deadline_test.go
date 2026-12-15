package mcpserver

import (
	"testing"
	"time"
)

func TestToolBudget(t *testing.T) {
	for _, tc := range []struct {
		name string
		args Args
		want time.Duration
	}{
		{"send", Args{"text": "hello"}, 20 * time.Second},
		{"send", Args{"path": "example.pdf"}, 5 * time.Minute},
		{"send", Args{"draft_id": "draft"}, MediaTimeout},
		{"send_file", nil, MediaTimeout},
		{"send_draft", nil, MediaTimeout},
		{"notify_me", Args{"attachment_id": "id"}, MediaTimeout},
		{"notify_me", Args{"text": "hi"}, ToolTimeout},
		{"upload_attachment", Args{"file": "example"}, MediaTimeout},
		{"upload_attachment", Args{"upload_id": "id"}, ToolTimeout},
		{"download_media", nil, MediaTimeout},
		{"more", Args{"action": "notify_me", "args": map[string]any{"content_text": "notes"}}, MediaTimeout},
		{"send_status", nil, ToolTimeout},
		{"get_updates", Args{"wait_seconds": float64(25)}, 30 * time.Second},
		{"get_updates", Args{"wait_seconds": float64(1)}, ToolTimeout},
		{"get_updates", Args{"wait_seconds": float64(999)}, ToolTimeout},
	} {
		if got := toolBudget(tc.name, tc.args); got != tc.want {
			t.Errorf("%s: budget %v, want %v", tc.name, got, tc.want)
		}
	}
}
