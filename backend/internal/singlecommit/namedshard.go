package singlecommit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// globalDirective marks a function outside the coordinator's packages that
// begins a transaction on the global database.
const globalDirective = "//vetchium:global-database"

// NamedShard reports a transaction begun on a pool or connection, and a tenant
// write query on pool-bound Queries, in the packages that exempt does not name
// (CS-WRT-001). It reads Queries bindings as Analyzer does.
func NamedShard(exempt func(packagePath string) bool) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name: "namedshard",
		Doc: "report tenant database writes outside a transaction of " +
			"backend/internal/shardtx",
		FactTypes: []analysis.Fact{new(writeQuery), new(commits)},
		Run: func(pass *analysis.Pass) (any, error) {
			a, decls := summarize(pass)
			if a == nil || exempt(pass.Pkg.Path()) {
				return nil, nil
			}
			checkShards(a, decls)
			return nil, nil
		},
	}
}

func checkShards(a *analyzer, decls []*ast.FuncDecl) {
	seen := map[token.Pos]bool{}
	a.violation = func(pos token.Pos, message string) {
		if !seen[pos] {
			seen[pos] = true
			a.pass.Reportf(pos, "%s; use backend/internal/shardtx", message)
		}
	}
	for _, decl := range decls {
		file := a.pass.Fset.File(decl.Pos())
		if file == nil || strings.HasSuffix(file.Name(), "_test.go") ||
			isGlobalDatabase(decl) {
			continue
		}
		a.function(decl)
		a.methodValues(decl)
	}
}

func isGlobalDatabase(decl *ast.FuncDecl) bool {
	if decl.Doc == nil {
		return false
	}
	for _, comment := range decl.Doc.List {
		if comment.Text == globalDirective {
			return true
		}
	}
	return false
}

// methodValues reports a write query of pool-bound Queries that is passed on
// without being called, which the walk over the calls does not follow.
func (a *analyzer) methodValues(decl *ast.FuncDecl) {
	called := map[ast.Expr]bool{}
	ast.Inspect(decl.Body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.CallExpr:
			called[ast.Unparen(node.Fun)] = true
		case *ast.SelectorExpr:
			if called[node] {
				return true
			}
			method, ok := a.pass.TypesInfo.Uses[node.Sel].(*types.Func)
			if !ok || method.Pkg() == nil || !isTenantSQLC(method.Pkg()) ||
				!a.pass.ImportObjectFact(method, new(writeQuery)) {
				return true
			}
			// A receiver that the analyzer cannot trace counts as the pool.
			source := a.source(node.X, &scope{})
			if _, isCall := ast.Unparen(node.X).(*ast.CallExpr); !isCall ||
				source.binding == poolBound {
				a.violate(node.Pos(), "%s is passed on from Queries that may "+
					"be pool-bound", method.Name())
			}
		}
		return true
	})
}

func isTenantSQLC(pkg *types.Package) bool {
	return isSQLCPackage(pkg) && strings.HasSuffix(pkg.Path(), "internal/db/sqlc")
}

func (a *analyzer) violate(pos token.Pos, format string, args ...any) {
	if a.violation != nil {
		a.violation(pos, fmt.Sprintf(format, args...))
	}
}

func (a *analyzer) checkWrite(pos token.Pos, name string, source queriesSource) {
	if source.binding == poolBound {
		a.violate(pos, "%s writes through pool-bound Queries", name)
	}
}

func (a *analyzer) isPackage(expression ast.Expr) bool {
	name, ok := ast.Unparen(expression).(*ast.Ident)
	if !ok {
		return false
	}
	_, ok = a.pass.TypesInfo.Uses[name].(*types.PkgName)
	return ok
}
