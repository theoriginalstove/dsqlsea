package golang

import (
	"fmt"

	"github.com/theoriginalstove/dsqlsea/internal/plugin"
)

type DynamicQuery struct {
	StaticCount  int
	HeadArgs     string // the Go expressions for the initial queryParams
	QuestionMark bool
	Opts         []DynamicPredicate
	Steps        []DynamicStep
	SortColumns  []DynamicSortColumn
	TailPre      string // static GROUP BY / HAVING / WINDOW, before a run-time ORDER BY
	TailPost     string // static ORDER BY / LIMIT / OFFSET / FETCH / FOR, after it
	TailParts    []DynamicTailPart
	HavingParts  []DynamicTailPart
}

type DynamicPredicate struct {
	FieldName string
	VarName   string
	GoType    string
	Column    string
	SQLOp     string
	IsSlice   bool
}

type DynamicSortColumn struct {
	ConstName string
	Value     string
}

type DynamicStep struct {
	Kind      string
	Predicate *DynamicPredicate
	Target    string
	SliceVar  string
	Connector string
	Not       bool
	Cap       int
}

type DynamicTailPart struct {
	Prefix   string
	Suffix   string
	HasParam bool
	Optional bool
	Arg      string
	VarName  string
}

func flattenDynamic(n *plugin.DynamicNode, predicates map[string]DynamicPredicate, target string, counter *int) []DynamicStep {
	if n.GetConnector() == "" {
		predicate := predicates[n.GetParam()]
		return []DynamicStep{{Kind: "leaf", Predicate: &predicate, Target: target}}
	}
	sliceVar := fmt.Sprintf("g%d", *counter)
	*counter++
	steps := []DynamicStep{{Kind: "open", SliceVar: sliceVar, Cap: len(n.GetChildren())}}
	for _, c := range n.GetChildren() {
		steps = append(steps, flattenDynamic(c, predicates, sliceVar, counter)...)
	}
	connector, not := n.GetConnector(), false
	if connector == "NOT" {
		connector, not = "AND", true
	}
	return append(steps, DynamicStep{Kind: "close", SliceVar: sliceVar, Target: target, Connector: connector, Not: not})
}

func dynamicTailParts(parts []*plugin.DynamicTailPart, arg, optVar map[int32]string) ([]DynamicTailPart, error) {
        out := []DynamicTailPart{}
        for _, part := range parts {
                n := part.GetParamNumber()
                tp := DynamicTailPart{
                        Prefix:   part.GetPrefix(),
                        Suffix:   part.GetSuffix(),
                        HasParam: n > 0,
                        Optional: part.GetOptional(),
                        Arg:      arg[n],
                        VarName:  optVar[n],
                }
                if tp.HasParam && tp.Arg == "" && tp.VarName == "" {
                        return nil, fmt.Errorf("no argument for parameter %d", n)
                }
                out = append(out, tp)
        }
        return out, nil
}
