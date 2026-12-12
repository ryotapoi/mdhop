package conventions

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
)

type registrationRegion struct {
	body      *ast.BlockStmt
	candidate rewriteCandidate
}

type registrationSite struct {
	body   *ast.BlockStmt
	object types.Object
}

func rewriteRegistrationFilters(file sourceFile, root ast.Node) map[ast.Node]bool {
	sites := make(map[ast.Stmt][]registrationSite)
	functions := make(map[*ast.BlockStmt]bool)
	ast.PreorderStack(root, nil, func(node ast.Node, stack []ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || file.object(call.Fun) != types.Universe.Lookup("append") {
			return true
		}
		typ := file.info.TypeOf(call)
		if typ == nil {
			return true
		}
		list, ok := typ.Underlying().(*types.Slice)
		if !ok || !isCoreNamedType(list.Elem(), file.pkg.Path(), "rewriteEntry") {
			return true
		}
		fn, body, stmt := registrationContext(root, stack, call.Pos())
		for _, arg := range call.Args[1:] {
			if object := file.object(arg); object != nil && body != nil && stmt != nil {
				sites[stmt] = append(sites[stmt], registrationSite{body, object})
				functions[fn] = true
			}
		}
		return true
	})

	origins := candidateFlow{file, sites, make(map[registrationRegion]map[ast.Stmt]bool)}
	for body := range functions {
		origins.block(body.List, make(candidateOrigins), registrationTargets[*candidateJoin]{})
	}
	filters := make(map[ast.Node]bool)
	for region, sites := range origins.registrations {
		flow := registrationFlow{file, region.candidate, sites, filters}
		flow.block(region.body.List, registrationPaths{}, registrationTargets[registrationPaths]{})
	}
	return filters
}

func registrationContext(root ast.Node, stack []ast.Node, pos token.Pos) (fn, body *ast.BlockStmt, stmt ast.Stmt) {
	fn, _ = root.(*ast.BlockStmt)
	body = fn
	for _, node := range stack {
		switch n := node.(type) {
		case *ast.FuncLit:
			fn, body = n.Body, n.Body
		case *ast.ForStmt:
			if n.Body.Pos() < pos {
				body = n.Body
			}
		case *ast.RangeStmt:
			if n.Body.Pos() < pos {
				body = n.Body
			}
		}
		if nearest, ok := node.(ast.Stmt); ok {
			stmt = nearest
		}
	}
	return fn, body, stmt
}

type rewriteCandidate struct {
	object  types.Object
	created token.Pos
}

type candidateOrigins map[types.Object]rewriteCandidate

func (origins candidateOrigins) of(object types.Object) rewriteCandidate {
	if candidate, found := origins[object]; found {
		return candidate
	}
	return rewriteCandidate{object, object.Pos()}
}

func joinCandidateOrigins(at token.Pos, left, right candidateOrigins) candidateOrigins {
	if left == nil {
		return right
	}
	if right == nil {
		return left
	}
	joined := make(candidateOrigins)
	for object := range left {
		joined[object] = joinedCandidate(at, object, left.of(object), right.of(object))
	}
	for object, candidate := range right {
		if _, found := joined[object]; !found {
			joined[object] = joinedCandidate(at, object, left.of(object), candidate)
		}
	}
	return joined
}

func joinedCandidate(at token.Pos, object types.Object, left, right rewriteCandidate) rewriteCandidate {
	if left == right {
		return left
	}
	return rewriteCandidate{object, at}
}

type candidateJoin struct {
	at      token.Pos
	origins candidateOrigins
}

func (j *candidateJoin) include(origins candidateOrigins) {
	if j != nil {
		j.origins = joinCandidateOrigins(j.at, j.origins, origins)
	}
}

type candidateFlow struct {
	file          sourceFile
	sites         map[ast.Stmt][]registrationSite
	registrations map[registrationRegion]map[ast.Stmt]bool
}

func (f candidateFlow) block(stmts []ast.Stmt, origins candidateOrigins, jumps registrationTargets[*candidateJoin]) candidateOrigins {
	for _, stmt := range stmts {
		origins = f.statement(stmt, origins, jumps, "")
	}
	return origins
}

