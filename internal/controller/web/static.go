package web

import (
	"bytes"
	"embed"
	"io"
	"net/http"
	"strings"
	"time"
)

// Embedded asset paths and caching headers for the Web Monitor SPA.
const (
	distDirName    = "dist"
	indexFileName  = "index.html"
	rootPath       = "/"
	indexPath      = "/index.html"
	assetsPrefix   = "/assets"
	assetsSlashPfx = "/assets/"
	allowHeader    = "Allow"
	allowGetHead   = "GET, HEAD"
	cacheNoCache   = "no-cache"
	cacheImmutable = "public, max-age=31536000, immutable"
)

// embeddedDist holds the built SPA bundle shipped inside the daemon binary.
//
//go:embed dist
var embeddedDist embed.FS

// serveStaticOrSPA serves embedded assets, rejects missing /assets/ paths, and falls back to index.html.
func (s *Service) serveStaticOrSPA(w http.ResponseWriter, r *http.Request, cleanPath string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set(allowHeader, allowGetHead)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	if cleanPath == rootPath || cleanPath == indexPath {
		s.serveIndex(w, r)
		return
	}

	rel := strings.TrimPrefix(cleanPath, rootPath)
	if file, err := s.assets.Open(rel); err == nil {
		defer func() { _ = file.Close() }()
		if info, statErr := file.Stat(); statErr == nil && !info.IsDir() {
			if strings.HasPrefix(cleanPath, assetsSlashPfx) {
				w.Header().Set(cacheControlHeader, cacheImmutable)
			}
			s.serveFileContent(w, r, info.Name(), info.ModTime(), file)
			return
		}
	}

	if cleanPath == assetsPrefix || strings.HasPrefix(cleanPath, assetsSlashPfx) {
		http.NotFound(w, r)
		return
	}

	s.serveIndex(w, r)
}

// serveIndex serves the cached SPA index.html with revalidation required.
func (s *Service) serveIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(cacheControlHeader, cacheNoCache)
	http.ServeContent(w, r, indexFileName, time.Time{}, bytes.NewReader(s.indexHTML))
}

// serveFileContent streams an embedded file via http.ServeContent, buffering when not seekable.
func (s *Service) serveFileContent(
	w http.ResponseWriter,
	r *http.Request,
	name string,
	modTime time.Time,
	file io.Reader,
) {
	if rs, ok := file.(io.ReadSeeker); ok {
		http.ServeContent(w, r, name, modTime, rs)
		return
	}
	data, err := io.ReadAll(file)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, name, modTime, bytes.NewReader(data))
}
