package hub

import (
	"context"
	"errors"
	"limmr/internal/dbutil"
	"limmr/internal/model"
	"limmr/internal/wa"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

func (s *Service) groupClient() wa.GroupClient {
	if c, ok := s.Recipients.(wa.GroupClient); ok {
		return c
	}
	c, _ := s.Messenger.(wa.GroupClient)
	return c
}
func maskNumber(address string) string {
	v := strings.TrimSuffix(phoneJID(address), "@s.whatsapp.net")
	if len(v) < 2 {
		return ""
	}
	return "•••• " + v[len(v)-2:]
}
func adminRole(role string) bool { return role == "superadmin" || role == "admin" }
func (s *Service) GroupMembers(ctx context.Context, a *model.Agent, id string) (model.NativeGroup, error) {
	g := model.NativeGroup{ID: id, Source: "stored", OwnerRole: "none", Members: []model.NativeMember{}, FetchedAt: s.Now().UTC()}
	if !strings.HasSuffix(id, "@g.us") {
		return g, model.Unsupported("not_a_group", "Choose a group chat.")
	}
	if a != nil && (!a.Permissions.ReadMessages || !s.CanChat(a, id) || a.RunChat != "" && a.RunChat != id) {
		return g, model.ErrNotFound
	}
	if a != nil {
		_, visible, err := s.Visible(a)
		if err != nil {
			return g, err
		}
		if !model.Contains(visible, id) {
			return g, model.ErrNotFound
		}
	}
	ps, err := List[model.Person](s.Repo, "people")
	if err != nil {
		return g, err
	}
	byAddress := map[string]model.Person{}
	for _, p := range ps {
		for _, j := range p.JIDs {
			byAddress[j] = p
		}
	}
	hidden := s.HiddenChatAccess()
	if c := s.groupClient(); c != nil && c.Supports("group_info") {
		if live, e := c.GroupSnapshot(ctx, id); e == nil {
			g.Source = "live"
			g.Name = live.Name
			account := s.linkedAccount()
			for j, role := range live.Roles {
				if j == account {
					g.OwnerRole = role
				}
				p := byAddress[j]
				if a != nil && hiddenMember(p, j, hidden) {
					continue
				}
				name := p.Name
				if name == "" {
					name = "Unnamed member"
				}
				g.Members = append(g.Members, model.NativeMember{PersonID: p.ID, Name: name, Role: role, PhoneMasked: maskNumber(j)})
			}
		}
	}
	if g.Source == "stored" {
		var stored model.Group
		if err := s.Repo.Get("groups", id, &stored); err != nil {
			return g, err
		}
		g.Name = stored.Name
		if stored.IAmAdmin {
			g.OwnerRole = "admin"
		}
		ms, err := List[model.Membership](s.Repo, "memberships")
		if err != nil {
			return g, err
		}
		for _, m := range ms {
			if m.Group != id {
				continue
			}
			var p model.Person
			if err := s.Repo.Get("people", m.Person, &p); err != nil {
				continue
			}
			addr := ""
			if len(p.JIDs) > 0 {
				addr = p.JIDs[0]
			}
			if a != nil && hiddenMember(p, addr, hidden) {
				continue
			}
			role := "member"
			if m.Admin {
				role = "admin"
			}
			if m.SuperAdmin {
				role = "superadmin"
			}
			if model.Contains(p.JIDs, s.linkedAccount()) {
				g.OwnerRole = role
			}
			g.Members = append(g.Members, model.NativeMember{PersonID: p.ID, Name: p.Name, Role: role, PhoneMasked: maskNumber(addr)})
		}
	}
	sort.Slice(g.Members, func(i, j int) bool {
		a, b := g.Members[i], g.Members[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.PersonID+a.PhoneMasked < b.PersonID+b.PhoneMasked
	})
	g.MemberCount = len(g.Members)
	return g, nil
}
func hiddenMember(p model.Person, j string, hidden func(string) bool) bool {
	if hidden(j) {
		return true
	}
	for _, alias := range p.JIDs {
		if hidden(alias) {
			return true
		}
	}
	return false
}

type groupRequest struct {
	Account, Group, Name string
	Inputs, Addresses    []string
}

func (s *Service) verifyMembers(ctx context.Context, a model.Agent, inputs []string) ([]model.NativeMember, []string, error) {
	out := make([]model.NativeMember, 0, len(inputs))
	addresses := []string{}
	seen := map[string]bool{}
	ps, err := List[model.Person](s.Repo, "people")
	if err != nil {
		return nil, nil, err
	}
	aliases, err := s.Messages.Aliases()
	if err != nil {
		return nil, nil, err
	}
	_, visible, err := s.Visible(&a)
	if err != nil {
		return nil, nil, err
	}
	bad := false
	for _, input := range inputs {
		m := model.NativeMember{Input: input, Status: "unknown"}
		addr := phoneJID(input)
		var person model.Person
		for _, p := range ps {
			if input == p.ID {
				person = p
				break
			}
			for _, j := range p.JIDs {
				if addr != "" && (addr == j || aliases[j] == addr) {
					person = p
					break
				}
			}
			if person.ID != "" {
				break
			}
		}
		if person.ID != "" {
			address, e := s.contactAddress(person)
			switch {
			case e != nil:
				m.Status = "hidden"
				addr = ""
			case !a.Permissions.ReadPeople:
				// A bare number discloses no stored identity.
			default:
				if !model.Contains(visible, address) {
					if _, e = s.ContactMember(a, person.ID); e != nil {
						break
					}
				}
				addr = address
				m.PersonID = person.ID
				m.Name = person.Name
			}
		}
		if addr != "" {
			if s.HiddenChat(addr) {
				m.Status = "hidden"
			} else if resolved, e := s.resolveFirstContact(ctx, addr); e == nil {
				addr = resolved
				switch {
				case s.HiddenChat(addr):
					m.Status = "hidden"
				case addr == s.linkedAccount():
					m.Status = "is_owner"
				case seen[addr]:
					m.Status = "duplicate"
				default:
					m.Status = "verified"
					m.PhoneMasked = maskNumber(addr)
					if m.Name == "" {
						m.Name = m.PhoneMasked
					}
				}
				seen[addr] = true
			} else if strings.Contains(e.Error(), "not on WhatsApp") {
				m.Status = "not_on_whatsapp"
			}
		}
		if m.Status != "verified" {
			bad = true
			m.Name = ""
			m.PersonID = ""
		}
		addresses = append(addresses, addr)
		out = append(out, m)
	}
	if bad {
		return out, nil, &model.NativeError{Code: "member_verification", Message: "Check each listed member before requesting this change.", Verified: out}
	}
	return out, addresses, nil
}
func (s *Service) inviteFor(group, addr string) (wa.Invite, error) {
	var inv wa.Invite
	if err := s.Repo.Get("group_private_invites", group+"/"+addr, &inv); err != nil {
		if err == model.ErrNotFound {
			return inv, model.Unsupported("no_invite", "This member has no pending private invite.")
		}
		return inv, err
	}
	if inv.Account != s.linkedAccount() {
		return inv, model.Unsupported("no_invite", "The current account has no pending invite.")
	}
	if inv.Code == "" || !inv.Expiry.After(s.Now()) || !inv.Issued.Add(7*24*time.Hour).After(s.Now()) {
		return inv, model.Unsupported("invite_expired", "The private invite has expired.")
	}
	return inv, nil
}
func (s *Service) groupPreflight(ctx context.Context, a model.Agent, kind string, q *groupRequest) ([]model.NativeMember, string, error) {
	c := s.groupClient()
	if c == nil || !c.Supports(kind) {
		return nil, "", model.Unsupported("unsupported_by_client", "The linked client cannot perform this group action.")
	}
	if err := s.firstContactReady(); err != nil {
		return nil, "", model.Unsupported("unsupported_by_client", "Group changes need the active standalone sending device.")
	}
	if !a.Enabled || !a.Permissions.RequestSend || a.RunChat != "" {
		return nil, "", model.ErrForbidden
	}
	if err := s.CheckAccess(a); err != nil {
		return nil, "", err
	}
	if s.linkedAccount() == "" || q.Account != s.linkedAccount() {
		return nil, "", model.Unsupported("offline", "Reconnect the original WhatsApp account.")
	}
	if kind != "group_create" {
		if _, _, err := s.sendAgent(a.ID, q.Group); err != nil {
			return nil, "", err
		}
	}
	members, addrs, err := s.verifyMembers(ctx, a, q.Inputs)
	if err != nil {
		return nil, "", err
	}
	for i, j := range addrs {
		if q.Addresses != nil && (len(q.Addresses) != len(addrs) || j != q.Addresses[i]) {
			return nil, "", model.ErrConflict
		}
		rule, e := s.AgentSendPolicy(a, j)
		if e != nil {
			return nil, "", e
		}
		if rule == "never" {
			return nil, "", model.ErrForbidden
		}
	}
	q.Addresses = addrs
	if kind == "group_create" {
		return members, "", nil
	}
	// Membership edits require a fresh role, including the target's superadmin status.
	info, err := c.GroupSnapshot(ctx, q.Group)
	if err != nil {
		return nil, "", err
	}
	role := info.Roles[q.Account]
	if !adminRole(role) {
		return nil, "", model.Unsupported("not_admin", "The linked owner must be a group admin.")
	}
	if kind == "group_remove" {
		for _, j := range addrs {
			if info.Roles[j] == "superadmin" {
				return nil, "", model.Unsupported("not_admin", "A group superadmin cannot be removed.")
			}
		}
	}
	if kind == "group_invite" {
		_, err = s.inviteFor(q.Group, addrs[0])
	}
	return members, role, err
}
func (s *Service) RequestGroup(ctx context.Context, a model.Agent, kind, id, name, key, quote string, inputs []string, options ...SendOptions) (model.Draft, error) {
	done, err := s.beginOutbound()
	if err != nil {
		return model.Draft{}, err
	}
	defer done()
	o, err := sendOptions(options)
	if err != nil {
		return model.Draft{}, err
	}
	if err := s.captureRepeatWindow(a.ID, &o); err != nil {
		return model.Draft{}, err
	}
	s.shared().mu.Lock()
	defer s.shared().mu.Unlock()
	if _, bound := HandoffIdentity(ctx); bound || a.RunChat != "" {
		return model.Draft{}, model.ErrForbidden
	}
	current, err := s.Agent(a.ID)
	if err != nil {
		return model.Draft{}, err
	}
	if !current.Enabled || !current.Permissions.RequestSend {
		return model.Draft{}, model.ErrForbidden
	}
	if err = s.CheckAccess(current); err != nil {
		return model.Draft{}, err
	}
	if _, err := sendOptions([]SendOptions{{OwnerInstruction: quote}}); err != nil {
		return model.Draft{}, err
	}
	if !model.Contains([]string{"group_create", "group_add", "group_remove", "group_invite"}, kind) || len(inputs) == 0 || len(key) > 128 {
		return model.Draft{}, model.ErrInvalid
	}
	if kind == "group_create" {
		if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 100 || len(inputs) > 50 || id != "" {
			return model.Draft{}, model.ErrInvalid
		}
	} else if !strings.HasSuffix(id, "@g.us") || len(inputs) > 20 || kind == "group_invite" && len(inputs) != 1 {
		return model.Draft{}, model.ErrInvalid
	}
	if key != "" {
		if d, e := s.keyedDraft(a.ID, key); e == nil {
			if !s.visibleSend(a, d) {
				return model.Draft{}, model.ErrNotFound
			}
			if err := s.expireItem(&d); err != nil {
				return d, err
			}
			return s.present(d), nil
		} else if e != model.ErrNotFound {
			return model.Draft{}, e
		}
	}
	if kind != "group_create" {
		if _, _, err := s.sendAgent(a.ID, id); err != nil {
			return model.Draft{}, err
		}
	}
	q := groupRequest{Account: s.linkedAccount(), Group: id, Name: name, Inputs: inputs}
	members, role, err := s.groupPreflight(ctx, current, kind, &q)
	addresses := q.Addresses
	if err != nil {
		return model.Draft{}, err
	}
	now := s.Now().UTC()
	d := model.Draft{ID: dbutil.ID(), AgentID: a.ID, ChatJID: id, Kind: kind, Key: key, OwnerInstruction: quote, CreatedAt: now, ExpiresAt: now.Add(30 * time.Minute), State: "pending", Status: "queued", NeedsConfirmation: true}
	d.Action = map[string]any{"members": members}
	d.VerifiedMembers = members
	d.ApprovalID = d.ID
	if kind == "group_create" {
		d.Action["name"] = name
	} else {
		g, err := s.GroupMembers(ctx, &a, id)
		if err != nil {
			return d, err
		}
		q.Name = g.Name
		d.Action["group"] = id
		d.Action["group_name"] = g.Name
		d.Action["owner_role"] = role
	}
	d.FinalText = strings.TrimPrefix(kind, "group_") + " · " + q.Name
	if kind == "group_invite" {
		d.ChatJID = addresses[0]
		chats, err := s.Messages.Chats()
		if err != nil {
			return d, err
		}
		exists := false
		for _, c := range chats {
			if c.JID == d.ChatJID {
				exists = true
			}
		}
		if exists {
			if _, _, err := s.sendAgent(a.ID, d.ChatJID); err != nil {
				return d, err
			}
		} else {
			if err := s.checkFirstContactLimit(); err != nil {
				return d, err
			}
			d.FirstContact = true
			d.FirstContactPerson = &model.ContactPerson{ID: members[0].PersonID, Name: members[0].Name, Phone: members[0].PhoneMasked}
			d.FirstContactGroup = &model.ContactGroup{ID: id, Name: q.Name}
		}
	}
	sorted := append([]string(nil), addresses...)
	sort.Strings(sorted)
	d.PayloadSHA256 = dbutil.Digest(dbutil.JSON([]any{kind, id, name, sorted}))
	if old, ok, e := s.duplicate(d, o); ok || e != nil {
		return old, e
	}
	err = s.Repo.Apply(Mutation{Bucket: "drafts", ID: d.ID, Value: d}, Mutation{Bucket: "group_requests", ID: d.ID, Value: q})
	return s.present(d), err
}
func (s *Service) executeGroup(ctx context.Context, d model.Draft) (model.Draft, error) {
	var q groupRequest
	if err := s.Repo.Get("group_requests", d.ID, &q); err != nil {
		return d, err
	}
	a, err := s.Agent(d.AgentID)
	if err != nil {
		return d, err
	}
	members, _, err := s.groupPreflight(ctx, a, d.Kind, &q)
	if err != nil {
		return d, err
	}
	var inv wa.Invite
	mutations := []Mutation{}
	if d.Kind == "group_invite" {
		inv, err = s.inviteFor(q.Group, d.ChatJID)
		if err != nil {
			return d, err
		}
		if d.FirstContact {
			chats, e := s.Messages.Chats()
			if e != nil {
				return d, e
			}
			for _, c := range chats {
				if c.JID == d.ChatJID {
					if _, _, e = s.sendAgent(a.ID, d.ChatJID); e != nil {
						return d, e
					}
					break
				}
			}
			if err = s.checkFirstContactLimit(); err != nil {
				return d, err
			}
			mutations = append(mutations, Mutation{Bucket: "first_contact_attempts", ID: d.ID, Value: map[string]any{"at_ns": s.Now().UnixNano()}})
		} else if _, _, err = s.sendAgent(a.ID, d.ChatJID); err != nil {
			return d, err
		}
	}
	if err := ctx.Err(); err != nil {
		return d, err
	}
	d.State = "sending"
	d.ConfirmedVia = "mac"
	mutations = append(mutations, Mutation{Bucket: "drafts", ID: d.ID, Value: d})
	if err = s.Repo.Apply(mutations...); err != nil {
		return d, err
	}
	now := s.Now().UTC()
	mutations = nil
	c := s.groupClient()
	if d.Kind == "group_invite" {
		d.MessageID, err = s.prepareAuthor(d.AgentID, d.ChatJID)
		if err != nil {
			return d, err
		}
		d.MessageID, err = c.PrivateInvite(ctx, q.Group, q.Name, d.ChatJID, inv, d.MessageID)
		if err == nil {
			mutations = append(mutations, Mutation{Bucket: "group_private_invites", ID: q.Group + "/" + d.ChatJID, Delete: true})
			if d.FirstContact {
				if e := s.Messages.PutChat(model.Chat{JID: d.ChatJID, Name: members[0].Name, LastMessageTime: &now}); e != nil {
					return d, e
				}
			}
		}
	} else {
		var results []wa.ParticipantResult
		var group string
		group, results, err = c.ChangeGroup(ctx, d.Kind, q.Group, q.Name, q.Addresses)
		if err == nil {
			if d.Kind == "group_create" {
				g := model.Group{JID: group, Name: q.Name, IAmAdmin: true}
				mutations = append(mutations, Mutation{Bucket: "groups", ID: group, Value: g})
				d.Action["group"] = group
				if e := s.Messages.PutChat(model.Chat{JID: group, Name: q.Name, IsGroup: true, LastMessageTime: &now}); e != nil {
					return d, e
				}
			}
			for i, m := range members {
				m.Status = "failed"
				for _, r := range results {
					if r.Address != q.Addresses[i] {
						continue
					}
					m.Status = r.Status
					if r.Invite != nil {
						inv := *r.Invite
						inv.Issued = now
						inv.Account = q.Account
						mutations = append(mutations, Mutation{Bucket: "group_private_invites", ID: group + "/" + r.Address, Value: inv})
						d.NextStep = "Ask the owner whether to send a private invite: group(action=invite, ...)"
					}
					break
				}
				if m.PersonID != "" {
					mid := group + ":" + m.PersonID
					switch m.Status {
					case "added":
						mutations = append(mutations, Mutation{Bucket: "memberships", ID: mid, Value: model.Membership{Group: group, Person: m.PersonID}})
					case "removed", "not_member":
						mutations = append(mutations, Mutation{Bucket: "memberships", ID: mid, Delete: true})
					}
				}
				d.MemberResults = append(d.MemberResults, m)
			}
		}
	}
	d.State, d.Status = "sent", "sent"
	d.UpdatedAt = &now
	if err == nil {
		d.SentAt = &now
	} else {
		d.State, d.Status = "failed", "failed"
		d.Failure = &model.SendFailure{Code: "whatsapp_error", Message: "WhatsApp could not complete this group action."}
		var native *model.NativeError
		if errors.As(err, &native) {
			d.Failure = &model.SendFailure{Code: native.Code, Message: native.Message}
		}
	}
	mutations = append(mutations, Mutation{Bucket: "drafts", ID: d.ID, Value: d})
	if e := s.Repo.Apply(mutations...); e != nil {
		return d, e
	}
	return s.present(d), s.recordUnlocked(model.Activity{FirstContactInfo: d.FirstContactInfo, AgentID: a.ID, Tool: "group", Kind: d.State, Count: len(members), ChatJIDs: []string{q.Group}})
}