func (f candidateFlow) statement(stmt ast.Stmt, origins candidateOrigins, jumps registrationTargets[*candidateJoin], label string) candidateOrigins {
	if origins == nil || stmt == nil {
		return origins
	}
	for _, site := range f.sites[stmt] {
		region := registrationRegion{site.body, origins.of(site.object)}
		if f.registrations[region] == nil {
			f.registrations[region] = make(map[ast.Stmt]bool)
		}
		f.registrations[region][stmt] = true
	}
	switch n := stmt.(type) {
	case *ast.AssignStmt:
		return f.assign(n.Pos(), origins, n.Lhs, n.Rhs)
	case *ast.DeclStmt:
		for _, spec := range n.Decl.(*ast.GenDecl).Specs {
			if values, ok := spec.(*ast.ValueSpec); ok {
				targets := make([]ast.Expr, len(values.Names))
				for i, name := range values.Names {
					targets[i] = name
				}
				origins = f.assign(values.Pos(), origins, targets, values.Values)
			}
		}
	case *ast.ReturnStmt:
		return nil
	case *ast.BranchStmt:
		jumps.target(n).include(origins)
		return nil
	case *ast.BlockStmt:
		return f.block(n.List, origins, jumps)
	case *ast.LabeledStmt:
		return f.statement(n.Stmt, origins, jumps, n.Label.Name)
	case *ast.IfStmt:
		origins = f.statement(n.Init, origins, jumps, "")
		yes := f.block(n.Body.List, origins, jumps)
		no := f.statement(n.Else, origins, jumps, "")
		return joinCandidateOrigins(n.End(), yes, no)
	case *ast.SwitchStmt:
		return f.switchCases(n, origins, jumps, label)
	case *ast.ForStmt:
		origins = f.statement(n.Init, origins, jumps, "")
		return f.loop(n.Body, n.Post, n.Cond != nil, origins, jumps, label)
	case *ast.RangeStmt:
		return f.loop(n.Body, nil, true, origins, jumps, label)
	}
	return origins
}

func (f candidateFlow) assign(at token.Pos, origins candidateOrigins, targets, values []ast.Expr) candidateOrigins {
	var updated candidateOrigins
	for i, target := range targets {
		name, ok := ast.Unparen(target).(*ast.Ident)
		if !ok {
			continue
		}
		object := f.file.info.ObjectOf(name)
		if object == nil || !isCoreNamedType(object.Type(), f.file.pkg.Path(), "rewriteEntry") {
			continue
		}
		candidate := rewriteCandidate{object, at}
		if len(targets) == len(values) {
			if source, ok := ast.Unparen(values[i]).(*ast.Ident); ok {
				if copied := f.file.object(source); copied != nil {
					candidate = origins.of(copied)
				}
			}
		}
		if updated == nil {
			updated = maps.Clone(origins)
		}
		updated[object] = candidate
	}
	if updated != nil {
		return updated
	}
	return origins
}

func (f candidateFlow) loop(body *ast.BlockStmt, post ast.Stmt, mayExit bool, origins candidateOrigins, jumps registrationTargets[*candidateJoin], label string) candidateOrigins {
	exit := &candidateJoin{at: body.End()}
	next := &candidateJoin{at: body.End()}
	jumps.breakTo, jumps.continueTo = exit, next
	next.include(f.block(body.List, origins, jumps.withLabel(label)))
	if mayExit {
		exit.include(origins)
		exit.include(f.statement(post, next.origins, jumps, ""))
	}
	return exit.origins
}

func (f candidateFlow) switchCases(branch *ast.SwitchStmt, origins candidateOrigins, jumps registrationTargets[*candidateJoin], label string) candidateOrigins {
	origins = f.statement(branch.Init, origins, jumps, "")
	exit := &candidateJoin{at: branch.End()}
	jumps.breakTo = exit
	jumps = jumps.withLabel(label)
	var fellThrough candidateOrigins
	hasDefault := false
	for _, stmt := range branch.Body.List {
		clause := stmt.(*ast.CaseClause)
		hasDefault = hasDefault || len(clause.List) == 0
		next := &candidateJoin{at: clause.End()}
		jumps.fallthroughTo = next
		entry := joinCandidateOrigins(clause.Pos(), origins, fellThrough)
		exit.include(f.block(clause.Body, entry, jumps))
		fellThrough = next.origins
	}
	if !hasDefault {
		exit.include(origins)
	}
	return exit.origins
}

type registrationPaths struct {
	decision  ast.Node
	registers bool
}

