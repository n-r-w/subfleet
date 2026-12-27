package subfleetmcp

// Memory query limits are shared by schema validation and execution. Page limits
// count results; character limits count text runes.
const (
	RecallDefaultLimit   = 5
	RecallMaxLimit       = 10
	SessionsDefaultLimit = 10
	SessionsMaxLimit     = 20
	ScanDefaultLimit     = 10
	ScanMaxLimit         = 20
	SketchDefaultChars   = 4000
	SketchMaxChars       = 10000
	GetDefaultChars      = 8000
	GetMaxChars          = 16000
)
