package compiler

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/theoriginalstove/dsqlsea/internal/metadata"
	"github.com/theoriginalstove/dsqlsea/internal/sql/ast"
)

func TestNormalizeDynamicOperator(t *testing.T) {
	tests := []struct {
		op     string
		want   string
		wantOK bool
	}{
		{"=", "=", true},
		{"<", "<", true},
		{">", ">", true},
		{"<=", "<=", true},
		{">=", ">=", true},
		{"<>", "<>", true},
		// Postgres canonicalizes != to <>, accepted defensively
		{"!=", "<>", true},
		// LIKE-family operator spellings normalize to keywords
		{"~~", "LIKE", true},
		{"!~~", "NOT LIKE", true},
		{"~~*", "ILIKE", true},
		{"!~~*", "NOT ILIKE", true},
		// unsupported / unknown tokens
		{"@", "", false},
		{"||", "", false},
		{"", "", false},
		{"@@", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			got, ok := normalizeDynamicOperator(tt.op)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("normalizeDynamicOperator(%q) = (%q, %v), want (%q, %v)",
					tt.op, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// opExpr builds an A_Expr of kind OP with the given operator token, e.g. ">=".
func opExpr(op string) *ast.A_Expr {
	return &ast.A_Expr{
		Kind: ast.A_Expr_Kind_OP,
		Name: &ast.List{Items: []ast.Node{&ast.String{Str: op}}},
	}
}

func TestDynamicOperator(t *testing.T) {
	tests := []struct {
		name   string
		expr   *ast.A_Expr
		want   string
		wantOK bool
	}{
		// LIKE / ILIKE / DISTINCT come from the Kind, not the operator token
		{"like from kind", &ast.A_Expr{Kind: ast.A_Expr_Kind_LIKE}, "LIKE", true},
		{"ilike from kind", &ast.A_Expr{Kind: ast.A_Expr_Kind_ILIKE}, "ILIKE", true},
		{"is distinct from", &ast.A_Expr{Kind: ast.A_Expr_Kind_DISTINCT}, "IS DISTINCT FROM", true},
		{"is not distinct from", &ast.A_Expr{Kind: ast.A_Expr_Kind_NOT_DISTINCT}, "IS NOT DISTINCT FROM", true},
		// standard operators flow through the token map
		{"eq from op token", opExpr("="), "=", true},
		{"gte from op token", opExpr(">="), ">=", true},
		{"tilde like from op token", opExpr("~~"), "LIKE", true},
		{"unknown op token", opExpr("&&"), "", false},
		{"op token with unset kind (sqlite/mysql)", &ast.A_Expr{Name: &ast.List{Items: []ast.Node{&ast.String{Str: "="}}}}, "=", true},
		// kinds we don't emit as a simple binary predicate
		{"between unsupported", &ast.A_Expr{Kind: ast.A_Expr_Kind_BETWEEN}, "", false},
		{"in unsupported (handled via slice)", &ast.A_Expr{Kind: ast.A_Expr_Kind_IN}, "", false},
		{"nil expr", nil, "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := dynamicOperator(tt.expr)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("dynamicOperator(%s) = (%q, %v), want (%q, %v)",
					tt.name, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func param(number int, name string) Parameter {
	return Parameter{Number: number, Column: &Column{Name: name}}
}

func dyn(names ...string) metadata.Metadata {
	dp := make(map[string]string, len(names))
	for _, n := range names {
		dp[n] = ""
	}
	return metadata.Metadata{Dynamic: true, DynamicParams: dp}
}

func TestBuildDynamicCodegenSQL(t *testing.T) {
	tests := []struct {
		name         string
		sql          string
		params       []Parameter
		md           metadata.Metadata
		questionMark bool // ? placeholders (MySQL/SQLite) instead of $N
		want         string
		wantPre      string
		wantPost     string
		wantParts    []DynamicTailPart
		wantHaving   []DynamicTailPart
		havingTerms  int // top-level AND terms the parser found in HAVING
		wantErr      bool
	}{
		{
			name: "mixed static and dynamic suffix",
			sql: "SELECT id, name, age, created_at FROM records\n" +
				"WHERE tenant_id = $1\n" +
				"  AND name = $2\n" +
				"  AND age > $3",
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "age")},
			md: metadata.Metadata{
				Dynamic:       true,
				DynamicParams: map[string]string{"name": "eq", "age": "gt"},
			},
			want: "SELECT id, name, age, created_at FROM records\n" +
				"WHERE tenant_id = $1",
		},
		{
			name: "entirely dynamic where clause",
			sql: "SELECT id, name, age FROM records\n" +
				"WHERE name = $1\n" +
				"  AND age > $2",
			params: []Parameter{param(1, "name"), param(2, "age")},
			md: metadata.Metadata{
				Dynamic:       true,
				DynamicParams: map[string]string{"name": "eq", "age": "gt"},
			},
			want: "SELECT id, name, age FROM records",
		},
		{
			name:   "not a dynamic query returns empty",
			sql:    "SELECT id FROM records WHERE tenant_id = $1",
			params: []Parameter{param(1, "tenant_id")},
			md:     metadata.Metadata{},
			want:   "",
		},
		{
			name: "dynamic OR group suffix",
			sql: "SELECT id, name, email FROM records\n" +
				"WHERE tenant_id = $1\n" +
				"  AND (name = $2 OR email = $3)",
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "email")},
			md: metadata.Metadata{
				Dynamic:       true,
				DynamicParams: map[string]string{"name": "", "email": ""},
			},
			want: "SELECT id, name, email FROM records\n" +
				"WHERE tenant_id = $1",
		},
		{
			name: "dynamic OR group then leaf",
			sql: "SELECT id, name, email, age FROM records\n" +
				"WHERE tenant_id = $1\n" +
				"  AND (name = $2 OR email = $3)\n" +
				"  AND age >= $4",
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "email"), param(4, "age")},
			md: metadata.Metadata{
				Dynamic:       true,
				DynamicParams: map[string]string{"name": "", "email": "", "age": ""},
			},
			want: "SELECT id, name, email, age FROM records\n" +
				"WHERE tenant_id = $1",
		},
		{
			name: "dynamic NOT group suffix",
			sql: "SELECT id, name, age FROM records\n" +
				"WHERE tenant_id = $1\n" +
				"  AND NOT (name = $2 AND age > $3)",
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "age")},
			md: metadata.Metadata{
				Dynamic:       true,
				DynamicParams: map[string]string{"name": "", "age": ""},
			},
			want: "SELECT id, name, age FROM records\n" +
				"WHERE tenant_id = $1",
		},
		{
			name: "entirely dynamic OR group",
			sql: "SELECT id, name, email FROM records\n" +
				"WHERE (name = $1 OR email = $2)",
			params: []Parameter{param(1, "name"), param(2, "email")},
			md: metadata.Metadata{
				Dynamic:       true,
				DynamicParams: map[string]string{"name": "", "email": ""},
			},
			want: "SELECT id, name, email FROM records",
		},
		{
			name: "dynamic param before static param is an error",
			sql: "SELECT id FROM records\n" +
				"WHERE name = $1\n" +
				"  AND tenant_id = $2",
			params: []Parameter{param(1, "name"), param(2, "tenant_id")},
			md: metadata.Metadata{
				Dynamic:       true,
				DynamicParams: map[string]string{"name": "eq"},
			},
			wantErr: true,
		},
		{
			name: "mixed static and dynamic suffix question marks",
			sql: "SELECT id, name, age FROM records\n" +
				"WHERE tenant_id = ?\n" +
				"  AND name = ?\n" +
				"  AND age > ?",
			params:       []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "age")},
			md:           metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"name": "eq", "age": "gt"}},
			questionMark: true,
			want: "SELECT id, name, age FROM records\n" +
				"WHERE tenant_id = ?",
		},
		{
			name: "dynamic OR group suffix question marks",
			sql: "SELECT id, name, status FROM records\n" +
				"WHERE tenant_id = ?\n" +
				"  AND (name = ? OR status = ?)",
			params:       []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "status")},
			md:           metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"name": "", "status": ""}},
			questionMark: true,
			want: "SELECT id, name, status FROM records\n" +
				"WHERE tenant_id = ?",
		},
		{
			name: "dynamic NOT group suffix question marks",
			sql: "SELECT id, name, status FROM records\n" +
				"WHERE tenant_id = ?\n" +
				"  AND NOT (name = ? OR status = ?)",
			params:       []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "status")},
			md:           metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"name": "", "status": ""}},
			questionMark: true,
			want: "SELECT id, name, status FROM records\n" +
				"WHERE tenant_id = ?",
		},
		{
			name: "IN slice suffix question marks",
			sql: "SELECT id, name FROM records\n" +
				"WHERE tenant_id = ?\n" +
				"  AND id IN (?)",
			params:       []Parameter{param(1, "tenant_id"), param(2, "ids")},
			md:           metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"ids": ""}},
			questionMark: true,
			want: "SELECT id, name FROM records\n" +
				"WHERE tenant_id = ?",
		},
		{
			name: "static ORDER BY and LIMIT after dynamic predicate",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"ORDER BY at desc, id desc LIMIT 50",
			params: []Parameter{param(1, "org"), param(2, "kind")},
			md: metadata.Metadata{
				Dynamic: true,
				DynamicParams: map[string]string{
					"kind": "eq",
				},
			},
			want:     "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantPost: "ORDER BY at desc, id desc LIMIT 50",
		},
		{
			name: "static ORDER BY only",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"ORDER BY at DESC",
			params:   []Parameter{param(1, "org"), param(2, "kind")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:     "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantPost: "ORDER BY at DESC",
		},
		{
			name: "static LIMIT only",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"LIMIT 50",
			params:   []Parameter{param(1, "org"), param(2, "kind")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:     "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantPost: "LIMIT 50",
		},
		{
			name: "lowercase tail keywords on separate lines",
			sql: "select id, at from ev\n" +
				"where org_id = $1 and kind = $2\n" +
				"order by at desc\n" +
				"limit 50 offset 10",
			params:   []Parameter{param(1, "org"), param(2, "kind")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:     "select id, at from ev\nwhere org_id = $1",
			wantPost: "order by at desc\nlimit 50 offset 10",
		},
		{
			name: "GROUP BY goes before the run-time ORDER BY, LIMIT after",
			sql: "SELECT kind, count(*) AS n FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY kind\n" +
				"LIMIT 50",
			params:   []Parameter{param(1, "org"), param(2, "kind")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:     "SELECT kind, count(*) AS n FROM ev\nWHERE org_id = $1",
			wantPre:  "GROUP BY kind",
			wantPost: "LIMIT 50",
		},
		{
			name: "GROUP BY and HAVING with nothing after",
			sql: "SELECT kind, count(*) AS n FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY kind\n" +
				"HAVING count(*) > 10",
			params:  []Parameter{param(1, "org"), param(2, "kind")},
			md:      metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:    "SELECT kind, count(*) AS n FROM ev\nWHERE org_id = $1",
			wantPre: "GROUP BY kind\nHAVING count(*) > 10",
		},
		{
			name: "full tail: ORDER BY inside a WINDOW definition is not the cut",
			sql: "SELECT kind, count(*) AS n, rank() OVER w AS r FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY kind\n" +
				"HAVING count(*) > 10\n" +
				"WINDOW w AS (ORDER BY count(*) DESC)\n" +
				"ORDER BY n DESC\n" +
				"LIMIT 50",
			params: []Parameter{param(1, "org"), param(2, "kind")},
			md:     metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:   "SELECT kind, count(*) AS n, rank() OVER w AS r FROM ev\nWHERE org_id = $1",
			wantPre: "GROUP BY kind\n" +
				"HAVING count(*) > 10\n" +
				"WINDOW w AS (ORDER BY count(*) DESC)",
			wantPost: "ORDER BY n DESC\nLIMIT 50",
		},
		{
			name: "tail keywords inside a subquery are not the cut",
			sql: "SELECT kind, count(*) AS n FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY kind\n" +
				"HAVING count(*) > (SELECT 1 ORDER BY 1 LIMIT 1)\n" +
				"LIMIT 50",
			params:   []Parameter{param(1, "org"), param(2, "kind")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:     "SELECT kind, count(*) AS n FROM ev\nWHERE org_id = $1",
			wantPre:  "GROUP BY kind\nHAVING count(*) > (SELECT 1 ORDER BY 1 LIMIT 1)",
			wantPost: "LIMIT 50",
		},
		{
			name: "tail keywords inside a string literal are not the cut",
			sql: "SELECT kind, count(*) AS n FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY kind\n" +
				"HAVING max(outcome) <> 'order by it''s limit'\n" +
				"LIMIT 50",
			params:   []Parameter{param(1, "org"), param(2, "kind")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:     "SELECT kind, count(*) AS n FROM ev\nWHERE org_id = $1",
			wantPre:  "GROUP BY kind\nHAVING max(outcome) <> 'order by it''s limit'",
			wantPost: "LIMIT 50",
		},
		{
			name: "a tail keyword must be a whole word",
			sql: "SELECT forum, count(*) AS n FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY forum, limit_at, offset_id\n" +
				"LIMIT 50",
			params:   []Parameter{param(1, "org"), param(2, "kind")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:     "SELECT forum, count(*) AS n FROM ev\nWHERE org_id = $1",
			wantPre:  "GROUP BY forum, limit_at, offset_id",
			wantPost: "LIMIT 50",
		},
		{
			name: "entirely dynamic where clause keeps its tail",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE kind = $1\n" +
				"ORDER BY at DESC LIMIT 50",
			params:   []Parameter{param(1, "kind")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:     "SELECT id, at FROM ev",
			wantPost: "ORDER BY at DESC LIMIT 50",
		},
		{
			name: "tail after a dynamic NOT group",
			sql: "SELECT id, name, status FROM records\n" +
				"WHERE tenant_id = $1\n" +
				"  AND NOT (name = $2 OR status = $3)\n" +
				"ORDER BY id LIMIT 10",
			params:   []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "status")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"name": "", "status": ""}},
			want:     "SELECT id, name, status FROM records\nWHERE tenant_id = $1",
			wantPost: "ORDER BY id LIMIT 10",
		},
		{
			name: "tail after an IN slice, question marks",
			sql: "SELECT id, name FROM records\n" +
				"WHERE tenant_id = ?\n" +
				"  AND id IN (?)\n" +
				"ORDER BY id LIMIT 10 FOR UPDATE",
			params:       []Parameter{param(1, "tenant_id"), param(2, "ids")},
			md:           metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"ids": ""}},
			questionMark: true,
			want:         "SELECT id, name FROM records\nWHERE tenant_id = ?",
			wantPost:     "ORDER BY id LIMIT 10 FOR UPDATE",
		},
		{
			name: "dynamic sort with a static LIMIT is allowed",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"LIMIT 50",
			params: []Parameter{param(1, "org"), param(2, "kind")},
			md: metadata.Metadata{
				Dynamic:       true,
				DynamicParams: map[string]string{"kind": ""},
				DynamicSort:   []string{"at", "id"},
			},
			want:     "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantPost: "LIMIT 50",
		},
		{
			name: "dynamic sort with a static ORDER BY is rejected",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"ORDER BY at DESC LIMIT 50",
			params: []Parameter{param(1, "org"), param(2, "kind")},
			md: metadata.Metadata{
				Dynamic:       true,
				DynamicParams: map[string]string{"kind": ""},
				DynamicSort:   []string{"at", "id"},
			},
			wantErr: true,
		},
		{
			name: "required LIMIT parameter becomes a tail part",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"ORDER BY at DESC LIMIT $3",
			params:    []Parameter{param(1, "org"), param(2, "kind"), param(3, "n")},
			md:        metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:      "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantPost:  "ORDER BY at DESC",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Number: 3}},
		},
		{
			name: "sort only: static LIMIT goes after the run-time ORDER BY",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1\n" +
				"LIMIT 50",
			params:   []Parameter{param(1, "org")},
			md:       metadata.Metadata{Dynamic: true, DynamicSort: []string{"at"}},
			want:     "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantPost: "LIMIT 50",
		},
		{
			name: "sort only: no tail keeps the whole query as the base",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1",
			params: []Parameter{param(1, "org")},
			md:     metadata.Metadata{Dynamic: true, DynamicSort: []string{"at"}},
			want:   "SELECT id, at FROM ev\nWHERE org_id = $1",
		},
		{
			name: "sort only: static ORDER BY is rejected",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1\n" +
				"ORDER BY at DESC",
			params:  []Parameter{param(1, "org")},
			md:      metadata.Metadata{Dynamic: true, DynamicSort: []string{"at"}},
			wantErr: true,
		},
		{
			name: "sort only: ORDER BY inside OVER in the select list is not the cut",
			sql: "SELECT id, rank() OVER (ORDER BY at) AS r FROM ev\n" +
				"WHERE org_id = $1\n" +
				"LIMIT 50",
			params:   []Parameter{param(1, "org")},
			md:       metadata.Metadata{Dynamic: true, DynamicSort: []string{"at"}},
			want:     "SELECT id, rank() OVER (ORDER BY at) AS r FROM ev\nWHERE org_id = $1",
			wantPost: "LIMIT 50",
		},
		{
			// GROUP without BY is not the GROUP BY clause.
			name: "sort only: WITHIN GROUP in the select list is not the cut",
			sql: "SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY at) AS p FROM ev\n" +
				"WHERE org_id = $1\n" +
				"LIMIT 50",
			params:   []Parameter{param(1, "org")},
			md:       metadata.Metadata{Dynamic: true, DynamicSort: []string{"at"}},
			want:     "SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY at) AS p FROM ev\nWHERE org_id = $1",
			wantPost: "LIMIT 50",
		},
		{
			name: "sort only: quoted identifiers named like tail keywords are not the cut",
			sql: "SELECT id, \"limit\", \"offset\" FROM ev\n" +
				"WHERE org_id = $1\n" +
				"LIMIT 50",
			params:   []Parameter{param(1, "org")},
			md:       metadata.Metadata{Dynamic: true, DynamicSort: []string{"at"}},
			want:     "SELECT id, \"limit\", \"offset\" FROM ev\nWHERE org_id = $1",
			wantPost: "LIMIT 50",
		},
		{
			name: "ORDER and BY on separate lines",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"ORDER\n" +
				"  BY at DESC LIMIT 10",
			params:   []Parameter{param(1, "org"), param(2, "kind")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:     "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantPost: "ORDER\n  BY at DESC LIMIT 10",
		},
		{
			// Placeholder numbers do not follow text order: the compiler
			// numbers OFFSET before LIMIT.
			name: "tail parts: LIMIT and OFFSET keep text order, not number order",
			sql: "select id, at from ev\n" +
				"where org_id = $1 and kind = $2\n" +
				"order by at desc\n" +
				"limit $4 offset $3",
			params:   []Parameter{param(1, "org"), param(2, "kind"), param(3, "off"), param(4, "n")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:     "select id, at from ev\nwhere org_id = $1",
			wantPost: "order by at desc",
			wantParts: []DynamicTailPart{
				{Prefix: "limit ", Number: 4},
				{Prefix: "offset ", Number: 3},
			},
		},
		{
			name: "tail parts: @dynamic LIMIT is optional",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"ORDER BY at DESC LIMIT $3",
			params:    []Parameter{param(1, "org"), param(2, "kind"), param(3, "n")},
			md:        metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": "", "n": ""}},
			want:      "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantPost:  "ORDER BY at DESC",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Number: 3, Optional: true}},
		},
		{
			name: "tail parts: @dynamic LIMIT with a required OFFSET",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"LIMIT $4 OFFSET $3",
			params: []Parameter{param(1, "org"), param(2, "kind"), param(3, "off"), param(4, "n")},
			md:     metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": "", "n": ""}},
			want:   "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantParts: []DynamicTailPart{
				{Prefix: "LIMIT ", Number: 4, Optional: true},
				{Prefix: "OFFSET ", Number: 3},
			},
		},
		{
			name: "tail parts: the LIMIT is the only dynamic parameter",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1\n" +
				"LIMIT $2",
			params:    []Parameter{param(1, "org"), param(2, "n")},
			md:        metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"n": ""}},
			want:      "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Number: 2, Optional: true}},
		},
		{
			name:      "tail parts: @dynamic LIMIT with no WHERE at all",
			sql:       "SELECT id, at FROM ev LIMIT $1",
			params:    []Parameter{param(1, "n")},
			md:        metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"n": ""}},
			want:      "SELECT id, at FROM ev",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Number: 1, Optional: true}},
		},
		{
			// The required LIMIT has a higher number than the dynamic
			// parameter; only statics before the tail must come first.
			name: "tail parts: entirely dynamic where clause with a required LIMIT",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE kind = $1\n" +
				"ORDER BY at DESC LIMIT $2",
			params:    []Parameter{param(1, "kind"), param(2, "n")},
			md:        metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:      "SELECT id, at FROM ev",
			wantPost:  "ORDER BY at DESC",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Number: 2}},
		},
		{
			name: "tail parts: GROUP BY stays in the pre tail",
			sql: "SELECT kind, count(*) FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY kind\n" +
				"LIMIT $3",
			params:    []Parameter{param(1, "org"), param(2, "kind"), param(3, "n")},
			md:        metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:      "SELECT kind, count(*) FROM ev\nWHERE org_id = $1",
			wantPre:   "GROUP BY kind",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Number: 3}},
		},
		{
			// A clause after a parameterised one has to stay behind it, so
			// it becomes a part with no parameter.
			name: "tail parts: FOR UPDATE after a LIMIT parameter",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"ORDER BY at DESC LIMIT $3 FOR UPDATE",
			params:   []Parameter{param(1, "org"), param(2, "kind"), param(3, "n")},
			md:       metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:     "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantPost: "ORDER BY at DESC",
			wantParts: []DynamicTailPart{
				{Prefix: "LIMIT ", Number: 3},
				{Prefix: "FOR UPDATE"},
			},
		},
		{
			name: "tail parts: text after the placeholder is the suffix",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"LIMIT $3::int",
			params:    []Parameter{param(1, "org"), param(2, "kind"), param(3, "n")},
			md:        metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:      "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Suffix: "::int", Number: 3}},
		},
		{
			name: "tail parts: sort only with a required LIMIT",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1\n" +
				"LIMIT $2",
			params:    []Parameter{param(1, "org"), param(2, "n")},
			md:        metadata.Metadata{Dynamic: true, DynamicSort: []string{"at"}},
			want:      "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Number: 2}},
		},
		{
			name: "tail parts: question marks are numbered by position",
			sql: "SELECT id, name FROM records\n" +
				"WHERE tenant_id = ? AND kind = ?\n" +
				"ORDER BY id LIMIT ? OFFSET ?",
			params: []Parameter{
				param(1, "tenant"), param(2, "kind"), param(3, "n"), param(4, "off"),
			},
			md:           metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": "", "off": ""}},
			questionMark: true,
			want:         "SELECT id, name FROM records\nWHERE tenant_id = ?",
			wantPost:     "ORDER BY id",
			wantParts: []DynamicTailPart{
				{Prefix: "LIMIT ", Number: 3},
				{Prefix: "OFFSET ", Number: 4, Optional: true},
			},
		},
		{
			// MySQL and SQLite have no OFFSET without LIMIT, so leaving the
			// limit unset would produce invalid SQL.
			name: "tail parts: @dynamic LIMIT before an OFFSET is rejected with question marks",
			sql: "SELECT id, name FROM records\n" +
				"WHERE tenant_id = ? AND kind = ?\n" +
				"ORDER BY id LIMIT ? OFFSET ?",
			params: []Parameter{
				param(1, "tenant"), param(2, "kind"), param(3, "n"), param(4, "off"),
			},
			md:           metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": "", "n": ""}},
			questionMark: true,
			wantErr:      true,
		},
		{
			// The required HAVING parameter has a higher number than the
			// dynamic one; only statics in WHERE must come first.
			name: "having: a required parameter becomes a having part",
			sql: "SELECT kind, count(*) FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY kind HAVING count(*) > $3",
			params:      []Parameter{param(1, "org"), param(2, "kind"), param(3, "min")},
			md:          metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			havingTerms: 1,
			want:        "SELECT kind, count(*) FROM ev\nWHERE org_id = $1",
			wantPre:     "GROUP BY kind",
			wantHaving:  []DynamicTailPart{{Prefix: "count(*) > ", Number: 3}},
		},
		{
			name: "tail parts: a parameter in ORDER BY is rejected",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"ORDER BY $3 LIMIT 10",
			params:  []Parameter{param(1, "org"), param(2, "kind"), param(3, "col")},
			md:      metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			wantErr: true,
		},
		{
			name: "tail parts: a parameter in FETCH FIRST is rejected",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"FETCH FIRST $3 ROWS ONLY",
			params:  []Parameter{param(1, "org"), param(2, "kind"), param(3, "n")},
			md:      metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			wantErr: true,
		},
		{
			name: "tail parts: two parameters in one clause are rejected",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"LIMIT $3 + $4",
			params:  []Parameter{param(1, "org"), param(2, "kind"), param(3, "a"), param(4, "b")},
			md:      metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			wantErr: true,
		},
		{
			name: "tail parts: MySQL LIMIT offset, count is rejected",
			sql: "SELECT id, name FROM records\n" +
				"WHERE tenant_id = ? AND kind = ?\n" +
				"LIMIT ?, ?",
			params: []Parameter{
				param(1, "tenant"), param(2, "kind"), param(3, "off"), param(4, "n"),
			},
			md:           metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			questionMark: true,
			wantErr:      true,
		},
		{
			// Hand-numbered placeholders: the tail parameter has the lowest
			// number, so the static left in the base is renumbered from 1. A
			// part keeps the parameter's own number.
			name: "tail parts: a tail parameter numbered before a WHERE static",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $2 AND kind = $3\n" +
				"LIMIT $1",
			params:    []Parameter{param(1, "n"), param(2, "org"), param(3, "kind")},
			md:        metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			want:      "SELECT id, at FROM ev\nWHERE org_id = $1",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Number: 1}},
		},
		{
			name: "having: @dynamic parameter next to a dynamic WHERE",
			sql: "SELECT kind, count(*) AS n FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY kind\n" +
				"HAVING count(*) > $3",
			params:      []Parameter{param(1, "org"), param(2, "kind"), param(3, "minn")},
			md:          metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": "", "minn": ""}},
			havingTerms: 1,
			want:        "SELECT kind, count(*) AS n FROM ev\nWHERE org_id = $1",
			wantPre:     "GROUP BY kind",
			wantHaving:  []DynamicTailPart{{Prefix: "count(*) > ", Number: 3, Optional: true}},
		},
		{
			name: "having: the only dynamic parameter is in HAVING",
			sql: "SELECT kind, count(*) AS n FROM ev\n" +
				"WHERE org_id = $1\n" +
				"GROUP BY kind\n" +
				"HAVING count(*) > $2",
			params:      []Parameter{param(1, "org"), param(2, "minn")},
			md:          metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"minn": ""}},
			havingTerms: 1,
			want:        "SELECT kind, count(*) AS n FROM ev\nWHERE org_id = $1",
			wantPre:     "GROUP BY kind",
			wantHaving:  []DynamicTailPart{{Prefix: "count(*) > ", Number: 2, Optional: true}},
		},
		{
			name:        "having: no WHERE at all",
			sql:         "SELECT kind, count(*) AS n FROM ev GROUP BY kind HAVING count(*) > $1",
			params:      []Parameter{param(1, "minn")},
			md:          metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"minn": ""}},
			havingTerms: 1,
			want:        "SELECT kind, count(*) AS n FROM ev",
			wantPre:     "GROUP BY kind",
			wantHaving:  []DynamicTailPart{{Prefix: "count(*) > ", Number: 1, Optional: true}},
		},
		{
			name: "having: entirely dynamic WHERE and a dynamic HAVING",
			sql: "SELECT kind, count(*) AS n FROM ev\n" +
				"WHERE kind = $1\n" +
				"GROUP BY kind\n" +
				"HAVING count(*) > $2",
			params:      []Parameter{param(1, "kind"), param(2, "minn")},
			md:          metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": "", "minn": ""}},
			havingTerms: 1,
			want:        "SELECT kind, count(*) AS n FROM ev",
			wantPre:     "GROUP BY kind",
			wantHaving:  []DynamicTailPart{{Prefix: "count(*) > ", Number: 2, Optional: true}},
		},
		{
			name: "having: followed by a static ORDER BY and LIMIT / OFFSET parameters",
			sql: "SELECT kind, count(*) AS n FROM ev\n" +
				"WHERE org_id = $1\n" +
				"GROUP BY kind\n" +
				"HAVING count(*) > $2\n" +
				"ORDER BY n DESC\n" +
				"LIMIT $3 OFFSET $4",
			params:      []Parameter{param(1, "org"), param(2, "minn"), param(3, "n"), param(4, "off")},
			md:          metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"minn": "", "off": ""}},
			havingTerms: 1,
			want:        "SELECT kind, count(*) AS n FROM ev\nWHERE org_id = $1",
			wantPre:     "GROUP BY kind",
			wantPost:    "ORDER BY n DESC",
			wantParts: []DynamicTailPart{
				{Prefix: "LIMIT ", Number: 3},
				{Prefix: "OFFSET ", Number: 4, Optional: true},
			},
			wantHaving: []DynamicTailPart{{Prefix: "count(*) > ", Number: 2, Optional: true}},
		},
		{
			// With ? the LIMIT parameter is the fourth placeholder: the one in
			// HAVING has to be counted before it.
			name: "having: question marks, with a LIMIT parameter after it",
			sql: "SELECT kind, count(*) AS n FROM ev " +
				"WHERE org_id = ? AND kind = ? " +
				"GROUP BY kind HAVING count(*) > ? LIMIT ?",
			params:       []Parameter{param(1, "org"), param(2, "kind"), param(3, "minn"), param(4, "n")},
			md:           metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": "", "minn": ""}},
			questionMark: true,
			havingTerms:  1,
			want:         "SELECT kind, count(*) AS n FROM ev WHERE org_id = ?",
			wantPre:      "GROUP BY kind",
			wantParts:    []DynamicTailPart{{Prefix: "LIMIT ", Number: 4}},
			wantHaving:   []DynamicTailPart{{Prefix: "count(*) > ", Number: 3, Optional: true}},
		},
		{
			// No parameter in HAVING: the clause stays in the static tail and
			// the term count is not looked at.
			name: "having: without a parameter it stays in the pre tail",
			sql: "SELECT kind, count(*) AS n FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY kind\n" +
				"HAVING count(*) BETWEEN 1 AND 5",
			params:      []Parameter{param(1, "org"), param(2, "kind")},
			md:          metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			havingTerms: 1,
			want:        "SELECT kind, count(*) AS n FROM ev\nWHERE org_id = $1",
			wantPre:     "GROUP BY kind\nHAVING count(*) BETWEEN 1 AND 5",
		},
		{
			name: "having: a parameter in GROUP BY is rejected",
			sql: "SELECT count(*) AS n FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY date_trunc($3, at)",
			params:  []Parameter{param(1, "org"), param(2, "kind"), param(3, "unit")},
			md:      metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			wantErr: true,
		},
		{
			name: "having: one parameter in both WHERE and HAVING is rejected",
			sql: "SELECT kind, count(*) AS n FROM ev\n" +
				"WHERE org_id = $1 AND kind = $2\n" +
				"GROUP BY kind\n" +
				"HAVING count(*) > $1",
			params:      []Parameter{param(1, "org"), param(2, "kind")},
			md:          metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"kind": ""}},
			havingTerms: 1,
			wantErr:     true,
		},
		{
			// The parser sees one term, the text has two ANDs' worth.
			name: "having: BETWEEN with parameters is rejected",
			sql: "SELECT kind, count(*) AS n FROM ev\n" +
				"WHERE org_id = $1\n" +
				"GROUP BY kind\n" +
				"HAVING count(*) BETWEEN $2 AND $3",
			params:      []Parameter{param(1, "org"), param(2, "lo"), param(3, "hi")},
			md:          metadata.Metadata{Dynamic: true, DynamicParams: map[string]string{"lo": "", "hi": ""}},
			havingTerms: 1,
			wantErr:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildDynamicCodegenSQL(tt.sql, tt.params, tt.md, !tt.questionMark, tt.havingTerms)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got none (result %+v)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Base != tt.want || got.TailPre != tt.wantPre || got.TailPost != tt.wantPost {
				t.Fatalf("buildDynamicCodegenSQL mismatch\n got: %+v\nwant: base %q pre %q post %q", got, tt.want, tt.wantPre, tt.wantPost)
			}
			if diff := cmp.Diff(tt.wantParts, got.TailParts); diff != "" {
				t.Errorf("tail parts mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantHaving, got.HavingParts); diff != "" {
				t.Errorf("having parts mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestBuildDynamicCodegenSQLWhereStatic(t *testing.T) {
	tests := []struct {
		name         string
		sql          string
		params       []Parameter
		md           metadata.Metadata
		questionMark bool
		want         string
		wantStatic   bool
	}{
		{
			name: "static parameter before the dynamic condition",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1\n" +
				"  AND kind = $2",
			params: []Parameter{param(1, "org"), param(2, "kind")},
			md:     dyn("kind"),
			want: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1",
			wantStatic: true,
		},
		{
			name: "entirely dynamic where",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE kind = $1\n" +
				"  AND outcome = $2",
			params:     []Parameter{param(1, "kind"), param(2, "outcome")},
			md:         dyn("kind", "outcome"),
			want:       "SELECT id, at FROM ev",
			wantStatic: false,
		},
		{
			name: "parameterless static condition is kept",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE outcome <> 'skipped'\n" +
				"  AND kind = $1",
			params: []Parameter{param(1, "kind")},
			md:     dyn("kind"),
			want: "SELECT id, at FROM ev\n" +
				"WHERE outcome <> 'skipped'",
			wantStatic: true,
		},
		{
			name: "parameterless static condition is kept (question marks)",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE outcome <> 'skipped'\n" +
				"  AND kind = ?",
			params:       []Parameter{param(1, "kind")},
			md:           dyn("kind"),
			questionMark: true,
			want: "SELECT id, at FROM ev\n" +
				"WHERE outcome <> 'skipped'",
			wantStatic: true,
		},
		{
			name: "several parameterless static conditions are kept",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE deleted_at IS NULL\n" +
				"  AND outcome <> 'skipped'\n" +
				"  AND kind = $1\n" +
				"  AND org_id = $2",
			params: []Parameter{param(1, "kind"), param(2, "org")},
			md:     dyn("kind", "org"),
			want: "SELECT id, at FROM ev\n" +
				"WHERE deleted_at IS NULL\n" +
				"  AND outcome <> 'skipped'",
			wantStatic: true,
		},
		{
			name: "static parameter then parameterless static condition",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1\n" +
				"  AND outcome <> 'skipped'\n" +
				"  AND kind = $2",
			params: []Parameter{param(1, "org"), param(2, "kind")},
			md:     dyn("kind"),
			want: "SELECT id, at FROM ev\n" +
				"WHERE org_id = $1\n" +
				"  AND outcome <> 'skipped'",
			wantStatic: true,
		},
		{
			name: "parameterless static condition before a dynamic OR group",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE deleted_at IS NULL\n" +
				"  AND (kind = $1 OR outcome = $2)",
			params: []Parameter{param(1, "kind"), param(2, "outcome")},
			md:     dyn("kind", "outcome"),
			want: "SELECT id, at FROM ev\n" +
				"WHERE deleted_at IS NULL",
			wantStatic: true,
		},
		{
			name: "entirely dynamic OR group",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE (kind = $1 OR outcome = $2)",
			params:     []Parameter{param(1, "kind"), param(2, "outcome")},
			md:         dyn("kind", "outcome"),
			want:       "SELECT id, at FROM ev",
			wantStatic: false,
		},
		{
			// A static parameter exists, but not in the WHERE. This is also the
			// shape of UPDATE ... SET x = $1 WHERE kind = $2.
			name: "select-list parameter with an entirely dynamic where",
			sql: "SELECT id, $1::text AS label FROM ev\n" +
				"WHERE kind = $2",
			params:     []Parameter{param(1, "label"), param(2, "kind")},
			md:         dyn("kind"),
			want:       "SELECT id, $1::text AS label FROM ev",
			wantStatic: false,
		},
		{
			name: "select-list parameter with a parameterless static condition",
			sql: "SELECT id, $1::text AS label FROM ev\n" +
				"WHERE outcome <> 'skipped'\n" +
				"  AND kind = $2",
			params: []Parameter{param(1, "label"), param(2, "kind")},
			md:     dyn("kind"),
			want: "SELECT id, $1::text AS label FROM ev\n" +
				"WHERE outcome <> 'skipped'",
			wantStatic: true,
		},
		{
			// The AND belongs to the subquery, before the outer WHERE.
			name: "an AND before the where does not count",
			sql: "SELECT id, (SELECT count(*) FROM tag WHERE tag.ev_id = ev.id AND tag.hidden = false) AS tags FROM ev\n" +
				"WHERE kind = $1",
			params:     []Parameter{param(1, "kind")},
			md:         dyn("kind"),
			want:       "SELECT id, (SELECT count(*) FROM tag WHERE tag.ev_id = ev.id AND tag.hidden = false) AS tags FROM ev",
			wantStatic: false,
		},
		{
			// The cut is the last AND before the dynamic placeholder, not the
			// one inside BETWEEN.
			name: "static BETWEEN before the dynamic condition",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE at BETWEEN $1 AND $2\n" +
				"  AND kind = $3",
			params: []Parameter{param(1, "lo"), param(2, "hi"), param(3, "kind")},
			md:     dyn("kind"),
			want: "SELECT id, at FROM ev\n" +
				"WHERE at BETWEEN $1 AND $2",
			wantStatic: true,
		},
		{
			name: "parameterless static condition with a tail",
			sql: "SELECT id, at FROM ev\n" +
				"WHERE outcome <> 'skipped'\n" +
				"  AND kind = $1\n" +
				"ORDER BY at DESC",
			params: []Parameter{param(1, "kind")},
			md:     dyn("kind"),
			want: "SELECT id, at FROM ev\n" +
				"WHERE outcome <> 'skipped'",
			wantStatic: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildDynamicCodegenSQL(tt.sql, tt.params, tt.md, !tt.questionMark, 0)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Base != tt.want {
				t.Errorf("base mismatch\n got: %q\nwant: %q", got.Base, tt.want)
			}
			if got.WhereStatic != tt.wantStatic {
				t.Errorf("WhereStatic = %v, want %v", got.WhereStatic, tt.wantStatic)
			}
		})
	}
}

func TestBuildDynamicCodegenSQLMutations(t *testing.T) {
	tests := []struct {
		name         string
		sql          string
		params       []Parameter
		md           metadata.Metadata
		questionMark bool
		want         string
		wantPost     string
		wantParts    []DynamicTailPart
		wantStatic   bool
		wantErr      bool
	}{
		{
			name: "update_set_param_dynamic_where",
			sql: "UPDATE records SET status = $1\n" +
				"WHERE name = $2",
			params: []Parameter{param(1, "status"), param(2, "name")},
			md:     dyn("name"),
			want:   "UPDATE records SET status = $1",
		},
		{
			name: "update_set_param_static_then_dynamic",
			sql: "UPDATE records SET status = $1\n" +
				"WHERE tenant_id = $2\n" +
				"  AND name = $3",
			params: []Parameter{param(1, "status"), param(2, "tenant_id"), param(3, "name")},
			md:     dyn("name"),
			want: "UPDATE records SET status = $1\n" +
				"WHERE tenant_id = $2",
			wantStatic: true,
		},
		{
			// The AND belongs to the SET expression, before the WHERE.
			name: "update_and_inside_set_ignored",
			sql: "UPDATE records SET flagged = (age > 65 AND status = 'open')\n" +
				"WHERE name = $1",
			params: []Parameter{param(1, "name")},
			md:     dyn("name"),
			want:   "UPDATE records SET flagged = (age > 65 AND status = 'open')",
		},
		{
			name: "update_from_join_condition_kept",
			sql: "UPDATE records r SET status = $1 FROM tenants t\n" +
				"WHERE t.id = r.tenant_id\n" +
				"  AND r.name = $2",
			params: []Parameter{param(1, "status"), param(2, "name")},
			md:     dyn("name"),
			want: "UPDATE records r SET status = $1 FROM tenants t\n" +
				"WHERE t.id = r.tenant_id",
			wantStatic: true,
		},
		{
			name: "delete_dynamic_where",
			sql: "DELETE FROM records\n" +
				"WHERE name = $1",
			params: []Parameter{param(1, "name")},
			md:     dyn("name"),
			want:   "DELETE FROM records",
		},
		{
			name: "delete_static_then_dynamic",
			sql: "DELETE FROM records\n" +
				"WHERE tenant_id = $1\n" +
				"  AND name = $2",
			params: []Parameter{param(1, "tenant_id"), param(2, "name")},
			md:     dyn("name"),
			want: "DELETE FROM records\n" +
				"WHERE tenant_id = $1",
			wantStatic: true,
		},
		{
			name: "update_returning_kept",
			sql: "UPDATE records SET status = $1\n" +
				"WHERE tenant_id = $2\n" +
				"  AND name = $3\n" +
				"RETURNING id, status",
			params: []Parameter{param(1, "status"), param(2, "tenant_id"), param(3, "name")},
			md:     dyn("name"),
			want: "UPDATE records SET status = $1\n" +
				"WHERE tenant_id = $2",
			wantPost:   "RETURNING id, status",
			wantStatic: true,
		},
		{
			name: "delete_returning_kept",
			sql: "DELETE FROM records\n" +
				"WHERE name = $1\n" +
				"RETURNING id",
			params:   []Parameter{param(1, "name")},
			md:       dyn("name"),
			want:     "DELETE FROM records",
			wantPost: "RETURNING id",
		},
		{
			// A parameter after the run-time conditions can only be a LIMIT or
			// OFFSET value (or a HAVING term on a SELECT).
			name: "update_param_in_returning_rejected",
			sql: "UPDATE records SET status = $1\n" +
				"WHERE name = $2\n" +
				"RETURNING id, $3::text AS label",
			params:  []Parameter{param(1, "status"), param(2, "name"), param(3, "label")},
			md:      dyn("name"),
			wantErr: true,
		},
		{
			// Optional SET columns are a separate feature (@dynamic-set).
			name: "update_dynamic_param_in_set_rejected",
			sql: "UPDATE records SET status = $1\n" +
				"WHERE tenant_id = $2",
			params:  []Parameter{param(1, "status"), param(2, "tenant_id")},
			md:      dyn("status"),
			wantErr: true,
		},
		{
			name: "mysql_update_order_by_limit_kept",
			sql: "UPDATE records SET status = ?\n" +
				"WHERE tenant_id = ? AND name = ?\n" +
				"ORDER BY id LIMIT 10",
			params:       []Parameter{param(1, "status"), param(2, "tenant_id"), param(3, "name")},
			md:           dyn("name"),
			questionMark: true,
			want: "UPDATE records SET status = ?\n" +
				"WHERE tenant_id = ?",
			wantPost:   "ORDER BY id LIMIT 10",
			wantStatic: true,
		},
		{
			name: "mysql_delete_limit_param_tail_part",
			sql: "DELETE FROM records\n" +
				"WHERE tenant_id = ? AND name = ?\n" +
				"LIMIT ?",
			params:       []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "n")},
			md:           dyn("name"),
			questionMark: true,
			want: "DELETE FROM records\n" +
				"WHERE tenant_id = ?",
			wantParts:  []DynamicTailPart{{Prefix: "LIMIT ", Number: 3}},
			wantStatic: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildDynamicCodegenSQL(tt.sql, tt.params, tt.md, !tt.questionMark, 0)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got none (result %+v)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Base != tt.want {
				t.Errorf("base mismatch\n got: %q\nwant: %q", got.Base, tt.want)
			}
			if got.TailPre != "" {
				t.Errorf("TailPre = %q, want empty", got.TailPre)
			}
			if got.TailPost != tt.wantPost {
				t.Errorf("TailPost = %q, want %q", got.TailPost, tt.wantPost)
			}
			if diff := cmp.Diff(tt.wantParts, got.TailParts); diff != "" {
				t.Errorf("tail parts mismatch (-want +got):\n%s", diff)
			}
			if got.WhereStatic != tt.wantStatic {
				t.Errorf("WhereStatic = %v, want %v", got.WhereStatic, tt.wantStatic)
			}
		})
	}
}