func mergeRegistrationPaths(decision ast.Node, left, right registrationPaths) registrationPaths {
	if left == right {
		return left
	}
	return registrationPaths{decision: decision}
}

type registrationTargets[T any] struct {
	breakTo, continueTo, fallthroughTo T
	labeled                            map[string]registrationTargets[T]
}

func (j registrationTargets[T]) target(branch *ast.BranchStmt) T {
	if branch.Label != nil {
		j = j.labeled[branch.Label.Name]
	}
	switch branch.Tok {
	case token.BREAK:
		return j.breakTo
	case token.CONTINUE:
		return j.continueTo
	case token.FALLTHROUGH:
		return j.fallthroughTo
	}
	var zero T
	return zero
}

func (j registrationTargets[T]) withLabel(label string) registrationTargets[T] {
	if label != "" {
		labeled := maps.Clone(j.labeled)
		if labeled == nil {
			labeled = make(map[string]registrationTargets[T])
		}
		labeled[label] = j
		j.labeled = labeled
	}
	return j
}

type registrationFlow struct {
	file      sourceFile
	candidate rewriteCandidate
	sites     map[ast.Stmt]bool
	filters   map[ast.Node]bool
}

func (f registrationFlow) block(stmts []ast.Stmt, after registrationPaths, jumps registrationTargets[registrationPaths]) registrationPaths {
	for _, stmt := range slices.Backward(stmts) {
		after = f.statement(stmt, after, jumps, "")
	}
	return after
}

func (f registrationFlow) statement(stmt ast.Stmt, after registrationPaths, jumps registrationTargets[registrationPaths], label string) registrationPaths {
	if f.sites[stmt] {
		return registrationPaths{registers: true}
	}
	switch n := stmt.(type) {
	case *ast.ReturnStmt:
		return registrationPaths{}
	case *ast.BranchStmt:
		if n.Tok != token.GOTO {
			return jumps.target(n)
		}
	case *ast.BlockStmt:
		return f.block(n.List, after, jumps)
	case *ast.LabeledStmt:
		return f.statement(n.Stmt, after, jumps, n.Label.Name)
	case *ast.IfStmt:
		yes := f.block(n.Body.List, after, jumps)
		no := f.statement(n.Else, after, jumps, "")
		if f.candidate.created < n.Pos() && testsLinkType(f.file, n.Cond) {
			f.filters[n] = f.filters[n] || yes != no
		}
		return mergeRegistrationPaths(n, yes, no)
	case *ast.SwitchStmt:
		return f.switchCases(n, after, jumps, label)
	case *ast.ForStmt:
		return f.loop(n.Body, after, jumps, label)
	case *ast.RangeStmt:
		return f.loop(n.Body, after, jumps, label)
	}
	return after
}

func (f registrationFlow) loop(body *ast.BlockStmt, after registrationPaths, jumps registrationTargets[registrationPaths], label string) registrationPaths {
	jumps.breakTo, jumps.continueTo = after, after
	return mergeRegistrationPaths(body, after, f.block(body.List, after, jumps.withLabel(label)))
}

func (f registrationFlow) switchCases(branch *ast.SwitchStmt, after registrationPaths, jumps registrationTargets[registrationPaths], label string) registrationPaths {
	jumps.breakTo = after
	jumps = jumps.withLabel(label)
	cases := branch.Body.List
	paths := make([]registrationPaths, len(cases))
	unmatched := after
	for i, stmt := range slices.Backward(cases) {
		clause := stmt.(*ast.CaseClause)
		paths[i] = f.block(clause.Body, after, jumps)
		if len(clause.List) == 0 {
			unmatched = paths[i]
		}
		jumps.fallthroughTo = paths[i]
	}

	testsTagType := linkTypeOperand(f.file, branch.Tag)
	for i, stmt := range slices.Backward(cases) {
		clause := stmt.(*ast.CaseClause)
		if len(clause.List) == 0 {
			continue
		}
		if paths[i] != unmatched && f.candidate.created < branch.Pos() &&
			(testsTagType || branch.Tag == nil && slices.ContainsFunc(clause.List, func(cond ast.Expr) bool {
				return testsLinkType(f.file, cond)
			})) {
			f.filters[branch] = true
		}
		unmatched = mergeRegistrationPaths(clause, paths[i], unmatched)
	}
	return unmatched
}
