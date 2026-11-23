package model

import "time"

type Event struct {
	Title          string     `json:"title"`
	Start          time.Time  `json:"start"`
	End            *time.Time `json:"end"`
	Timezone       string     `json:"timezone"`
	TimezoneSource string     `json:"timezone_source"`
	Location       string     `json:"location"`
	Link           string     `json:"link"`
	Description    string     `json:"description"`
	Canceled       bool       `json:"canceled"`
}
type EventReading struct {
	Event
	RSVPs          map[string][]Voter `json:"rsvps"`
	RSVPsAvailable bool               `json:"rsvps_available"`
}
