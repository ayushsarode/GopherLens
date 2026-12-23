package engine

import (
	"fmt"
	"go/types"
	"reflect"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"
)

// driver runs analyzers over one package, resolving their prerequisites
// (Requires) first and sharing each prerequisite's result between the
// analyzers that need it, as the official checker does.
//
// Facts are kept within the package: an analyzer can export a fact about a
// function and import it again elsewhere in the same package, but facts
// about imported packages are unavailable. Computing those would mean
// analyzing every dependency's source, which is what makes full checkers
// slow; the rules here only lose some cross-package precision.
type driver struct {
	pkg      *packages.Package
	info     *types.Info
	module   *analysis.Module
	readFile func(string) ([]byte, error)
	results  map[*analysis.Analyzer]result
	facts    map[factKey]analysis.Fact
}

type result struct {
	value any
	err   error
}

type factKey struct {
	obj types.Object // nil for package facts
	pkg *types.Package
	typ reflect.Type
}

func newDriver(pkg *packages.Package, info *types.Info, readFile func(string) ([]byte, error)) *driver {
	return &driver{
		pkg:      pkg,
		info:     info,
		module:   analysisModule(pkg.Module),
		readFile: readFile,
		results:  make(map[*analysis.Analyzer]result),
		facts:    make(map[factKey]analysis.Fact),
	}
}

// run executes a (with its prerequisites) and sends a's diagnostics to
// report. Prerequisites' diagnostics are dropped: they are not rules. A
// panic anywhere in the chain becomes an error.
func (d *driver) run(a *analysis.Analyzer, report func(analysis.Diagnostic)) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	_, err = d.exec(a, report)
	return err
}

func (d *driver) exec(a *analysis.Analyzer, report func(analysis.Diagnostic)) (any, error) {
	if report == nil {
		if r, ok := d.results[a]; ok {
			return r.value, r.err
		}
	}
	inputs := make(map[*analysis.Analyzer]any, len(a.Requires))
	for _, req := range a.Requires {
		v, err := d.exec(req, nil)
		if err != nil {
			return nil, fmt.Errorf("prerequisite %s: %w", req.Name, err)
		}
		inputs[req] = v
	}
	if report == nil {
		report = func(analysis.Diagnostic) {}
	}
	pass := &analysis.Pass{
		Analyzer:     a,
		Fset:         d.pkg.Fset,
		Files:        d.pkg.Syntax,
		OtherFiles:   d.pkg.OtherFiles,
		IgnoredFiles: d.pkg.IgnoredFiles,
		Pkg:          d.pkg.Types,
		TypesInfo:    d.info,
		TypesSizes:   d.pkg.TypesSizes,
		TypeErrors:   d.pkg.TypeErrors,
		Module:       d.module,
		ResultOf:     inputs,
		Report:       report,
		ReadFile:     d.readFile,
		ImportObjectFact: func(obj types.Object, fact analysis.Fact) bool {
			return d.importFact(factKey{obj: obj, typ: reflect.TypeOf(fact)}, fact)
		},
		ExportObjectFact: func(obj types.Object, fact analysis.Fact) {
			d.facts[factKey{obj: obj, typ: reflect.TypeOf(fact)}] = fact
		},
		ImportPackageFact: func(pkg *types.Package, fact analysis.Fact) bool {
			return d.importFact(factKey{pkg: pkg, typ: reflect.TypeOf(fact)}, fact)
		},
		ExportPackageFact: func(fact analysis.Fact) {
			d.facts[factKey{pkg: d.pkg.Types, typ: reflect.TypeOf(fact)}] = fact
		},
		AllObjectFacts:  func() []analysis.ObjectFact { return nil },
		AllPackageFacts: func() []analysis.PackageFact { return nil },
	}
	v, err := a.Run(pass)
	if err == nil && a.ResultType != nil && v != nil && reflect.TypeOf(v) != a.ResultType {
		err = fmt.Errorf("analyzer %s returned %T, want %s", a.Name, v, a.ResultType)
	}
	d.results[a] = result{v, err}
	return v, err
}

// importFact copies a stored fact into ptr, which points to a value of the
// same type.
func (d *driver) importFact(key factKey, ptr analysis.Fact) bool {
	stored, ok := d.facts[key]
	if !ok {
		return false
	}
	reflect.ValueOf(ptr).Elem().Set(reflect.ValueOf(stored).Elem())
	return true
}
