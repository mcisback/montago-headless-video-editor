package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
)

// cacheVersion changes when the meaning of cached results does.
const cacheVersion = 1

// contentKey identifies the current content of a file. The modification time is
// part of it because the fingerprint does not cover the middle of large files.
func contentKey(path string) (string, error) {
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", errs.New(errs.NotFound, "media file %s does not exist", path)
	} else if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errs.New(errs.Media, "%s is not a regular file", path)
	}
	f, err := media.Fingerprint(path)
	return fmt.Sprintf("%d %s %d", cacheVersion, f, st.ModTime().UnixNano()), err
}

// cacheFile names the result of a computation on a file's content.
func cacheFile(s project.Store, kind, key string, args ...any) string {
	b, _ := json.Marshal(args)
	h := sha256.Sum256([]byte(key + "\n" + string(b)))
	return filepath.Join(s.StateDir(), kind, hex.EncodeToString(h[:16])+".json")
}

// readCache reports false for missing and damaged entries alike: both are
// computed again.
func readCache(path string, v any) bool {
	b, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(b, v) == nil
}

func writeCache(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return project.WriteAtomic(path, b)
}
