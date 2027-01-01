package chat

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// Managed control operations and unresolved delivery disposition.
const (
	Queue      = "queue"
	Edit       = "edit"
	Withdraw   = "withdraw"
	Pause      = "pause"
	CancelEdit = "cancel_edit"
	Resume     = "resume"
	Steer      = "steer"
	Native     = "command"
	Settings   = "settings"
	Workflow   = "workflow"
	Uncertain  = "uncertain"
)

// Request carries the guards specific to a single operation, not a global activity cursor.
type Request struct {
	// Binding preserves the selected catalog entry even if it disappears.
	Binding mo.Option[PromptBinding]
	// EditOwner guards a single editing session across tab-local item switches.
	EditOwner string
	// CorrectionID identifies the Steer submission targeted by a separate mutation.
	CorrectionID string
	// Images holds uploaded or retained image parts for the request.
	Images []ImageInput
	// Text, Command, Workflow, RunID, and CatalogRevision carry operation-specific input and catalog guards.
	Text, Command, Workflow, RunID, CatalogRevision string
	// ItemID, Revision, AttemptID, Epoch, and CapabilityRevision guard against stale state or choices.
	ItemID, Revision, AttemptID, Epoch, CapabilityRevision int64
	// Choice holds the requested model and optional thinking level.
	Choice Selection
}

// Message keeps its identity and position across edits, claims and returns.
type Message struct {
	// Binding isolates a prompt-bound entry until dispatch or an explicit edit.
	Binding mo.Option[PromptBinding]
	// Images holds metadata for image attachments retained on this message.
	Images []Image
	// ID is the chat-local message identifier; Revision increments on every edit or hold return.
	ID, Revision int64
	// Text is the message body.
	Text string
}

// Action is a command or targeted steer, never an ordinary attempt.
type Action struct {
	// Binding identifies the entry to revalidate before steering.
	Binding mo.Option[PromptBinding]
	// Images holds metadata for images attached to a steering action.
	Images []Image
	// ID, Kind, and Text identify the action, its operation kind, and submitted text.
	ID, Kind, Text string
	// AttemptID and CapabilityRevision bind the action to the targeted attempt and capability snapshot.
	AttemptID, CapabilityRevision int64
}

type (
	// Selection requests a model and, when nonempty, a specific thinking level.
	Selection struct {
		// Model is the selected backend model identifier.
		Model string
		// Thinking is the optional thinking level override for Model.
		Thinking string
	}
	// Model contains only choices available on this session.
	Model struct {
		// Name is the model identifier advertised by the session.
		Name string
		// Thinking lists supported thinking level values for Name.
		Thinking  []string
		ModelOnly bool // The model can be selected without a thinking override.
	}
)

// Catalog entry kinds distinguish immediate actions from prompt invocations.
const (
	Standalone  = "standalone"
	PromptBound = "prompt_bound"
)

// PromptBinding captures the exact advertised invocation selected in one snapshot.
type PromptBinding struct {
	Token              string // Driver-published first word.
	Kind               string // Only prompt-bound entries can accompany ordinary input.
	Epoch              int64  // Handle generation.
	CapabilityRevision int64  // Catalog snapshot.
}

// matches reports whether an edit kept the original leading invocation.
func (b PromptBinding) matches(text string) bool {
	return strings.HasPrefix(text, "/") && strings.Fields(text)[0] == b.Token
}

// sameInvocation reports whether two bindings identify the same advertised skill token and kind.
func (b PromptBinding) sameInvocation(other PromptBinding) bool {
	return b.Token == other.Token && b.Kind == other.Kind
}

// ErrStalePrompt prevents a removed invocation from becoming plain text.
var ErrStalePrompt = errors.New(
	"could not verify the skill in this session. After reconnecting, wait for the skill list to load before retrying",
)

