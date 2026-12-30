package compiler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/theoriginalstove/dsqlsea/internal/config"
	"github.com/theoriginalstove/dsqlsea/internal/debug"
	"github.com/theoriginalstove/dsqlsea/internal/metadata"
	"github.com/theoriginalstove/dsqlsea/internal/opts"
	"github.com/theoriginalstove/dsqlsea/internal/source"
	"github.com/theoriginalstove/dsqlsea/internal/sql/ast"
	"github.com/theoriginalstove/dsqlsea/internal/sql/astutils"
	"github.com/theoriginalstove/dsqlsea/internal/sql/preprocess"
	"github.com/theoriginalstove/dsqlsea/internal/sql/validate"
	"github.com/theoriginalstove/dsqlsea/internal/sqlcdebug"
)

var debugDumpAST = sqlcdebug.New("dumpast")

func (c *Compiler) parseQuery(stmt ast.Node, pp *preprocess.Result, o opts.Parser) (*Query, error) {
	raw, ok := stmt.(*ast.RawStmt)
	if !ok {
		return nil, errors.New("node is not a statement")
	}

	// The preprocessor already replaced every sqlc.* construct with native SQL
	// and recorded what it replaced.
	pre := pp.Statement(raw.StmtLocation)
	if pre.Err != nil {
		return nil, pre.Err
	}

	// Engines number bind parameters in whatever order they convert the AST.
	// Restore the numbering the preprocessor assigned in source order.
	renumberParams(raw, pre.Numbers)

	ctx := context.Background()

	if debugDumpAST.Value() == "1" {
		debug.Dump(stmt)
	}

	rawSQL, err := source.Pluck(pp.Text, raw.StmtLocation, raw.StmtLen)
	if err != nil {
		return nil, err
	}
	if rawSQL == "" {
		return nil, errors.New("missing semicolon at end of file")
	}

	name, cmd, err := metadata.ParseQueryNameAndType(rawSQL, metadata.CommentSyntax(c.parser.CommentSyntax()))
	if err != nil {
		return nil, err
	}

	if name == "" {
		return nil, nil
	}

	if err := validate.Cmd(raw.Stmt, name, cmd); err != nil {
		return nil, err
	}

	md := metadata.Metadata{
		Name: name,
		Cmd:  cmd,
	}

	// TODO eventually can use this for name and type/cmd parsing too
	cleanedComments, err := source.CleanedComments(rawSQL, c.parser.CommentSyntax())
	if err != nil {
		return nil, err
	}

	md.Params, md.Flags, md.RuleSkiplist, md.DynamicParams, md.DynamicSort, err = metadata.ParseCommentFlags(cleanedComments)
	if err != nil {
		return nil, err
	}
	md.Dynamic = len(md.DynamicParams) > 0 || len(md.DynamicSort) > 0

	var anlys *analysis
	if c.databaseOnlyMode && c.expander != nil {
		// In database-only mode, use the expander for star expansion
		// and rely entirely on the database analyzer for type resolution
		expandedQuery, err := c.expander.Expand(ctx, rawSQL)
		if err != nil {
			return nil, fmt.Errorf("star expansion failed: %w", err)
		}

		// Parse named parameters from the expanded query
		expandedStmts, err := c.parser.Parse(strings.NewReader(expandedQuery))
		if err != nil {
			return nil, fmt.Errorf("parsing expanded query failed: %w", err)
		}
		if len(expandedStmts) == 0 {
			return nil, errors.New("no statements in expanded query")
		}
		expandedRaw := expandedStmts[0].Raw

		// Use the analyzer to get type information from the database
		result, err := c.analyzer.Analyze(ctx, expandedRaw, expandedQuery, c.schema, nil)
		if err != nil {
			return nil, err
		}

		// Convert the analyzer result to the internal analysis format
		var cols []*Column
		for _, col := range result.Columns {
			cols = append(cols, convertColumn(col))
		}
		var params []Parameter
		for _, p := range result.Params {
			params = append(params, Parameter{
				Number: int(p.Number),
				Column: convertColumn(p.Column),
			})
		}

		// Determine the insert table if applicable
		var table *ast.TableName
		if insert, ok := expandedRaw.Stmt.(*ast.InsertStmt); ok {
			table, _ = ParseTableName(insert.Relation)
		}

		anlys = &analysis{
			Table:      table,
			Columns:    cols,
			Parameters: params,
			Query:      expandedQuery,
		}
	} else if c.analyzer != nil {
		inference, _ := c.inferQuery(raw, rawSQL, pre)
		if inference == nil {
			inference = &analysis{}
		}
		if inference.Query == "" {
			inference.Query = rawSQL
		}

		result, err := c.analyzer.Analyze(ctx, raw, inference.Query, c.schema, inference.Named)
		if err != nil {
			return nil, err
		}

		// If the query uses star expansion, verify that it was edited. If not,
		// return an error.
		stars := astutils.Search(raw, func(node ast.Node) bool {
			_, ok := node.(*ast.A_Star)
			return ok
		})
		hasStars := len(stars.Items) > 0
		unchanged := inference.Query == rawSQL
		if unchanged && hasStars {
			return nil, fmt.Errorf("star expansion failed for query")
		}

		// FOOTGUN: combineAnalysis mutates inference
		anlys = combineAnalysis(inference, result)
	} else {
		anlys, err = c.analyzeQuery(raw, rawSQL, pre)
		if err != nil {
			return nil, err
		}
	}

	for i := range anlys.Parameters {
		if c := anlys.Parameters[i].Column; c != nil {
			if _, ok := md.DynamicParams[c.Name]; ok {
				c.IsDynamic = true
			}
		}
	}
	missing := unmatchedDynamic(anlys.Parameters, md)
	if len(missing) > 0 {
		return nil, fmt.Errorf("query %q: @dynamic names %q, but the query has no parameter with that name", name, missing[0])
	}
	var dynamicWhere *DynamicNode
	var wantTail bool
	havingTerms := 0
	if md.Dynamic {
		switch md.Cmd {
		case metadata.CmdOne, metadata.CmdMany, metadata.CmdExec, metadata.CmdExecRows:
		default:
			return nil, fmt.Errorf("query %q: @dynamic and @dynamic-sort are only supported on :one, :many, :exec, :execrows queries, not %s", name, md.Cmd)
		}

		var where ast.Node
		isSelect := false
		switch n := raw.Stmt.(type) {
		case *ast.SelectStmt:
			isSelect = true
			where = n.WhereClause
			wantTail = hasStaticTail(n)
			if n.HavingClause != nil {
				havingTerms = len(flattenBool(n.HavingClause, ast.BoolExprTypeAnd))
			}
		case *ast.UpdateStmt:
			err := checkDynamicSet(name, n.TargetList, anlys.Parameters, md)
			if err != nil {
				return nil, err
			}
			where = n.WhereClause
			wantTail = hasMutationTail(n.ReturningList, n.LimitCount)
		case *ast.DeleteStmt:
			where = n.WhereClause
			wantTail = hasMutationTail(n.ReturningList, n.LimitCount)
		default:
			return nil, fmt.Errorf("query %q: @dynamic and @dynamic-sort are only supported on SELECT, UPDATE, and DELETE queries", name)
		}
		if !isSelect && len(md.DynamicSort) > 0 {
			return nil, fmt.Errorf("query %q: @dynamic-sort is only supported on SELECT queries", name)
		}
		dynamicWhere, err = buildDynamicTree(where, anlys.Parameters, md)
		if err != nil {
			return nil, err
		}
	}

	expanded := anlys.Query

	// If the query string was edited, make sure the syntax is valid
	if expanded != rawSQL {
		if _, err := c.parser.Parse(strings.NewReader(expanded)); err != nil {
			return nil, fmt.Errorf("edited query syntax is invalid: %w", err)
		}
	}

	trimmed, comments, err := source.StripComments(expanded)
	if err != nil {
		return nil, err
	}

	md.Comments = comments

	dollar := c.conf.Engine == config.EnginePostgreSQL
	codegenSQL, err := buildDynamicCodegenSQL(trimmed, anlys.Parameters, md, dollar, havingTerms)
	if err != nil {
		return nil, err
	}

	if wantTail && codegenSQL.Base != "" && codegenSQL.TailPre == "" && codegenSQL.TailPost == "" &&
		len(codegenSQL.TailParts) == 0 && len(codegenSQL.HavingParts) == 0 {
		return nil, fmt.Errorf("dynamic query %q: could not keep the clauses after WHERE", name)
	}

	return &Query{
		RawStmt:    raw,
		Metadata:   md,
		Params:     anlys.Parameters,
		Columns:    anlys.Columns,
		SQL:        trimmed,
		CodegenSQL: codegenSQL.Base,
		DynamicParts: DynamicQueryParts{
			TailPre:            codegenSQL.TailPre,
			TailPost:           codegenSQL.TailPost,
			TailParts:          codegenSQL.TailParts,
			HavingParts:        codegenSQL.HavingParts,
			Where:              dynamicWhere,
			WhereStatic:        codegenSQL.WhereStatic,
			UnfilteredMutation: unfilteredMutation(raw.Stmt, dynamicWhere, codegenSQL.WhereStatic),
		},
		InsertIntoTable: anlys.Table,
	}, nil
}