func TestNthQuestionMark(t *testing.T) {
	t.Run("counts unquoted placeholders in order", func(t *testing.T) {
		sql := "a = ? AND b = ? AND c = ?"
		for n, want := range map[int]int{1: 4, 2: 14, 3: 24} {
			if got := nthQuestionMark(sql, n); got != want {
				t.Errorf("nthQuestionMark(_, %d) = %d, want %d", n, got, want)
			}
		}
	})

	t.Run("skips a placeholder inside a string literal", func(t *testing.T) {
		sql := "label = 'huh?' AND name = ?"
		if got, want := nthQuestionMark(sql, 1), strings.LastIndexByte(sql, '?'); got != want {
			t.Fatalf("got %d, want the real param at %d", got, want)
		}
	})

	t.Run("handles an escaped quote inside a literal", func(t *testing.T) {
		sql := "note = 'it''s ok?' AND x = ?"
		if got, want := nthQuestionMark(sql, 1), strings.LastIndexByte(sql, '?'); got != want {
			t.Fatalf("got %d, want the real param at %d", got, want)
		}
	})

	t.Run("returns -1 when there are too few", func(t *testing.T) {
		if got := nthQuestionMark("a = ? AND b = ?", 3); got != -1 {
			t.Fatalf("got %d, want -1", got)
		}
		if got := nthQuestionMark("a = 1", 1); got != -1 {
			t.Fatalf("got %d, want -1", got)
		}
	})
}

