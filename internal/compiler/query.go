package compiler

import (
	"github.com/theoriginalstove/dsqlsea/internal/metadata"
	"github.com/theoriginalstove/dsqlsea/internal/sql/ast"
	"github.com/theoriginalstove/dsqlsea/internal/sql/catalog"
)

type Function struct {
	Rel        *ast.FuncName
	ReturnType *ast.TypeName
	Outs       []*catalog.Argument
}

type Table struct {
	Rel     *ast.TableName
	Columns []*Column
}

type Column struct {
	Name         string
	OriginalName string
	DataType     string
	NotNull      bool
	Unsigned     bool
	IsArray      bool
	ArrayDims    int
	Comment      string
	Length       *int
	IsNamedParam bool
	IsFuncCall   bool
	IsDynamic    bool
	DynamicOp    string

	// XXX: Figure out what PostgreSQL calls `foo.id`
	Scope      string
	Table      *ast.TableName
	TableAlias string
	Type       *ast.TypeName
	EmbedTable *ast.TableName

	IsSqlcSlice bool // is this sqlc.slice()

	skipTableRequiredCheck bool
}

type Query struct {
	// CodegenSQL is the stripped base query emitted as the Go const for
	// dynamic queries as annotated by @dynamic|@dynamic-sort. This should be empty for normal queries.
	CodegenSQL   string
	SQL          string
	Metadata     metadata.Metadata
	Columns      []*Column
	Params       []Parameter
	DynamicParts DynamicQueryParts

	// Needed for CopyFrom
	InsertIntoTable *ast.TableName

	// Needed for vet
	RawStmt *ast.RawStmt
}

type DynamicQueryParts struct {
	Where *DynamicNode
	// TailPre and DynamicTailPost are the static clauses that followed a WHERE clause
	// in a dynamic query.
	TailPre  string // GROUP BY, HAVING, WINDOW
	TailPost string // ORDER BY, LIMIT, OFFSET, FETCH, FOR
	// TailParts are the clauses from the first parameterised LIMIT or OFFSET
	TailParts []DynamicTailPart
	// HavingParts are the AND terms of a HAVING clause that holds a parameter
	HavingParts []DynamicTailPart
	// WhereStatic reports whether the query text ends inside a WHERE clause
	// so runtime conditions are joined with AND instead of WHERE
	WhereStatic bool
	// UnfilteredMutation reports an UPDATE or DELETE whose WHERE conditions
	// are all optional
	UnfilteredMutation bool
}

type Parameter struct {
	Number int
	Column *Column
}

// DynamicTailPart is one clause of the tail that follows TailPost.
type DynamicTailPart struct {
	Prefix   string // text before the placeholder, e.g. "limit"
	Suffix   string // text after the placeholder, e.g. "::int"
	Number   int
	Optional bool // if the parameter is @dynamic then we should leave the clause out when unset
}