// Command identifies an advertised slash command and its origin.
type Command struct {
	Kind        string // Standalone operation or prompt-bound invocation.
	Description string // Purpose provided by the active session.
	// Name is the slash-prefixed command token.
	Name string
	// Source identifies where the command originated.
	Source string
}

// Capabilities is replaced as a unit for a single handle generation.
type Capabilities struct {
	// Images includes fixed and non-selectable models. An unnamed session uses the empty key.
	Images map[string]ImageLimits
	// SteerImages reports whether steering actions accept image attachments.
	SteerImages bool
	// Revision increments whenever the session publishes a new capability snapshot.
	Revision int64
	// Effective holds the model and thinking level confirmed by the live handle.
	Effective mo.Option[Selection]
	// Models lists the selectable models and their supported thinking levels.
	Models []Model
	// Commands lists native slash commands advertised by the session.
	Commands []Command
	// CommandsPending distinguishes discovery in progress from an advertised empty inventory.
	CommandsPending bool
	// Steer reports whether the live handle supports mid-turn steering.
	Steer bool
	// Compact reports support for dedicated native context compaction.
	Compact bool
	// Provisional reports whether Models and Images were seeded from cached orchestrator state rather than a live handle.
	Provisional bool
	// ImageKnown reports whether Images authoritatively describes image support for Models.
	ImageKnown bool
}

// HasModel reports whether name is present in the advertised selectable model list.
func (c Capabilities) HasModel(name string) bool {
	return modelsContain(c.Models, name)
}

// SameInventory reports whether c and other describe the same model list, thinking levels, and image limits.
func (c Capabilities) SameInventory(other Capabilities) bool {
	if c.ImageKnown != other.ImageKnown || !maps.Equal(c.Images, other.Images) {
		return false
	}
	return slices.EqualFunc(c.Models, other.Models, func(a, b Model) bool {
		return a.Name == b.Name && a.ModelOnly == b.ModelOnly && slices.Equal(a.Thinking, b.Thinking)
	})
}

// ImageBudget reports the discovered allowances for a selection and operation.
func (c Capabilities) ImageBudget(choice Selection, steer bool) ImageLimits {
	limits := c.Images[choice.Model]
	if !limits.Supported || steer && (!c.Steer || !c.SteerImages) {
		return ImageLimits{}
	}
	return limits
}

// Controls holds chat-specific choices independent of individual attempts.
type Controls struct {
	// LastID allocates chat-local message IDs; QueueRevision increments on queue state changes.
	LastID, QueueRevision int64
	// SteeringRevision advances on committed Steering content, visibility, or availability changes.
	SteeringRevision int64
	// EditItemID identifies the Queue boundary; zero with an owner holds the full Queue.
	EditItemID int64
	// EditOwner authorizes only release of the temporary edit hold.
	EditOwner string
	// EncodedOverflow records a definitely-unsent rejection until the request changes.
	EncodedOverflow string
	// EncodedOverflowModel is the model that rejected the head group; an empty name is valid.
	EncodedOverflowModel string
	// Paused requires explicit recovery, independently of any editor.
	Paused bool
	// Capabilities holds the latest snapshot advertised by the live handle.
	Capabilities Capabilities
	// SettingsRevision tracks Desired updates; UsedRevision records the last applied revision.
	SettingsRevision, UsedRevision int64
	// Desired holds the user-selected model and thinking override for subsequent turns.
	Desired mo.Option[Selection]
	// Hold records the pre-write selection or image-limit reason that paused the queue.
	Hold mo.Option[HoldNotice]
}

// clearEncodedOverflow forgets rejection evidence for the previous model or head group.
func (c *Controls) clearEncodedOverflow() {
	c.EncodedOverflow, c.EncodedOverflowModel = "", ""
}

// Held reports a full Queue hold; item-specific holds only bound the claim prefix.
func (c Controls) Held() bool { return c.Paused || c.legacyEditHold() }

// legacyEditHold reports a persisted edit hold without a known Queue boundary.
func (c Controls) legacyEditHold() bool { return c.EditOwner != "" && c.EditItemID == 0 }

