package config

import (
	"fmt"
	"math"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config/fields"
)

// maxWaitSecondsKey is the optional ceiling shared by role and managed launch settings.
const maxWaitSecondsKey = "max_wait_seconds"

// readMaxWaitSeconds accepts only integer seconds that can be converted to a positive duration.
func readMaxWaitSeconds(f fields.Fields) (mo.Option[int], error) {
	if !f.Has(maxWaitSecondsKey) {
		return mo.None[int](), nil
	}
	var seconds int
	if err := f.Read(maxWaitSecondsKey, &seconds); err != nil {
		return mo.None[int](), err
	}
	const maxSeconds = math.MaxInt64 / int64(time.Second)
	if seconds <= 0 || int64(seconds) > maxSeconds {
		return mo.None[int](), fmt.Errorf("%s must be between 1 and %d seconds", maxWaitSecondsKey, maxSeconds)
	}
	return mo.Some(seconds), nil
}
