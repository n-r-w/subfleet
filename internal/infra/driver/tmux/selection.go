package tmux

import (
	"encoding/json/v2"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// SavedSelections asks the original terminal profile to interpret its immutable selections.
func (s *Service) SavedSelections(saved driver.SavedLaunch) (driver.LaunchSelection, error) {
	var snapshot launchSnapshot
	if err := json.Unmarshal(saved.Snapshot, &snapshot); err != nil {
		return driver.LaunchSelection{}, err
	}
	reg, ok := s.profiles[snapshot.Profile]
	if !ok {
		return driver.LaunchSelection{}, fmt.Errorf("unknown terminal profile %q", snapshot.Profile)
	}
	profile, ok := reg.Compatibility.Default()
	if !ok {
		return driver.LaunchSelection{}, fmt.Errorf(
			"terminal profile %q has no compatibility routes",
			snapshot.Profile,
		)
	}
	sel := profile.SavedSelections(snapshot.launchContext(""))
	if saved.HasManagedAgent {
		sel.BackendAgent = ""
	}
	return sel, nil
}