// guardEdit validates ownership and target before granting or consuming release authority.
func (c *Controls) guardEdit(kind, owner string, itemID int64, head bool) bool {
	switch kind {
	case Pause:
		if strings.TrimSpace(owner) == "" {
			return false
		}
		// Recovery must not move another editor's boundary. A legacy full hold begins at the head.
		if c.EditOwner != "" && c.EditOwner != owner {
			validTarget := c.EditItemID == itemID || c.legacyEditHold() && head
			if !validTarget {
				return false
			}
		}
		c.EditOwner, c.EditItemID = owner, itemID
	case Edit, CancelEdit:
		if c.EditOwner == "" || c.EditOwner != owner || c.EditItemID != 0 && c.EditItemID != itemID {
			return false
		}
		c.EditOwner, c.EditItemID = "", 0
	case Withdraw:
		if c.EditItemID == itemID {
			c.EditOwner, c.EditItemID = "", 0
		}
	default:
		return false
	}
	return true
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
	return modelsSupport(c.Models, v)
}

// modelsSupport checks whether models contains v.Model with an allowed thinking level.
func modelsSupport(models []Model, v Selection) bool {
	for _, model := range models {
		if model.Name == v.Model && v.Model != "" {
			return slices.Contains(model.Thinking, v.Thinking) || model.ModelOnly && v.Thinking == ""
		}
	}
	return false
}

// modelsContain reports whether models includes a non-empty entry matching name.
func modelsContain(models []Model, name string) bool {
	if name == "" {
		return false
	}
	for _, model := range models {
		if model.Name == name {
			return true
		}
	}
	return false
}

// ConfirmsFixed reports whether a live fixed-model session without selectable inventory confirms v.
func (c Capabilities) ConfirmsFixed(v Selection) bool {
	return len(c.Models) == 0 && !c.Provisional && c.Revision > 0 && c.Confirms(v)
}

// ConfirmsSelection reports whether live capabilities confirm v either within the selectable inventory
// or on a live fixed-model session without selectable inventory.
func (c Capabilities) ConfirmsSelection(v Selection) bool {
	return c.Confirms(v) && (c.Supports(v) || c.ConfirmsFixed(v))
}

// CanApplySaved permits applying or retaining an already admitted selection, including
// confirmed live fixed-model sessions without selectable inventory and model switches
// that must discover dependent thinking levels. Dispatch still requires confirmation.
func (c Capabilities) CanApplySaved(v Selection) bool {
	if c.Supports(v) || c.ConfirmsFixed(v) {
		return true
	}
	model := Selection{
		Model:    v.Model,
		Thinking: "",
	}
	return !c.Confirms(model) && c.Supports(model)
}

// Advertises requires the requested command to match the draft.
func (c Capabilities) Advertises(text, name string) bool {
	parts := strings.Fields(text)
	if len(parts) == 0 || parts[0] != name || !strings.HasPrefix(name, "/") {
		return false
	}
	for _, cmd := range c.Commands {
		if cmd.Name == name && cmd.Kind == Standalone {
			return true
		}
	}
	return false
}

// Prompt resolves only leading invocation tokens; embedded references are ordinary text.
func (s State) Prompt(text string) mo.Option[PromptBinding] {
	if !strings.HasPrefix(text, "/") {
		return mo.None[PromptBinding]()
	}
	token := strings.Fields(text)[0]
	caps := s.Controls.Capabilities
	for _, cmd := range caps.Commands {
		if cmd.Kind == PromptBound && cmd.Name == token {
			return mo.Some(PromptBinding{
				Token:              token,
				Kind:               cmd.Kind,
				Epoch:              s.Epoch,
				CapabilityRevision: caps.Revision,
			})
		}
	}
	return mo.None[PromptBinding]()
}

