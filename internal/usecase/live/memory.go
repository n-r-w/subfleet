package live

import (
	"maps"
	"slices"
)

// dirtyMemoryLimit caps the distinct conversations tracked between indexer reads.
const dirtyMemoryLimit = 4096

// MemoryWake returns the coalesced wake channel for committed history changes.
func (s *Service) MemoryWake() <-chan struct{} { return s.memoryWake }

// DrainDirtyMemory transfers pending history IDs and the overflow flag to the indexer.
func (s *Service) DrainDirtyMemory() ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids, fullScan := slices.Collect(maps.Keys(s.dirtyMemory)), s.fullMemoryScan
	clear(s.dirtyMemory)
	s.fullMemoryScan = false
	return ids, fullScan
}

// markMemoryDirtyLocked records an incremental update or schedules a full scan on overflow.
func (s *Service) markMemoryDirtyLocked(id string) {
	if !s.fullMemoryScan {
		if _, exists := s.dirtyMemory[id]; !exists {
			if len(s.dirtyMemory) == dirtyMemoryLimit {
				s.fullMemoryScan = true
			} else {
				s.dirtyMemory[id] = struct{}{}
			}
		}
	}
	select {
	case s.memoryWake <- struct{}{}:
	default:
	}
}
