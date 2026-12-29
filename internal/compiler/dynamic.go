package compiler

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/theoriginalstove/dsqlsea/internal/metadata"
	"github.com/theoriginalstove/dsqlsea/internal/sql/ast"
	"github.com/theoriginalstove/dsqlsea/internal/sql/astutils"
)

var (
	errStaticOrderBy       = errors.New("dynamic: a static ORDER BY cannot be combined with @dynamic-sort")
	errTailParam           = errors.New("dynamic: after WHERE, parameters are only supported in HAVING, LIMIT and OFFSET")
	errSplitTail           = errors.New("dynamic: could not split the clauses after WHERE")
	errSingleParam         = errors.New("dynamic: LIMIT and OFFSET take one parameter each")
	errOptionalLimitOffset = errors.New("dynamic: LIMIT cannot be @dynamic when the query has an OFFSET: this engine does not allow OFFSET without LIMIT")
	errHavingSplit         = errors.New("dynamic: could not split the HAVING clause into its 'AND' terms (BETWEEN, or OR mixed with AND, is not supported next to a HAVING parameter)")
	errHavingSingleParam   = errors.New("dynamic: a HAVING condition takes one parameter")
	errHavingWindow        = errors.New("dynamic: WINDOW is not supported together with a HAVING parameter")
	errStaticAfterDynamic  = errors.New("dynamic: a static condition cannot follow a dynamic one: move it before the first @dynamic condition")
)

const space = " \t\n\r"

// dynamicSQL is a dynamic query's SQL split around its runtime parts
type dynamicSQL struct {
	Base        string
	TailPre     string
	TailPost    string
	TailParts   []DynamicTailPart
	HavingParts []DynamicTailPart
	WhereStatic bool
}

func dynamicOperator(n *ast.A_Expr) (string, bool) {
	if n == nil {
		return "", false
	}
	switch n.Kind {
	case ast.A_Expr_Kind_LIKE:
		return "LIKE", true
	case ast.A_Expr_Kind_ILIKE:
		return "ILIKE", true
	case ast.A_Expr_Kind_DISTINCT:
		return "IS DISTINCT FROM", true
	case ast.A_Expr_Kind_NOT_DISTINCT:
		return "IS NOT DISTINCT FROM", true
	default:
		return normalizeDynamicOperator(astutils.Join(n.Name, "."))
	}
}

func normalizeDynamicOperator(op string) (string, bool) {
	switch op {
	case "=", "<", ">", "<=", ">=", "<>":
		return op, true
	case "!=":
		return "<>", true
	case "~~":
		return "LIKE", true
	case "!~~":
		return "NOT LIKE", true
	case "~~*":
		return "ILIKE", true
	case "!~~*":
		return "NOT ILIKE", true
	default:
		return "", false
	}
}