// BindPrompt classifies typed input and checks an explicit binding against the live session.
func (s State) BindPrompt(kind string, r *Request) bool {
	switch kind {
	case Native:
		return r.Binding.IsNone()
	case Send, Queue, Edit, Steer:
	default:
		return true
	}
	// Keeping a removed token on edit cannot turn a pending skill into ordinary text.
	if kind == Edit && r.Binding.IsNone() {
		for _, item := range s.Queue {
			if old, ok := item.Binding.Get(); ok && item.ID == r.ItemID && old.matches(r.Text) {
				r.Binding = item.Binding
				break
			}
		}
	}
	current := s.Prompt(r.Text)
	// Settings changes or reopens can rotate guards without changing the advertised skill.
	if old, ok := r.Binding.Get(); ok {
		now, has := current.Get()
		if !has || !old.sameInvocation(now) {
			return false
		}
	}
	r.Binding = current
	return true
}

// CheckPrompts fences a frozen group against changes before the first native write.
func (s State) CheckPrompts(messages []Message) error {
	for _, m := range messages {
		if HasCompactPrefix(m.Text) {
			return ErrReservedCompact
		}
		// Reopening or changing settings can rotate guards without changing the invocation.
		old, had := m.Binding.Get()
		now, has := s.Prompt(m.Text).Get()
		if had != has || (had && !old.sameInvocation(now)) {
			return ErrStalePrompt
		}
	}
	return nil
}

// CanQueue allows follow-ups behind an admitted turn or compaction.
func (s State) CanQueue() bool {
	return !s.Stopping && (s.InFlight() || s.pendingStart() || s.Compaction.IsSome())
}

// CanSteer admits corrections only against an identified reply with established support.
func (s State) CanSteer() bool {
	caps := s.Controls.Capabilities
	return s.correctionTarget() && caps.Revision > 0 && caps.Steer
}

// correctionTarget reports whether the original ordinary reply remains live for corrections.
func (s State) correctionTarget() bool {
	return !s.Stopping && !s.Blocked && !s.ClosedToCorrections && s.InFlight() && s.Epoch > 0 &&
		s.Version.AttemptID > 0 &&
		(s.Delivery == execution.Preparing || s.Delivery == execution.Dispatching || s.Delivery == execution.Acknowledged)
}

// UnavailableSelection reports whether the saved Desired choice is rejected by the current catalog or live session.
func (s State) UnavailableSelection() bool {
	desired, ok := s.Controls.Desired.Get()
	if !ok {
		return false
	}
	caps := s.Controls.Capabilities
	if len(caps.Models) > 0 || (!caps.Provisional && caps.Revision > 0) {
		return !caps.CanApplySaved(desired)
	}
	return false
}

// CanEditSettings reports whether the operator may choose or repair next-turn model settings.
func (s State) CanEditSettings() bool {
	return s.releasableIdle() || s.CanQueue() ||
		(!s.Stopping && !s.Blocked && s.Status == Starting && s.Active.IsNone())
}

// CanSelectWorkflow permits a durable workflow change between turns.
func (s State) CanSelectWorkflow() bool { return s.releasableIdle() }

// CanResume permits explicit queue recovery between turns once startup is no longer pending.
func (s State) CanResume() bool {
	return !s.Blocked && !s.UnavailableSelection() && s.releasableIdle() &&
		s.Controls.Paused && len(s.prefix()) > 0 && s.Overflow() == ""
}

// Current binds a selection to its originating snapshot.
func (s State) Current(r Request) bool {
	return s.Epoch == r.Epoch && s.Controls.Capabilities.Revision == r.CapabilityRevision
}

// Select changes only the desired pair for the next ordinary turn.
func (s *State) Select(r Request) bool {
	c := &s.Controls
	if !s.CanEditSettings() || !s.Current(r) || r.Revision != c.SettingsRevision ||
		!c.Capabilities.Supports(r.Choice) {
		return false
	}
	c.SettingsRevision++
	if s.QueueModel() != r.Choice.Model {
		c.clearEncodedOverflow()
	}
	c.Desired = mo.Some(r.Choice)
	if hold, ok := c.Hold.Get(); ok {
		if hold.Kind == HoldSelection || (hold.Kind == HoldImageLimit && s.Overflow() == "") {
			c.Hold = mo.None[HoldNotice]()
		}
	}
	return true
}

