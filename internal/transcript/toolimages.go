package transcript

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"agentdesk/internal/store"
)

// Images a tool returned (a screenshot it read, a browser capture) are
// embedded in the transcript as base64. They're saved once, named by their
// content hash, so the GUI can show thumbnails without re-reading the
// transcript.

const maxToolImage = 10 << 20

var (
	imageExt  = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}
	ImageName = regexp.MustCompile(`^[0-9a-f]{32}\.(png|jpg|gif|webp)$`)
)

// ToolImageDir holds the saved images.
func ToolImageDir() string { return filepath.Join(store.StateDir(), "toolimages") }

type imagePart struct {
	Type   string `json:"type"`
	Source struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
	} `json:"source"`
}

// resultImages saves the images in a tool result and returns their names.
func resultImages(raw json.RawMessage) []string {
	var parts []imagePart
	if json.Unmarshal(raw, &parts) != nil {
		return nil
	}
	var names []string
	for _, p := range parts {
		ext, ok := imageExt[p.Source.MediaType]
		if p.Type != "image" || p.Source.Type != "base64" || !ok || len(p.Source.Data) > maxToolImage*4/3 {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(p.Source.Data)
		if err != nil {
			continue // a damaged image is skipped; the text result still shows
		}
		if name, err := saveImage(data, ext); err == nil {
			names = append(names, name)
		}
	}
	return names
}

func saveImage(data []byte, ext string) (string, error) {
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:16]) + ext
	path := filepath.Join(ToolImageDir(), name)
	if _, err := os.Stat(path); err == nil {
		return name, nil // already saved from an earlier read
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(ToolImageDir(), 0o700); err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", err
	}
	return name, os.Rename(tmp, path)
}
