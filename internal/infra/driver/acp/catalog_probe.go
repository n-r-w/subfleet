package acp

import (
	"context"
	"fmt"
	"regexp"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// credentialNamePattern matches secret-bearing env keys and header/field names in probe diagnostics.
const credentialNamePattern = `(?:authorization|token|secret|password|(?:x-)?api[_-]?key)`

// credentialKeyPattern and credentialValuePattern scrub secret env values and credential patterns from probe errors.
var (
	credentialKeyPattern   = regexp.MustCompile(`(?i)` + credentialNamePattern)
	credentialValuePattern = regexp.MustCompile(`(?i)(bearer[ \t]+|` + credentialNamePattern + `"?\s*[:=]\s*)` +
		`(?:"(?:\\.|[^"\\])*"|(?:(?:bearer|basic|token|apikey)[ \t]+)?[^"\s,;}]+)`)
)

// SupportsCatalogProbe reports whether the backend's ACP profile supports side-effect-free catalog probing.
func (s *Service) SupportsCatalogProbe(settings executionuc.ManagedSettings) bool {
	reg, err := s.lookupProfile(settings.Backend.Profile)
	if err != nil {
		return false
	}
	_, ok := reg.Profile.(CatalogProbeProfile)
	return ok
}

// ProbeModelCatalog resolves the backend executable, checks profile compatibility, probes models, and
// invalidates cached thinking entries for the backend on success.
func (s *Service) ProbeModelCatalog(
	ctx context.Context,
	settings executionuc.ManagedSettings,
) (chat.CatalogSnapshot, error) {
	reg, err := s.lookupProfile(settings.Backend.Profile)
	if err != nil {
		return chat.CatalogSnapshot{}, err
	}
	prober, ok := reg.Profile.(CatalogProbeProfile)
	if !ok {
		return chat.CatalogSnapshot{}, fmt.Errorf(
			"ACP profile %q does not support model catalog probing",
			settings.Backend.Profile,
		)
	}
	mergedEnv := mergeProfileEnv(reg.DefaultEnv, settings.Backend.Env)
	resolved, err := proc.LookPath(settings.Backend.Bin, mergedEnv)
	if err != nil {
		return chat.CatalogSnapshot{}, RedactError(err, mergedEnv)
	}
	if avail := reg.Profile.CheckAvailability(ctx, resolved, mergedEnv); avail.Failure != nil {
		return chat.CatalogSnapshot{}, RedactError(avail.Failure, mergedEnv)
	}
	snapshot, err := prober.ProbeModelCatalog(ctx, resolved, mergedEnv)
	if err != nil {
		return chat.CatalogSnapshot{}, RedactError(err, mergedEnv)
	}
	if len(snapshot.Models) > 0 {
		// Invalidate both configured and resolved executable spellings so live sessions using either key refresh.
		s.thinking.invalidateBackend(settings.Backend.Profile, settings.Backend.Bin, mergedEnv)
		if resolved != settings.Backend.Bin {
			s.thinking.invalidateBackend(settings.Backend.Profile, resolved, mergedEnv)
		}
	}
	return snapshot, nil
}

// RedactError removes configured secret env values and bearer/credential patterns from err.
func RedactError(err error, env map[string]string) error {
	return common.SanitizeError(err, func(text string) string {
		return redactDiagnosticText(text, env)
	})
}

// redactDiagnosticText scrubs configured secret env values and bearer/credential patterns from text.
func redactDiagnosticText(text string, env map[string]string) string {
	var secrets []string
	for key, value := range env {
		if value != "" && credentialKeyPattern.MatchString(key) {
			secrets = append(secrets, value)
		}
	}
	text = common.ReplaceSecrets(text, secrets, redactedProof)
	return credentialValuePattern.ReplaceAllString(text, "$1"+redactedProof)
}
