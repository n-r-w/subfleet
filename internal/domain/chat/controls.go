package chat

import (
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// Managed control operations and unresolved delivery disposition.
const (
	Queue     = "queue"
	Edit      = "edit"
	Withdraw  = "withdraw"
	Pause     = "pause"
	Resume    = "resume"
	Steer     = "steer"
	Native    = "command"
	Settings  = "settings"
	Workflow  = "workflow"
	Uncertain = "uncertain"
)

// Request carries the guards specific to a single operation, not a global activity cursor.
type Request struct {
	Images                                                 []ImageInput
	Text, Command, Workflow, RunID, CatalogRevision        string
	ItemID, Revision, AttemptID, Epoch, CapabilityRevision int64
	Choice                                                 Selection
}

// Message keeps its identity and position across edits, claims and returns.
type Message struct {
	Images       []Image
	ID, Revision int64
	Text         string
}

// Action is a command or targeted steer, never an ordinary attempt.
type Action struct {
	Images                        []Image
	ID, Kind, Text                string
	AttemptID, CapabilityRevision int64
}

type (
	// Selection requests a model and, when nonempty, a specific thinking level.
	Selection struct{ Model, Thinking string }
	// Model contains only choices available on this session.
	Model struct {
		Name      string
		Thinking  []string
		ModelOnly bool // The model can be selected without a thinking override.
	}
)

// Command identifies an advertised slash command and its origin.
type Command struct{ Name, Source string }

// Capabilities is replaced as a unit for a single handle generation.
type Capabilities struct {
	// ImageCounts includes fixed and non-selectable models. An unnamed session uses the empty key.
	ImageCounts map[string]int
	ImageBytes  int32
	SteerImages bool
	Revision    int64
	Effective   mo.Option[Selection]
	Models      []Model
	Commands    []Command
	Steer       bool
}

// Controls holds chat-specific choices independent of individual attempts.
type Controls struct {
	LastID, QueueRevision          int64
	Paused                         bool
	Capabilities                   Capabilities
	SettingsRevision, UsedRevision int64
	Desired                        mo.Option[Selection]
}

// Pending includes a previously used override that the current handle must reapply.
func (c Controls) Pending() bool {
	desired, ok := c.Desired.Get()
	return c.SettingsRevision != c.UsedRevision || ok && !c.Capabilities.Confirms(desired)
}

// Confirms requires readback of every requested setting, not a particular default for an omitted one.
func (c Capabilities) Confirms(v Selection) bool {
	actual, ok := c.Effective.Get()
	return ok && actual.Model == v.Model && (v.Thinking == "" || actual.Thinking == v.Thinking)
}

// Supports checks the pair, not two independent catalogs.
func (c Capabilities) Supports(v Selection) bool {
	for _, model := range c.Models {
		if model.Name == v.Model && v.Model != "" {
			return slices.Contains(model.Thinking, v.Thinking) || model.ModelOnly && v.Thinking == ""
		}
	}
	return false
}

// CanApplySaved permits switching models to discover dependent levels for an
// already admitted selection. Dispatch still requires full support and readback.
func (c Capabilities) CanApplySaved(v Selection) bool {
	if c.Supports(v) {
		return true
	}
	model := Selection{
		Model:    v.Model,
		Thinking: "",
	}
	return !c.Confirms(model) && c.Supports(model)
}

// Reserved applies only to standalone local actions.
func Reserved(text string) bool {
	switch strings.TrimSpace(text) {
	case "/new", "/workflow", "/stop":
		return true
	}
	return false
}

// Advertises requires the requested command to match the draft.
func (c Capabilities) Advertises(text, name string) bool {
	parts := strings.Fields(text)
	if len(parts) == 0 || parts[0] != name || Reserved(name) || !strings.HasPrefix(name, "/") {
		return false
	}
	for _, cmd := range c.Commands {
		if cmd.Name == name {
			return true
		}
	}
	return false
}

// CanQueue prevents another input from entering a fenced conversation.
func (s State) CanQueue() bool { return !s.Stopping && s.InFlight() }

// CanSteer excludes a pending delivery and an unidentified native turn.
func (s State) CanSteer() bool {
	return s.CanQueue() && s.Delivery == execution.Acknowledged && s.Controls.Capabilities.Steer && s.Active.IsNone()
}

// CanSelectWorkflow permits a durable workflow change between turns.
func (s State) CanSelectWorkflow() bool { return s.CanSend() }

// CanResume allows a held queue to restart immediately or after the current turn.
func (s State) CanResume() bool {
	return !s.Blocked && (s.CanSend() || s.CanQueue()) && s.Controls.Paused && len(s.Queue) > 0
}

// Current binds a selection to its originating snapshot.
func (s State) Current(r Request) bool {
	return s.Epoch == r.Epoch && s.Controls.Capabilities.Revision == r.CapabilityRevision
}

// Select changes only the desired pair for the next ordinary turn.
func (s *State) Select(r Request) bool {
	c := &s.Controls
	if !s.CanSend() && !s.CanQueue() || !s.Current(r) || r.Revision != c.SettingsRevision ||
		!c.Capabilities.Supports(r.Choice) {
		return false
	}
	c.SettingsRevision++
	c.Desired = mo.Some(r.Choice)
	return true
}

// NewMessage allocates a chat-local ID independent of accepted attempts.
func (s *State) NewMessage(text string, images []Image) Message {
	s.Controls.LastID++
	return Message{
		Images:   images,
		ID:       s.Controls.LastID,
		Revision: 1,
		Text:     text,
	}
}

// MutateQueue returns the affected item; its stable ID orders the pending set.
func (s *State) MutateQueue(kind string, r Request, images []Image) (Message, bool) {
	if kind == Queue {
		if !s.CanQueue() {
			return Message{}, false
		}
		m := s.NewMessage(r.Text, images)
		s.Queue = append(slices.Clone(s.Queue), m)
		s.Controls.QueueRevision++
		return m, true
	}
	for n, m := range s.Queue {
		if m.ID != r.ItemID || m.Revision != r.Revision {
			continue
		}
		s.Controls.QueueRevision++
		if kind == Pause {
			s.Controls.Paused = true
			return m, true
		}
		m.Revision++
		s.Queue = slices.Clone(s.Queue)
		if kind == Withdraw {
			s.Queue = slices.Delete(s.Queue, n, n+1)
			if len(s.Queue) == 0 {
				s.Controls.Paused = false
			}
		} else {
			m.Text = r.Text
			m.Images = images
			s.Queue[n] = m
		}
		return m, true
	}
	return Message{}, false
}

// Claim consumes only the oldest pending item and never implicitly releases a pause.
func (s *State) Claim(resume bool) (Message, bool) {
	if resume {
		if !s.CanResume() || s.InFlight() {
			return Message{}, false
		}
	} else if !s.ReadyIdle() || s.Controls.Paused || len(s.Queue) == 0 {
		return Message{}, false
	}
	m := s.Queue[0]
	s.Queue = s.Queue[1:]
	s.Controls.QueueRevision++
	s.Controls.Paused = false
	return m, true
}

// Hold puts an unattempted claim back in front. Sent attempts are never retried.
func (s *State) Hold(unsent mo.Option[Message]) mo.Option[Message] {
	if m, ok := unsent.Get(); ok {
		m.Revision++
		unsent = mo.Some(m)
		s.Queue = append([]Message{m}, s.Queue...)
		s.Controls.QueueRevision++
	}
	s.Controls.Paused = len(s.Queue) > 0
	return unsent
}
