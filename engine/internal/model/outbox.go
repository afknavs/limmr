package model

import "time"

type ApprovalLocator struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Where     string    `json:"where"`
	ExpiresAt time.Time `json:"expires_at"`
}
type SendFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
type SendInfo struct {
	VerifiedMembers []NativeMember   `json:"verified_members,omitempty"`
	MemberResults   []NativeMember   `json:"member_results,omitempty"`
	Lifecycle       string           `json:"lifecycle,omitempty"`
	Approval        *ApprovalLocator `json:"approval,omitempty"`
	Failure         *SendFailure     `json:"failure,omitempty"`
	PayloadSHA256   string           `json:"payload_sha256,omitempty"`
	Deduplicated    bool             `json:"deduplicated,omitempty"`
	UpdatedAt       *time.Time       `json:"updated_at,omitempty"`
	Action          map[string]any   `json:"action,omitempty"`
}
type OutboxItem struct {
	Draft
	ID        string `json:"id"`
	Summary   string `json:"summary"`
	AgentName string `json:"agent_name"`
	ChatName  string `json:"chat_name"`
}
