package golang

// dynamicLocals are the variables the dynamic query templates declare in the generated method.
var dynamicLocals = map[string]bool{
	"query":       true,
	"queryParams": true,
	"conds":       true,
	"n":           true,
	"opts":        true,
	"ph":          true,
	"having":      true,
	"result":      true,
	"err":         true,
	"row":         true,
	"rows":        true,
	"items":       true,
}

func escape(s string) string {
	if IsReserved(s) {
		return s + "_"
	}
	return s
}

func IsReserved(s string) bool {
	switch s {
	case "break":
		return true
	case "default":
		return true
	case "func":
		return true
	case "interface":
		return true
	case "select":
		return true
	case "case":
		return true
	case "defer":
		return true
	case "go":
		return true
	case "map":
		return true
	case "struct":
		return true
	case "chan":
		return true
	case "else":
		return true
	case "goto":
		return true
	case "package":
		return true
	case "switch":
		return true
	case "const":
		return true
	case "fallthrough":
		return true
	case "if":
		return true
	case "range":
		return true
	case "type":
		return true
	case "continue":
		return true
	case "for":
		return true
	case "import":
		return true
	case "return":
		return true
	case "var":
		return true
	case "q":
		return true
	// Not a keyword, but generated code uses the predeclared type `any`, so a
	// package-scope identifier with that name would shadow it.
	case "any":
		return true
	default:
		return false
	}
}
