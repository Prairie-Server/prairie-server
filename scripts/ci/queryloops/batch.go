package main

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
)

// batchDirective marks a function that reads one item and names the function
// that reads many: //prairie:batch ListCapabilitiesFor.
const batchDirective = "//prairie:batch "

// loopCall is one call, inside a loop, that takes a value of that loop.
type loopCall struct {
	pos token.Position
	// targets are the functions the call can reach, by full name.
	targets []string
}

// batchSiblings maps each marked function's full name to its batch function's.
func batchSiblings(pkgs []*packages.Package) map[string]string {
	siblings := map[string]string{}
	for _, pkg := range pkgs {
		for _, file := range pkg.Syntax {
			for _, decl := range file.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Doc == nil {
					continue
				}
				for _, comment := range fd.Doc.List {
					name, ok := strings.CutPrefix(comment.Text, batchDirective)
					if fn, isFunc := pkg.TypesInfo.Defs[fd.Name].(*types.Func); ok && isFunc {
						siblings[fn.FullName()] = strings.TrimSpace(name)
					}
				}
			}
		}
	}
	return siblings
}

// batchable reports the calls in loops of fd to a function that has a batch
// sibling. A function that calls the batch sibling too is left alone: its loop
// is what remains for a reader without the batch method.
func (w *walker) batchable(fd *ast.FuncDecl, siblings map[string]string) []finding {
	var findings []finding
	for _, call := range w.loopCalls(fd.Body) {
		for _, target := range call.targets {
			batch, ok := siblings[target]
			if !ok || w.callsFunc(fd.Body, target[:strings.LastIndex(target, ".")+1]+batch) {
				continue
			}
			findings = append(findings, finding{pos: call.pos, single: shortName(target), batch: batch})
			break
		}
	}
	return findings
}

// callsFunc reports whether body calls the function with this full name, directly
// or through an interface.
func (w *walker) callsFunc(body *ast.BlockStmt, name string) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && !found {
			fn := w.callee(call)
			if fn != nil && types.IsInterface(receiver(fn)) {
				found = slices.Contains(w.impls.of(fn), name)
			} else {
				found = fn != nil && fn.FullName() == name
			}
		}
		return !found
	})
	return found
}

// loopCalls finds the calls in body that run once per turn of a loop and take a
// value that differs per turn. A retry or a poll passes the same values each
// time, so it is not one.
func (w *walker) loopCalls(body *ast.BlockStmt) []loopCall {
	var calls []loopCall
	var loops []ast.Node
	var stack []ast.Node
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if len(loops) > 0 && loops[len(loops)-1] == top {
				loops = loops[:len(loops)-1]
			}
			return true
		}
		stack = append(stack, n)
		switch s := n.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			loops = append(loops, n)
		case *ast.CallExpr:
			// The range expression runs once, before the loop.
			var around []ast.Node
			for _, loop := range loops {
				if r, ok := loop.(*ast.RangeStmt); ok && s.Pos() >= r.X.Pos() && s.End() <= r.X.End() {
					continue
				}
				around = append(around, loop)
			}
			if !w.takesLoopValue(s, around) {
				return true
			}
			if fn := w.callee(s); fn != nil {
				call := loopCall{pos: w.pkg.Fset.Position(s.Pos()), targets: []string{fn.FullName()}}
				if types.IsInterface(receiver(fn)) {
					call.targets = w.impls.of(fn)
				}
				calls = append(calls, call)
			}
		}
		return true
	})
	return calls
}

// takesLoopValue reports whether an argument of call uses a variable that one of
// the loops declares or steps, other than a context.
func (w *walker) takesLoopValue(call *ast.CallExpr, loops []ast.Node) bool {
	found := false
	for _, arg := range call.Args {
		if _, ok := ast.Unparen(arg).(*ast.FuncLit); ok {
			continue
		}
		ast.Inspect(arg, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || found {
				return !found
			}
			v, ok := w.pkg.TypesInfo.Uses[id].(*types.Var)
			if !ok || v.IsField() || v.Type().String() == "context.Context" {
				return true
			}
			for _, loop := range loops {
				if (v.Pos() >= loop.Pos() && v.Pos() < loop.End()) || w.steps(loop, v) {
					found = true
				}
			}
			return true
		})
	}
	return found
}

// steps reports whether the header of loop sets v on each turn, for a variable
// declared before the loop: `for _, v = range` or `for ; ; v++`.
func (w *walker) steps(loop ast.Node, v *types.Var) bool {
	var set []ast.Expr
	switch s := loop.(type) {
	case *ast.RangeStmt:
		set = []ast.Expr{s.Key, s.Value}
	case *ast.ForStmt:
		switch post := s.Post.(type) {
		case *ast.IncDecStmt:
			set = []ast.Expr{post.X}
		case *ast.AssignStmt:
			set = post.Lhs
		}
	}
	for _, expr := range set {
		if id, ok := expr.(*ast.Ident); ok && w.pkg.TypesInfo.Uses[id] == v {
			return true
		}
	}
	return false
}
