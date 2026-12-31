package main

import (
	"go/ast"
	"go/token"
	"go/types"
)

// writeLoop is a loop that sends one statement per item on a transaction and
// ignores what each one returns.
type writeLoop struct {
	pos token.Position
	// query names the first such call, such as "tx.Exec".
	query string
	// others are the other functions that the loop calls, by full name. One that
	// queries has to see the writes before it, so the loop is left alone.
	others []string
}

// writeLoops finds the range loops in body that a dbbatch.Batch can replace as they
// are. The transaction makes the statements atomic either way, and a batch runs
// them in the same order.
func (w *walker) writeLoops(body *ast.BlockStmt) []writeLoop {
	var loops []writeLoop
	ast.Inspect(body, func(n ast.Node) bool {
		loop, ok := n.(*ast.RangeStmt)
		if !ok || !w.rangesOverItems(loop.X) {
			return true
		}
		if found, ok := w.writeLoop(loop); ok {
			loops = append(loops, found)
			return false
		}
		return true
	})
	return loops
}

// rangesOverItems reports whether x is a slice or a map of a size that the code
// does not fix. An iterator such as slices.Chunk already groups its items, and a
// count is a retry.
func (w *walker) rangesOverItems(x ast.Expr) bool {
	if _, literal := ast.Unparen(x).(*ast.CompositeLit); literal {
		return false
	}
	t := w.pkg.TypesInfo.TypeOf(x)
	if t == nil {
		return false
	}
	switch t.Underlying().(type) {
	case *types.Slice, *types.Map:
		return true
	}
	return false
}

func (w *walker) writeLoop(loop *ast.RangeStmt) (writeLoop, bool) {
	var found writeLoop
	ignored := map[*ast.CallExpr]bool{}
	batchable := true
	ast.Inspect(loop.Body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.FuncLit:
			// It can run at another time, or on another transaction.
			batchable = false
		case *ast.AssignStmt:
			if len(s.Lhs) == 2 && len(s.Rhs) == 1 {
				blank, isIdent := s.Lhs[0].(*ast.Ident)
				call, isCall := ast.Unparen(s.Rhs[0]).(*ast.CallExpr)
				if isIdent && isCall && blank.Name == "_" {
					ignored[call] = true
				}
			}
		case *ast.CallExpr:
			fn := w.callee(s)
			switch {
			case fn == nil:
			case isQuery(fn):
				if !ignored[s] || !w.isRepeatedWrite(s, fn, loop) {
					batchable = false
				} else if found.query == "" {
					found.pos = w.pkg.Fset.Position(s.Pos())
					found.query = types.ExprString(s.Fun)
				}
			case types.IsInterface(receiver(fn)):
				found.others = append(found.others, w.impls.of(fn)...)
			default:
				found.others = append(found.others, fn.FullName())
			}
		}
		return batchable
	})
	return found, batchable && found.query != ""
}

// isRepeatedWrite reports whether call is Exec on a pgx.Tx, with a statement
// that is the same on each turn of the loop and a value that is not.
func (w *walker) isRepeatedWrite(call *ast.CallExpr, fn *types.Func, loop ast.Node) bool {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || fn.Name() != "Exec" || len(call.Args) < 3 {
		return false
	}
	named, ok := types.Unalias(w.pkg.TypesInfo.TypeOf(sel.X)).(*types.Named)
	if !ok || named.Obj().Name() != "Tx" || !fromDatabasePackage(named.Obj().Pkg()) || !types.IsInterface(named) {
		return false
	}
	return w.pkg.TypesInfo.Types[call.Args[1]].Value != nil && w.takesLoopValue(call, []ast.Node{loop})
}

// leadsToQuery reports whether one of the named functions queries, itself or
// through others.
func leadsToQuery(routes map[string]route, names []string) bool {
	for _, name := range names {
		if _, ok := routes[name]; ok {
			return true
		}
	}
	return false
}

// writeLoopFindings drops the loops that also make another query.
func writeLoopFindings(loops []writeLoop, routes map[string]route) []finding {
	var findings []finding
	for _, loop := range loops {
		if !leadsToQuery(routes, loop.others) {
			findings = append(findings, finding{pos: loop.pos, query: loop.query, perItemWrite: true})
		}
	}
	return findings
}