func buildDynamicCodegenSQL(sql string, params []Parameter, md metadata.Metadata, dollar bool, havingTerms int) (dynamicSQL, error) {
	if !md.Dynamic {
		return dynamicSQL{}, nil
	}

	if len(md.DynamicParams) == 0 && len(md.DynamicSort) == 0 {
		return dynamicSQL{}, nil
	}

	start, pre, post := splitDynamicTail(sql, 0)
	head := sql[:start]
	if len(md.DynamicSort) > 0 && keywordAt(post, 0, "ORDER") {
		return dynamicSQL{}, errStaticOrderBy
	}

	optional := map[int]bool{}
	for _, p := range params {
		if p.Column == nil {
			continue
		}
		if _, ok := md.DynamicParams[p.Column.Name]; ok {
			optional[p.Number] = true
		}
	}

	headCount := placeholderCount(head, dollar)
	preCount := placeholderCount(pre, dollar)
	pre, having, err := splitHaving(pre, dollar, headCount, optional, havingTerms)
	if err != nil {
		return dynamicSQL{}, err
	}
	rest, parts, err := splitTailParts(post, dollar, headCount+preCount, optional)
	if err != nil {
		return dynamicSQL{}, err
	}

	out := dynamicSQL{TailPre: pre, TailPost: rest, TailParts: parts, HavingParts: having}

	inTail := map[int]bool{}
	for _, part := range slices.Concat(having, parts) {
		if part.Number > 0 {
			inTail[part.Number] = true
		}
	}

	statics := []int{}
	idx := -1
	firstDyn := 0
	firstName := ""
	for _, p := range params {
		if p.Column == nil {
			continue
		}
		if inTail[p.Number] {
			if dollar && paramPosition(p.Number, head, dollar) >= 0 {
				return dynamicSQL{}, fmt.Errorf("dynamic: parameter %q is used in both WHERE and a later clause", p.Column.Name)
			}
			continue
		}
		at := paramPosition(p.Number, head, dollar)
		if at < 0 {
			return dynamicSQL{}, fmt.Errorf("dynamic: couldn't locate the placeholder for %q", p.Column.Name)
		}
		if !optional[p.Number] {
			statics = append(statics, p.Number)
			continue
		}
		if idx < 0 || at < idx {
			idx = at
			firstDyn = p.Number
			firstName = p.Column.Name
		}
	}
	slices.Sort(statics)

	if idx < 0 {
		out.Base = renumberPlaceholders(strings.TrimRight(head, space), statics)
		out.WhereStatic = lastKeyword(head, "WHERE") >= 0
		return out, nil
	}

	for _, n := range statics {
		if paramPosition(n, head, dollar) > idx {
			return dynamicSQL{}, fmt.Errorf("dynamic: param %q must appear after all static parameters", firstName)
		}
	}

	before := head[:idx]
	where := lastKeyword(before, "WHERE")
	if where < 0 {
		return dynamicSQL{}, fmt.Errorf("dynamic: couldn't locate \"WHERE\" before $%d", firstDyn)
	}
	cut := where
	if and := lastKeyword(before, "AND"); and > where {
		cut = and
		out.WhereStatic = true
	}
	out.Base = renumberPlaceholders(strings.TrimRight(head[:cut], space), statics)
	return out, nil
}

func placeholderIndex(sql string, n int) int {
	needle := "$" + strconv.Itoa(n)
	for from := 0; ; {
		i := strings.Index(sql[from:], needle)
		if i < 0 {
			return -1
		}
		i += from
		end := i + len(needle)
		if end >= len(sql) || sql[end] < '0' || sql[end] > '9' {
			return i
		}
		from = end
	}
}

func nthQuestionMark(sql string, n int) int {
	inStr := false
	count := 0
	for i := 0; i < len(sql); i++ {
		switch sql[i] {
		case '\'':
			if inStr && i+1 < len(sql) && sql[i+1] == '\'' {
				i++ // escaped '' inside a string literal
				continue
			}
			inStr = !inStr
		case '?':
			if !inStr {
				count++
				if count == n {
					return i
				}
			}
		}
	}
	return -1
}

func paramPosition(n int, head string, dollar bool) int {
	if dollar {
		return placeholderIndex(head, n)
	}
	return nthQuestionMark(head, n)
}

func placeholderCount(s string, dollar bool) int {
	_, n := tailClauses(s, dollar, 0, nil)
	return n
}

func renumberPlaceholders(s string, numbers []int) string {
	to := map[int]int{}
	same := true
	for k, n := range numbers {
		to[n] = k + 1
		same = same && n == k+1
	}
	if same {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		j := i + 1
		for s[i] == '$' && j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		n, _ := strconv.Atoi(s[i+1 : j])
		if m, ok := to[n]; ok && j > i+1 {
			b.WriteString("$" + strconv.Itoa(m))
		} else {
			b.WriteString(s[i:j])
		}
		i = j - 1
	}
	return b.String()
}

var (
	tailPreKeywords  = []string{"GROUP BY", "HAVING", "WINDOW"}
	tailPostKeywords = []string{"ORDER BY", "LIMIT", "OFFSET", "FETCH", "FOR", "RETURNING"}
)

// splitDynamicTail returns what follows the WHERE clause
func splitDynamicTail(sql string, from int) (start int, pre, post string) {
	var quote byte
	start, cut := -1, len(sql)
	depth := 0

	for i := from; i < len(sql); i++ {
		c := sql[i]
		if quote != 0 {
			if c == quote {
				if i+1 < len(sql) && sql[i+1] == quote {
					i++
					continue
				}
				quote = 0
			}
			continue
		}

		switch c {
		case '\'', '"', '`':
			quote = c
			continue
		case '(':
			depth++
			continue
		case ')':
			if depth > 0 {
				depth--
			}
			continue
		}

		if depth > 0 {
			continue
		}
		if keywordAmong(sql, i, tailPostKeywords) {
			cut = i
			if start < 0 {
				start = i
			}
			break
		}
		if start < 0 && keywordAmong(sql, i, tailPreKeywords) {
			start = i
		}
	}

	if start < 0 {
		return len(sql), "", ""
	}
	return start, strings.TrimSpace(sql[start:cut]), strings.TrimSpace(sql[cut:])
}

