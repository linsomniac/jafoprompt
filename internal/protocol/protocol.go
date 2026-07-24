package protocol

const (
	RecordSeparator = byte(0x1f)
	RecordCache     = byte('C')
	RecordDone      = byte('E')
	RecordPrimary   = byte('P')
	RecordRight     = byte('R')
	RecordTransient = byte('T')
)

type ShellRequest struct {
	Command    string `json:"command"`
	ID         uint64 `json:"id,omitempty"`
	CWD        string `json:"cwd,omitempty"`
	Status     int    `json:"status,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Columns    int    `json:"columns,omitempty"`
	GitCache   string `json:"git_cache,omitempty"`
}