// NewMessage allocates a chat-local ID independent of accepted attempts.
func (s *State) NewMessage(text string, images []Image) Message {
	s.Controls.LastID++
	return Message{
		Binding:  s.Prompt(text),
		Images:   images,
		ID:       s.Controls.LastID,
		Revision: 1,
		Text:     text,
	}
}

// QueueChange describes the touched item and any final claim in one writer decision.
type QueueChange struct {
	// Item identifies the mutation for reconciliation.
	Item Message
	// Claimed freezes membership after release.
	Claimed []Message
}

// MutateQueue applies the item guard before changing either hold.
func (s *State) MutateQueue(kind string, r Request, images []Image) (QueueChange, bool) {
	if kind == Queue {
		return s.appendQueue(r.Text, images)
	}
	c := &s.Controls
	var result QueueChange
	for n, m := range s.Queue {
		if m.ID != r.ItemID || m.Revision != r.Revision {
			continue
		}
		prior := s.prefix()
		takeover := kind == Pause && c.EditOwner != "" && c.EditOwner != r.EditOwner
		newHold := kind == Pause && (c.EditOwner != r.EditOwner || c.EditItemID != r.ItemID)
		if !c.guardEdit(kind, r.EditOwner, r.ItemID, n == 0) {
			return result, false
		}
		c.QueueRevision++
		if kind == Edit || kind == Withdraw {
			m = s.updatePending(n, kind, r, images)
		} else if newHold {
			// Fence requests prepared before this editor acquired the member.
			m.Revision++
			s.Queue = slices.Clone(s.Queue)
			s.Queue[n] = m
		}
		result.Item = m
		if takeover {
			// Recovery changes ownership, not the eligible prefix or its pause.
			return result, true
		}
		if !slices.EqualFunc(prior, s.prefix(), sameQueueInput) {
			c.clearEncodedOverflow()
		}
		result.Claimed, _ = s.Claim(false)
		return result, true
	}
	return result, false
}

// appendQueue admits a new member without changing the active edit boundary.
func (s *State) appendQueue(text string, images []Image) (QueueChange, bool) {
	var result QueueChange
	if !s.CanQueue() {
		return result, false
	}
	prior := s.prefix()
	result.Item = s.NewMessage(text, images)
	s.Queue = append(slices.Clone(s.Queue), result.Item)
	if len(prior) != len(s.prefix()) {
		s.Controls.clearEncodedOverflow()
	}
	s.Controls.QueueRevision++
	return result, true
}

// sameQueueInput compares the saved inputs that contribute to encoded overflow evidence.
func sameQueueInput(a, b Message) bool {
	return a.ID == b.ID && a.Text == b.Text && a.Binding == b.Binding && slices.Equal(a.Images, b.Images)
}

// updatePending replaces or removes a Queue item without modifying the original slice.
func (s *State) updatePending(n int, kind string, r Request, images []Image) Message {
	m := s.Queue[n]
	m.Revision++
	s.Queue = slices.Clone(s.Queue)
	if kind == Withdraw {
		s.Queue = slices.Delete(s.Queue, n, n+1)
		if hold, ok := s.Controls.Hold.Get(); ok && hold.ItemID == m.ID {
			s.Controls.Hold = mo.None[HoldNotice]()
		}
		if len(s.Queue) == 0 {
			s.Controls.Paused = false
			s.Controls.EditOwner, s.Controls.EditItemID = "", 0
			s.Controls.Hold = mo.None[HoldNotice]()
		}
	} else {
		m.Text, m.Images, m.Binding = r.Text, images, s.Prompt(r.Text)
		s.Queue[n] = m
		if hold, ok := s.Controls.Hold.Get(); ok && hold.Kind == HoldImageLimit &&
			hold.ItemID == m.ID && s.Overflow() == "" {
			s.Controls.Hold = mo.None[HoldNotice]()
		}
	}
	return m
}