// tailClause is one clause of the post tail with the placeholder it holds
type tailClause struct {
	start            int
	end              int
	placeholderStart int // the first placeholder when params > 0
	placeholderEnd   int
	params           int
	number           int // number of placeholders the clause holds
}

func (cl *tailClause) addParam(start, end, number int) {
	if cl.params == 0 {
		cl.placeholderStart = start
		cl.placeholderEnd = end
		cl.number = number
	}
	cl.params++
}

func tailClauses(post string, dollar bool, before int, keywords []string) ([]tailClause, int) {
	depth := 0
	count := 0
	clauses := []tailClause{}

	var quote byte
	for i := 0; i < len(post); i++ {
		c := post[i]
		if quote != 0 {
			if c == quote {
				if i+1 < len(post) && post[i+1] == quote {
					i++
					continue
				}
				quote = 0
			}
			continue
		}

		switch {
		case c == '\'' || c == '"' || c == '`':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			if depth > 0 {
				depth--
			}
		case dollar && c == '$':
			j := i + 1
			for j < len(post) && post[j] >= '0' && post[j] <= '9' {
				j++
			}
			if j > i+1 {
				n, _ := strconv.Atoi(post[i+1 : j])
				count++
				if len(clauses) > 0 {
					clauses[len(clauses)-1].addParam(i, j, n)
				}
				i = j - 1
			}
		case !dollar && c == '?':
			count++
			if len(clauses) > 0 {
				clauses[len(clauses)-1].addParam(i, i+1, before+count)
			}
		case depth == 0 && keywordAmong(post, i, keywords):
			if len(clauses) > 0 {
				clauses[len(clauses)-1].end = i
			}
			clauses = append(clauses, tailClause{start: i, end: len(post)})
		}
	}
	return clauses, count
}

// splitTailParts cuts the post tail at its first clause that holds a placeholder.
func splitTailParts(post string, dollar bool, before int, optional map[int]bool) (string, []DynamicTailPart, error) {
	clauses, count := tailClauses(post, dollar, before, tailPostKeywords)
	if count == 0 {
		return post, nil, nil
	}

	if len(clauses) == 0 || clauses[0].start != 0 {
		return "", nil, errSplitTail
	}
	rest := ""
	parts := []DynamicTailPart{}
	for _, cl := range clauses {
		text := post[cl.start:cl.end]
		switch {
		case cl.params == 0 && len(parts) == 0:
			rest = strings.TrimRight(post[:cl.end], space)
		case cl.params == 0:
			parts = append(parts, DynamicTailPart{Prefix: strings.TrimRight(text, space)})
		case !keywordAt(text, 0, "LIMIT") && !keywordAt(text, 0, "OFFSET"):
			return "", nil, errTailParam
		case cl.params > 1:
			return "", nil, errSingleParam
		default:
			parts = append(parts, DynamicTailPart{
				Prefix:   post[cl.start:cl.placeholderStart],
				Suffix:   strings.TrimRight(post[cl.placeholderEnd:cl.end], space),
				Number:   cl.number,
				Optional: optional[cl.number],
			})
		}
	}
	if !dollar {
		for k, part := range parts {
			if !part.Optional || !keywordAt(part.Prefix, 0, "LIMIT") {
				continue
			}
			for _, later := range parts[k+1:] {
				if keywordAt(later.Prefix, 0, "OFFSET") {
					return "", nil, errOptionalLimitOffset
				}
			}
		}
	}
	return rest, parts, nil
}

