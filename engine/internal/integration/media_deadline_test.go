package integration_test

import (
	"context"
	"testing"
	"time"

	"limmr/internal/mcpserver"
	"limmr/internal/model"
)

type mediaProbe struct {
	budgets    []time.Duration
	onDownload func()
}

func (p *mediaProbe) record(ctx context.Context) {
	deadline, _ := ctx.Deadline()
	p.budgets = append(p.budgets, time.Until(deadline))
}
func (p *mediaProbe) Send(ctx context.Context, a model.Approval) (string, error) {
	p.record(ctx)
	return a.MessageID, nil
}
func (p *mediaProbe) Download(ctx context.Context, _, _ string) (string, error) {
	p.record(ctx)
	if p.onDownload != nil {
		p.onDownload()
	}
	return "synthetic-media", nil
}

func TestMediaDeadlineAtBridge(t *testing.T) {
	r := newRig(t)
	n1Circle(t, r, chatA, "free", false)
	p := &mediaProbe{}
	r.h.Messenger, r.mc.Downloader = p, p
	download := mcpserver.Args{"chat_jid": chatA, "message_id": firstMessage(t, r, chatA).ID}
	_, err := r.mc.Call(context.Background(), r.a.ID, "download_media", download)
	must(t, err)
	file := map[string]any{"recipient": chatA, "content_text": "Synthetic notes", "filename": "notes.txt", "key": "one-file"}
	for range 2 {
		_, err = r.call(t, "send", file)
		must(t, err)
	}
	if len(p.budgets) != 2 {
		t.Fatalf("want one download and one file delivery, got %d calls", len(p.budgets))
	}
	for _, d := range p.budgets {
		if d <= mcpserver.ToolTimeout || d > mcpserver.MediaTimeout {
			t.Fatalf("unexpected transfer budget %v", d)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = r.mc.Call(ctx, r.a.ID, "download_media", download)
	must(t, err)
	if d := p.budgets[2]; d <= 0 || d > 10*time.Second {
		t.Fatalf("caller deadline lost: %v", d)
	}
}

func TestDownloadRechecksAccessAfterTransfer(t *testing.T) {
	r := newRig(t)
	p := &mediaProbe{}
	r.mc.Downloader = p
	p.onDownload = func() {
		a := r.a
		a.Permissions.DownloadMedia = false
		if err := r.h.UpdateAgent(a); err != nil {
			t.Error(err)
		}
	}
	out, err := r.call(t, "download_media", map[string]any{"chat_jid": chatA, "message_id": firstMessage(t, r, chatA).ID})
	if len(p.budgets) != 1 || err == nil || out != nil {
		t.Fatal("expected access revocation during the transfer to suppress the result")
	}
}
