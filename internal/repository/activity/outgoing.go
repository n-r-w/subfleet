package activity

import "encoding/json/v2"

// OutgoingException records the message's exceptional delivery result and original diagnostic.
type OutgoingException struct {
	Status     string `json:"status"`     // Delivery status, independent of the reply result.
	Diagnostic string `json:"diagnostic"` // Complete original cause.
}

// OutgoingChange is a cursor-bearing live update with no copy of the message body.
type OutgoingChange struct {
	Origin        string             `json:"origin"`                  // Ordinary attempt or correction scope.
	AttemptID     int64              `json:"attempt_id"`              // Original reply attempt.
	OperationID   string             `json:"operation_id,omitempty"`  // Affected Steer operation, if any.
	TargetCursor  int64              `json:"target_cursor,omitzero"`  // Cursor used to locate the exception.
	QueueRevision int64              `json:"queue_revision,omitzero"` // Membership revision on safe return.
	Returned      bool               `json:"returned,omitzero"`       // Positive safe-return fact.
	Exception     *OutgoingException `json:"exception,omitempty"`     // Terminal delivery exception, if any.
}

// Encode serializes the live journal reference without the message body.
func (c OutgoingChange) Encode() ([]byte, error) {
	return json.Marshal(c)
}

// DecodeOutgoingChange reads a live journal reference.
func DecodeOutgoingChange(raw string) (OutgoingChange, error) {
	var c OutgoingChange
	err := json.Unmarshal([]byte(raw), &c)
	return c, err
}