// splitHaving moves a parameterized HAVING clause out of pre and returns unchanged when HAVING has no parameter
func splitHaving(pre string, dollar bool, before int, optional map[int]bool, terms int) (string, []DynamicTailPart, error) {
	clauses, count := tailClauses(pre, dollar, before, tailPreKeywords)
	if count == 0 {
		return pre, nil, nil
	}

	having := -1
	for k, cl := range clauses {
		switch {
		case keywordAt(pre[cl.start:], 0, "HAVING"):
			having = k
		case cl.params > 0:
			return "", nil, errTailParam
		}
	}
	if having < 0 {
		return "", nil, errTailParam
	}
	if having != len(clauses)-1 {
		return "", nil, errHavingWindow
	}

	h := clauses[having]
	text := pre[h.start:h.end]
	found, _ := tailClauses(text, dollar, before, []string{"HAVING", "AND"})
	if len(found) != terms {
		return "", nil, errHavingSplit
	}

	parts := []DynamicTailPart{}
	for k, t := range found {
		skip := len("AND")
		if k == 0 {
			skip = len("HAVING")
		}
		switch {
		case t.params > 1:
			return "", nil, errHavingSingleParam
		case t.params == 0:
			parts = append(parts, DynamicTailPart{Prefix: strings.TrimSpace(text[t.start+skip : t.end])})
		default:
			parts = append(parts, DynamicTailPart{
				Prefix:   strings.TrimLeft(text[t.start+skip:t.placeholderStart], space),
				Suffix:   strings.TrimRight(text[t.placeholderEnd:t.end], space),
				Number:   t.number,
				Optional: optional[t.number],
			})
		}
	}
	return strings.TrimRight(pre[:h.start], space), parts, nil
}

func isWordByte(b byte) bool {
	return b == '_' ||
		b >= '0' && b <= '9' ||
		b >= 'a' && b <= 'z' ||
		b >= 'A' && b <= 'Z'
}

// keywordAt reports whether a keyword is a whole word at i
func keywordAt(sql string, i int, keyword string) bool {
	if i > 0 && isWordByte(sql[i-1]) {
		return false
	}
	for n, word := range strings.Fields(keyword) {
		if n > 0 {
			j := i
			for j < len(sql) && isSpace(sql[j]) {
				j++
			}
			if j == i {
				return false
			}
			i = j
		}
		end := i + len(word)
		if end > len(sql) || !strings.EqualFold(sql[i:end], word) {
			return false
		}
		if end < len(sql) && isWordByte(sql[end]) {
			return false
		}
		i = end
	}
	return true
}

func keywordAmong(sql string, i int, keywords []string) bool {
	for _, keyword := range keywords {
		if keywordAt(sql, i, keyword) {
			return true
		}
	}
	return false
}

func hasStaticTail(sel *ast.SelectStmt) bool {
	set := func(n ast.Node) bool {
		if n == nil {
			return false
		}
		_, todo := n.(*ast.TODO)
		return !todo
	}
	items := func(l *ast.List) bool {
		return l != nil && len(l.Items) > 0
	}

	return items(sel.GroupClause) || set(sel.HavingClause) || items(sel.WindowClause) ||
		items(sel.SortClause) || set(sel.LimitCount) || set(sel.LimitOffset) ||
		items(sel.LockingClause)
}

func hasMutationTail(returning *ast.List, limit ast.Node) bool {
	if returning != nil && len(returning.Items) > 0 {
		return true
	}
	if limit == nil {
		return false
	}
	_, todo := limit.(*ast.TODO)
	return !todo
}

func checkDynamicSet(name string, targets *ast.List, params []Parameter, md metadata.Metadata) error {
	refs := astutils.Search(targets, func(n ast.Node) bool {
		_, ok := n.(*ast.ParamRef)
		return ok
	})
	for _, item := range refs.Items {
		num := item.(*ast.ParamRef).Number
		for _, p := range params {
			if p.Number != num || p.Column == nil {
				continue
			}
			_, ok := md.DynamicParams[p.Column.Name]
			if ok {
				return fmt.Errorf("query %q: @dynamic parameter %q is in the SET list: optional SET columns are not supported", name, p.Column.Name)
			}
		}
	}
	return nil
}

func lastKeyword(s, kw string) int {
	lower, lkw := strings.ToLower(s), strings.ToLower(kw)
	for from := len(lower); ; {
		i := strings.LastIndex(lower[:from], lkw)
		if i < 0 {
			return -1
		}
		beforeOK := i == 0 || isSpace(lower[i-1])
		after := i + len(lkw)
		aftreOK := after >= len(lower) || isSpace(lower[after])
		if beforeOK && aftreOK {
			return i
		}
		from = i
	}
}

func isSpace(b byte) bool {
	return b == ' ' ||
		b == '\t' ||
		b == '\n' ||
		b == '\r'
}

type DynamicNode struct {
	Connector string
	Param     string
	Children  []*DynamicNode
}

