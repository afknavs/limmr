package mcpserver

import (
	"context"
	"limmr/internal/model"
)

func (s *Service) nativeSend(ctx context.Context, a model.Agent, args Args, act *model.Activity, kind string, obj map[string]any) (any, error) {
	for k := range args {
		if !model.Contains([]string{kind, "recipient", "key", "owner_instruction", "queue_for_approval", "allow_repeat", "task_id", "draft_only", "owner_authorization"}, k) {
			return nil, model.ErrInvalid
		}
	}
	o := sendOptions(args)
	if kind == "poll" && obj["multiple"] == nil {
		obj["multiple"] = false
	}
	o.Action = obj
	summary, _ := obj["question"].(string)
	if kind != "poll" {
		summary, _ = obj["title"].(string)
		if summary == "" {
			summary = kind
		}
	}
	d, e := s.Hub.DraftSendKey(ctx, a, kind, args.str("recipient"), summary, "", "", "", args.str("key"), o)
	act.Kind = "send_requested"
	act.ChatJIDs = []string{d.ChatJID}
	act.Count = 1
	return d, e
}
