package hub

import (
	"context"
	"limmr/internal/dbutil"
	"limmr/internal/model"
	"strings"
	"time"
	"unicode/utf8"
)

type backgroundKey struct{}

func WithBackground(ctx context.Context, background bool) context.Context {
	return context.WithValue(ctx, backgroundKey{}, background)
}
func Background(ctx context.Context, a model.Agent) bool {
	v, _ := ctx.Value(backgroundKey{}).(bool)
	return v || a.Name == "limmr-nightly"
}

// SendOptions carries the owner's quoted request, not a change to permissions.
type SendOptions struct {
	alreadySent        map[string]bool
	Action             map[string]any
	OwnerAuthorization string
	TaskID             string
	AllowRepeat        bool
	DraftOnly          bool
	OwnerInstruction   string
	QueueForApproval   bool
	AsDocument         bool
}

func sendOptions(options []SendOptions) (SendOptions, error) {
	var o SendOptions
	if len(options) > 0 {
		o = options[0]
	}
	if o.OwnerInstruction != "" && (strings.TrimSpace(o.OwnerInstruction) == "" || utf8.RuneCountInString(o.OwnerInstruction) > 500) {
		return o, model.ErrInvalid
	}
	return o, nil
}
func instructed(a model.Agent, d model.Draft) bool {
	if d.FirstContact {
		return d.OwnerAuthorization != nil && d.OwnerAuthorization.Accepted
	}
	return a.Preset == "own" && d.OwnerInstruction != ""
}
func parkForReview(ctx context.Context, a model.Agent, d model.Draft) bool {
	if d.FirstContact {
		return d.QueueForApproval || !instructed(a, d)
	}
	if d.QueueForApproval || d.Rule == "ask_in_limmr" {
		return true
	}
	if instructed(a, d) {
		return false
	}
	if a.Preset == "own" {
		return Background(ctx, a)
	}
	// Given agents retain the existing, stricter confirmation behavior.
	return Background(ctx, a) && d.Rule == "confirm" || a.Name == "limmr-nightly"
}

