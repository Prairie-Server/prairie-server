package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

var wantComment = regexp.MustCompile(`// want "([^"]+)"`)

func loadFixture(t *testing.T, name string) []*packages.Package {
	t.Helper()
	pkgs, err := load("./testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 1 || len(pkgs[0].Errors) > 0 {
		t.Fatalf("load %s: %d packages, errors %v", name, len(pkgs), pkgs[0].Errors)
	}
	return pkgs
}

func TestReportsQueriesInLoops(t *testing.T) {
	for name, fix := range map[string]string{
		"bad":      "Read the rows into a slice",
		"batchbad": "once before the loop",
		"writebad": "dbbatch.Batch",
	} {
		t.Run(name, func(t *testing.T) {
			source, err := os.ReadFile("testdata/" + name + "/" + name + ".go")
			if err != nil {
				t.Fatal(err)
			}
			want := map[int]string{}
			for i, line := range strings.Split(string(source), "\n") {
				if m := wantComment.FindStringSubmatch(line); m != nil {
					want[i+1] = m[1]
				}
			}
			if len(want) == 0 {
				t.Fatal("the fixture has no want comments")
			}
			for _, f := range check(loadFixture(t, name)) {
				text, ok := want[f.pos.Line]
				if !ok {
					t.Errorf("line %d: unexpected report: %s", f.pos.Line, f.message())
					continue
				}
				delete(want, f.pos.Line)
				if !strings.Contains(f.message(), text) {
					t.Errorf("line %d: report %q does not contain %q", f.pos.Line, f.message(), text)
				}
				if !strings.Contains(f.message(), fix) {
					t.Errorf("line %d: report does not say how to fix it: %q", f.pos.Line, f.message())
				}
			}
			for line, text := range want {
				t.Errorf("line %d: no report, want %q", line, text)
			}
		})
	}
}

func TestAcceptsOtherQueries(t *testing.T) {
	for _, name := range []string{"good", "batchgood", "writegood"} {
		for _, f := range check(loadFixture(t, name)) {
			t.Errorf("%s line %d: unexpected report: %s", name, f.pos.Line, f.message())
		}
	}
}

func TestShortName(t *testing.T) {
	for full, want := range map[string]string{
		"(*example.com/a/b.T).M": "(*b.T).M",
		"(example.com/a/b.T).M":  "(b.T).M",
		"example.com/a/b.F":      "b.F",
		"main.f":                 "main.f",
	} {
		if got := shortName(full); got != want {
			t.Errorf("shortName(%q) = %q, want %q", full, got, want)
		}
	}
}
