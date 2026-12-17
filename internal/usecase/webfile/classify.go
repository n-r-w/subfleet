package webfile

import (
	"bytes"
	"cmp"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/samber/mo"

	web "github.com/n-r-w/subfleet/internal/controller/web"
)

const (
	maxTextPreviewBytes = 2 * 1024 * 1024
	sniffSampleBytes    = 8 * 1024
	textMedia           = "text/plain; charset=utf-8"
	markdownMedia       = "text/markdown; charset=utf-8"
	fallbackMedia       = "application/octet-stream"
	svgMedia            = "image/svg+xml"
	pdfMedia            = "application/pdf"
)

type formatInfo struct {
	kind     web.FilePreviewKind
	inline   web.FileInlineKind
	media    string
	language string
}

func classify(path, resolved string) formatInfo {
	name := strings.ToLower(filepath.Base(path))
	ext := filepath.Ext(name)
	if ext == "" && specialLanguage(name) == "" {
		name = strings.ToLower(filepath.Base(resolved))
		ext = filepath.Ext(name)
	}
	if media := rasterMedia(ext); media != "" {
		return formatInfo{
			kind:     web.PreviewImage,
			inline:   web.FileInlineRasterImage,
			media:    media,
			language: "",
		}
	}
	info := formatInfo{
		kind:     web.PreviewBinary,
		inline:   web.FileInlineNone,
		media:    fallbackMedia,
		language: "",
	}
	switch ext {
	case ".svg":
		info.kind, info.inline, info.media = web.PreviewImage, web.FileInlineSVG, svgMedia
	case ".pdf":
		info.kind, info.inline, info.media = web.PreviewPDF, web.FileInlinePDF, pdfMedia
	case ".md", ".markdown":
		info.kind, info.media = web.PreviewMarkdown, markdownMedia
	case ".docx", ".xlsx", ".pptx", ".zip", ".tar", ".gz", ".bz2", ".xz", ".7z", ".rar", ".wasm", ".exe",
		".so", ".dylib", ".a", ".o", ".bin", ".class", ".jar", ".db", ".sqlite", ".sqlite3", ".mp3", ".mp4",
		".mov", ".avi", ".ico", ".woff", ".woff2", ".ttf", ".otf":
		info.media = cmp.Or(mime.TypeByExtension(ext), fallbackMedia)
	default:
		info.language = cmp.Or(specialLanguage(name), extensionLanguage(ext))
		info.kind = web.PreviewText
		if info.language != "" {
			info.media = textMedia
		}
		if info.language == plaintextLanguage {
			info.language = ""
		}
	}
	return info
}

func rasterMedia(ext string) string {
	const (
		png  = "image/png"
		jpeg = "image/jpeg"
		gif  = "image/gif"
		webp = "image/webp"
		avif = "image/avif"
	)
	switch ext {
	case ".png":
		return png
	case ".jpg", ".jpeg":
		return jpeg
	case ".gif":
		return gif
	case ".webp":
		return webp
	case ".avif":
		return avif
	default:
		return ""
	}
}

const (
	dockerLanguage     = "dockerfile"
	makeLanguage       = "makefile"
	xmlLanguage        = "xml"
	cssLanguage        = "css"
	scssLanguage       = "scss"
	goLanguage         = "go"
	typescriptLanguage = "typescript"
	javascriptLanguage = "javascript"
	pythonLanguage     = "python"
	rustLanguage       = "rust"
	cLanguage          = "c"
	cppLanguage        = "cpp"
	javaLanguage       = "java"
	kotlinLanguage     = "kotlin"
	rubyLanguage       = "ruby"
	phpLanguage        = "php"
	bashLanguage       = "bash"
	sqlLanguage        = "sql"
	jsonLanguage       = "json"
	yamlLanguage       = "yaml"
	iniLanguage        = "ini"
	diffLanguage       = "diff"
	protobufLanguage   = "protobuf"
	graphqlLanguage    = "graphql"
	plaintextLanguage  = "plaintext"
)

func specialLanguage(name string) string {
	switch name {
	case dockerLanguage:
		return dockerLanguage
	case makeLanguage:
		return makeLanguage
	case "go.mod", "go.sum":
		return goLanguage
	default:
		return ""
	}
}

func extensionLanguage(ext string) string {
	switch ext {
	case ".html", ".htm", ".xml", ".xhtml":
		return xmlLanguage
	case ".css":
		return cssLanguage
	case ".scss":
		return scssLanguage
	case ".go":
		return goLanguage
	case ".ts", ".tsx":
		return typescriptLanguage
	case ".js", ".jsx", ".mjs", ".cjs":
		return javascriptLanguage
	case ".py":
		return pythonLanguage
	case ".rs":
		return rustLanguage
	case ".c", ".h":
		return cLanguage
	case ".cpp", ".hpp":
		return cppLanguage
	case ".java":
		return javaLanguage
	case ".kt":
		return kotlinLanguage
	case ".rb":
		return rubyLanguage
	default:
		return dataLanguage(ext)
	}
}

func dataLanguage(ext string) string {
	switch ext {
	case ".php":
		return phpLanguage
	case ".sh", ".bash", ".zsh":
		return bashLanguage
	case ".sql":
		return sqlLanguage
	case ".json", ".jsonc":
		return jsonLanguage
	case ".yaml", ".yml":
		return yamlLanguage
	case ".toml", ".ini", ".conf", ".env":
		return iniLanguage
	case ".diff", ".patch":
		return diffLanguage
	case ".proto":
		return protobufLanguage
	case ".graphql":
		return graphqlLanguage
	case ".txt", ".log", ".csv", ".tsv", ".tsp":
		return plaintextLanguage
	default:
		return ""
	}
}

func preview(file HostFile, view *web.FileInspectView) error {
	if view.PreviewKind != web.PreviewText && view.PreviewKind != web.PreviewMarkdown {
		return nil
	}
	limited := io.LimitReader(file.Content, maxTextPreviewBytes+1)
	var data []byte
	if view.MediaType == fallbackMedia {
		sample, err := io.ReadAll(io.LimitReader(limited, sniffSampleBytes))
		if err != nil {
			return err
		}
		if !textSample(sample) {
			binaryPreview(view, sample)
			return nil
		}
		data = sample
		view.MediaType = textMedia
	}
	if file.Size > maxTextPreviewBytes {
		oversizedPreview(view)
		return nil
	}
	rest, err := io.ReadAll(limited)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		data = rest
	} else {
		data = append(data, rest...)
	}
	switch {
	case len(data) > maxTextPreviewBytes:
		oversizedPreview(view)
	case !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0:
		binaryPreview(view, data)
	default:
		view.Text = mo.Some(string(data))
	}
	return nil
}

func oversizedPreview(view *web.FileInspectView) {
	view.PreviewKind = web.PreviewOversized
	view.Language = mo.None[string]()
	view.PreviewLimitBytes = mo.Some(int64(maxTextPreviewBytes))
}

func binaryPreview(view *web.FileInspectView, data []byte) {
	view.PreviewKind = web.PreviewBinary
	view.MediaType = http.DetectContentType(data)
	view.Language = mo.None[string]()
}

// A full sample can split a rune. The complete preview is validated again.
func textSample(data []byte) bool {
	if len(data) == sniffSampleBytes {
		i := len(data) - 1
		for i > 0 && !utf8.RuneStart(data[i]) && len(data)-i < utf8.UTFMax {
			i--
		}
		if !utf8.FullRune(data[i:]) {
			data = data[:i]
		}
	}
	return bytes.IndexByte(data, 0) < 0 && utf8.Valid(data)
}
