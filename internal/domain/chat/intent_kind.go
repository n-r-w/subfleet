package chat

// MayExecute reports whether an operator command can dispatch work or change its launch instructions.
func MayExecute(kind string) bool {
	switch kind {
	case Open, Send, Queue, Edit, CancelEdit, Resume, Steer, Native, Compact, Settings, Workflow:
		return true
	default:
		return false
	}
}
