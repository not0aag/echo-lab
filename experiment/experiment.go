// Package experiment saves a simulation so someone else can run it again
// and get the same numbers, and compares two versions of a scene.
//
// An experiment file holds the scene itself (not a path to it), the
// settings that change the answer, and one or more variants. A variant is
// the scene plus a list of edits, such as "remove the office" or "add this
// wall", so "what if" questions are written down as the edits that make
// them rather than as a second copy of the city. Running an experiment
// fills in its results and the engine version that produced them; checking
// one runs it again and says whether the numbers still match.
//
// Files never hold a local path or any audio. The scene is embedded whole,
// so a file can be sent to someone without the rest of a disk.
package experiment

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/scene"
	"github.com/not0aag/echo-lab/sim"
)

// FormatName and FormatVersion identify experiment files.
const (
	FormatName    = "echo-experiment"
	FormatVersion = 1
)

// MaxFileSize caps an experiment file. The embedded scene dominates, so it
// is the scene limit plus room for everything else.
const MaxFileSize = scene.MaxFileSize + 1<<20

// ErrFormat is wrapped by every error about the file's structure.
var ErrFormat = errors.New("not a valid echo experiment")

// Experiment is one saved study.
type Experiment struct {
	Name     string
	Notes    string
	Scene    *scene.Scene
	Settings Settings
	Variants []Variant
	// Results is nil until the experiment has been run.
	Results *Results
}

// Settings are shared by every variant, so a comparison only ever differs
// by the variants' edits.
type Settings struct {
	Source string `json:"source"`
	// Listeners to report on. Empty means every listener in the scene.
	Listeners []string             `json:"listeners,omitempty"`
	Solver    Solver               `json:"solver"`
	Air       acoustics.Atmosphere `json:"air"`
	// Grid, when set, also maps the level over an area.
	Grid *sim.Grid `json:"grid,omitempty"`
}

// Solver holds the acoustics.Options a user can set, by name.
type Solver struct {
	MaxOrder       int     `json:"max_order"`
	MaxDiffraction int     `json:"max_diffraction"`
	Search         string  `json:"search"`
	Rays           int     `json:"rays"`
	MaxLength      float64 `json:"max_length_m"`
}

// DefaultSettings are the engine defaults for the given source.
func DefaultSettings(source string) Settings {
	d := acoustics.DefaultOptions()
	return Settings{
		Source: source,
		Solver: Solver{
			MaxOrder:       d.MaxOrder,
			MaxDiffraction: d.MaxDiffraction,
			Search:         d.Search.String(),
			Rays:           d.Rays,
			MaxLength:      d.MaxLength,
		},
		Air: d.Atmosphere,
	}
}

// Options turns the settings into solver options.
func (s Settings) Options() (acoustics.Options, error) {
	o := acoustics.DefaultOptions()
	o.MaxOrder, o.MaxDiffraction = s.Solver.MaxOrder, s.Solver.MaxDiffraction
	o.Rays, o.MaxLength = s.Solver.Rays, s.Solver.MaxLength
	o.Atmosphere = s.Air
	switch s.Solver.Search {
	case "guided":
		o.Search = acoustics.Guided
	case "exhaustive":
		o.Search = acoustics.Exhaustive
	default:
		return o, fmt.Errorf("unknown search %q (want guided or exhaustive)", s.Solver.Search)
	}
	return o, o.Validate()
}

// Variant is the base scene with some edits applied.
type Variant struct {
	Name string `json:"name"`
	Ops  []Op   `json:"ops"`
}

type file struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Name     string          `json:"name,omitempty"`
	Notes    string          `json:"notes,omitempty"`
	Scene    json.RawMessage `json:"scene"`
	Settings Settings        `json:"settings"`
	Variants []Variant       `json:"variants"`
	Results  *Results        `json:"results,omitempty"`
}

