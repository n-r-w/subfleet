package web

import (
	"bytes"
	"embed"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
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
	sniffSize      = 512
)

// embeddedDist holds the built SPA bundle shipped inside the daemon binary.
//
//go:embed dist
var embeddedDist embed.FS

// serveStaticOrSPA serves logical assets, using index.html for SPA navigation.
func (s *Service) serveStaticOrSPA(w http.ResponseWriter, r *http.Request, cleanPath string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set(allowHeader, allowGetHead)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	folded := strings.ToLower(cleanPath)
	if strings.HasSuffix(folded, gzipSuffix) || strings.HasSuffix(folded, brotliSuffix) {
		http.NotFound(w, r)
		return
	}

	if cleanPath != rootPath && cleanPath != indexPath {
		cache := ""
		if strings.HasPrefix(cleanPath, assetsSlashPfx) {
			cache = cacheImmutable
		}
		if s.serveAsset(w, r, strings.TrimPrefix(cleanPath, rootPath), cache) {
			return
		}
		if cleanPath == assetsPrefix || cache == cacheImmutable {
			http.NotFound(w, r)
			return
		}
	}
	if s.serveAsset(w, r, indexFileName, cacheNoCache) {
		return
	}
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

// serveAsset returns false if the logical asset is missing or is a directory.
func (s *Service) serveAsset(w http.ResponseWriter, r *http.Request, name, cache string) bool {
	original, info := s.openAsset(name)
	if original == nil {
		return false
	}
	defer func() { _ = original.Close() }()

	w.Header().Add(varyHeader, acceptEncodingHeader)
	prefs := parseAssetPreferences(r.Header.Values(acceptEncodingHeader))
	if r.Header.Get(rangeHeader) != "" {
		if r.Method == http.MethodGet && prefs.quality(identityCoding) > 0 {
			serveRepresentation(w, r, name, cache, identityCoding, info, original, original)
			return true
		}
		// HEAD and encoded representations ignore Range without mutating the caller's request.
		r = r.Clone(r.Context())
		r.Header.Del(rangeHeader)
	}

	for _, coding := range prefs.rankedCodings() {
		if prefs.quality(coding.name) == 0 {
			break
		}
		if coding.name == identityCoding {
			serveRepresentation(w, r, name, cache, coding.name, info, original, original)
			return true
		}
		encoded, _ := s.openAsset(name + coding.suffix)
		if encoded != nil {
			serveRepresentation(w, r, name, cache, coding.name, info, original, encoded)
			_ = encoded.Close()
			return true
		}
	}
	http.Error(w, http.StatusText(http.StatusNotAcceptable), http.StatusNotAcceptable)
	return true
}

// openAsset opens a regular embedded file and transfers ownership to the caller.
func (s *Service) openAsset(name string) (fs.File, fs.FileInfo) {
	file, err := s.assets.Open(name)
	if err != nil {
		return nil, nil
	}
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		_ = file.Close()
		return nil, nil
	}
	return file, info
}

// serveRepresentation delegates conditional and range handling to ServeContent for all codings.
func serveRepresentation(
	w http.ResponseWriter, r *http.Request, name, cache, coding string, info fs.FileInfo, original, selected fs.File,
) {
	content, err := seekableAsset(selected)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" && coding != identityCoding {
		// ServeContent can sniff identity itself; encoded bytes need the original media type first.
		var sample [sniffSize]byte
		n, readErr := io.ReadFull(original, sample[:])
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		contentType = http.DetectContentType(sample[:n])
	}
	if contentType != "" {
		w.Header().Set(contentTypeHeader, contentType)
	}
	http.ServeContent(staticWriter{
		ResponseWriter: w,
		cache:          cache,
		coding:         coding,
	}, r, name, info.ModTime(), content)
}

// seekableAsset uses the embedded file directly, buffering only for filesystems without seeking.
func seekableAsset(file fs.File) (io.ReadSeeker, error) {
	if content, ok := file.(io.ReadSeeker); ok {
		return content, nil
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(data), nil
}

// staticWriter commits cache and encoding metadata only after ServeContent chooses a status.
type staticWriter struct {
	http.ResponseWriter
	// cache is the logical asset's cache policy.
	cache string
	// coding is the chosen content coding.
	coding string
}

// staticWriter supplies the standard HTTP response contract.
var _ http.ResponseWriter = staticWriter{}

// WriteHeader preserves ServeContent's length calculation and keeps encoded headers off non-200 responses.
func (w staticWriter) WriteHeader(status int) {
	if w.cache != "" &&
		(status == http.StatusOK || status == http.StatusPartialContent || status == http.StatusNotModified) {
		w.Header().Set(cacheControlHeader, w.cache)
	}
	if status == http.StatusOK && w.coding != identityCoding {
		// With no Content-Encoding header before this point, ServeContent calculates the actual encoded size.
		w.Header().Set(contentEncodingHeader, w.coding)
	}
	if status == http.StatusNotModified {
		w.Header().Del(contentLengthHeader)
	}
	w.ResponseWriter.WriteHeader(status)
}
