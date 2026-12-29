package web

import (
	"fmt"
	"net/http"

	"github.com/klauspost/compress/gzhttp"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// minCompressBytes avoids compression framing overhead on tiny JSON responses.
const minCompressBytes = 1024

// newJSONCompressor builds a reusable middleware that compresses large JSON REST responses.
func newJSONCompressor() webapi.MiddlewareFunc {
	wrap, err := gzhttp.NewWrapper(
		gzhttp.MinSize(minCompressBytes),
		gzhttp.ContentTypes([]string{jsonMedia}),
	)
	if err != nil {
		// Static options are validated at application startup before serving traffic.
		panic(fmt.Errorf("initialize JSON response compressor: %w", err))
	}
	return func(next http.Handler) http.Handler {
		return wrap(next)
	}
}
