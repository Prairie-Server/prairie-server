package main

import (
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

// finding is one call that queries while rows are open, reads one item per turn
// of a loop when a batch read exists, or writes one item per turn when one
// dbbatch.Batch can hold them all.
type finding struct {
	pos token.Position
	// single and batch name the function that reads one item and the one that
	// reads many. They are empty for a query under open rows.
	single, batch string
	// chain is the called function and those it goes through, ending in the one
	// that queries. It is empty when the call is the query itself.
	chain []string
	query string
	// perItemWrite marks a write that belongs in a dbbatch.Batch.
	perItemWrite bool
}

func (f finding) message() string {
	if f.perItemWrite {
		return f.query + " makes one round trip to the database for each item of this loop. " +
			"Queue the statements on a dbbatch.Batch in the loop, then send them together with its Exec method after it."
	}
	if f.batch != "" {
		return f.single + " runs its own query on each turn of this loop. " +
			"Collect the keys first, call " + f.batch + " once before the loop, and look each result up in it."
	}
	what := f.query + " runs"
	if len(f.chain) > 0 {
		what = f.chain[0] + " leads to a query (" + strings.Join(append(f.chain[:len(f.chain):len(f.chain)], f.query), " > ") + ")"
	}
	return what + " while the rows of the loop around it are open, so it needs a second pool connection. " +
		"Read the rows into a slice, then query after the loop, for all of them at once if possible."
}

// callSite is one call in a function body.
type callSite struct {
	pos token.Position
	// query names the call when it is a query, such as "pool.Query".
	query string
	// targets are the functions the call can reach, by full name.
	targets []string
	// open reports whether rows are being read around the call.
	open bool
}

type function struct {
	name  string
	calls []callSite
}

// route is the shortest way from a function to a query: the next function on
// it, or the query when the function makes it itself.
type route struct {
	next  string
	query string
}

func check(pkgs []*packages.Package) []finding {
	impls := newImplementations(pkgs)
	siblings := batchSiblings(pkgs)
	var functions []function
	var findings []finding
	var writes []writeLoop
	for _, pkg := range pkgs {
		for _, file := range pkg.Syntax {
			for _, decl := range file.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				obj, ok := pkg.TypesInfo.Defs[fd.Name].(*types.Func)
				if !ok {
					continue
				}
				w := &walker{pkg: pkg, impls: impls}
				w.visit(fd.Body, false)
				functions = append(functions, function{name: obj.FullName(), calls: w.calls})
				findings = append(findings, w.batchable(fd, siblings)...)
				writes = append(writes, w.writeLoops(fd.Body)...)
			}
		}
	}

	routes := routesToQueries(functions)
	findings = append(findings, writeLoopFindings(writes, routes)...)
	for _, fn := range functions {
		for _, call := range fn.calls {
			if !call.open {
				continue
			}
			if call.query != "" {
				findings = append(findings, finding{pos: call.pos, query: call.query})
				continue
			}
			var best *finding
			for _, target := range call.targets {
				f, ok := follow(routes, target)
				if ok && (best == nil || len(f.chain) < len(best.chain)) {
					f.pos = call.pos
					best = &f
				}
			}
			if best != nil {
				findings = append(findings, *best)
			}
		}
	}
	sort.Slice(findings, func(i, j int) bool {
		a, b := findings[i].pos, findings[j].pos
		if a.Filename != b.Filename {
			return a.Filename < b.Filename
		}
		return a.Offset < b.Offset
	})
	return findings
}

// routesToQueries finds every function that leads to a query, breadth first
// from the ones that make one, so each route is a shortest one.
func routesToQueries(functions []function) map[string]route {
	routes := map[string]route{}
	callers := map[string][]string{}
	var queue []string
	for _, fn := range functions {
		for _, call := range fn.calls {
			if call.query != "" {
				if _, ok := routes[fn.name]; !ok {
					routes[fn.name] = route{query: call.query}
					queue = append(queue, fn.name)
				}
			}
			for _, target := range call.targets {
				callers[target] = append(callers[target], fn.name)
			}
		}
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		for _, caller := range callers[name] {
			if _, ok := routes[caller]; !ok {
				routes[caller] = route{next: name}
				queue = append(queue, caller)
			}
		}
	}
	return routes
}

func follow(routes map[string]route, name string) (finding, bool) {
	var f finding
	for {
		r, ok := routes[name]
		if !ok {
			return finding{}, false
		}
		f.chain = append(f.chain, shortName(name))
		if r.query != "" {
			f.query = r.query
			return f, true
		}
		name = r.next
	}
}

