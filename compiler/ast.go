// Package compiler implements the zero-dependency AOT .gx parser, scoped <style>
// compiler, specialized flat Block code generator, formatter, and SourceMap
// recorder (prepared for v0.2 gx lsp gopls proxying).
package compiler

// Pos tracks a 1-based line/column and 0-based byte offset inside a source file.
type Pos struct {
	Offset int
	Line   int
	Col    int
}

// SpanMapping maps an expression range in a .gx source file to the generated *_gx.go file.
type SpanMapping struct {
	GXStart Pos
	GXEnd   Pos
	GoStart Pos
	GoEnd   Pos
}

// SourceMap stores bidirectional expression coordinate mappings between .gx and *_gx.go.
type SourceMap struct {
	GXFile   string
	GoFile   string
	Mappings []SpanMapping
}

// FileAST is the root AST of a parsed .gx file.
type FileAST struct {
	Filename    string
	Package     string
	PackageSpan Span
	Imports     []ImportDecl
	Components  []ComponentDecl
}

type ImportDecl struct {
	Alias     string
	Path      string
	Line      int
	AliasSpan Span
	PathSpan  Span
	Span      Span
}

type ParamKind uint8

const (
	ParamIn ParamKind = iota
	ParamModel
	ParamOut
	ParamSlot
	ParamRawField // plain Go value field scanned from a hand-written .go component struct
)

// ParamDecl represents one declaration inside `component (...) Name(...)`.
type ParamDecl struct {
	Kind           ParamKind
	Name           string
	TypeExpr       string // e.g. "string", "[]T", "int"
	DefaultExpr    string // optional default value expression for `in` / `model`
	OutArgName     string // optional payload parameter name for `out Submit(query string)`
	OutArgType     string // optional payload parameter type for `out Submit(query string)`
	SlotArgName    string // optional parameter name for scoped `slot Row(r: RowCtx[T])`
	SlotArgType    string // optional parameter type for scoped `slot Row(r: RowCtx[T])`
	Line           int
	KindSpan       Span
	NameSpan       Span
	TypeSpan       Span
	DefaultSpan    Span
	OutArgTypeSpan Span
	SlotArgSpan    Span
	Span           Span
}

// StyleBlockSpan records the exact spans of a `<style>...</style>` block inside a component.
type StyleBlockSpan struct {
	OpenSpan  Span // `<style>`
	BodySpan  Span // interior raw style text passed to StyleTokenizer
	CloseSpan Span // `</style>` (empty if unclosed)
}

// ComponentDecl represents a complete component block in a .gx file.
type ComponentDecl struct {
	Comments       []string // optional leading `//` doc comment lines
	Receiver       string   // e.g. "u" in `component (u *UserCard) UserCard(...)`
	Name           string   // e.g. "UserCard"
	TypeParams     string   // optional generic declaration e.g. "[T any]"
	TypeArgs       string   // optional generic instantiation names e.g. "[T]"
	HasState       bool     // `state` modifier -> embeds lowerCamelState from companion .go
	Params         []ParamDecl
	Styles         []StyleRuleDecl
	StyleBlocks    []StyleBlockSpan
	Body           []Node
	Line           int
	KeywordSpan    Span
	ReceiverSpan   Span
	NameSpan       Span
	TypeParamsSpan Span
	ParamsSpan     Span
	StateSpan      Span
	BodySpan       Span
	Span           Span
}

// StylePropDecl represents one key: value declaration inside a <style> rule.
type StylePropDecl struct {
	Key         string
	Value       string
	Line        int
	KeySpan     Span
	ValueSpan   Span
	ValueTokens []StyleToken // zero-copy sub-slice of value tokens from StyleTokenizer
	Span        Span
}

// StylePseudoDecl represents a nested `&:hover { ... }` pseudo-state block.
type StylePseudoDecl struct {
	State     string // "hover", "pressed", "focus", "disabled", "selected"
	Props     []StylePropDecl
	AmpSpan   Span
	StateSpan Span
	BodySpan  Span
	Span      Span
}

// StyleRuleDecl represents one `.className { ... }` rule inside <style>.
type StyleRuleDecl struct {
	ClassName    string
	Props        []StylePropDecl
	Pseudos      []StylePseudoDecl
	Line         int
	SelectorSpan Span // `.className`
	NameSpan     Span // `className` (without leading '.')
	BodySpan     Span // interior between '{' and '}'
	Span         Span
}

// Node is the sealed AST node interface for .gx template markup & control-flow blocks.
type Node interface {
	isGXNode()
	NodeLine() int
}

type AttrKind uint8

const (
	AttrStaticString AttrKind = iota // label="Save"
	AttrStaticInt                    // gap=6
	AttrStaticFloat                  // step=0.5
	AttrStaticBool                   // disabled or disabled=true
	AttrExpr                         // text={u.Name.Get()}
	AttrModel                        // model:Text={u.Query}
	AttrClassCond                    // class:active={u.IsActive()}
	AttrEvent                        // @Click={u.onSave()} or @TextChange={u.onInput($event)}
	AttrRef                          // ref={&u.inputRef}
	AttrTransition                   // @transition:fade=150ms or @transition={expr}
	AttrTween                        // @tween:value="200ms spring"
	AttrRawProp                      // raw:Policy={richtext.PolicyPlainOnly()} (non-In Go struct field)
)

