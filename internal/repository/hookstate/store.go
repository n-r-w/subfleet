// Package hookstate persists local client-hook conversation bindings using file locking and atomic replacement.
package hookstate

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/clienthook"
)

const (
	// stateFileName stores local conversation-to-orchestrator bindings inside the state directory.
	stateFileName = "hook-state.json"

	// stateLockName serializes concurrent hook processes updating hook-state.json.
	stateLockName = "hook-state.lock"

	// stateTempPattern creates same-directory temp files for atomic state replacement.
	stateTempPattern = "hook-state-*.tmp"

	// stateDirPerm restricts the state directory to the current user.
	stateDirPerm os.FileMode = 0o700

	// stateFilePerm restricts bearer tokens stored in hook-state.json to the current user.
	stateFilePerm os.FileMode = 0o600
)

// conversationRecord is the on-disk JSON representation of one client conversation's hook state.
type conversationRecord struct {
	// InstructionDigest records the digest of instructions already injected for the conversation.
	InstructionDigest string `json:"instruction_digest,omitempty"`
	// OrchestratorToken holds the bearer token bound to the conversation.
	OrchestratorToken string `json:"orchestrator_token,omitempty"`
	// LastCheckpointStep tracks the highest conversation step already processed by hooks.
	LastCheckpointStep int64 `json:"last_checkpoint_step"`
	// UpdatedAt records the UTC timestamp of the last modification to this entry.
	UpdatedAt time.Time `json:"updated_at"`
}

// stateDocument is the on-disk JSON schema of hook-state.json.
type stateDocument struct {
	// Conversations maps client conversation IDs to their persisted hook records.
	Conversations map[string]conversationRecord `json:"conversations"`
}

// Store persists local conversation bindings with file locking and atomic replacement.
type Store struct {
	// dir is the filesystem directory holding the lock file and hook-state.json.
	dir string
}

var _ clienthook.StateStore = (*Store)(nil)

// New creates a store backed by stateDir.
func New(stateDir string) *Store {
	return &Store{dir: stateDir}
}

// Load returns the saved state for conversationID or a zero state with LastCheckpointStep = NoCheckpoint.
func (s *Store) Load(conversationID string) (clienthook.ConversationState, error) {
	if s == nil || s.dir == "" || conversationID == "" {
		return defaultConversationState(), nil
	}
	var result clienthook.ConversationState
	err := s.withLock(false, func(doc *stateDocument) (bool, error) {
		entry, ok := doc.Conversations[conversationID]
		if !ok {
			result = defaultConversationState()
			return false, nil
		}
		result = clienthook.ConversationState{
			InstructionDigest:  entry.InstructionDigest,
			OrchestratorToken:  entry.OrchestratorToken,
			LastCheckpointStep: entry.LastCheckpointStep,
			UpdatedAt:          entry.UpdatedAt,
		}
		return false, nil
	})
	return result, err
}

// SaveSessionStart binds conversationID to token and resets LastCheckpointStep to NoCheckpoint.
func (s *Store) SaveSessionStart(conversationID, token, digest string) error {
	if s == nil || s.dir == "" || conversationID == "" {
		return nil
	}
	return s.withLock(true, func(doc *stateDocument) (bool, error) {
		if token == "" && digest == "" {
			_, exists := doc.Conversations[conversationID]
			delete(doc.Conversations, conversationID)
			return exists, nil
		}
		doc.Conversations[conversationID] = conversationRecord{
			InstructionDigest:  digest,
			OrchestratorToken:  token,
			LastCheckpointStep: clienthook.NoCheckpoint,
			UpdatedAt:          time.Now().UTC(),
		}
		return true, nil
	})
}

// UpdateToken updates the saved orchestrator token while preserving any recorded checkpoint step.
func (s *Store) UpdateToken(conversationID, token string) error {
	if s == nil || s.dir == "" || conversationID == "" || token == "" {
		return nil
	}
	return s.withLock(true, func(doc *stateDocument) (bool, error) {
		entry, ok := doc.Conversations[conversationID]
		if !ok {
			entry = defaultConversationRecord()
		}
		if entry.OrchestratorToken == token {
			return false, nil
		}
		entry.OrchestratorToken = token
		entry.UpdatedAt = time.Now().UTC()
		doc.Conversations[conversationID] = entry
		return true, nil
	})
}

