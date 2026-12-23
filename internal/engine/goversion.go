package engine

import (
	"fmt"
	"go/ast"
	"go/types"
	"go/version"
	"os"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/ayushsarode/gopherlens/internal/diag"
	"github.com/ayushsarode/gopherlens/internal/fix"
	"github.com/ayushsarode/gopherlens/internal/rules"
)

// NormalizeGoVersion turns "1.27", "go1.27.5" or "go1.27.5 X:nodwarf5" into
// the language version "go1.27". It returns "" for anything else.
func NormalizeGoVersion(v string) string {
	v = strings.TrimSpace(v)
	if i := strings.IndexAny(v, " \t-+"); i >= 0 {
		v = v[:i]
	}
	if !strings.HasPrefix(v, "go") {
		v = "go" + v
	}
	if !version.IsValid(v) {
		return ""
	}
	return version.Lang(v)
}

// upgradeTarget reports the version to try when the goversion rule is
// enabled and the package's main module declares an older go version than
// opts.TargetGoVersion.
func upgradeTarget(pkg *packages.Package, selected []rules.Metadata, opts Options) (string, bool) {
	target := NormalizeGoVersion(opts.TargetGoVersion)
	if target == "" || pkg.Module == nil || !pkg.Module.Main || pkg.Module.GoMod == "" {
		return "", false
	}
	if excluded(opts.Exclude, "goversion") {
		return "", false
	}
	enabled := false
	for _, md := range selected {
		if md.ID == "goversion" {
			enabled = true
		}
	}
	current := NormalizeGoVersion(pkg.Module.GoVersion)
	if !enabled || current == "" || version.Compare(current, target) >= 0 {
		return "", false
	}
	return target, true
}

// withGoVersion returns a copy of the package's type information in which
// every file is treated as built with at least target. Version-aware
// analyzers read only FileVersions, so this asks them "what would you
// suggest after an upgrade?" without reloading or retyping anything.
func withGoVersion(pkg *packages.Package, target string) *types.Info {
	info := *pkg.TypesInfo
	info.FileVersions = make(map[*ast.File]string, len(pkg.TypesInfo.FileVersions))
	for file, v := range pkg.TypesInfo.FileVersions {
		if v == "" || version.Compare(v, target) < 0 {
			v = target
		}
		info.FileVersions[file] = v
	}
	return &info
}

// moduleUpgrade collects, for one main module, what raising its go
// directive would unlock.
type moduleUpgrade struct {
	goMod   string
	current string
	sites   map[diagKey]bool
}

var (
	goLine        = regexp.MustCompile(`(?m)^go[ \t]+([0-9][^ \t\r\n/]*)[ \t]*(?://.*)?\r?$`)
	toolchainLine = regexp.MustCompile(`(?m)^toolchain[ \t]+(go[^ \t\r\n/]+)[ \t]*(?://.*)?\r?\n?`)
)

// goModFinding reports, on the go directive itself, that the toolchain is
// newer than the module's go version and what an upgrade would enable. Its
// fix raises the directive (and drops a toolchain line the new version would
// make invalid), after which a rescan turns the goversion findings into
// modernize findings with their own fixes.
func goModFinding(up moduleUpgrade, target, baseDir string) (diag.Finding, bool) {
	content, err := os.ReadFile(up.goMod)
	if err != nil {
		return diag.Finding{}, false
	}
	m := goLine.FindSubmatchIndex(content)
	if m == nil {
		return diag.Finding{}, false
	}
	counts := map[string]int{}
	for k := range up.sites {
		counts[k.analyzer]++
	}
	total := len(up.sites)
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] != counts[names[j]] {
			return counts[names[i]] > counts[names[j]]
		}
		return names[i] < names[j]
	})
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = fmt.Sprintf("%s %d", name, counts[name])
	}

	oldVersion := string(content[m[2]:m[3]])
	newVersion := strings.TrimPrefix(target, "go")
	if strings.Count(oldVersion, ".") >= 2 {
		newVersion += ".0" // keep the file's style: go 1.26.0 -> go 1.27.0
	}
	edits := []diag.Edit{{Start: m[2], End: m[3], OldText: oldVersion, NewText: newVersion}}
	if t := toolchainLine.FindSubmatchIndex(content); t != nil {
		if tv := NormalizeGoVersion(string(content[t[2]:t[3]])); tv != "" && version.Compare(tv, target) < 0 {
			edits = append(edits, diag.Edit{Start: t[0], End: t[1], OldText: string(content[t[0]:t[1]])})
		}
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].Start < edits[j].Start })

	md, _ := rules.ByID("goversion")
	line := 1 + strings.Count(string(content[:m[0]]), "\n")
	return diag.Finding{
		Rule:     md.ID,
		Category: md.Category,
		Severity: md.Severity,
		Message: fmt.Sprintf("go.mod declares go %s; the toolchain supports go %s, which would enable %d modernization(s): %s",
			oldVersion, strings.TrimPrefix(target, "go"), total, strings.Join(parts, ", ")),
		Suggestion: fmt.Sprintf("raise the go directive to %s (the module will then need a go %s toolchain to build), rescan, and apply the modernize fixes", newVersion, strings.TrimPrefix(target, "go")),
		File:       displayPath(baseDir, up.goMod),
		Line:       line,
		Column:     1,
		Fix:        &diag.Fix{Edits: edits, FileHash: fix.Hash(content)},
	}, true
}
