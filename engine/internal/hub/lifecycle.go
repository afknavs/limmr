package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"limmr/internal/dbutil"
	"limmr/internal/model"
)

// Lifecycle interprets legacy records as well as the additive draft-only flag.
func Lifecycle(d model.Draft, now time.Time) string {
	switch d.State {
	case "pending", "suggested":
	case "draft":
		if d.DraftOnly || !d.NeedsConfirmation {
			return "draft"
		}
	case "approved", "edited", "queued_peer", "sending":
		return "sending"
	default:
		return d.State
	}
	if !d.ExpiresAt.IsZero() && !now.Before(d.ExpiresAt) {
		return "expired"
	}
	return "pending_approval"
}

func (s *Service) present(d model.Draft) model.Draft {
	d.Lifecycle = Lifecycle(d, s.Now())
	d.Approval = nil
	if d.Lifecycle == "pending_approval" {
		d.ApprovalID = d.ID
		d.Approval = &model.ApprovalLocator{ID: d.ID, URL: "limmr://approvals/" + d.ID, Where: "Limmr → Approvals (menu bar badge shows the count)", ExpiresAt: d.ExpiresAt}
	}
	if d.Lifecycle == "failed" && d.Failure == nil {
		d.Failure = &model.SendFailure{Code: "whatsapp_error", Message: "Delivery failed. Review the request in Limmr."}
	}
	return d
}

func draftApproval(d model.Draft) model.Approval {
	return model.Approval{SendInfo: d.SendInfo, FirstContactInfo: d.FirstContactInfo, ID: d.ID, AgentID: d.AgentID, ChatJID: d.ChatJID, Kind: d.Kind, Text: d.FinalText, Attachment: d.Attachment, AsDocument: d.AsDocument, ReplyTo: d.ReplyTo, State: d.State, Status: d.Status, CreatedAt: d.CreatedAt, ExpiresAt: d.ExpiresAt, SentAt: d.SentAt, MessageID: d.MessageID, Edited: d.Edited, Upload: d.Upload}
}

func payloadDigest(d model.Draft) string {
	attachment := ""
	if d.Attachment != nil {
		attachment = d.Attachment.ID
	}
	b, _ := json.Marshal(map[string]any{"text": d.FinalText, "reply_to": d.ReplyTo, "attachment_id": attachment, "as_document": d.AsDocument, "action": d.Action})
	return dbutil.Digest(string(b))
}

// Only acknowledgements already visible when a repeat was requested may be skipped.
func (s *Service) captureRepeatWindow(agent string, o *SendOptions) error {
	if !o.AllowRepeat {
		return nil
	}
	rows, err := s.Repo.DB.Query(`SELECT id FROM objects WHERE bucket='drafts' AND json_extract(data,'$.agent_id')=? AND json_extract(data,'$.state')='sent' AND julianday(json_extract(data,'$.sent_at'))>=julianday(?)`, agent, s.Now().Add(-10*time.Minute).UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	defer rows.Close()
	o.alreadySent = map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		o.alreadySent[id] = true
	}
	return rows.Err()
}
func (s *Service) duplicate(d model.Draft, options SendOptions) (model.Draft, bool, error) {
	rows, err := s.Repo.DB.Query(`SELECT data FROM objects WHERE bucket='drafts' AND json_extract(data,'$.agent_id')=? AND json_extract(data,'$.chat_jid')=? AND json_extract(data,'$.kind')=? ORDER BY json_extract(data,'$.created_at') DESC`, d.AgentID, d.ChatJID, d.Kind)
	if err != nil {
		return d, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var old model.Draft
		if err := rows.Scan(&raw); err != nil {
			return d, false, err
		}
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			return d, false, err
		}
		if old.ID == d.ID {
			continue
		}
		if old.PayloadSHA256 == "" {
			old.PayloadSHA256 = payloadDigest(old)
		}
		if old.PayloadSHA256 != d.PayloadSHA256 {
			continue
		}
		state := Lifecycle(old, s.Now())
		if state == "pending_approval" || state == "sending" || state == "sent" && !options.alreadySent[old.ID] && old.SentAt != nil && old.SentAt.After(s.Now().Add(-10*time.Minute)) {
			if err := rows.Close(); err != nil {
				return d, false, err
			}
			if !old.Deduplicated {
				old.Deduplicated = true
				if err := s.Repo.Put("drafts", old.ID, old); err != nil {
					return d, false, err
				}
			}
			return s.present(old), true, nil
		}
	}
	return d, false, rows.Err()
}