func cmpLeaf(col string, paramNum int) *ast.A_Expr {
	return &ast.A_Expr{
		Kind:  ast.A_Expr_Kind_OP,
		Name:  &ast.List{Items: []ast.Node{&ast.String{Str: "="}}},
		Lexpr: &ast.ColumnRef{Name: col},
		Rexpr: &ast.ParamRef{Number: paramNum},
	}
}

// constLeaf is a condition with no parameter: col <> 'x'.
func constLeaf(col string) *ast.A_Expr {
	return &ast.A_Expr{
		Kind:  ast.A_Expr_Kind_OP,
		Name:  &ast.List{Items: []ast.Node{&ast.String{Str: "<>"}}},
		Lexpr: &ast.ColumnRef{Name: col},
		Rexpr: &ast.A_Const{Val: &ast.String{Str: "x"}},
	}
}

func boolExpr(op ast.BoolExprType, args ...ast.Node) *ast.BoolExpr {
	return &ast.BoolExpr{Boolop: op, Args: &ast.List{Items: args}}
}

func leafNode(param string) *DynamicNode {
	return &DynamicNode{Param: param}
}

func groupNode(conn string, kids ...*DynamicNode) *DynamicNode {
	return &DynamicNode{Connector: conn, Children: kids}
}

func dumpNode(n *DynamicNode) string {
	if n == nil {
		return "<nil>"
	}
	if n.Connector == "" {
		return n.Param
	}
	parts := make([]string, len(n.Children))
	for i, c := range n.Children {
		parts[i] = dumpNode(c)
	}
	return n.Connector + "(" + strings.Join(parts, ", ") + ")"
}