// prefix stops at the earlier of the edit boundary and the first isolated prompt.
func (s State) prefix() []Message {
	if s.Controls.legacyEditHold() {
		return nil
	}
	for i, m := range s.Queue {
		if m.ID != 0 && m.ID == s.Controls.EditItemID {
			return s.Queue[:i]
		}
		if m.Binding.IsSome() {
			return s.Queue[:max(i, 1)]
		}
	}
	return s.Queue
}

// QueueModel selects the model that will receive the next claim.
func (s State) QueueModel() string {
	c := s.Controls
	return c.Desired.OrElse(c.Capabilities.Effective.OrElse(s.ConfiguredSelection.OrEmpty())).Model
}

// RecordOverflow blocks only the model that rejected the request, not a newer selection.
func (s *State) RecordOverflow(model, diagnostic string) {
	if model == s.QueueModel() {
		s.Controls.EncodedOverflow = diagnostic
		s.Controls.EncodedOverflowModel = model
	}
}

// ApplyCapabilities installs a snapshot and drops encoded overflow for a different queue model.
func (s *State) ApplyCapabilities(caps Capabilities) {
	s.Controls.Capabilities = caps
	if caps.Revision > 0 && s.Controls.EncodedOverflowModel != s.QueueModel() {
		s.Controls.clearEncodedOverflow()
	}
}

// Overflow combines the current image budget with native pre-write evidence for the head group.
func (s State) Overflow() string {
	group := s.prefix()
	if len(group) == 0 {
		return ""
	}
	if err := s.ImageBudget(false).CheckGroup(group); err != nil {
		return err.Error()
	}
	return s.Controls.EncodedOverflow
}

// PauseOnOverflow freezes recovery without disturbing the current editor or queue membership.
func (s *State) PauseOnOverflow() {
	if len(s.Queue) > 0 && !s.Controls.Paused && s.Overflow() != "" {
		s.Controls.Paused = true
		s.Controls.QueueRevision++
	}
}

// Claim freezes one FIFO turn or imposes a recovery hold without consuming any part.
func (s *State) Claim(resume bool) ([]Message, bool) {
	if !s.canClaim(resume) {
		return nil, false
	}
	group := s.prefix()
	s.Queue = s.Queue[len(group):]
	s.Controls.QueueRevision++
	s.Controls.Paused = false
	s.Controls.Hold = mo.None[HoldNotice]()
	return slices.Clip(group), true
}

// canClaim evaluates resume or automatic claim eligibility, imposing a recovery pause when blocked.
func (s *State) canClaim(resume bool) bool {
	if resume {
		return s.CanResume()
	}
	if !s.releasableIdle() || s.Controls.Held() || len(s.prefix()) == 0 {
		return false
	}
	if s.UnavailableSelection() {
		s.Controls.Paused = true
		s.Controls.QueueRevision++
		return false
	}
	s.PauseOnOverflow()
	return !s.Controls.Paused
}

// HoldForStop pauses the root queue and invalidates outstanding steering requests.
func (s *State) HoldForStop() {
	s.Hold(nil)
	s.Controls.SteeringRevision++
}

// Hold pauses Queue recovery and restores only definitely unsubmitted work.
func (s *State) Hold(unsent []Message) []Message {
	returned := slices.Clone(unsent)
	for i := range returned {
		returned[i].Revision++
	}
	if len(returned) > 0 {
		s.Queue = slices.Concat(returned, s.Queue)
		s.Controls.clearEncodedOverflow()
	}
	if len(s.Queue) > 0 {
		s.Controls.QueueRevision++
	}
	s.Controls.Paused = len(s.Queue) > 0
	return returned
}
