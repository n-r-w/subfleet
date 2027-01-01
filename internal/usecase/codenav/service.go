package codenav

import "github.com/n-r-w/subfleet/internal/controller/web"

// Service binds language analysis to admitted source and target files.
type Service struct {
	access Access
	engine Engine
}

// The Workbench consumes revision-bound lookups.
var _ web.CodeNavigationUsecase = (*Service)(nil)

// New combines file admission with the symbol resolver.
func New(access Access, engine Engine) *Service {
	return &Service{
		access: access,
		engine: engine,
	}
}