func (s *Service) setTerminal(d model.Draft, state string) (model.Draft, error) {
	now := s.Now().UTC()
	if state == "expired" {
		now = d.ExpiresAt
	}
	d.State, d.Status, d.UpdatedAt = state, "failed", &now
	var ms []Mutation
	var existing model.Draft
	if err := s.Repo.Get("drafts", d.ID, &existing); err == nil {
		ms = append(ms, Mutation{Bucket: "drafts", ID: d.ID, Value: d})
	} else if err != model.ErrNotFound {
		return d, err
	}
	var ap model.Approval
	if err := s.Repo.Get("approvals", d.ID, &ap); err == nil {
		ap.State, ap.Status, ap.UpdatedAt = state, "failed", &now
		ms = append(ms, Mutation{Bucket: "approvals", ID: d.ID, Value: ap})
	} else if err != model.ErrNotFound {
		return d, err
	}
	if d.SuggestionID != "" {
		var x model.Suggestion
		if err := s.Repo.Get("suggestions", d.SuggestionID, &x); err != nil {
			return d, err
		}
		x.State = state
		ms = append(ms, Mutation{Bucket: "suggestions", ID: x.ID, Value: x})
	}
	if err := s.Repo.Apply(ms...); err != nil {
		return d, err
	}
	return s.present(d), s.recordUnlocked(model.Activity{FirstContactInfo: d.FirstContactInfo, AgentID: d.AgentID, Tool: "approval", Kind: state, ChatJIDs: []string{d.ChatJID}})
}

func (s *Service) loadItem(id string) (model.Draft, error) {
	var d model.Draft
	if err := s.Repo.Get("drafts", id, &d); err != model.ErrNotFound {
		return d, err
	}
	var ap model.Approval
	err := s.Repo.Get("approvals", id, &ap)
	return approvalDraft(ap), err
}
func (s *Service) CancelSend(a *model.Agent, id string) (model.Draft, error) {
	s.shared().mu.Lock()
	defer s.shared().mu.Unlock()
	d, err := s.loadItem(id)
	if err != nil {
		return model.Draft{}, err
	}
	if a != nil && (d.AgentID != a.ID || !s.visibleSend(*a, d)) {
		return model.Draft{}, model.ErrNotFound
	}
	state := Lifecycle(d, s.Now())
	if state == "canceled" {
		return s.present(d), nil
	}
	if state == "expired" && d.State != "expired" {
		if _, err := s.setTerminal(d, state); err != nil {
			return d, err
		}
	}
	if state != "draft" && state != "pending_approval" {
		return d, fmt.Errorf("%s: %w", state, model.ErrConflict)
	}
	return s.setTerminal(d, "canceled")
}

func (s *Service) visibleSend(a model.Agent, d model.Draft) bool {
	if strings.HasPrefix(d.Kind, "group_") {
		if a.RunChat != "" {
			return false
		}
		group, _ := d.Action["group"].(string)
		if s.HiddenChat(group) || s.HiddenChat(d.ChatJID) || d.Kind != "group_create" && !s.CanChat(&a, group) {
			return false
		}
		_, visible, err := s.Visible(&a)
		if err != nil {
			return false
		}
		for _, m := range d.VerifiedMembers {
			if pn := phoneJID(m.Input); pn != "" && s.HiddenChat(pn) {
				return false
			}
			if m.PersonID == "" {
				continue
			}
			var person model.Person
			if !a.Permissions.ReadPeople || s.Repo.Get("people", m.PersonID, &person) != nil {
				return false
			}
			address, err := s.contactAddress(person)
			if err != nil {
				return false
			}
			if !model.Contains(visible, address) {
				if _, err = s.ContactMember(a, m.PersonID); err != nil {
					return false
				}
			}
		}
		return true
	}
	if d.FirstContact {
		return s.canSeeContactDraft(a, d)
	}
	return s.CanChat(&a, d.ChatJID) && (a.RunChat == "" || a.RunChat == d.ChatJID)
}

