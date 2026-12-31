package suggestions

import "strings"

// History budgets count UTF-8 bytes of the filtered input, not provider tokens.
const (
	highWater   = 64 << 10
	lowWater    = 32 << 10
	titlePrefix = "Chat: "
	separator   = "\n\n"
)

// epoch retains only the main chat prefix and fixed backend settings.
type epoch struct {
	session Session // Operations bound when the epoch opens.
	cursor  int64   // Durable settlement position of the last successful append.
	input   string  // Full filtered prompt, excluding all generator replies.
}

// retire closes the owned session before abandoning its cursor or reseeding.
func (e *epoch) retire() {
	if e.session.Close != nil {
		e.session.Close()
		*e = epoch{}
	}
}

// extend keeps the existing bytes unchanged for provider prefix caching.
func (e epoch) extend(turns []string) (string, bool) {
	if len(turns) == 0 {
		return "", true
	}
	var input strings.Builder
	input.WriteString(e.input)
	for _, turn := range turns {
		if input.Len()+len(separator)+len(turn) > highWater {
			return "", false
		}
		input.WriteString(separator)
		input.WriteString(turn)
	}
	return input.String(), true
}

// seed keeps the title and most recent complete snapshots below the low-water mark.
func seed(h History) string {
	var input strings.Builder
	input.WriteString(titlePrefix)
	input.WriteString(h.Title)
	remaining := lowWater - input.Len()
	first := len(h.Turns)
	for first > 0 {
		remaining -= len(separator) + len(h.Turns[first-1])
		if remaining < 0 {
			break
		}
		first--
	}
	for _, turn := range h.Turns[first:] {
		input.WriteString(separator)
		input.WriteString(turn)
	}
	return input.String()
}
