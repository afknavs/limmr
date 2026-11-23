package demo

import (
	"limmr/internal/hub"
	"limmr/internal/model"
	"limmr/internal/wa"
)

// ConfigureNativeFake gives the demo's fake WhatsApp client a linked account and
// group roles from the invented directory, so group, poll and event actions can be
// exercised end to end without any network. The owner (Alex) is an admin of the
// first demo group and a plain member of the others; Robin Bell's privacy setting
// requires a private invite, and one invented number is not on WhatsApp.
func ConfigureNativeFake(h *hub.Service, f *wa.Fake) error {
	owner := DM(1)
	f.AccountJID = owner
	f.InviteRequired = map[string]bool{DM(12): true}
	f.NotOnWhatsApp = map[string]bool{"15550199999@s.whatsapp.net": true}
	people, err := hub.List[model.Person](h.Repo, "people")
	if err != nil {
		return err
	}
	address := map[string]string{}
	for _, p := range people {
		if len(p.JIDs) > 0 {
			address[p.ID] = p.JIDs[0]
		}
	}
	groups, err := hub.List[model.Group](h.Repo, "groups")
	if err != nil {
		return err
	}
	memberships, err := hub.List[model.Membership](h.Repo, "memberships")
	if err != nil {
		return err
	}
	f.Groups = map[string]wa.GroupSnapshot{}
	for _, g := range groups {
		roles := map[string]string{owner: "member"}
		if g.JID == Group(1) {
			roles[owner] = "admin"
		}
		for _, m := range memberships {
			j := address[m.Person]
			if m.Group != g.JID || j == "" || j == owner {
				continue
			}
			switch {
			case m.SuperAdmin:
				roles[j] = "superadmin"
			case m.Admin:
				roles[j] = "admin"
			default:
				roles[j] = "member"
			}
		}
		f.Groups[g.JID] = wa.GroupSnapshot{ID: g.JID, Name: g.Name, Roles: roles}
	}
	return nil
}
