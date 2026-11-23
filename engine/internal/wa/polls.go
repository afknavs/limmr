package wa

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
	"limmr/internal/dbutil"
	"limmr/internal/model"
	"strings"
	"time"
)

type Poll struct {
	OptionHashes []string `json:"option_hashes,omitempty"`
	Question     string   `json:"question"`
	Options      []string `json:"options"`
	Multiple     bool     `json:"multiple"`
	Selectable   int      `json:"selectable_count"`
}

// Message secrets remain in whatsmeow's device store. Only availability and decrypted choices are persisted here.
func (s *Store) saveNative(chat, id, kind string, payload any, available bool) error {
	if p, ok := payload.(Poll); ok {
		p.OptionHashes = make([]string, len(p.Options))
		for i, name := range p.Options {
			p.OptionHashes[i] = dbutil.Digest(name)
		}
		payload = p
	}
	_, err := s.exec(`INSERT INTO native_messages(chat,id,kind,payload,available) VALUES(?,?,?,?,?) ON CONFLICT(chat,id) DO UPDATE SET available=max(available,excluded.available),payload=CASE WHEN excluded.kind='event' AND json_extract(excluded.payload,'$.timezone_source')='limmr' THEN excluded.payload ELSE payload END`, chat, id, kind, dbutil.JSON(payload), available)
	return err
}
func (s *Store) saveResponse(chat, id, voter, name string, choices []string, at time.Time, updateID string) error {
	_, err := s.exec(`INSERT INTO native_responses(chat,id,voter,name,choices,at,update_id) VALUES(?,?,?,?,?,?,?) ON CONFLICT(chat,id,voter) DO UPDATE SET name=excluded.name,choices=excluded.choices,at=excluded.at,update_id=excluded.update_id WHERE (excluded.at,excluded.update_id)>(at,update_id)`, chat, id, voter, name, dbutil.JSON(choices), at.UnixMilli(), updateID)
	return err
}
func (s *Store) nativeResponses(chat, id string, hidden func(string) bool, visit func(model.Voter, []string)) error {
	rows, err := s.DB.Query("SELECT voter,name,choices FROM native_responses WHERE chat=? AND id=? ORDER BY voter", chat, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var voter, name, raw string
		var choices []string
		if err := rows.Scan(&voter, &name, &raw); err != nil {
			return err
		}
		if hidden != nil && hidden(voter) {
			continue
		}
		if err := json.Unmarshal([]byte(raw), &choices); err != nil {
			return err
		}
		if name == "" {
			name = "Unnamed member"
		}
		visit(model.Voter{Address: voter, PersonID: model.PersonID(voter), Name: name}, choices)
	}
	return rows.Err()
}
func (s *Store) ReadNative(m *model.Message, hidden func(string) bool) error {
	if m.DeletedAt != nil {
		return nil
	}
	var kind, data string
	var available bool
	err := s.DB.QueryRow("SELECT kind,payload,available FROM native_messages WHERE chat=? AND id=?", m.ChatJID, m.ID).Scan(&kind, &data, &available)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	m.NativeHeader = &model.NativeHeader{Type: kind, MessageID: m.ID, Chat: m.ChatJID}
	if kind == "event" {
		return s.readEvent(m, data, available, hidden)
	}
	var p Poll
	if err = json.Unmarshal([]byte(data), &p); err != nil {
		return err
	}
	view := &model.PollReading{Question: p.Question, Multiple: p.Selectable != 1, SelectableCount: p.Selectable, VotersAvailable: available}
	hashes := map[string]int{}
	for i, name := range p.Options {
		o := model.PollOption{Name: name}
		if available {
			o.Votes = new(int)
			o.Voters = []model.Voter{}
		}
		view.Options = append(view.Options, o)
		hash := dbutil.Digest(name)
		if len(p.OptionHashes) == len(p.Options) {
			hash = p.OptionHashes[i]
		}
		hashes[hash] = i
	}
	m.PollReading = view
	if !available {
		m.Note = "This Mac has no message secret for the poll. Vote counts are unavailable."
		m.Supported = new(bool)
		m.Code = "voters_unavailable"
		m.Message = m.Note
		return nil
	}
	m.Note = "Votes cast before this Mac was linked are not visible."
	view.TotalVoters = new(int)
	return s.nativeResponses(m.ChatJID, m.ID, hidden, func(v model.Voter, choices []string) {
		seen := map[int]bool{}
		for _, hash := range choices {
			i, ok := hashes[hash]
			if !ok || seen[i] {
				continue
			}
			seen[i] = true
			o := &view.Options[i]
			*o.Votes++
			o.Voters = append(o.Voters, v)
		}
		if len(seen) > 0 {
			*view.TotalVoters++
		}
	})
}
func decodePoll(msg *waE2E.Message) *waE2E.PollCreationMessage {
	for _, p := range []*waE2E.PollCreationMessage{msg.GetPollCreationMessage(), msg.GetPollCreationMessageV2(), msg.GetPollCreationMessageV3(), msg.GetPollCreationMessageV4().GetMessage().GetPollCreationMessage(), msg.GetPollCreationMessageV5(), msg.GetPollCreationMessageV6()} {
		if p != nil {
			return p
		}
	}
	return nil
}
func (l *Live) ingestPoll(ctx context.Context, s *Store, v *events.Message, chat, voter string) (bool, error) {
	if p := decodePoll(v.Message); p != nil {
		poll := Poll{Question: p.GetName(), Selectable: int(p.GetSelectableOptionsCount())}
		for _, o := range p.GetOptions() {
			poll.Options = append(poll.Options, o.GetOptionName())
		}
		available := l.hasSecret(ctx, v)
		return false, s.saveNative(chat, v.Info.ID, "poll", poll, available)
	}
	if update := v.Message.GetPollUpdateMessage(); update != nil {
		vote, err := l.Client.DecryptPollVote(ctx, v)
		if err != nil {
			return true, nil
		}
		choices := []string{}
		for _, b := range vote.GetSelectedOptions() {
			choices = append(choices, hex.EncodeToString(b))
		}
		at := v.Info.Timestamp
		if update.GetSenderTimestampMS() > 0 {
			at = time.UnixMilli(update.GetSenderTimestampMS())
		}
		return true, s.saveResponse(chat, update.GetPollCreationMessageKey().GetID(), voter, v.Info.PushName, choices, at, v.Info.ID)
	}
	return false, nil
}
func (l *Live) hasSecret(ctx context.Context, v *events.Message) bool {
	if len(v.Message.GetMessageContextInfo().GetMessageSecret()) == 32 {
		return true
	}
	if l.Client == nil || l.Client.Store.MsgSecrets == nil {
		return false
	}
	b, _, err := l.Client.Store.MsgSecrets.GetMessageSecret(ctx, v.Info.Chat, v.Info.Sender, v.Info.ID)
	return err == nil && len(b) == 32
}
func (f *Fake) InjectPollVote(chat, id, voter, name string, options []string, at time.Time) error {
	choices := make([]string, 0, len(options))
	for _, o := range options {
		choices = append(choices, dbutil.Digest(o))
	}
	return f.Messages.saveResponse(chat, id, voter, name, choices, at, strings.Join(choices, "/"))
}
func pollFromAction(a map[string]any) Poll {
	var p Poll
	b, _ := json.Marshal(a)
	_ = json.Unmarshal(b, &p)
	if p.Multiple {
		p.Selectable = 0
	} else {
		p.Selectable = 1
	}
	return p
}