func assertTree(t *testing.T, got, want *DynamicNode) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildDynamicTree mismatch\n got: %s\nwant: %s",
			dumpNode(got), dumpNode(want))
	}
}

func TestBuildDynamicTree(t *testing.T) {
	tests := []struct {
		name    string
		where   ast.Node
		params  []Parameter
		md      metadata.Metadata
		want    *DynamicNode
		wantErr bool
	}{
		{
			name: "flat AND of static + dynamic leaves",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("tenant_id", 1), cmpLeaf("name", 2), cmpLeaf("age", 3)),
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "age")},
			md:     dyn("name", "age"),
			want:   groupNode("AND", leafNode("name"), leafNode("age")),
		},
		{
			name: "left-nested AND chain is flattened",
			where: boolExpr(ast.BoolExprTypeAnd,
				boolExpr(ast.BoolExprTypeAnd, cmpLeaf("tenant_id", 1), cmpLeaf("name", 2)),
				cmpLeaf("age", 3)),
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "age")},
			md:     dyn("name", "age"),
			want:   groupNode("AND", leafNode("name"), leafNode("age")),
		},
		{
			name: "left-nested OR chain is flattened",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("tenant_id", 1),
				boolExpr(ast.BoolExprTypeOr,
					boolExpr(ast.BoolExprTypeOr, cmpLeaf("name", 2), cmpLeaf("email", 3)),
					cmpLeaf("phone", 4))),
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "email"), param(4, "phone")},
			md:     dyn("name", "email", "phone"),
			want: groupNode("AND",
				groupNode("OR", leafNode("name"), leafNode("email"), leafNode("phone"))),
		},
		{
			name: "IN slice predicate is a dynamic leaf",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("tenant_id", 1),
				&ast.In{
					Expr: &ast.ColumnRef{Name: "id"},
					List: []ast.Node{&ast.ParamRef{Number: 2}},
				}),
			params: []Parameter{param(1, "tenant_id"), param(2, "ids")},
			md:     dyn("ids"),
			want:   groupNode("AND", leafNode("ids")),
		},
		{
			name: "static leaf plus a dynamic OR group",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("tenant_id", 1),
				boolExpr(ast.BoolExprTypeOr, cmpLeaf("name", 2), cmpLeaf("email", 3))),
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "email")},
			md:     dyn("name", "email"),
			want: groupNode("AND",
				groupNode("OR", leafNode("name"), leafNode("email"))),
		},
		{
			name: "dynamic OR group followed by a dynamic leaf",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("tenant_id", 1),
				boolExpr(ast.BoolExprTypeOr, cmpLeaf("name", 2), cmpLeaf("email", 3)),
				cmpLeaf("age", 4)),
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "email"), param(4, "age")},
			md:     dyn("name", "email", "age"),
			want: groupNode("AND",
				groupNode("OR", leafNode("name"), leafNode("email")),
				leafNode("age")),
		},
		{
			name: "NOT wrapping a nested dynamic AND group",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("tenant_id", 1),
				boolExpr(ast.BoolExprTypeNot,
					boolExpr(ast.BoolExprTypeAnd, cmpLeaf("name", 2), cmpLeaf("age", 3)))),
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "age")},
			md:     dyn("name", "age"),
			want: groupNode("AND",
				groupNode("NOT",
					groupNode("AND", leafNode("name"), leafNode("age")))),
		},
		{
			name: "entirely dynamic top-level OR group",
			where: boolExpr(ast.BoolExprTypeOr,
				cmpLeaf("name", 1), cmpLeaf("email", 2)),
			params: []Parameter{param(1, "name"), param(2, "email")},
			md:     dyn("name", "email"),
			want: groupNode("AND",
				groupNode("OR", leafNode("name"), leafNode("email"))),
		},
		{
			name: "deeply nested dynamic groups",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("tenant_id", 1),
				boolExpr(ast.BoolExprTypeOr,
					cmpLeaf("name", 2),
					boolExpr(ast.BoolExprTypeAnd, cmpLeaf("min_age", 3), cmpLeaf("max_age", 4)))),
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "min_age"), param(4, "max_age")},
			md:     dyn("name", "min_age", "max_age"),
			want: groupNode("AND",
				groupNode("OR",
					leafNode("name"),
					groupNode("AND", leafNode("min_age"), leafNode("max_age")))),
		},
		{
			name: "NOT wrapping a single dynamic leaf",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("tenant_id", 1),
				boolExpr(ast.BoolExprTypeNot, cmpLeaf("name", 2))),
			params: []Parameter{param(1, "tenant_id"), param(2, "name")},
			md:     dyn("name"),
			want:   groupNode("AND", groupNode("NOT", leafNode("name"))),
		},
		{
			name: "fully static nested group is dropped",
			where: boolExpr(ast.BoolExprTypeAnd,
				boolExpr(ast.BoolExprTypeAnd, cmpLeaf("tenant_id", 1), cmpLeaf("status", 2)),
				cmpLeaf("name", 3)),
			params: []Parameter{param(1, "tenant_id"), param(2, "status"), param(3, "name")},
			md:     dyn("name"),
			want:   groupNode("AND", leafNode("name")),
		},
		{
			name:   "single dynamic leaf as the whole where",
			where:  cmpLeaf("name", 1),
			params: []Parameter{param(1, "name")},
			md:     dyn("name"),
			want:   groupNode("AND", leafNode("name")),
		},
		{
			name:   "non-dynamic query yields a nil tree",
			where:  boolExpr(ast.BoolExprTypeAnd, cmpLeaf("tenant_id", 1)),
			params: []Parameter{param(1, "tenant_id")},
			md:     metadata.Metadata{},
			want:   nil,
		},
		{
			name: "mixed static and dynamic in one group is an error",
			where: boolExpr(ast.BoolExprTypeOr,
				cmpLeaf("tenant_id", 1), cmpLeaf("name", 2)),
			params:  []Parameter{param(1, "tenant_id"), param(2, "name")},
			md:      dyn("name"),
			wantErr: true,
		},
		{
			name: "parameterless static leaf before the dynamic leaves",
			where: boolExpr(ast.BoolExprTypeAnd,
				constLeaf("outcome"), cmpLeaf("name", 1), cmpLeaf("age", 2)),
			params: []Parameter{param(1, "name"), param(2, "age")},
			md:     dyn("name", "age"),
			want:   groupNode("AND", leafNode("name"), leafNode("age")),
		},
		{
			name: "static leaf after a dynamic leaf is an error",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("name", 1), cmpLeaf("tenant_id", 2)),
			params:  []Parameter{param(1, "name"), param(2, "tenant_id")},
			md:      dyn("name"),
			wantErr: true,
		},
		{
			name: "parameterless static leaf after a dynamic leaf is an error",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("tenant_id", 1), cmpLeaf("name", 2), constLeaf("outcome")),
			params:  []Parameter{param(1, "tenant_id"), param(2, "name")},
			md:      dyn("name"),
			wantErr: true,
		},
		{
			name: "static leaf between two dynamic leaves is an error",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("name", 1), constLeaf("outcome"), cmpLeaf("age", 2)),
			params:  []Parameter{param(1, "name"), param(2, "age")},
			md:      dyn("name", "age"),
			wantErr: true,
		},
		{
			name: "fully static group after a dynamic leaf is an error",
			where: boolExpr(ast.BoolExprTypeAnd,
				cmpLeaf("name", 1),
				boolExpr(ast.BoolExprTypeOr, constLeaf("outcome"), constLeaf("status"))),
			params:  []Parameter{param(1, "name")},
			md:      dyn("name"),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildDynamicTree(tt.where, tt.params, tt.md)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got none (tree %+v)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertTree(t, got, tt.want)
		})
	}
}

