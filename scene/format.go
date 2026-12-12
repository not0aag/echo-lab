package scene

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// FormatName and FormatVersion identify scene files. A reader refuses any
// other version rather than guessing at fields it does not know.
const (
	FormatName    = "echo-scene"
	FormatVersion = 1
)

// MaxFileSize caps how much a scene file may hold. Scene files can come
// from anywhere, and a JSON decoder will happily allocate whatever it is
// fed. 256 MiB is far beyond a city block (a few MB).
const MaxFileSize = 256 << 20

type file struct {
	Format  string `json:"format"`
	Version int    `json:"version"`
	Scene
}

// ErrFormat is wrapped by every error about the file's structure, as
// opposed to I/O errors.
var ErrFormat = errors.New("not a valid echo scene")

// Decode reads a scene. Unknown fields are an error, so a typo in a field
// name is reported instead of silently ignored.
func Decode(r io.Reader) (*Scene, error) {
	lr := &io.LimitedReader{R: r, N: MaxFileSize + 1}
	dec := json.NewDecoder(lr)
	dec.DisallowUnknownFields()
	var f file
	if err := dec.Decode(&f); err != nil {
		if lr.N <= 0 {
			return nil, fmt.Errorf("%w: larger than %d bytes", ErrFormat, MaxFileSize)
		}
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%w: trailing data after the scene object", ErrFormat)
	}
	if f.Format != FormatName {
		return nil, fmt.Errorf("%w: format is %q, want %q", ErrFormat, f.Format, FormatName)
	}
	if f.Version != FormatVersion {
		return nil, fmt.Errorf("%w: version %d, this build reads version %d", ErrFormat, f.Version, FormatVersion)
	}
	return &f.Scene, nil
}

// Encode writes a scene as indented JSON.
func Encode(w io.Writer, s *Scene) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(file{Format: FormatName, Version: FormatVersion, Scene: *s})
}

// Load reads a scene file from disk.
func Load(path string) (*Scene, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s, err := Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}
