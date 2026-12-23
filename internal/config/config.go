// Package config loads the optional .gopherlens.json project file.
//
// The file holds the settings a team wants every scan to share, so they do
// not depend on who runs the tool or which flags they remember. Flags given
// on the command line still win over it.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// FileName is the config file looked up in the directory a scan runs from.
const FileName = ".gopherlens.json"

// Config is the project configuration. Pointer fields distinguish "not set"
// from false.
type Config struct {
	// Exclude lists rule IDs that never run.
	Exclude []string `json:"exclude,omitempty"`
	// MinSeverity is low, medium or high.
	MinSeverity string `json:"minSeverity,omitempty"`
	// Tests also analyzes _test.go files.
	Tests *bool `json:"tests,omitempty"`
	// IncludeGenerated also reports findings in generated files.
	IncludeGenerated *bool `json:"includeGenerated,omitempty"`
	// Baseline is a baseline file, relative to the config file.
	Baseline string `json:"baseline,omitempty"`
	// Ignore silences rules on matching paths.
	Ignore []Ignore `json:"ignore,omitempty"`
}

// Ignore silences findings whose file matches one of Paths. An empty Rules
// list silences every rule.
type Ignore struct {
	Paths  []string `json:"paths"`
	Rules  []string `json:"rules,omitempty"`
	Reason string   `json:"reason,omitempty"`
}

// Matches reports whether the ignore entry covers rule on file. file is
// slash- or OS-separated and relative to the scan directory.
func (ig Ignore) Matches(file, rule string) bool {
	if len(ig.Rules) > 0 {
		found := false
		for _, r := range ig.Rules {
			// "modernize" covers modernize/rangeint; this mirrors
			// rules.Covers without importing the rule set.
			if r == rule || r == "all" || strings.HasPrefix(rule, r+"/") {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	file = filepath.ToSlash(file)
	for _, p := range ig.Paths {
		if Match(p, file) {
			return true
		}
	}
	return false
}

// Load reads a config file. Unknown fields are errors, so a typo such as
// "exlude" is reported instead of being silently ignored.
func Load(name string) (*Config, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	for i, ig := range c.Ignore {
		if len(ig.Paths) == 0 {
			return nil, fmt.Errorf("%s: ignore[%d] has no paths", name, i)
		}
		for _, p := range ig.Paths {
			if err := validPattern(p); err != nil {
				return nil, fmt.Errorf("%s: ignore[%d]: %w", name, i, err)
			}
		}
	}
	if c.Baseline != "" && !filepath.IsAbs(c.Baseline) {
		c.Baseline = filepath.Join(filepath.Dir(name), c.Baseline)
	}
	return &c, nil
}

// Find loads FileName from dir. It returns nil, nil when there is none.
func Find(dir string) (*Config, string, error) {
	name := filepath.Join(dir, FileName)
	c, err := Load(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	return c, name, nil
}

// Match reports whether name matches pattern. Both use slashes. "**" matches
// any number of directories, and the other segments follow path.Match. A
// pattern without a slash matches the base name at any depth, as in
// .gitignore: "*.pb.go" covers api/v1/user.pb.go.
func Match(pattern, name string) bool {
	pattern = strings.TrimPrefix(pattern, "./")
	name = strings.TrimPrefix(name, "./")
	if !strings.Contains(pattern, "/") {
		ok, _ := path.Match(pattern, path.Base(name))
		return ok
	}
	return matchSegments(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchSegments(pattern, name []string) bool {
	for len(pattern) > 0 {
		if pattern[0] == "**" {
			rest := pattern[1:]
			for i := 0; i <= len(name); i++ {
				if matchSegments(rest, name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, _ := path.Match(pattern[0], name[0]); !ok {
			return false
		}
		pattern, name = pattern[1:], name[1:]
	}
	return len(name) == 0
}

func validPattern(p string) error {
	for _, seg := range strings.Split(p, "/") {
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return fmt.Errorf("bad pattern %q: %w", p, err)
		}
	}
	return nil
}