// SetCheckpoint updates LastCheckpointStep while preserving any saved orchestrator token.
func (s *Store) SetCheckpoint(conversationID string, step int64) error {
	if s == nil || s.dir == "" || conversationID == "" {
		return nil
	}
	return s.withLock(true, func(doc *stateDocument) (bool, error) {
		entry, ok := doc.Conversations[conversationID]
		if !ok {
			entry = defaultConversationRecord()
		}
		entry.LastCheckpointStep = step
		entry.UpdatedAt = time.Now().UTC()
		doc.Conversations[conversationID] = entry
		return true, nil
	})
}

// defaultConversationState returns an empty conversation entry with no processed checkpoint.
func defaultConversationState() clienthook.ConversationState {
	return clienthook.ConversationState{
		InstructionDigest:  "",
		OrchestratorToken:  "",
		LastCheckpointStep: clienthook.NoCheckpoint,
		UpdatedAt:          time.Time{},
	}
}

// defaultConversationRecord returns an empty on-disk conversation record with no processed checkpoint.
func defaultConversationRecord() conversationRecord {
	return conversationRecord{
		InstructionDigest:  "",
		OrchestratorToken:  "",
		LastCheckpointStep: clienthook.NoCheckpoint,
		UpdatedAt:          time.Time{},
	}
}

// withLock serializes read-modify-write access to hook-state.json across hook invocations.
func (s *Store) withLock(createDir bool, fn func(*stateDocument) (bool, error)) error {
	if createDir {
		if err := os.MkdirAll(s.dir, stateDirPerm); err != nil {
			return fmt.Errorf("create hook state directory: %w", err)
		}
	} else if _, err := os.Stat(s.dir); errors.Is(err, os.ErrNotExist) {
		empty := stateDocument{Conversations: make(map[string]conversationRecord)}
		_, callErr := fn(&empty)
		return callErr
	}

	lockPath := filepath.Join(s.dir, stateLockName)
	//nolint:gosec // lockPath is constructed from the configured state directory and a constant file name.
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, stateFilePerm)
	if err != nil {
		return fmt.Errorf("open hook state lock: %w", err)
	}
	defer func() { _ = lockFile.Close() }()

	if flockErr := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); flockErr != nil {
		return fmt.Errorf("lock hook state: %w", flockErr)
	}
	defer func() { _ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN) }()

	doc, err := s.readDocument()
	if err != nil {
		return err
	}
	changed, err := fn(&doc)
	if err != nil || !changed {
		return err
	}
	return s.writeDocument(doc)
}

// readDocument loads hook-state.json, returning an empty document if the file does not exist.
func (s *Store) readDocument() (stateDocument, error) {
	path := filepath.Join(s.dir, stateFileName)
	//nolint:gosec // path is constructed from the configured state directory and a constant file name.
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || len(data) == 0 {
		return stateDocument{Conversations: make(map[string]conversationRecord)}, nil
	}
	if err != nil {
		return stateDocument{}, fmt.Errorf("read hook state: %w", err)
	}
	var doc stateDocument
	if unmarshalErr := json.Unmarshal(data, &doc); unmarshalErr != nil {
		// Recover cleanly from a corrupt local cache rather than permanently failing hooks.
		//nolint:nilerr // Corrupt local hook cache is reset instead of failing hooks.
		return stateDocument{Conversations: make(map[string]conversationRecord)}, nil
	}
	if doc.Conversations == nil {
		doc.Conversations = make(map[string]conversationRecord)
	}
	return doc, nil
}

// writeDocument atomically replaces hook-state.json via a same-directory temp file.
func (s *Store) writeDocument(doc stateDocument) error {
	data, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("encode hook state: %w", err)
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(s.dir, stateTempPattern)
	if err != nil {
		return fmt.Errorf("create temp hook state: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if chmodErr := tmp.Chmod(stateFilePerm); chmodErr != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp hook state: %w", chmodErr)
	}
	if _, writeErr := tmp.Write(data); writeErr != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp hook state: %w", writeErr)
	}
	if closeErr := tmp.Close(); closeErr != nil {
		return fmt.Errorf("close temp hook state: %w", closeErr)
	}
	if renameErr := os.Rename(tmpPath, filepath.Join(s.dir, stateFileName)); renameErr != nil {
		return fmt.Errorf("replace hook state: %w", renameErr)
	}
	cleanup = false
	return nil
}