func buildDynamicTree(where ast.Node, params []Parameter, md metadata.Metadata) (*DynamicNode, error) {
	if !md.Dynamic || len(md.DynamicParams) == 0 {
		return nil, nil
	}
	numName := make(map[int]string, len(params))
	dynNum := make(map[int]bool, len(params))

	for _, p := range params {
		if p.Column == nil {
			continue
		}

		numName[p.Number] = p.Column.Name
		if _, ok := md.DynamicParams[p.Column.Name]; ok {
			dynNum[p.Number] = true
		}
	}

	terms := flattenBool(where, ast.BoolExprTypeAnd)
	seenDynamic := false
	root := &DynamicNode{Connector: "AND"}
	for _, term := range terms {
		node, isDyn, err := classifyDynamic(term, numName, dynNum)
		if err != nil {
			return nil, err
		}
		if !isDyn {
			if seenDynamic {
				return nil, errStaticAfterDynamic
			}
			continue
		}
		seenDynamic = true
		root.Children = append(root.Children, node)
	}
	return root, nil
}

func classifyDynamic(n ast.Node, numName map[int]string, dynNum map[int]bool) (*DynamicNode, bool, error) {
	if boolExpr, ok := n.(*ast.BoolExpr); ok {
		switch boolExpr.Boolop {
		case ast.BoolExprTypeNot:
			var inner ast.Node
			if boolExpr.Args != nil && len(boolExpr.Args.Items) > 0 {
				inner = boolExpr.Args.Items[0]
			}
			child, isDyn, err := classifyDynamic(inner, numName, dynNum)
			if err != nil || !isDyn {
				return nil, false, err
			}
			return &DynamicNode{Connector: "NOT", Children: []*DynamicNode{child}}, true, nil
		case ast.BoolExprTypeAnd, ast.BoolExprTypeOr:
			connector := "AND"
			if boolExpr.Boolop == ast.BoolExprTypeOr {
				connector = "OR"
			}
			var children []*DynamicNode
			var anyStatic, anyDynamic bool
			for _, arg := range flattenBool(boolExpr, boolExpr.Boolop) {
				child, isDyn, err := classifyDynamic(arg, numName, dynNum)
				if err != nil {
					return nil, false, err
				}
				if isDyn {
					anyDynamic = true
					children = append(children, child)
				} else {
					anyStatic = true
				}
			}
			switch {
			case anyStatic && anyDynamic:
				return nil, false, fmt.Errorf("dynamic: a group must be entirely dynamic (mixes static and dynamic)")
			case anyDynamic:
				return &DynamicNode{Connector: connector, Children: children}, true, nil
			default:
				// fully static group to stay in the const
				return nil, false, nil
			}
		}
	}
	num, ok := leafParamNumber(n)
	if !ok || !dynNum[num] {
		return nil, false, nil
	}
	return &DynamicNode{Param: numName[num]}, true, nil
}

func leafParamNumber(n ast.Node) (int, bool) {
	if n == nil {
		return 0, false
	}
	refs := astutils.Search(n, func(node ast.Node) bool {
		_, ok := node.(*ast.ParamRef)
		return ok
	})
	if refs == nil || len(refs.Items) == 0 {
		return 0, false
	}
	pr, ok := refs.Items[0].(*ast.ParamRef)
	if !ok {
		return 0, false
	}
	return pr.Number, true
}

func flattenBool(n ast.Node, op ast.BoolExprType) []ast.Node {
	boolExpr, ok := n.(*ast.BoolExpr)
	if !ok || boolExpr.Boolop != op {
		return []ast.Node{n}
	}
	var out []ast.Node
	for _, arg := range boolExpr.Args.Items {
		out = append(out, flattenBool(arg, op)...)
	}
	return out
}

func unmatchedDynamic(params []Parameter, md metadata.Metadata) []string {
	seen := make(map[string]bool, len(params))
	for _, p := range params {
		if p.Column != nil {
			seen[p.Column.Name] = true
		}
	}
	missing := []string{}
	for name := range md.DynamicParams {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	return missing
}

func unfilteredMutation(stmt ast.Node, where *DynamicNode, whereStatic bool) bool {
	switch stmt.(type) {
	case *ast.UpdateStmt, *ast.DeleteStmt:
	default:
		return false
	}
	return !whereStatic && where != nil && len(where.Children) > 0
}
