package session

import "time"

// AttachHint names a verified local tmux endpoint and pane while its handle is attached.
type AttachHint struct {
	SocketPath string
	PaneID     string
}

// HistoryEvent is one durable sequence entry with its original normalized payload.
type HistoryEvent struct {
	SessionID    string
	Seq          int64
	PromptNumber int64
	Kind         EventKind
	CreatedAt    time.Time
	Payload      []byte
}