// shortName drops the directory from a full name:
// "(*example.com/a/b.T).M" becomes "(*b.T).M".
func shortName(full string) string {
	i := strings.LastIndex(full, "/")
	if i < 0 {
		return full
	}
	prefix := ""
	if strings.HasPrefix(full, "(*") {
		prefix = "(*"
	} else if strings.HasPrefix(full, "(") {
		prefix = "("
	}
	return prefix + full[i+1:]
}

type walker struct {
	pkg   *packages.Package
	impls *implementations
	calls []callSite
}

// visit records the calls under n. open says whether rows are being read
// around n.
func (w *walker) visit(n ast.Node, open bool) {
	ast.Inspect(n, func(m ast.Node) bool {
		switch s := m.(type) {
		case *ast.ForStmt:
			rows := w.rowsRead(s)
			if rows == nil {
				return true
			}
			if s.Init != nil {
				w.visit(s.Init, open)
			}
			w.visitReadLoop(s.Body, rows, open)
			return false
		case *ast.CallExpr:
			w.call(s, open)
			if !w.readsRowsForCallback(s) {
				return true
			}
			for _, arg := range s.Args {
				_, callback := ast.Unparen(arg).(*ast.FuncLit)
				w.visit(arg, open || callback)
			}
			return false
		}
		return true
	})
}

// visitReadLoop visits a loop body up to a statement that closes the rows; what
// follows it in the body no longer runs with them open.
func (w *walker) visitReadLoop(body *ast.BlockStmt, rows types.Object, open bool) {
	w.visitUntilClosed(body.List, rows, open)
}

func (w *walker) visitUntilClosed(stmts []ast.Stmt, rows types.Object, open bool) {
	closed := false
	for _, stmt := range stmts {
		inner := open || !closed
		// A branch that closes the rows does so for its own statements only.
		if s, ok := stmt.(*ast.IfStmt); ok && !closed {
			for s != nil {
				if s.Init != nil {
					w.visit(s.Init, inner)
				}
				w.visit(s.Cond, inner)
				w.visitUntilClosed(s.Body.List, rows, open)
				next, isIf := s.Else.(*ast.IfStmt)
				if block, ok := s.Else.(*ast.BlockStmt); ok && !isIf {
					w.visitUntilClosed(block.List, rows, open)
				}
				s = next
			}
			continue
		}
		w.visit(stmt, inner)
		if w.closes(stmt, rows) {
			closed = true
		}
	}
}

func (w *walker) closes(stmt ast.Stmt, rows types.Object) bool {
	expr, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := expr.X.(*ast.CallExpr)
	return ok && w.methodOnRows(call, "Close") == rows
}

// rowsRead returns the rows that a loop reads: `for rows.Next()`, or a loop
// that calls Next in its body on rows opened outside it.
func (w *walker) rowsRead(s *ast.ForStmt) types.Object {
	var found types.Object
	next := func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && found == nil {
			found = w.methodOnRows(call, "Next")
		}
		return found == nil
	}
	if s.Cond != nil {
		ast.Inspect(s.Cond, next)
		if found != nil {
			return found
		}
	}
	ast.Inspect(s.Body, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
			return false // reads its own rows, or is reported by itself
		}
		return next(n)
	})
	if found != nil && found.Pos() >= s.Pos() && found.Pos() < s.End() {
		return nil // opened anew by each turn of the loop
	}
	return found
}

// methodOnRows returns the variable or field that call calls the named method
// on, if it holds a query's rows.
func (w *walker) methodOnRows(call *ast.CallExpr, method string) types.Object {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method || !isRows(w.pkg.TypesInfo.TypeOf(sel.X)) {
		return nil
	}
	switch x := ast.Unparen(sel.X).(type) {
	case *ast.Ident:
		return w.pkg.TypesInfo.ObjectOf(x)
	case *ast.SelectorExpr:
		return w.pkg.TypesInfo.ObjectOf(x.Sel)
	}
	return nil
}

// isRows reports whether t reads query results: it has the Next, Scan and Err
// methods that pgx.Rows and sql.Rows share.
func isRows(t types.Type) bool {
	if t == nil {
		return false
	}
	for _, name := range []string{"Next", "Scan", "Err"} {
		obj, _, _ := types.LookupFieldOrMethod(t, true, nil, name)
		if _, ok := obj.(*types.Func); !ok {
			return false
		}
	}
	return true
}

// readsRowsForCallback reports whether call is a pgx helper that runs its
// function argument for each row, with the rows open.
func (w *walker) readsRowsForCallback(call *ast.CallExpr) bool {
	fn := w.callee(call)
	if fn == nil || fn.Pkg() == nil || !strings.HasPrefix(fn.Pkg().Path(), "github.com/jackc/pgx/") {
		return false
	}
	switch fn.Name() {
	case "ForEachRow", "CollectRows", "AppendRows", "CollectOneRow", "CollectExactlyOneRow":
		return true
	}
	return false
}

