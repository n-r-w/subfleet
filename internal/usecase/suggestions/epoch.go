package suggestions

import "strings"

// History budgets count UTF-8 bytes of the filtered input, not provider tokens.
const (
	highWater   = 64 << 10
	lowWater    = 32 << 10
	titlePrefix = "Chat: "
	separator   = "\n\n"
)

// epoch owns one backend session and its successfully submitted history prefix.
type epoch struct {
	session Session // Operations bound when the epoch opens.
	cursor  int64   // Durable settlement position of the last successful append.
	size    int     // Cumulative filtered input bytes.
}

// retire closes the owned session before abandoning its cursor or reseeding.
func (e *epoch) retire() {
	if e.session.Close != nil {
		e.session.Close()
		*e = epoch{}
	}
}

// delta joins only newly settled snapshots, stopping as soon as rollover is required.
func (e epoch) delta(turns []string) (string, bool) {
	var input strings.Builder
	for _, turn := range turns {
		if input.Len() > 0 {
			input.WriteString(separator)
		}
		if e.size+input.Len()+len(turn) > highWater {
			return "", false
		}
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