// renumberParams applies the parameter numbers the preprocessor assigned,
// matching each node by the location of its placeholder in the query text.
func renumberParams(raw *ast.RawStmt, numbers map[int]int) {
	if len(numbers) == 0 {
		return
	}
	astutils.Walk(astutils.VisitorFunc(func(node ast.Node) {
		ref, ok := node.(*ast.ParamRef)
		if !ok {
			return
		}
		if n, ok := numbers[ref.Location]; ok {
			ref.Number = n
		}
	}), raw)
}

func rangeVars(root ast.Node) []*ast.RangeVar {
	var vars []*ast.RangeVar
	find := astutils.VisitorFunc(func(node ast.Node) {
		switch n := node.(type) {
		case *ast.RangeVar:
			vars = append(vars, n)
		}
	})
	astutils.Walk(find, root)
	return vars
}

func uniqueParamRefs(in []paramRef, dollar bool) []paramRef {
	m := make(map[int]bool, len(in))
	o := make([]paramRef, 0, len(in))
	for _, v := range in {
		if !m[v.ref.Number] {
			m[v.ref.Number] = true
			if v.ref.Number != 0 {
				o = append(o, v)
			}
		}
	}
	if !dollar {
		start := 1
		for _, v := range in {
			if v.ref.Number == 0 {
				for m[start] {
					start++
				}
				v.ref.Number = start
				o = append(o, v)
			}
		}
	}
	return o
}
