package tmux

import (
	"encoding/json/v2"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/usecase/operator"
)

// SavedSelections asks the original terminal profile to interpret its immutable selections.
func (s *Service) SavedSelections(saved operator.SavedLaunch) (operator.LaunchSelection, error) {
	var snapshot launchSnapshot
	if err := json.Unmarshal(saved.Snapshot, &snapshot); err != nil {
		return operator.LaunchSelection{}, err
	}
	reg, ok := s.profiles[snapshot.Profile]
	if !ok {
		return operator.LaunchSelection{}, fmt.Errorf("unknown terminal profile %q", snapshot.Profile)
	}
	profile, ok := reg.Compatibility.Default()
	if !ok {
		return operator.LaunchSelection{}, fmt.Errorf(
			"terminal profile %q has no compatibility routes",
			snapshot.Profile,
		)
	}
	agent, model := profile.Selections(snapshot.Agent, snapshot.Model, snapshot.ExtraArgs)
	if saved.HasManagedAgent {
		agent = ""
	}
	return operator.LaunchSelection{
		BackendAgent: agent,
		Model:        model,
	}, nil
}
