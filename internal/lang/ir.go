package lang

// AnalyzerVersion bumps whenever FileIR semantics or AST probe logic changes,
// invalidating stale SQLite blob_ir entries cleanly.
const AnalyzerVersion = 15

// CanonicalLang collapses frontend JS/TS/TSX/Vue/ArkTS dialects into the shared "ts"
// module-graph family and C/C++/CUDA/AscendC dialects into "cpp" so cross-file imports
// (.ts <-> .vue <-> .js <-> .ets, .cpp <-> .h <-> .cu <-> .asc) unify cleanly.
func CanonicalLang(l string) string {
	switch l {
	case "ts", "tsx", "js", "jsx", "vue", "ets":
		return "ts"
	case "c", "cpp", "cuda", "ascendc":
		return "cpp"
	default:
		return l
	}
}

// IsStylesheetLang reports whether l is a declarative stylesheet language (e.g. CSS).
// Stylesheets participate in per-file size, duplication, debt, and monolith checks
// without inflating code BizLOC denominators (branchDensity, testDensity, testRatio).
func IsStylesheetLang(l string) bool {
	return CanonicalLang(l) == "css"
}

type Severity string

const (
	SeverityHard Severity = "hard"
	SeverityWarn Severity = "warn"
	SeverityInfo Severity = "info"
)

type ImportRef struct {
	Line    int    `json:"line"`
	Spec    string `json:"s"`
	Runtime bool   `json:"r,omitempty"`
}

type FuncInfo struct {
	Name        string `json:"n"`
	DisplayName string `json:"d"`
	Line        int    `json:"l"`
	EndLine     int    `json:"e"`
	LOC         int    `json:"loc"`
	Branches    int    `json:"b"`
	Kernel      bool   `json:"k,omitempty"`
}

type ClassInfo struct {
	Name   string `json:"n"`
	Fields int    `json:"f"`
	Line   int    `json:"l"`
}

type Finding struct {
	Rule     string   `json:"rule"`
	Severity Severity `json:"severity"`
	Lang     string   `json:"lang"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Symbol   string   `json:"symbol,omitempty"`
	Detail   string   `json:"detail"`
}

type DupWindow struct {
	Hash   uint64 `json:"h"`
	Offset int    `json:"i"` // zero-based normalized line, before short windows are filtered
	Start  int    `json:"s"`
	End    int    `json:"e"`
}

type DupFingerprint struct {
	NormLines int         `json:"n"`
	Windows   []DupWindow `json:"w,omitempty"`
}

type StateSurface struct {
	MutableFields int `json:"mf,omitempty"`
	RemoteStores  int `json:"rs,omitempty"`
	AsyncEntries  int `json:"ae,omitempty"`
}

// FileIR is the single canonical structural representation produced by every
// language analyzer. Downstream graph, history, ratchet, and server packages
// operate exclusively on FileIR without knowing language AST details.
type FileIR struct {
	Path        string          `json:"p"`
	Lang        string          `json:"l"`
	Module      string          `json:"m"`
	Package     string          `json:"pkg,omitempty"`
	IsTest      bool            `json:"t,omitempty"`
	LOC         int             `json:"loc"`
	Bytes       int             `json:"bytes"`
	Branches    int             `json:"br"`
	Imports     []ImportRef     `json:"imp,omitempty"`
	Functions   []FuncInfo      `json:"fn,omitempty"`
	TopSymbols  []string        `json:"tsym,omitempty"`
	RefSymbols  []string        `json:"rsym,omitempty"`
	Routes      []string        `json:"rt,omitempty"`
	Tables      []string        `json:"tbl,omitempty"`
	ClassFields []ClassInfo     `json:"cls,omitempty"`
	HookStates   int             `json:"hs,omitempty"`
	HookRefs     int             `json:"hr,omitempty"`
	HookEffects  int             `json:"he,omitempty"`
	StateSurface *StateSurface   `json:"ss,omitempty"`
	TestCases   int             `json:"tc,omitempty"`
	DebtMarkers int             `json:"debt,omitempty"`
	TestSkips   int             `json:"skip,omitempty"`
	Findings    []Finding       `json:"f,omitempty"`
	Dup         *DupFingerprint `json:"dup,omitempty"`
	ParseError  string          `json:"err,omitempty"`
}
