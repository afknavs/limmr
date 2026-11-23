package model

type NativeHeader struct {
	Supported *bool  `json:"supported,omitempty"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
	Type      string `json:"type"`
	MessageID string `json:"message_id"`
	Chat      string `json:"chat"`
	Note      string `json:"note,omitempty"`
}
type Voter struct {
	Address  string `json:"-"`
	PersonID string `json:"person_id"`
	Name     string `json:"name"`
}
type PollOption struct {
	Name   string  `json:"name"`
	Votes  *int    `json:"votes"`
	Voters []Voter `json:"voters"`
}
type PollReading struct {
	Question        string       `json:"question"`
	Multiple        bool         `json:"multiple"`
	SelectableCount int          `json:"selectable_count"`
	Options         []PollOption `json:"options"`
	TotalVoters     *int         `json:"total_voters"`
	VotersAvailable bool         `json:"voters_available"`
	CountsComplete  bool         `json:"counts_complete"`
}