func TestSplitTailParts(t *testing.T) {
	tests := []struct {
		name         string
		post         string
		questionMark bool
		before       int
		optional     map[int]bool
		wantRest     string
		wantParts    []DynamicTailPart
		wantErr      bool
	}{
		{
			name:     "no placeholder leaves the tail alone",
			post:     "ORDER BY at DESC LIMIT 50",
			wantRest: "ORDER BY at DESC LIMIT 50",
		},
		{
			name: "empty tail",
		},
		{
			name:      "LIMIT placeholder after a static ORDER BY",
			post:      "ORDER BY at DESC LIMIT $3",
			wantRest:  "ORDER BY at DESC",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Number: 3}},
		},
		{
			name: "LIMIT and OFFSET stay in text order",
			post: "limit $4 offset $3",
			wantParts: []DynamicTailPart{
				{Prefix: "limit ", Number: 4},
				{Prefix: "offset ", Number: 3},
			},
		},
		{
			name:     "clauses on separate lines",
			post:     "ORDER BY at DESC\nLIMIT $2\nOFFSET $1",
			wantRest: "ORDER BY at DESC",
			wantParts: []DynamicTailPart{
				{Prefix: "LIMIT ", Number: 2},
				{Prefix: "OFFSET ", Number: 1},
			},
		},
		{
			name: "a clause after a placeholder becomes a part with no parameter",
			post: "LIMIT $3 FOR UPDATE",
			wantParts: []DynamicTailPart{
				{Prefix: "LIMIT ", Number: 3},
				{Prefix: "FOR UPDATE"},
			},
		},
		{
			name:      "text after the placeholder is the suffix",
			post:      "LIMIT $3::int",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Suffix: "::int", Number: 3}},
		},
		{
			name:      "placeholder inside parentheses",
			post:      "LIMIT ($3)",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT (", Suffix: ")", Number: 3}},
		},
		{
			name:      "two-digit placeholder",
			post:      "LIMIT $12",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Number: 12}},
		},
		{
			name:     "optional parameters are flagged",
			post:     "LIMIT $4 OFFSET $3",
			optional: map[int]bool{4: true},
			wantParts: []DynamicTailPart{
				{Prefix: "LIMIT ", Number: 4, Optional: true},
				{Prefix: "OFFSET ", Number: 3},
			},
		},
		{
			name:         "question marks are numbered after the ones before the tail",
			post:         "ORDER BY id LIMIT ? OFFSET ?",
			questionMark: true,
			before:       2,
			optional:     map[int]bool{4: true},
			wantRest:     "ORDER BY id",
			wantParts: []DynamicTailPart{
				{Prefix: "LIMIT ", Number: 3},
				{Prefix: "OFFSET ", Number: 4, Optional: true},
			},
		},
		{
			name:         "optional LIMIT alone is allowed with question marks",
			post:         "ORDER BY id LIMIT ?",
			questionMark: true,
			before:       2,
			optional:     map[int]bool{3: true},
			wantRest:     "ORDER BY id",
			wantParts:    []DynamicTailPart{{Prefix: "LIMIT ", Number: 3, Optional: true}},
		},
		{
			name:         "optional LIMIT before an OFFSET parameter is rejected with question marks",
			post:         "LIMIT ? OFFSET ?",
			questionMark: true,
			before:       2,
			optional:     map[int]bool{3: true},
			wantErr:      true,
		},
		{
			name:         "optional LIMIT before a literal OFFSET is rejected with question marks",
			post:         "LIMIT ? OFFSET 10",
			questionMark: true,
			before:       2,
			optional:     map[int]bool{3: true},
			wantErr:      true,
		},
		{
			name:     "optional LIMIT before a literal OFFSET is allowed with dollar placeholders",
			post:     "LIMIT $3 OFFSET 10",
			optional: map[int]bool{3: true},
			wantParts: []DynamicTailPart{
				{Prefix: "LIMIT ", Number: 3, Optional: true},
				{Prefix: "OFFSET 10"},
			},
		},
		{
			name:      "a placeholder inside a string literal is text",
			post:      "ORDER BY coalesce(note, '$1') LIMIT $2",
			wantRest:  "ORDER BY coalesce(note, '$1')",
			wantParts: []DynamicTailPart{{Prefix: "LIMIT ", Number: 2}},
		},
		{
			name:         "a question mark inside a string literal is text",
			post:         "ORDER BY coalesce(note, '?') LIMIT ?",
			questionMark: true,
			before:       1,
			wantRest:     "ORDER BY coalesce(note, '?')",
			wantParts:    []DynamicTailPart{{Prefix: "LIMIT ", Number: 2}},
		},
		{
			name:    "placeholder in ORDER BY is rejected",
			post:    "ORDER BY $3 LIMIT 10",
			wantErr: true,
		},
		{
			name:    "placeholder in FETCH is rejected",
			post:    "FETCH FIRST $3 ROWS ONLY",
			wantErr: true,
		},
		{
			name:    "two placeholders in one clause are rejected",
			post:    "LIMIT $3 + $4",
			wantErr: true,
		},
		{
			name:         "MySQL LIMIT offset, count is rejected",
			post:         "LIMIT ?, ?",
			questionMark: true,
			before:       2,
			wantErr:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rest, parts, err := splitTailParts(tt.post, !tt.questionMark, tt.before, tt.optional)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got none (rest %q parts %+v)", rest, parts)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if rest != tt.wantRest {
				t.Errorf("rest mismatch\n got: %q\nwant: %q", rest, tt.wantRest)
			}
			if diff := cmp.Diff(tt.wantParts, parts); diff != "" {
				t.Errorf("tail parts mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSplitHaving(t *testing.T) {
	tests := []struct {
		name         string
		pre          string
		questionMark bool
		before       int
		optional     map[int]bool
		terms        int // top-level AND terms the parser found in HAVING
		wantPre      string
		wantParts    []DynamicTailPart
		wantErr      bool
	}{
		{
			name: "empty pre tail",
		},
		{
			name:    "no HAVING leaves the pre tail alone",
			pre:     "GROUP BY kind",
			wantPre: "GROUP BY kind",
		},
		{
			// Nothing to bind, so the clause is not split and the term count
			// is not checked.
			name:    "HAVING without a placeholder is left alone",
			pre:     "GROUP BY kind\nHAVING count(*) BETWEEN 1 AND 5",
			terms:   1,
			wantPre: "GROUP BY kind\nHAVING count(*) BETWEEN 1 AND 5",
		},
		{
			name:      "one required term",
			pre:       "GROUP BY kind\nHAVING count(*) > $2",
			terms:     1,
			wantPre:   "GROUP BY kind",
			wantParts: []DynamicTailPart{{Prefix: "count(*) > ", Number: 2}},
		},
		{
			name:      "one optional term",
			pre:       "GROUP BY kind\nHAVING count(*) > $2",
			optional:  map[int]bool{2: true},
			terms:     1,
			wantPre:   "GROUP BY kind",
			wantParts: []DynamicTailPart{{Prefix: "count(*) > ", Number: 2, Optional: true}},
		},
		{
			name:     "terms stay in text order",
			pre:      "group by kind\nhaving count(*) > $3\n  and max(at) < $2",
			optional: map[int]bool{2: true},
			terms:    2,
			wantPre:  "group by kind",
			wantParts: []DynamicTailPart{
				{Prefix: "count(*) > ", Number: 3},
				{Prefix: "max(at) < ", Number: 2, Optional: true},
			},
		},
		{
			name:     "a term without a placeholder keeps its text in the prefix",
			pre:      "GROUP BY kind HAVING max(at) < now() AND count(*) > $2",
			optional: map[int]bool{2: true},
			terms:    2,
			wantPre:  "GROUP BY kind",
			wantParts: []DynamicTailPart{
				{Prefix: "max(at) < now()"},
				{Prefix: "count(*) > ", Number: 2, Optional: true},
			},
		},
		{
			name:      "HAVING with no GROUP BY",
			pre:       "HAVING count(*) > $1",
			terms:     1,
			wantParts: []DynamicTailPart{{Prefix: "count(*) > ", Number: 1}},
		},
		{
			name:      "text after the placeholder is the suffix",
			pre:       "GROUP BY kind HAVING count(*) > $2::bigint",
			terms:     1,
			wantPre:   "GROUP BY kind",
			wantParts: []DynamicTailPart{{Prefix: "count(*) > ", Suffix: "::bigint", Number: 2}},
		},
		{
			name:      "placeholder on the left",
			pre:       "GROUP BY kind HAVING $2 < count(*)",
			terms:     1,
			wantPre:   "GROUP BY kind",
			wantParts: []DynamicTailPart{{Suffix: " < count(*)", Number: 2}},
		},
		{
			name:     "question marks are numbered from before",
			pre:      "GROUP BY kind HAVING count(*) > ? AND max(at) < ?",
			optional: map[int]bool{4: true},
			terms:    2,
			wantPre:  "GROUP BY kind",
			wantParts: []DynamicTailPart{
				{Prefix: "count(*) > ", Number: 3},
				{Prefix: "max(at) < ", Number: 4, Optional: true},
			},
			questionMark: true,
			before:       2,
		},
		{
			name:    "AND inside parentheses is not a split point",
			pre:     "GROUP BY kind HAVING count(*) FILTER (WHERE id > 0 AND org_id > 0) > $2",
			terms:   1,
			wantPre: "GROUP BY kind",
			wantParts: []DynamicTailPart{
				{Prefix: "count(*) FILTER (WHERE id > 0 AND org_id > 0) > ", Number: 2},
			},
		},
		{
			name:    "AND inside a string literal is not a split point",
			pre:     "GROUP BY kind HAVING max(outcome) <> 'this and that' AND count(*) > $2",
			terms:   2,
			wantPre: "GROUP BY kind",
			wantParts: []DynamicTailPart{
				{Prefix: "max(outcome) <> 'this and that'"},
				{Prefix: "count(*) > ", Number: 2},
			},
		},
		{
			name:    "a column whose name contains and is not a split point",
			pre:     "GROUP BY brand HAVING max(brand) <> 'x' AND count(*) > $2",
			terms:   2,
			wantPre: "GROUP BY brand",
			wantParts: []DynamicTailPart{
				{Prefix: "max(brand) <> 'x'"},
				{Prefix: "count(*) > ", Number: 2},
			},
		},
		{
			// A top-level OR with no AND is one term: kept or dropped whole.
			name:     "an OR expression is a single term",
			pre:      "GROUP BY kind HAVING count(*) > $2 OR max(at) < now()",
			optional: map[int]bool{2: true},
			terms:    1,
			wantPre:  "GROUP BY kind",
			wantParts: []DynamicTailPart{
				{Prefix: "count(*) > ", Suffix: " OR max(at) < now()", Number: 2, Optional: true},
			},
		},
		{
			name:    "two placeholders in one term are rejected",
			pre:     "GROUP BY kind HAVING count(*) > $2 + $3",
			terms:   1,
			wantErr: true,
		},
		{
			// The text splits in two at the AND; the parser has one term.
			name:    "BETWEEN with placeholders is rejected",
			pre:     "GROUP BY kind HAVING count(*) BETWEEN $2 AND $3",
			terms:   1,
			wantErr: true,
		},
		{
			// A static BETWEEN next to a parameterised term: the text has
			// three pieces, the parser two. A known limit of the text split.
			name:    "a static BETWEEN next to a placeholder is rejected",
			pre:     "GROUP BY kind HAVING count(*) BETWEEN 1 AND 5 AND max(at) < $2",
			terms:   2,
			wantErr: true,
		},
		{
			// AND binds tighter than OR, so the parser has one OR term and
			// splitting the text at the AND would change the meaning.
			name:    "OR mixed with AND is rejected",
			pre:     "GROUP BY kind HAVING count(*) > $2 OR max(at) < now() AND min(at) > $3",
			terms:   1,
			wantErr: true,
		},
		{
			name:    "WINDOW after a parameterised HAVING is rejected",
			pre:     "GROUP BY kind HAVING count(*) > $2 WINDOW w AS (PARTITION BY kind)",
			terms:   1,
			wantErr: true,
		},
		{
			name:    "a placeholder in GROUP BY is rejected",
			pre:     "GROUP BY date_trunc($2, at) HAVING count(*) > 10",
			terms:   1,
			wantErr: true,
		},
		{
			name:    "a placeholder in WINDOW is rejected",
			pre:     "WINDOW w AS (ORDER BY at ROWS $2 PRECEDING)",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pre, parts, err := splitHaving(tt.pre, !tt.questionMark, tt.before, tt.optional, tt.terms)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got none (pre %q parts %+v)", pre, parts)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if pre != tt.wantPre {
				t.Errorf("pre mismatch\n got: %q\nwant: %q", pre, tt.wantPre)
			}
			if diff := cmp.Diff(tt.wantParts, parts); diff != "" {
				t.Errorf("having parts mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestUnmatchedDynamic(t *testing.T) {
	tests := []struct {
		name   string
		params []Parameter
		md     metadata.Metadata
		want   []string
	}{
		{
			name:   "no_annotations",
			params: []Parameter{param(1, "tenant_id")},
			md:     metadata.Metadata{},
		},
		{
			name:   "all_matched",
			params: []Parameter{param(1, "tenant_id"), param(2, "name"), param(3, "age")},
			md:     dyn("name", "age"),
		},
		{
			name:   "no_parameters_at_all",
			params: nil,
			md:     dyn("name"),
			want:   []string{"name"},
		},
		{
			name:   "typo_leaves_annotation_unmatched",
			params: []Parameter{param(1, "tenant_id"), param(2, "name")},
			md:     dyn("nmae"),
			want:   []string{"nmae"},
		},
		{
			name:   "one_matched_one_not",
			params: []Parameter{param(1, "tenant_id"), param(2, "name")},
			md:     dyn("name", "status"),
			want:   []string{"status"},
		},
		{
			name:   "several_unmatched_are_sorted",
			params: []Parameter{param(1, "tenant_id")},
			md:     dyn("status", "age", "name"),
			want:   []string{"age", "name", "status"},
		},
		{
			name:   "parameter_without_column_is_skipped",
			params: []Parameter{{Number: 1}, param(2, "name")},
			md:     dyn("name"),
		},
		{
			name:   "sort_only_query_has_nothing_to_match",
			params: []Parameter{param(1, "tenant_id")},
			md:     metadata.Metadata{Dynamic: true, DynamicSort: []string{"name"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := unmatchedDynamic(tt.params, tt.md)
			if !slices.Equal(got, tt.want) {
				t.Errorf("unmatchedDynamic() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUnfilteredMutation(t *testing.T) {
	optional := groupNode("AND", leafNode("status"))

	tests := []struct {
		name        string
		stmt        ast.Node
		where       *DynamicNode
		whereStatic bool
		want        bool
	}{
		{
			name:  "delete_all_conditions_optional",
			stmt:  &ast.DeleteStmt{},
			where: optional,
			want:  true,
		},
		{
			name:  "update_all_conditions_optional",
			stmt:  &ast.UpdateStmt{},
			where: optional,
			want:  true,
		},
		{
			name:  "update_optional_or_group",
			stmt:  &ast.UpdateStmt{},
			where: groupNode("AND", groupNode("OR", leafNode("name"), leafNode("status"))),
			want:  true,
		},
		{
			name:        "delete_with_static_condition",
			stmt:        &ast.DeleteStmt{},
			where:       optional,
			whereStatic: true,
		},
		{
			name:        "update_with_static_condition",
			stmt:        &ast.UpdateStmt{},
			where:       optional,
			whereStatic: true,
		},
		{
			name:  "select_all_conditions_optional",
			stmt:  &ast.SelectStmt{},
			where: optional,
		},
		{
			// Dynamic only through a LIMIT parameter: the WHERE has nothing optional.
			name:  "delete_no_optional_where_conditions",
			stmt:  &ast.DeleteStmt{},
			where: groupNode("AND"),
		},
		{
			name: "delete_without_dynamic_tree",
			stmt: &ast.DeleteStmt{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := unfilteredMutation(tt.stmt, tt.where, tt.whereStatic)
			if got != tt.want {
				t.Errorf("unfilteredMutation() = %v, want %v", got, tt.want)
			}
		})
	}
}