// SendPolicy uses canonical identifiers and only confirmed circles. Uncircled
// chats require confirmation.
func (s *Service) SendPolicy(chat string) (string, error) {
	xs, e := List[model.Circle](s.Repo, "circles")
	if e != nil {
		return "", e
	}
	aliases, e := s.Messages.Aliases()
	if e != nil {
		return "", e
	}
	canonical := func(j string) string {
		if p := aliases[j]; p != "" {
			return p
		}
		return j
	}
	rule, found := "free", false
	for _, c := range xs {
		if !c.Confirmed || c.Archived {
			continue
		}
		for _, j := range c.Chats {
			if canonical(j.ChatJID) != canonical(chat) {
				continue
			}
			found = true
			if c.SendRule == "never" {
				rule = "never"
			} else if c.SendRule == "ask_in_limmr" && rule != "never" {
				rule = "ask_in_limmr"
			} else if c.SendRule != "free" && rule != "never" && rule != "ask_in_limmr" {
				rule = "confirm"
			}
		}
	}
	if !found {
		return "confirm", nil
	}
	return rule, nil
}
func (s *Service) sendAgent(id, chat string) (model.Agent, string, error) {
	a, e := s.Agent(id)
	if e != nil || !a.Enabled || !a.Permissions.RequestSend {
		return a, "", model.ErrForbidden
	}
	cs, _, err := s.Visible(&a)
	if err != nil {
		return a, "", err
	}
	exists := false
	for _, c := range cs {
		if c.JID == chat {
			exists = true
		}
	}
	if !exists || !s.CanChat(&a, chat) {
		return a, "", model.ErrNotFound
	}
	rule, e := s.AgentSendPolicy(a, chat)
	if e != nil {
		return a, "", e
	}
	if rule == "never" {
		return a, "", model.ErrForbidden
	}
	return a, rule, nil
}
func (s *Service) DraftMessage(ctx context.Context, a model.Agent, chat, text, voice string, sendNow bool, options ...SendOptions) (model.Draft, error) {
	return s.DraftMessageVariations(ctx, a, chat, text, voice, sendNow, nil, options...)
}
func (s *Service) DraftMessageVariations(ctx context.Context, a model.Agent, chat, text, voice string, sendNow bool, variations []string, options ...SendOptions) (model.Draft, error) {
	if e := ValidateVariations(variations); e != nil {
		return model.Draft{}, e
	}
	return s.draftSend(ctx, a, "message", chat, text, voice, "", "", sendNow, variations, "", options...)
}
func (s *Service) DraftSend(ctx context.Context, a model.Agent, kind, chat, text, voice, reply, attachment string, sendNow bool, options ...SendOptions) (model.Draft, error) {
	return s.draftSend(ctx, a, kind, chat, text, voice, reply, attachment, sendNow, nil, "", options...)
}
func (s *Service) draftSend(ctx context.Context, a model.Agent, kind, chat, text, _, reply, attachment string, sendNow bool, variations []string, key string, options ...SendOptions) (result model.Draft, retErr error) {
	defer func() { result = s.present(result) }()
	done, err := s.beginOutbound()
	if err != nil {
		return model.Draft{}, err
	}
	defer done()
	o, e := sendOptions(options)
	if e != nil {
		return model.Draft{}, e
	}
	var resolveErr error
	chat, resolveErr = s.ResolveChat(chat)
	if resolveErr != nil {
		return model.Draft{}, resolveErr
	}
	if err := s.captureRepeatWindow(a.ID, &o); err != nil {
		return model.Draft{}, err
	}
	s.shared().mu.Lock()
	defer s.shared().mu.Unlock()
	if len([]rune(key)) > 128 {
		return model.Draft{}, model.ErrInvalid
	}
	if key != "" {
		current, err := s.Agent(a.ID)
		if err != nil || !current.Enabled || !current.Permissions.RequestSend {
			return model.Draft{}, model.ErrForbidden
		}
		if err := s.CheckAccess(current); err != nil {
			return model.Draft{}, err
		}
		current.RunChat = a.RunChat
		a = current
		if previous, e := s.keyedDraft(a.ID, key); e == nil {
			if !s.visibleSend(a, previous) {
				return model.Draft{}, model.ErrNotFound
			}
			if err := s.expireItem(&previous); err != nil {
				return model.Draft{}, err
			}
			return previous, nil
		} else if e != model.ErrNotFound {
			return model.Draft{}, e
		}
	}
	a, chat, rule, contact, e := s.sendRecipient(ctx, a, chat, kind, reply, o)
	if e != nil {
		return model.Draft{}, e
	}
	if !model.Contains([]string{"message", "file", "reaction", "poll", "event", "event_update", "event_cancel"}, kind) || len(text) > 65536 || kind == "message" && strings.TrimSpace(text) == "" || kind == "reaction" && reply == "" {
		return model.Draft{}, model.ErrInvalid
	}
	if reply != "" {
		var n int
		e = s.Messages.DB.QueryRow("SELECT count(*) FROM messages WHERE chat_jid=? AND id=?", chat, reply).Scan(&n)
		if e != nil {
			return model.Draft{}, e
		}
		if n != 1 {
			return model.Draft{}, model.ErrNotFound
		}
	}
	d := model.Draft{ID: dbutil.ID(), AgentID: a.ID, ChatJID: chat, FinalText: text, Rule: rule, NeedsConfirmation: rule != "free", CreatedAt: s.Now().UTC(), ExpiresAt: s.Now().UTC().Add(30 * time.Minute), State: "draft", Kind: kind, ReplyTo: reply}
	d.Action = o.Action
	if err := s.checkNative(d); err != nil {
		return model.Draft{}, err
	}
	if d.Kind == "event_update" || d.Kind == "event_cancel" {
		// The owner reviews a change to a specific event: carry what it is now,
		// so the card can say which event and show old → new.
		id, _ := d.Action["message_id"].(string)
		if before, _, err := s.Messages.StoredEvent(d.ChatJID, id); err == nil {
			action := map[string]any{}
			for k, v := range d.Action {
				action[k] = v
			}
			action["before"] = before
			d.Action = action
		}
	}
	d.DraftOnly = o.DraftOnly
	d.FirstContactInfo = contact
	if err := s.authorize(&d, o.OwnerAuthorization); err != nil {
		return model.Draft{}, err
	}
	// A bare number is eligible without a readable source group only through the
	// owner's own quoted digits or an accepted proof. A rejected token must not
	// make an otherwise ineligible number reachable, even as a review card.
	if d.FirstContact && d.FirstContactGroup == nil && o.OwnerAuthorization != "" &&
		(d.OwnerAuthorization == nil || !d.OwnerAuthorization.Accepted) &&
		(a.Preset != "own" || !quoteNamesContact(o.OwnerInstruction, d.FirstContactInfo)) {
		return model.Draft{}, model.ErrNotFound
	}
	if d.FirstContact && o.OwnerAuthorization != "" {
		if err := s.checkFirstContactLimit(); err != nil {
			return model.Draft{}, err
		}
	}
	d.FirstContactUnattended = d.FirstContact && (Background(ctx, a) || o.TaskID != "")
	if d.FirstContact {
		d.NextStep = "Reply access still follows your existing permissions."
	}
	d.TaskID = o.TaskID
	if d.TaskID != "" {
		if s.TaskSendValidate == nil {
			return model.Draft{}, model.ErrConflict
		}
		if err := s.TaskSendValidate(a, d.TaskID, chat); err != nil {
			return model.Draft{}, err
		}
	}
	d.AsDocument = o.AsDocument
	d.OwnerInstruction = o.OwnerInstruction
	if a.Preset != "own" {
		d.OwnerInstruction = ""
	}
	d.QueueForApproval = o.QueueForApproval
	d.NeedsConfirmation = rule != "free" && !instructed(a, d) || d.QueueForApproval || rule == "ask_in_limmr"
	d.Key = key
	d.Status = "queued"
	if rule == "confirm" && d.NeedsConfirmation && !o.DraftOnly {
		d.ApprovalID = d.ID
	}
	d.Variations = variations
	if kind == "file" {
		var at model.Attachment
		if e = s.Repo.Get("attachments", attachment, &at); e != nil {
			return d, e
		}
		d.Attachment = &at
	}
	d.PayloadSHA256 = payloadDigest(d)
	if previous, found, err := s.duplicate(d, o); err != nil || found {
		if found && d.OwnerAuthorization != nil {
			previous.OwnerAuthorization = d.OwnerAuthorization
		}
		return previous, err
	}
	if identity, ok := HandoffIdentity(ctx); ok {
		d.HandoffID = identity.HandoffID
		d.RunID = identity.RunID
		mode, err := s.handoffPolicy(ctx, d, false)
		if err != nil {
			return model.Draft{}, err
		}
		if mode == "park" {
			return s.parkDraft(d, "Handoff quiet hours or reply budget requires review.")
		}
	}
	if d.Kind == "event_update" || d.Kind == "event_cancel" {
		d.State = "pending"
		d.ApprovalID = d.ID
		d.NeedsConfirmation = true
		return d, s.Repo.Put("drafts", d.ID, d)
	}
	if o.DraftOnly {
		return d, s.Repo.Put("drafts", d.ID, d)
	}
	if parkForReview(ctx, a, d) {
		if d.FirstContact {
			return s.parkFirstContact(d)
		}
		return s.parkDraft(d, "Draft requires your review in Limmr.")
	}

	if e = s.Repo.Put("drafts", d.ID, d); e != nil {
		return d, e
	}
	if instructed(a, d) {
		via := "owner_instruction"
		if d.FirstContact {
			via = "owner_authorization"
		}
		return s.deliverDraft(ctx, d, via)
	}
	if sendNow && rule == "free" {
		return s.deliverDraft(ctx, d, "free")
	}
	return d, nil
}
func (s *Service) SendDraft(ctx context.Context, a model.Agent, id string, options ...SendOptions) (result model.Draft, retErr error) {
	defer func() { result = s.present(result) }()
	done, err := s.beginOutbound()
	if err != nil {
		return model.Draft{}, err
	}
	defer done()
	o, e := sendOptions(options)
	if e != nil {
		return model.Draft{}, e
	}
	if err := s.captureRepeatWindow(a.ID, &o); err != nil {
		return model.Draft{}, err
	}
	s.shared().mu.Lock()
	defer s.shared().mu.Unlock()
	if id == "" {
		return model.Draft{}, model.ErrInvalid
	}
	var d model.Draft
	if e := s.Repo.Get("drafts", id, &d); e != nil {
		return d, e
	}
	if d.AgentID != a.ID || a.RunChat != "" && d.ChatJID != a.RunChat {
		return model.Draft{}, model.ErrNotFound
	}
	if d.State == "draft" && d.DraftOnly && s.visibleSend(a, d) {
		d.PayloadSHA256 = payloadDigest(d)
		if previous, found, err := s.duplicate(d, o); found || err != nil {
			return previous, err
		}
	}
	if err := s.expireItem(&d); err != nil {
		return d, err
	}
	if d.FirstContact {
		if !s.canSeeContactDraft(a, d) {
			return model.Draft{}, model.ErrNotFound
		}
		if o.TaskID != "" && o.TaskID != d.TaskID {
			return d, model.ErrInvalid
		}
		if d.State != "draft" || !s.Now().Before(d.ExpiresAt) {
			return d, model.ErrConflict
		}
		if _, bound := HandoffIdentity(ctx); bound || a.RunChat != "" {
			return model.Draft{}, model.ErrForbidden
		}
		if err := s.authorize(&d, o.OwnerAuthorization); err != nil {
			return d, err
		}
		if err := s.recheckProof(&d); err != nil {
			return d, err
		}
		current, err := s.recheckFirstContact(ctx, d)
		if err != nil {
			return d, err
		}
		if o.OwnerInstruction != "" {
			d.OwnerInstruction = o.OwnerInstruction
		}
		d.FirstContactUnattended = d.FirstContactUnattended || Background(ctx, a) || d.TaskID != ""
		d.QueueForApproval = d.QueueForApproval || o.QueueForApproval
		d.Rule, err = s.firstContactRule(current, d.ChatJID, d.FirstContactInfo)
		if err != nil {
			return d, err
		}
		if parkForReview(ctx, current, d) {
			return s.parkFirstContact(d)
		}
		via := "owner_instruction"
		if d.FirstContact {
			via = "owner_authorization"
		}
		return s.deliverDraft(ctx, d, via)
	}
	current, rule, e := s.sendAgent(a.ID, d.ChatJID)
	if e != nil {
		return model.Draft{}, e
	}
	if o.TaskID != "" && o.TaskID != d.TaskID {
		return d, model.ErrInvalid
	}
	if d.TaskID != "" {
		if s.TaskSendValidate == nil {
			return d, model.ErrConflict
		}
		if err := s.TaskSendValidate(current, d.TaskID, d.ChatJID); err != nil {
			return d, err
		}
	}
	if d.State != "draft" || !s.Now().Before(d.ExpiresAt) {
		return d, model.ErrConflict
	}

	if err := s.authorize(&d, o.OwnerAuthorization); err != nil {
		return d, err
	}
	d.Rule = rule
	if current.Preset != "own" {
		d.OwnerInstruction = ""
	} else if o.OwnerInstruction != "" {
		d.OwnerInstruction = o.OwnerInstruction
	}
	d.QueueForApproval = d.QueueForApproval || o.QueueForApproval
	d.NeedsConfirmation = rule != "free" && !instructed(current, d) || d.QueueForApproval || rule == "ask_in_limmr"
	if mode, err := s.handoffPolicy(ctx, d, false); err != nil {
		return model.Draft{}, err
	} else if mode == "park" {
		return s.parkDraft(d, "Handoff quiet hours or reply budget requires review.")
	}
	if parkForReview(ctx, current, d) {
		return s.parkDraft(d, "Draft requires your review in Limmr.")
	}
	if instructed(current, d) {
		via := "owner_instruction"
		if d.FirstContact {
			via = "owner_authorization"
		}
		return s.deliverDraft(ctx, d, via)
	}

	if rule == "confirm" && s.Now().Sub(d.CreatedAt) < 2*time.Second {
		return d, model.ErrConflict
	}
	via := "free"
	if rule == "confirm" {
		via = "chat"
	}
	return s.deliverDraft(ctx, d, via)
}

