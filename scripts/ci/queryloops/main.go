// Command queryloops fails on three kinds of database query in a loop.
//
// The first is a query made while an earlier query's rows are still being read.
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
// The second is a read of one item per turn of a loop, when a function that
// reads many at once exists. The one-item function names it in its doc comment:
//
//	//prairie:batch GetByIDs
//
// A call to such a function, or to an interface method that it implements, is
// reported when it takes a value of the loop around it. A function that also
// calls the batch function is not: its loop serves readers without that method.
//
// The third is a write of one item per turn of a loop on a transaction, which
// costs a round trip each. It is reported when a dbbatch.Batch can replace it as
// it is: the statement is constant, nothing reads its result, and the loop makes
// no other query.
//
// Known limits:
//   - Calls through function values and struct fields of function type are not
//     followed. Neither are interfaces declared outside the checked packages.
//   - A query between an earlier Query call and its read loop is not reported.
//   - A helper that makes the one-item read is not followed. Mark the helper too
//     once it has a batch function.
//   - A write inside a helper, on a pool, or whose result is used is not reported.
//     Neither is one in a loop that counts an index instead of using range.
//   - A write loop may also do other work per item, such as sending an event. The
//     check does not see that this work now has to wait for the batch.
//   - Tests are not checked.
//
// Usage (the repository root is the cwd):
//
//	go run ./scripts/ci/queryloops ./cmd/... ./internal/...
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
		fmt.Fprintln(os.Stderr, "usage: queryloops <package pattern>...")
		os.Exit(2)
	}
	// The loader runs the go command on PATH with modules off, which ignores the
	// toolchain go.mod selects, and then refuses that version's standard library.
	goroot, err := exec.CommandContext(context.Background(), "go", "env", "GOROOT").Output()
	if err != nil {
		fmt.Fprintf(os.Stderr, "queryloops: go env GOROOT: %v\n", err)
		os.Exit(1)
	}
	path := filepath.Join(strings.TrimSpace(string(goroot)), "bin") + string(os.PathListSeparator) + os.Getenv("PATH")
	if err := os.Setenv("PATH", path); err != nil {
		fmt.Fprintf(os.Stderr, "queryloops: set PATH: %v\n", err)
		os.Exit(1)
	}

	pkgs, err := load(os.Args[1:]...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "queryloops: %v\n", err)
		os.Exit(1)
	}
	failed := false
	// A call that does not type-check cannot be followed, so an error here would
	// hide findings instead of reporting them.
	for _, pkg := range pkgs {
		for _, e := range pkg.Errors {
			fmt.Printf("::error::queryloops could not type-check %s: %s\n", pkg.PkgPath, e)
			failed = true
		}
	}
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "queryloops: %v\n", err)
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
