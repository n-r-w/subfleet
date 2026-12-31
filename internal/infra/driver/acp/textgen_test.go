//go:build !integration

package acp

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// textGenCapableMockProfile combines generated Profile and TextGenProfile mocks for delegation tests.
type textGenCapableMockProfile struct {
	*MockProfile
	*MockTextGenProfile
}

// TestServiceCheckTextGen validates profile lookup and optional TextGenProfile eligibility delegation.
func TestServiceCheckTextGen(t *testing.T) {
	t.Parallel()

	// Arrange an ACP service with a baseline profile and a TextGenProfile-capable profile.
	ctrl := gomock.NewController(t)
	baseProfile := NewMockProfile(ctrl)
	checked := textGenCapableMockProfile{
		MockProfile:        NewMockProfile(ctrl),
		MockTextGenProfile: NewMockTextGenProfile(ctrl),
	}
	wantErr := errors.New("conflicting launch flag")
	checkedBackend := policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       "agy",
		ExtraArgs: []string{"--agent", "other"},
		Env:       nil,
		Settings:  nil,
	}
	checked.MockTextGenProfile.EXPECT().ValidateTextGen(checkedBackend).Return(wantErr)

	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic:     {Label: "generic", DefaultEnv: nil, Profile: baseProfile},
		driver.Antigravity: {Label: "antigravity", DefaultEnv: nil, Profile: checked},
	}, "test")

	// Act by checking an unknown profile, a plain profile, and a TextGenProfile-capable profile.
	unknownErr := svc.CheckTextGen(policy.Backend{
		Driver:    driver.ACP,
		Profile:   "unknown",
		Bin:       "cli",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	genericErr := svc.CheckTextGen(policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Generic,
		Bin:       "cli",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	antigravityErr := svc.CheckTextGen(checkedBackend)

	// Assert unknown profiles fail, plain profiles pass, and TextGenProfile errors propagate.
	require.ErrorContains(t, unknownErr, "unknown ACP profile")
	require.NoError(t, genericErr)
	require.ErrorIs(t, antigravityErr, wantErr)
}
