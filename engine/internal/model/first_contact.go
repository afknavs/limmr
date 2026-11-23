package model

import "time"

// FirstContactInfo is a bounded provenance snapshot, never a full private profile.
type FirstContactInfo struct {
	OwnerAuthorization *OwnerAuthorization `json:"owner_authorization,omitempty"`
	FirstContact       bool                `json:"first_contact,omitempty"`
	FirstContactPerson *ContactPerson      `json:"first_contact_person,omitempty"`
	FirstContactGroup  *ContactGroup       `json:"first_contact_group,omitempty"`
}
type ContactPerson struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Phone string `json:"phone,omitempty"`
	Role  string `json:"role,omitempty"`
}
type ContactGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type OwnerAuthorization struct {
	Accepted   bool       `json:"accepted"`
	Reason     string     `json:"reason,omitempty"`
	OptinID    string     `json:"optin_id,omitempty"`
	KeyID      string     `json:"kid,omitempty"`
	VerifiedAt *time.Time `json:"verified_at,omitempty"`
}
type FirstContactOptin struct {
	ID        string     `json:"id"`
	AgentID   string     `json:"agent_id"`
	Account   string     `json:"account_jid"`
	KeyID     string     `json:"key_id"`
	PublicKey string     `json:"public_key"`
	Label     string     `json:"label"`
	CreatedAt time.Time  `json:"created_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}
