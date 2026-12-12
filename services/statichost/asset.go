package statichost

import (
	"image/png"
	"io"
	"io/fs"
	"mime"
	"path"
	"strings"
)

// AssetError is safe to return through the hosting API and Native IPC.
type AssetError struct {
	Code   string `json:"code"`
	Path   string `json:"path,omitempty"`
	Stage  string `json:"stage"`
	MIME   string `json:"mime,omitempty"`
	Action string `json:"action"`
}

func (e *AssetError) Error() string { return e.Code }

func assetError(stage, name, code, kind, action string) *AssetError {
	if !relativeName(name) {
		name = ""
	}
	return &AssetError{Code: code, Path: name, Stage: stage, MIME: kind, Action: action}
}

func relativeName(name string) bool {
	return fs.ValidPath(name) && name != "." && len(name) <= 1024 &&
		strings.Count(name, "/") < 12 && !strings.ContainsAny(name, "\\:\x00") &&
		strings.IndexFunc(name, func(r rune) bool { return r < ' ' || r == 127 }) == -1
}

func allowedPath(name string) bool {
	if !relativeName(name) {
		return false
	}
	for _, part := range strings.Split(strings.ToLower(name), "/") {
		if strings.HasPrefix(part, ".") || part == "node_modules" ||
			strings.HasPrefix(part, "id_rsa") || strings.HasPrefix(part, "id_ed25519") ||
			strings.HasPrefix(part, "credentials.") {
			return false
		}
	}
	return true
}

func safeName(name string, directory bool) bool {
	if !allowedPath(name) {
		return false
	}
	if directory {
		return true
	}
	_, allowed := assetMIME(name)
	return allowed
}

// Keep extensionless content constrained to the Next.js metadata route.
// Snapshot verifies image content independently before activating a release.
func assetMIME(name string) (string, bool) {
	extension := strings.ToLower(path.Ext(name))
	switch extension {
	case ".png":
		return "image/png", true
	case ".wav":
		return "audio/wav", true
	case ".html", ".htm", ".css", ".js", ".mjs", ".json", ".webmanifest", ".xml", ".txt",
		".svg", ".jpeg", ".jpg", ".gif", ".webp", ".avif", ".ico",
		".woff", ".woff2", ".ttf", ".otf", ".wasm", ".mp4", ".webm", ".mp3", ".ogg", ".pdf":
		return mime.TypeByExtension(extension), true
	case "":
		if path.Base(name) == "opengraph-image" {
			return "image/png", true
		}
	}
	return "", false
}

func validPNGHeader(file io.ReadSeeker) bool {
	// Limit decoded pixel memory independently of the ZIP and file size limits.
	const maxPixels = 16 << 20
	config, err := png.DecodeConfig(file)
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > maxPixels/config.Height {
		return false
	}
	_, err = file.Seek(0, io.SeekStart)
	return err == nil
}

func validatePNG(file io.ReadSeeker) bool {
	if !validPNGHeader(file) {
		return false
	}
	if _, err := png.Decode(file); err != nil {
		return false
	}
	var extra [1]byte
	n, err := file.Read(extra[:])
	return n == 0 && err == io.EOF
}
