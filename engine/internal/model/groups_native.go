package model

import "time"

type NativeError struct {
	Supported bool           `json:"supported"`
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Verified  []NativeMember `json:"verified_members,omitempty"`
}

func (e *NativeError) Error() string { return e.Code + ": " + e.Message }
func Unsupported(code, message string) *NativeError {
	return &NativeError{Code: code, Message: message}
}

type NativeMember struct {
	Input       string `json:"input,omitempty"`
	PersonID    string `json:"person_id,omitempty"`
	Name        string `json:"name,omitempty"`
	PhoneMasked string `json:"phone_masked,omitempty"`
	Role        string `json:"role,omitempty"`
	Status      string `json:"status,omitempty"`
	Detail      string `json:"detail,omitempty"`
}
type NativeGroup struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	OwnerRole   string         `json:"owner_role"`
	MemberCount int            `json:"member_count"`
	Members     []NativeMember `json:"members"`
	Source      string         `json:"source"`
	FetchedAt   time.Time      `json:"fetched_at"`
}