func (w *walker) callee(call *ast.CallExpr) *types.Func {
	fun := ast.Unparen(call.Fun)
	switch x := fun.(type) {
	case *ast.IndexExpr:
		fun = x.X
	case *ast.IndexListExpr:
		fun = x.X
	}
	var id *ast.Ident
	switch x := fun.(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
	default:
		return nil
	}
	fn, ok := w.pkg.TypesInfo.Uses[id].(*types.Func)
	if !ok {
		return nil
	}
	return fn.Origin()
}

func (w *walker) call(call *ast.CallExpr, open bool) {
	fn := w.callee(call)
	if fn == nil {
		return
	}
	site := callSite{pos: w.pkg.Fset.Position(call.Pos()), open: open}
	switch {
	case isQuery(fn):
		site.query = types.ExprString(call.Fun)
	case types.IsInterface(receiver(fn)):
		site.targets = w.impls.of(fn)
	default:
		site.targets = []string{fn.FullName()}
	}
	w.calls = append(w.calls, site)
}

func receiver(fn *types.Func) types.Type {
	if recv := fn.Signature().Recv(); recv != nil {
		return recv.Type()
	}
	return types.Typ[types.Invalid]
}

// isQuery reports whether fn needs a database connection: a pgx or database/sql
// call by one of the names below, or a method of the same name and result on an
// interface that stands in for a pool.
func isQuery(fn *types.Func) bool {
	switch fn.Name() {
	case "Query", "QueryRow", "Exec", "SendBatch", "CopyFrom", "Begin", "BeginTx", "BeginFunc", "BeginTxFunc", "Acquire",
		"QueryContext", "QueryRowContext", "ExecContext":
	default:
		return false
	}
	// Query, QueryRow and Exec on a sent batch read its results, on the
	// connection it already has.
	if fn.Signature().Params().Len() == 0 {
		return false
	}
	// On a queued query the same names only set what handles its result.
	if ptr, ok := receiver(fn).(*types.Pointer); ok {
		if named, ok := ptr.Elem().(*types.Named); ok && named.Obj().Name() == "QueuedQuery" && fromDatabasePackage(named.Obj().Pkg()) {
			return false
		}
	}
	if fromDatabasePackage(fn.Pkg()) {
		return true
	}
	results := fn.Signature().Results()
	for i := range results.Len() {
		t := results.At(i).Type()
		if p, ok := t.(*types.Pointer); ok {
			t = p.Elem()
		}
		if named, ok := t.(*types.Named); ok && fromDatabasePackage(named.Obj().Pkg()) {
			return true
		}
	}
	return false
}

func fromDatabasePackage(pkg *types.Package) bool {
	return pkg != nil && (pkg.Path() == "database/sql" || strings.HasPrefix(pkg.Path(), "github.com/jackc/pgx/"))
}

// implementations finds which methods an interface call can reach.
type implementations struct {
	checked map[*types.Package]bool
	// byMethod holds a pointer to each named type, under each of its methods.
	byMethod map[string][]types.Type
	cache    map[*types.Func][]string
}

func newImplementations(pkgs []*packages.Package) *implementations {
	im := &implementations{
		checked:  map[*types.Package]bool{},
		byMethod: map[string][]types.Type{},
		cache:    map[*types.Func][]string{},
	}
	for _, pkg := range pkgs {
		im.checked[pkg.Types] = true
		scope := pkg.Types.Scope()
		for _, name := range scope.Names() {
			obj, ok := scope.Lookup(name).(*types.TypeName)
			if !ok || obj.IsAlias() {
				continue
			}
			named, ok := obj.Type().(*types.Named)
			if !ok || named.TypeParams().Len() > 0 || types.IsInterface(named) {
				continue
			}
			ptr := types.NewPointer(named)
			methods := types.NewMethodSet(ptr)
			for i := range methods.Len() {
				method := methods.At(i).Obj().Name()
				im.byMethod[method] = append(im.byMethod[method], ptr)
			}
		}
	}
	return im
}

func (im *implementations) of(method *types.Func) []string {
	if names, ok := im.cache[method]; ok {
		return names
	}
	var names []string
	iface, ok := receiver(method).Underlying().(*types.Interface)
	if ok && im.checked[method.Pkg()] {
		for _, t := range im.byMethod[method.Name()] {
			if !types.Implements(t, iface) {
				continue
			}
			obj, _, _ := types.LookupFieldOrMethod(t, true, method.Pkg(), method.Name())
			if fn, ok := obj.(*types.Func); ok {
				names = append(names, fn.Origin().FullName())
			}
		}
	}
	im.cache[method] = names
	return names
}
