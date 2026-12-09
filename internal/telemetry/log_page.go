package telemetry

const (
	LogCapacity = 5000
	LogPageSize = 200
)

// Through fixes the inclusive upper bound for subsequent pages of Source.
// A first read leaves Through zero and can resume from a previous Source.
type LogPageRequest struct {
	Source  string `json:"source,omitempty"`
	After   int64  `json:"after"`
	Through int64  `json:"through,omitempty"`
	Limit   int    `json:"limit"`
}

type LogPage struct {
	Source  string     `json:"source"`
	Oldest  int64      `json:"oldest"`
	High    int64      `json:"high"`
	Entries []LogEntry `json:"entries"`
}
