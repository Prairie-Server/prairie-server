// Command openrows fails on a database query made while an earlier query's rows
// are still being read.
//
// Open rows hold their pool connection. A query inside the read loop needs a
// second one, so a request holds two at once, and enough such requests wait for
// each other until the pool times out. On a transaction, which has only one
// connection, the inner query fails with "conn busy". It is also one query per
// row.
//
// A call is reported when it queries itself or leads to a query, through any
// chain of the packages' functions, methods and interface implementations. The
// report shows the chain.
//
// Known limits:
//   - Calls through function values and struct fields of function type are not
//     followed. Neither are interfaces declared outside the checked packages.
//   - A query between an earlier Query call and its read loop is not reported.
//   - Tests are not checked.
//
// Usage (the repository root is the cwd):
//
//	go run ./scripts/ci/openrows ./cmd/... ./internal/...
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/packages"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: openrows <package pattern>...")
		os.Exit(2)
	}
	// The loader runs the go command on PATH with modules off, which ignores the
	// toolchain go.mod selects, and then refuses that version's standard library.
	goroot, err := exec.CommandContext(context.Background(), "go", "env", "GOROOT").Output()
	if err != nil {
		fmt.Fprintf(os.Stderr, "openrows: go env GOROOT: %v\n", err)
		os.Exit(1)
	}
	path := filepath.Join(strings.TrimSpace(string(goroot)), "bin") + string(os.PathListSeparator) + os.Getenv("PATH")
	if err := os.Setenv("PATH", path); err != nil {
		fmt.Fprintf(os.Stderr, "openrows: set PATH: %v\n", err)
		os.Exit(1)
	}

	pkgs, err := load(os.Args[1:]...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "openrows: %v\n", err)
		os.Exit(1)
	}
	failed := false
	// A call that does not type-check cannot be followed, so an error here would
	// hide findings instead of reporting them.
	for _, pkg := range pkgs {
		for _, e := range pkg.Errors {
			fmt.Printf("::error::openrows could not type-check %s: %s\n", pkg.PkgPath, e)
			failed = true
		}
	}
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "openrows: %v\n", err)
		os.Exit(1)
	}
	for _, f := range check(pkgs) {
		file := f.pos.Filename
		if rel, err := filepath.Rel(root, file); err == nil {
			file = filepath.ToSlash(rel)
		}
		fmt.Printf("::error file=%s,line=%d::%s:%d: %s\n", file, f.pos.Line, file, f.pos.Line, f.message())
		failed = true
	}
	if failed {
		os.Exit(1)
	}
}

func load(patterns ...string) ([]*packages.Package, error) {
	// Dependencies come from export data, which the build cache keeps, so only
	// the checked packages are type-checked from source.
	return packages.Load(&packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedImports |
			packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedExportFile,
	}, patterns...)
}