type AttrDecl struct {
	Kind           AttrKind
	Name           string // attribute/prop/event/class name (prefix stripped)
	Value          string // literal value or verbatim Go expression
	Pos            Pos
	NameSpan       Span // full raw attribute name (`model:Value`, `@Click`, `gap`)
	PrefixSpan     Span // prefix (`model:`, `@`, `@tween:`, empty if none)
	KeySpan        Span // stripped key name (`Value`, `Click`, `gap`)
	ValueSpan      Span // full value token including quotes/braces (`"card"`, `{u.X()}`)
	InnerValueSpan Span // interior value span (trimmed Go expr inside `{...}` or unquoted string interior)
	Span           Span
}

// NamedSlotFill represents `<:Header>...</:Header>` or `<:Row let:r>...</:Row>` inside a component call.
type NamedSlotFill struct {
	Name         string
	LetVar       string // non-empty for scoped slot `<:Row let:r>`
	Content      []Node
	Line         int
	OpenSpan     Span // `<:Header ...>`
	NameSpan     Span // `Header` (without `<:`)
	LetAttrSpan  Span // `let:r`
	LetVarSpan   Span // `r`
	CloseTagSpan Span // `:Header` inside `</:Header>`
	Span         Span
}

// ElementNode represents `<VBox ...>...</VBox>`, `<TButton .../>`, `<slot .../>`, or `<Portal ...>`.
type ElementNode struct {
	Tag          string // e.g. "VBox", "TButton", "tkit.TCard", "slot", "Portal"
	TypeArgs     string // optional generic instantiation e.g. "[Item]"
	Attrs        []AttrDecl
	NamedSlots   []NamedSlotFill
	Children     []Node
	Pos          Pos
	OpenSpan     Span // `<Tag ...>` or `<Tag .../>`
	TagSpan      Span // `Tag` after `<`
	TypeArgsSpan Span // `[Item]`
	CloseTagSpan Span // `Tag` inside `</Tag>` (empty if self-closing)
	Span         Span
}

func (*ElementNode) isGXNode()       {}
func (n *ElementNode) NodeLine() int { return n.Pos.Line }

type IfBranch struct {
	Cond        string // empty for @else
	Body        []Node
	Pos         Pos
	KeywordSpan Span
	CondSpan    Span
	BodySpan    Span
}

// IfNode represents @if or @show with optional @else if and @else branches.
// Retain selects @show's persistent, visibility-suspended branch lifecycle.
type IfNode struct {
	Branches        []IfBranch
	ElseBody        []Node
	Retain          bool
	Pos             Pos
	ElseKeywordSpan Span
	ElseBodySpan    Span
	Span            Span
}

func (*IfNode) isGXNode()       {}
func (n *IfNode) NodeLine() int { return n.Pos.Line }

type SwitchCase struct {
	Expr        string
	Body        []Node
	Pos         Pos
	KeywordSpan Span
	ExprSpan    Span
	BodySpan    Span
}

// SwitchNode represents `@switch expr { @case a: ... @default: ... }`.
type SwitchNode struct {
	Expr               string
	Cases              []SwitchCase
	DefaultBody        []Node
	Pos                Pos
	KeywordSpan        Span
	ExprSpan           Span
	DefaultKeywordSpan Span
	DefaultBodySpan    Span
	Span               Span
}

func (*SwitchNode) isGXNode()       {}
func (n *SwitchNode) NodeLine() int { return n.Pos.Line }

// ForNode represents `@for (item of itemsExpr; track keyExpr) { ... } @empty { ... }`.
type ForNode struct {
	ItemVar          string
	ItemsExpr        string
	TrackExpr        string
	Body             []Node
	EmptyBody        []Node
	Pos              Pos
	KeywordSpan      Span
	HeaderSpan       Span
	ItemSpan         Span
	OfSpan           Span
	ItemsExprSpan    Span
	TrackKeywordSpan Span
	TrackExprSpan    Span
	BodySpan         Span
	EmptyKeywordSpan Span
	EmptyBodySpan    Span
	Span             Span
}

func (*ForNode) isGXNode()       {}
func (n *ForNode) NodeLine() int { return n.Pos.Line }

// KeyNode represents `@key expr { ... }`.
type KeyNode struct {
	KeyExpr     string
	Body        []Node
	Pos         Pos
	KeywordSpan Span
	KeyExprSpan Span
	BodySpan    Span
	Span        Span
}

func (*KeyNode) isGXNode()       {}
func (n *KeyNode) NodeLine() int { return n.Pos.Line }

// LetNode represents `@let name [Type] = expr` template-local derived variable declarations.
type LetNode struct {
	Name        string
	TypeExpr    string
	Expr        string
	Pos         Pos
	KeywordSpan Span
	NameSpan    Span
	TypeSpan    Span
	ExprSpan    Span
	Span        Span
}

func (*LetNode) isGXNode()       {}
func (n *LetNode) NodeLine() int { return n.Pos.Line }
