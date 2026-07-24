package protocol

import "github.com/linsomniac/jafoprompt/internal/gitstatus"

const (
	RecordSeparator = byte(0x1f)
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
}

type GitRequest struct {
	Type       string `json:"type"`
	Generation uint64 `json:"generation"`
	CWD        string `json:"cwd"`
}

type GitResponse struct {
	Type       string            `json:"type"`
	Generation uint64            `json:"generation"`
	Repo       string            `json:"repo,omitempty"`
	Status     *gitstatus.Status `json:"status,omitempty"`
	Stale      bool              `json:"stale,omitempty"`
	Initial    bool              `json:"initial,omitempty"`
}