// Decode reads an experiment and checks that it can be run: the scene
// parses, the settings are in range, and every variant's edits apply.
func Decode(r io.Reader) (*Experiment, error) {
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
		return nil, fmt.Errorf("%w: trailing data after the experiment", ErrFormat)
	}
	if f.Format != FormatName {
		return nil, fmt.Errorf("%w: format is %q, want %q", ErrFormat, f.Format, FormatName)
	}
	if f.Version != FormatVersion {
		return nil, fmt.Errorf("%w: version %d, this build reads version %d", ErrFormat, f.Version, FormatVersion)
	}
	if len(f.Scene) == 0 {
		return nil, fmt.Errorf("%w: no scene", ErrFormat)
	}
	s, err := scene.Decode(bytes.NewReader(f.Scene))
	if err != nil {
		return nil, fmt.Errorf("%w: scene: %w", ErrFormat, err)
	}
	e := &Experiment{Name: f.Name, Notes: f.Notes, Scene: s, Settings: f.Settings, Variants: f.Variants, Results: f.Results}
	if err := e.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	return e, nil
}

// Encode writes an experiment as indented JSON.
func Encode(w io.Writer, e *Experiment) error {
	var sb bytes.Buffer
	if err := scene.Encode(&sb, e.Scene); err != nil {
		return err
	}
	f := file{
		Format: FormatName, Version: FormatVersion,
		Name: e.Name, Notes: e.Notes,
		Scene:    json.RawMessage(bytes.TrimSpace(sb.Bytes())),
		Settings: e.Settings, Variants: e.Variants, Results: e.Results,
	}
	if f.Variants == nil {
		f.Variants = []Variant{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(f)
}

// Load reads an experiment file from disk.
func Load(path string) (*Experiment, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	e, err := Decode(fh)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return e, nil
}

// Validate checks everything that can be checked without running.
func (e *Experiment) Validate() error {
	if e.Scene == nil {
		return errors.New("no scene")
	}
	if len(e.Variants) == 0 {
		return errors.New("no variants: add at least one, with no ops for the scene as it is")
	}
	if _, err := e.Settings.Options(); err != nil {
		return err
	}
	if g := e.Settings.Grid; g != nil {
		if err := g.Validate(); err != nil {
			return fmt.Errorf("grid: %w", err)
		}
	}
	names := map[string]bool{}
	for i, v := range e.Variants {
		if v.Name == "" {
			return fmt.Errorf("variant %d has no name", i+1)
		}
		if names[v.Name] {
			return fmt.Errorf("two variants are called %q", v.Name)
		}
		names[v.Name] = true
		s, err := Apply(e.Scene, v.Ops)
		if err != nil {
			return fmt.Errorf("variant %q: %w", v.Name, err)
		}
		if _, err := pointByID(s.Sources, e.Settings.Source, "source"); err != nil {
			return fmt.Errorf("variant %q: %w", v.Name, err)
		}
		for _, id := range e.Settings.Listeners {
			if _, err := pointByID(s.Listeners, id, "listener"); err != nil {
				return fmt.Errorf("variant %q: %w", v.Name, err)
			}
		}
	}
	return nil
}

// Variant returns the variant called name.
func (e *Experiment) Variant(name string) (Variant, bool) {
	for _, v := range e.Variants {
		if v.Name == name {
			return v, true
		}
	}
	return Variant{}, false
}

// SceneHash is the SHA-256 of a scene's canonical encoding. Two scenes
// with the same hash describe the same world, whatever their files looked
// like.
func SceneHash(s *scene.Scene) string {
	h := sha256.New()
	if err := scene.Encode(h, s); err != nil {
		// Encoding a valid scene to a hash cannot fail.
		panic(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func pointByID(ps []scene.Point, id, what string) (scene.Point, error) {
	if id == "" {
		return scene.Point{}, fmt.Errorf("no %s given", what)
	}
	for _, p := range ps {
		if p.ID == id {
			return p, nil
		}
	}
	return scene.Point{}, fmt.Errorf("no %s called %q", what, id)
}