// Caller holds mu. Persist the irreversible transition before invoking Messenger.
func (s *Service) deliverDraft(ctx context.Context, d model.Draft, via string) (model.Draft, error) {
	if err := s.checkNative(d); err != nil {
		return d, err
	}
	if s.Messenger == nil {
		return d, model.ErrConflict
	}
	if d.FirstContact {
		a, err := s.recheckFirstContact(ctx, d)
		if err != nil {
			return d, err
		}
		if via != "mac" {
			if err := s.recheckProof(&d); err != nil {
				return d, err
			}
		}
		if via != "mac" && (!instructed(a, d) || d.QueueForApproval) {
			return s.parkFirstContact(d)
		}
		if d.Kind != "message" && d.Kind != "file" || d.ReplyTo != "" {
			return d, model.ErrNotFound
		}
	}
	if mode, err := s.handoffPolicy(ctx, d, true); err != nil {
		return d, err
	} else if mode == "park" {
		return s.parkDraft(d, "Handoff quiet hours or reply budget requires review.")
	}
	d.PayloadSHA256 = payloadDigest(d)
	d.State = "sending"
	d.Status = "queued"
	if d.Attachment != nil {
		d.Upload = &model.UploadProgress{Phase: "ready", Total: d.Attachment.Size}
	}
	d.ConfirmedVia = via
	mutations := []Mutation{{Bucket: "drafts", ID: d.ID, Value: d}}
	if d.FirstContact {
		mutations = append(mutations, Mutation{Bucket: "first_contact_attempts", ID: d.ID, Value: map[string]any{"at_ns": s.Now().UnixNano()}})
	}
	if e := s.Repo.Apply(mutations...); e != nil {
		return d, e
	}
	reserved, e := s.prepareAuthor(d.AgentID, d.ChatJID)
	if e != nil {
		return d, e
	}
	if e = ctx.Err(); e != nil {
		return d, e
	}
	ctx = model.WithUploadProgress(ctx, func(p model.UploadProgress) error { d.Upload = &p; return s.Repo.Put("drafts", d.ID, d) })
	id, e := s.Messenger.Send(ctx, model.Approval{SendInfo: d.SendInfo, FirstContactInfo: d.FirstContactInfo, AsDocument: d.AsDocument, MessageID: reserved, ID: d.ID, AgentID: d.AgentID, ChatJID: d.ChatJID, Kind: d.Kind, Text: d.FinalText, Attachment: d.Attachment, ReplyTo: d.ReplyTo, State: "approved", CreatedAt: d.CreatedAt, ExpiresAt: d.ExpiresAt})
	if e == ErrSendQueued {
		d.State = "queued_peer"
		d.Status = "queued"
		d.MessageID = reserved
	} else if e == ErrSendUncertain {
		d.State = "uncertain"
		d.Status = "uncertain"
		d.MessageID = reserved
	} else if e != nil {
		d.State = "failed"
		d.Failure = deliveryFailure(e)
		d.Status = "failed"
	} else {
		d.State = "sent"
		d.MessageID = id
		d.Status = "sent"
		at := s.Now().UTC()
		d.SentAt = &at
	}
	updated := s.Now().UTC()
	d.UpdatedAt = &updated
	completed := []Mutation{{Bucket: "drafts", ID: d.ID, Value: d}}
	if d.SuggestionID != "" {
		var x model.Suggestion
		if err := s.Repo.Get("suggestions", d.SuggestionID, &x); err != nil {
			return d, err
		}
		x.State = d.State
		completed = append(completed, Mutation{Bucket: "suggestions", ID: x.ID, Value: x})
	}
	if e = s.Repo.Apply(completed...); e != nil {
		return d, e
	}
	if d.State == "sent" {
		if d.FirstContact {
			name := d.FirstContactPerson.Name
			at := s.Now().UTC()
			if err := s.Messages.PutChat(model.Chat{JID: d.ChatJID, Name: name, LastMessageTime: &at}); err != nil {
				return d, err
			}
		}
		if s.TaskSent != nil {
			if err := s.TaskSent(d); err != nil {
				return d, err
			}
		}
		if err := s.recordOutbound(context.Background(), d); err != nil {
			return d, err
		}
	}
	act := model.Activity{FirstContactInfo: d.FirstContactInfo, AgentID: d.AgentID, Tool: "send_draft", Kind: d.State, ChatJIDs: []string{d.ChatJID}, Count: 1, Note: d.FinalText, ConfirmedVia: via, OwnerInstruction: d.OwnerInstruction, QueueForApproval: d.QueueForApproval}
	act.Description = "sent by integration"
	if via == "mac" {
		act.Description = "sent by you from Limmr"
		if d.State != "sent" {
			act.Description = "send failed from Limmr"
		}
		act.DraftedBy = d.DraftedBy
		act.Edited = &d.Edited
		act.Variation = &d.Variation
	}
	if d.MessageID != "" {
		act.MessageIDs = []string{d.MessageID}
	}
	return d, s.recordUnlocked(act)
}
func (s *Service) Suggestions() ([]model.Suggestion, error) {
	xs, e := List[model.Suggestion](s.Repo, "suggestions")
	if e != nil {
		return nil, e
	}
	out := []model.Suggestion{}
	for _, x := range xs {
		if x.State == "pending" && s.Now().Before(x.ExpiresAt) {
			x, e = s.PresentSuggestion(x)
			if e != nil {
				return nil, e
			}
			out = append(out, x)
		}
	}
	sortSuggestions(out)
	return out, e
}
func (s *Service) DismissSuggestion(id string) error {
	s.shared().mu.Lock()
	defer s.shared().mu.Unlock()
	var x model.Suggestion
	if e := s.Repo.Get("suggestions", id, &x); e != nil {
		return e
	}
	if x.State != "pending" {
		return model.ErrConflict
	}
	x.State = "dismissed"
	mutations := []Mutation{{Bucket: "suggestions", ID: id, Value: x}}
	if x.DraftID != "" {
		var d model.Draft
		err := s.Repo.Get("drafts", x.DraftID, &d)
		if err != nil && err != model.ErrNotFound {
			return err
		}
		if err == nil && d.State == "suggested" {
			d.State = "denied"
			d.Status = "failed"
			mutations = append(mutations, Mutation{Bucket: "drafts", ID: d.ID, Value: d})
		}
	}
	if err := s.Repo.Apply(mutations...); err != nil {
		return err
	}
	if s.TaskSuggestionDone != nil {
		return s.TaskSuggestionDone(x)
	}
	return nil
}
func (s *Service) SendSuggestion(ctx context.Context, id string, text *string) (model.Draft, error) {
	return s.SendSuggestionOptions(ctx, id, SuggestionSend{Text: text})
}
func (s *Service) SendSuggestionOptions(ctx context.Context, id string, options SuggestionSend) (result model.Draft, retErr error) {
	defer func() { result = s.present(result) }()
	done, err := s.beginOutbound()
	if err != nil {
		return model.Draft{}, err
	}
	defer done()
	ctx = context.WithValue(ctx, ownerReviewKey{}, true)
	s.shared().mu.Lock()
	defer s.shared().mu.Unlock()
	var x model.Suggestion
	if e := s.Repo.Get("suggestions", id, &x); e != nil {
		return model.Draft{}, e
	}
	if (x.Kind != "reply" && x.Kind != "check_in" && x.Kind != "nudge") || x.ChatJID == "" || x.State != "pending" || !s.Now().Before(x.ExpiresAt) {
		return model.Draft{}, model.ErrConflict
	}
	var d model.Draft
	if x.DraftID != "" {
		if e := s.Repo.Get("drafts", x.DraftID, &d); e != nil {
			return d, e
		}
		if d.State != "suggested" {
			return d, model.ErrConflict
		}
	} else {
		d = model.Draft{ID: dbutil.ID(), AgentID: x.CreatedBy, ChatJID: x.ChatJID, FinalText: x.DraftText, CreatedAt: s.Now().UTC(), ExpiresAt: x.ExpiresAt, Kind: "message", SuggestionID: x.ID}
	}
	d.TaskID = x.TaskID
	a, rule, e := s.ownerSendAgent(d.AgentID, d.ChatJID)
	if e != nil {
		return model.Draft{}, e
	}
	if d.TaskID != "" {
		if s.TaskSendValidate == nil {
			return d, model.ErrConflict
		}
		if err := s.TaskSendValidate(a, d.TaskID, d.ChatJID); err != nil {
			return d, err
		}
	}
	x, e = s.PresentSuggestion(x)
	if e != nil {
		return d, e
	}
	index := 0
	if options.Variation != nil {
		index = *options.Variation
	}
	if index < 0 || index >= len(x.Variations) {
		return d, model.ErrInvalid
	}
	body := x.Variations[index]
	if options.Text != nil {
		body = *options.Text
	}
	d.Rule = rule
	d.NeedsConfirmation = rule == "confirm"
	d.Variation = index
	d.Edited = body != x.Variations[index]
	d.DraftedBy = a.Name
	d.FinalText = body
	if d.Kind == "message" && strings.TrimSpace(body) == "" || len(d.FinalText) > 65536 {
		return d, model.ErrInvalid
	}
	if s.Messenger == nil {
		return d, model.ErrConflict
	}
	if mode, err := s.handoffPolicy(ctx, d, false); err != nil {
		return d, err
	} else if mode == "park" {
		return d, model.ErrConflict
	}
	// Consume suggestion first; a crash must never enable a duplicate delivery.
	x.State = "sending"
	if e = s.Repo.Put("suggestions", x.ID, x); e != nil {
		return d, e
	}
	d, e = s.deliverDraft(ctx, d, "mac")
	if e != nil {
		return d, e
	}
	x.State = d.State
	return d, s.Repo.Put("suggestions", x.ID, x)
}

func (s *Service) circleForChat(chat string) string {
	cs, e := List[model.Circle](s.Repo, "circles")
	if e != nil {
		return ""
	}
	for _, c := range cs {
		if !c.Confirmed || c.Archived {
			continue
		}
		for _, j := range c.Chats {
			if j.ChatJID == chat {
				return c.ID
			}
		}
	}
	return ""
}