// allItems joins legacy approvals and draft-backed review cards by their stable ID.
func (s *Service) allItems() ([]model.Draft, error) {
	ds, err := List[model.Draft](s.Repo, "drafts")
	if err != nil {
		return nil, err
	}
	as, err := List[model.Approval](s.Repo, "approvals")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for i, d := range ds {
		ds[i] = s.present(d)
		seen[d.ID] = true
	}
	for _, a := range as {
		if !seen[a.ID] {
			ds = append(ds, s.present(approvalDraft(a)))
		}
	}
	sort.Slice(ds, func(i, j int) bool {
		if ds[i].CreatedAt.Equal(ds[j].CreatedAt) {
			return ds[i].ID < ds[j].ID
		}
		return ds[i].CreatedAt.After(ds[j].CreatedAt)
	})
	return ds, nil
}
func (s *Service) expireItem(d *model.Draft) error {
	if d.State != "expired" && Lifecycle(*d, s.Now()) == "expired" {
		updated, err := s.setTerminal(*d, "expired")
		*d = updated
		return err
	}
	return nil
}
func (s *Service) expireLocked() error {
	// Close the result set before mutating: both stores use one SQLite connection.
	rows, err := s.Repo.DB.Query(`SELECT DISTINCT id FROM objects WHERE bucket IN ('drafts','approvals') AND json_extract(data,'$.state') IN ('pending','suggested','draft') AND julianday(json_extract(data,'$.expires_at'))<=julianday(?) AND (json_extract(data,'$.state')!='draft' OR (json_extract(data,'$.needs_confirmation') AND NOT coalesce(json_extract(data,'$.draft_only'),0)))`, s.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		d, err := s.loadItem(id)
		if err != nil {
			return err
		}
		if err = s.expireItem(&d); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) Outbox(filter []string, limit int) ([]model.OutboxItem, map[string]int, error) {
	s.shared().mu.Lock()
	defer s.shared().mu.Unlock()
	if err := s.expireLocked(); err != nil {
		return nil, nil, err
	}
	ds, err := s.allItems()
	if err != nil {
		return nil, nil, err
	}
	chats, err := s.Messages.Chats()
	if err != nil {
		return nil, nil, err
	}
	names := map[string]string{}
	for _, c := range chats {
		names[c.JID] = c.Name
	}
	items := []model.OutboxItem{}
	counts := map[string]int{"pending_approval": 0, "failed_24h": 0, "expired_24h": 0}
	for _, d := range ds {
		t := d.CreatedAt
		if d.UpdatedAt != nil {
			t = *d.UpdatedAt
		} else if d.SentAt != nil {
			t = *d.SentAt
		}
		if d.Lifecycle == "pending_approval" {
			counts[d.Lifecycle]++
		} else if (d.Lifecycle == "expired" || d.Lifecycle == "failed") && t.After(s.Now().Add(-24*time.Hour)) {
			counts[d.Lifecycle+"_24h"]++
		}
		if len(items) >= limit || len(filter) > 0 && !model.Contains(filter, d.Lifecycle) {
			continue
		}
		a, _ := s.Agent(d.AgentID)
		d.UpdatedAt = &t
		items = append(items, model.OutboxItem{Draft: d, ID: d.ID, Summary: d.FinalText, AgentName: a.Name, ChatName: names[d.ChatJID]})
	}
	return items, counts, nil
}
func (s *Service) decideDraft(ctx context.Context, d model.Draft, approve bool, body *string) (model.Approval, error) {
	if Lifecycle(d, s.Now()) != "pending_approval" {
		return draftApproval(d), fmt.Errorf("%s: %w", Lifecycle(d, s.Now()), model.ErrConflict)
	}
	if !approve {
		d, err := s.setTerminal(d, "denied")
		return draftApproval(d), err
	}
	if strings.HasPrefix(d.Kind, "group_") {
		if body != nil {
			return model.Approval{}, model.ErrInvalid
		}
		d, err := s.executeGroup(ctx, d)
		return draftApproval(d), err
	}
	a, rule, err := s.sendAgent(d.AgentID, d.ChatJID)
	if err != nil {
		return model.Approval{}, err
	}
	d.Rule = rule
	if d.TaskID != "" {
		if s.TaskSendValidate == nil {
			return model.Approval{}, model.ErrConflict
		}
		if err := s.TaskSendValidate(a, d.TaskID, d.ChatJID); err != nil {
			return model.Approval{}, err
		}
	}
	if body != nil && (d.Kind == "poll" || strings.HasPrefix(d.Kind, "event")) {
		return model.Approval{}, model.ErrInvalid
	}
	if body != nil {
		if len(*body) > 65536 || (d.Kind == "message" && *body == "") {
			return model.Approval{}, model.ErrInvalid
		}
		d.Edited = d.FinalText != *body
		d.FinalText = *body
	}
	ctx = context.WithValue(ctx, ownerReviewKey{}, true)
	d, err = s.deliverDraft(ctx, d, "mac")
	return draftApproval(s.present(d)), err
}

func deliveryFailure(err error) *model.SendFailure {
	var native *model.NativeError
	if errors.As(err, &native) {
		return &model.SendFailure{Code: native.Code, Message: native.Message}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "disconnected") {
		return &model.SendFailure{Code: "offline", Message: "Delivery could not complete. Check the linked device."}
	}
	return &model.SendFailure{Code: "whatsapp_error", Message: "WhatsApp could not complete delivery. Review the request in Limmr."}
}
