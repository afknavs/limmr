package wa

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
	"limmr/internal/dbutil"
	"limmr/internal/model"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func EventFromAction(a map[string]any) (model.Event, error) {
	var e model.Event
	b, err := json.Marshal(a)
	if err != nil {
		return e, err
	}
	err = json.Unmarshal(b, &e)
	e.TimezoneSource = "limmr"
	return e, err
}
func eventMessage(a map[string]any) (*waE2E.Message, error) {
	e, err := EventFromAction(a)
	if err != nil {
		return nil, err
	}
	native := &waE2E.EventMessage{Name: &e.Title, StartTime: proto.Int64(e.Start.Unix()), Description: &e.Description, JoinLink: &e.Link}
	if e.End != nil {
		native.EndTime = proto.Int64(e.End.Unix())
	}
	if e.Location != "" {
		native.Location = &waE2E.LocationMessage{Name: &e.Location}
	}
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		return nil, err
	}
	return &waE2E.Message{EventMessage: native, MessageContextInfo: &waE2E.MessageContextInfo{MessageSecret: secret}}, nil
}
func eventFromWire(p *waE2E.EventMessage) model.Event {
	loc := time.Local
	zone := loc.String()
	if zone == "Local" {
		if configured := os.Getenv("TZ"); configured != "" {
			zone = configured
		} else if path, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
			if _, z, ok := strings.Cut(path, "/zoneinfo/"); ok {
				zone = z
			}
		}
	}
	e := model.Event{Title: p.GetName(), Description: p.GetDescription(), Location: p.GetLocation().GetName(), Link: p.GetJoinLink(), Start: time.Unix(p.GetStartTime(), 0).In(loc), Timezone: zone, TimezoneSource: "device", Canceled: p.GetIsCanceled()}
	if p.EndTime != nil {
		end := time.Unix(p.GetEndTime(), 0).In(loc)
		e.End = &end
	}
	return e
}
func (s *Store) StoredEvent(chat, id string) (model.Event, bool, error) {
	var e model.Event
	var raw string
	var own bool
	err := s.DB.QueryRow(`SELECT n.payload,m.is_from_me FROM native_messages n JOIN messages m ON m.chat_jid=n.chat AND m.id=n.id WHERE n.chat=? AND n.id=? AND n.kind='event' AND m.deleted_at IS NULL`, chat, id).Scan(&raw, &own)
	if err == sql.ErrNoRows {
		return e, false, model.ErrNotFound
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &e)
	}
	return e, own, err
}
func (s *Store) readEvent(m *model.Message, raw string, available bool, hidden func(string) bool) error {
	view := &model.EventReading{RSVPs: map[string][]model.Voter{"going": {}, "not_going": {}, "maybe": {}}, RSVPsAvailable: available}
	if err := json.Unmarshal([]byte(raw), &view.Event); err != nil {
		return err
	}
	// History can deliver edits before their creation. Bind the latest decrypted edit
	// to the creator stored on the original visible message.
	var rawEdit string
	err := s.DB.QueryRow("SELECT payload FROM native_event_edits WHERE chat=? AND id=? AND sender=?", m.ChatJID, m.ID, m.Sender).Scan(&rawEdit)
	if err == nil {
		zone, source := view.Timezone, view.TimezoneSource
		if err = json.Unmarshal([]byte(rawEdit), &view.Event); err != nil {
			return err
		}
		view.Timezone, view.TimezoneSource = zone, source
	} else if err != sql.ErrNoRows {
		return err
	}
	m.EventReading = view
	if !available {
		m.Note = "This Mac cannot decrypt responses for this event."
		return nil
	}
	return s.nativeResponses(m.ChatJID, m.ID, hidden, func(v model.Voter, c []string) {
		if len(c) == 1 {
			if _, ok := view.RSVPs[c[0]]; ok {
				view.RSVPs[c[0]] = append(view.RSVPs[c[0]], v)
			}
		}
	})
}
func (l *Live) ingestEventContent(ctx context.Context, s *Store, v *events.Message, chat, voter string) (bool, error) {
	if p := v.Message.GetEventMessage(); p != nil {
		return false, s.saveNative(chat, v.Info.ID, "event", eventFromWire(p), l.hasSecret(ctx, v))
	}
	if r := v.Message.GetEncEventResponseMessage(); r != nil {
		raw, err := l.Client.DangerousInternals().DecryptMsgSecret(ctx, v, whatsmeow.EncSecretEventResponse, r, r.GetEventCreationMessageKey())
		if err != nil {
			return true, nil
		}
		var response waE2E.EventResponseMessage
		if proto.Unmarshal(raw, &response) != nil {
			return true, nil
		}
		at := v.Info.Timestamp
		if response.GetTimestampMS() > 0 {
			at = time.UnixMilli(response.GetTimestampMS())
		}
		return true, s.saveResponse(chat, r.GetEventCreationMessageKey().GetID(), voter, v.Info.PushName, []string{strings.ToLower(response.GetResponse().String())}, at, v.Info.ID)
	}
	if edit := v.Message.GetSecretEncryptedMessage(); edit != nil && edit.GetSecretEncType() == waE2E.SecretEncryptedMessage_EVENT_EDIT {
		updated, err := l.Client.DecryptSecretEncryptedMessage(ctx, v)
		if err != nil || updated.GetEventMessage() == nil {
			return true, nil
		}
		// WhatsApp authenticates the edit. Also bind it to the original author.
		e := eventFromWire(updated.GetEventMessage())
		_, err = s.exec(`INSERT INTO native_event_edits(chat,id,sender,payload,at,update_id) VALUES(?,?,?,?,?,?) ON CONFLICT(chat,id,sender) DO UPDATE SET payload=excluded.payload,at=excluded.at,update_id=excluded.update_id WHERE (excluded.at,excluded.update_id)>(at,update_id)`, chat, edit.GetTargetMessageKey().GetID(), voter, dbutil.JSON(e), v.Info.Timestamp.UnixMilli(), v.Info.ID)
		return true, err
	}
	return false, nil
}
func (f *Fake) InjectRSVP(chat, id, voter, name, choice string, at time.Time) error {
	if !model.Contains([]string{"going", "not_going", "maybe"}, choice) {
		return model.ErrInvalid
	}
	return f.Messages.saveResponse(chat, id, voter, name, []string{choice}, at, choice)
}
func (f *Fake) applyEvent(a model.Approval, id string) error {
	if a.Kind == "event" {
		e, err := EventFromAction(a.Action)
		if err != nil {
			return err
		}
		return f.Messages.saveNative(a.ChatJID, id, "event", e, !f.Unsupported["event_rsvps"])
	}
	target, _ := a.Action["message_id"].(string)
	e, own, err := f.Messages.StoredEvent(a.ChatJID, target)
	if err != nil {
		return err
	}
	if !own {
		return model.Unsupported("not_creator", "Only the event creator can edit it.")
	}
	if a.Kind == "event_cancel" {
		e.Canceled = true
	} else {
		b, _ := json.Marshal(a.Action)
		if err := json.Unmarshal(b, &e); err != nil {
			return err
		}
	}
	_, err = f.Messages.exec("UPDATE native_messages SET payload=? WHERE chat=? AND id=?", dbutil.JSON(e), a.ChatJID, target)
	return err
}
