package hub

import (
	"encoding/json"
	"limmr/internal/model"
	"limmr/internal/wa"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

func (s *Service) checkNative(d model.Draft) error {
	if strings.HasPrefix(d.Kind, "event") {
		return s.checkEvent(d)
	}
	if d.Kind != "poll" {
		return nil
	}
	if c := s.groupClient(); c == nil || !c.Supports(d.Kind) {
		return model.Unsupported("unsupported_by_client", "This client cannot send a native poll.")
	}
	var p wa.Poll
	b, err := json.Marshal(d.Action)
	if err != nil || json.Unmarshal(b, &p) != nil {
		return model.ErrInvalid
	}
	if strings.TrimSpace(p.Question) == "" || utf8.RuneCountInString(p.Question) > 255 || len(p.Options) < 2 || len(p.Options) > 12 {
		return model.ErrInvalid
	}
	seen := map[string]bool{}
	for _, o := range p.Options {
		key := strings.TrimSpace(o)
		if key == "" || utf8.RuneCountInString(o) > 100 || seen[key] {
			return model.ErrInvalid
		}
		seen[key] = true
	}
	return nil
}

func (s *Service) checkEvent(d model.Draft) error {
	var e model.Event
	if d.Kind != "event" {
		id, _ := d.Action["message_id"].(string)
		if id == "" || d.Kind == "event_update" && len(d.Action) < 2 {
			return model.ErrInvalid
		}
		original, own, err := s.Messages.StoredEvent(d.ChatJID, id)
		if err != nil {
			return err
		}
		if !own {
			return model.Unsupported("not_creator", "Only events created by the linked owner can be changed.")
		}
		e = original
	}
	if c := s.groupClient(); c == nil || !c.Supports(d.Kind) {
		if d.Kind == "event" {
			return model.Unsupported("unsupported_by_client", "This client cannot create an event.")
		}
		return model.Unsupported("event_edit_unsupported", "This client cannot encrypt an event edit.")
	}
	if d.Kind == "event_cancel" {
		return nil
	}
	b, err := json.Marshal(d.Action)
	if err != nil || json.Unmarshal(b, &e) != nil {
		return model.ErrInvalid
	}
	if strings.TrimSpace(e.Title) == "" || utf8.RuneCountInString(e.Title) > 255 || e.Start.IsZero() || e.Timezone == "" || e.Timezone == "Local" || e.End != nil && !e.End.After(e.Start) || utf8.RuneCountInString(e.Description) > 2048 || utf8.RuneCountInString(e.Location) > 255 || utf8.RuneCountInString(e.Link) > 500 {
		return model.ErrInvalid
	}
	if _, err := time.LoadLocation(e.Timezone); err != nil {
		return model.ErrInvalid
	}
	if e.Link != "" {
		u, err := url.Parse(e.Link)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" {
			return model.ErrInvalid
		}
	}
	return nil
}

// Use this engine's directory IDs for known voters, including merged profiles.
func (s *Service) ReadNative(m *model.Message, hidden func(string) bool) error {
	if err := s.Messages.ReadNative(m, hidden); err != nil {
		return err
	}
	if m.NativeHeader == nil {
		return nil
	}
	ps, err := List[model.Person](s.Repo, "people")
	if err != nil {
		return err
	}
	addresses := map[string]model.Person{}
	for _, p := range ps {
		for _, j := range p.JIDs {
			addresses[j] = p
		}
	}
	identify := func(voters []model.Voter) {
		for i, v := range voters {
			if p, ok := addresses[v.Address]; ok {
				voters[i].PersonID = p.ID
				if p.Name != "" {
					voters[i].Name = p.Name
				}
			}
		}
	}
	if m.PollReading != nil {
		for _, o := range m.Options {
			identify(o.Voters)
		}
	}
	if m.EventReading != nil {
		for _, vs := range m.RSVPs {
			identify(vs)
		}
	}
	return nil
}
