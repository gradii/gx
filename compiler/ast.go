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
	Filename   string
	Package    string
	Imports    []ImportDecl
	Components []ComponentDecl
}

type ImportDecl struct {
	Alias string
	Path  string
	Line  int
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
	Kind        ParamKind
	Name        string
	TypeExpr    string // e.g. "string", "[]T", "int"
	DefaultExpr string // optional default value expression for `in` / `model`
	OutArgName  string // optional payload parameter name for `out Submit(query string)`
	OutArgType  string // optional payload parameter type for `out Submit(query string)`
	SlotArgName string // optional parameter name for scoped `slot Row(r: RowCtx[T])`
	SlotArgType string // optional parameter type for scoped `slot Row(r: RowCtx[T])`
	Line        int
}

// ComponentDecl represents a complete component block in a .gx file.
type ComponentDecl struct {
	Comments   []string // optional leading `//` doc comment lines
	Receiver   string   // e.g. "u" in `component (u *UserCard) UserCard(...)`
	Name       string   // e.g. "UserCard"
	TypeParams string   // optional generic declaration e.g. "[T any]"
	TypeArgs   string   // optional generic instantiation names e.g. "[T]"
	HasState   bool     // `state` modifier -> embeds lowerCamelState from companion .go
	Params     []ParamDecl
	Styles     []StyleRuleDecl
	Body       []Node
	Line       int
}

// StylePropDecl represents one key: value declaration inside a <style> rule.
type StylePropDecl struct {
	Key   string
	Value string
	Line  int
}

// StylePseudoDecl represents a nested `&:hover { ... }` pseudo-state block.
type StylePseudoDecl struct {
	State string // "hover", "pressed", "focus", "disabled", "selected"
	Props []StylePropDecl
}

// StyleRuleDecl represents one `.className { ... }` rule inside <style>.
type StyleRuleDecl struct {
	ClassName string
	Props     []StylePropDecl
	Pseudos   []StylePseudoDecl
	Line      int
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
	Kind  AttrKind
	Name  string // attribute/prop/event/class name
	Value string // literal value or verbatim Go expression
	Pos   Pos
}

// NamedSlotFill represents `<:Header>...</:Header>` or `<:Row let:r>...</:Row>` inside a component call.
type NamedSlotFill struct {
	Name    string
	LetVar  string // non-empty for scoped slot `<:Row let:r>`
	Content []Node
	Line    int
}

// ElementNode represents `<VBox ...>...</VBox>`, `<TButton .../>`, `<slot .../>`, or `<Portal ...>`.
type ElementNode struct {
	Tag        string // e.g. "VBox", "TButton", "tkit.TCard", "slot", "Portal"
	TypeArgs   string // optional generic instantiation e.g. "[Item]"
	Attrs      []AttrDecl
	NamedSlots []NamedSlotFill
	Children   []Node
	Pos        Pos
}

func (*ElementNode) isGXNode()       {}
func (n *ElementNode) NodeLine() int { return n.Pos.Line }

type IfBranch struct {
	Cond string // empty for @else
	Body []Node
	Pos  Pos
}

// IfNode represents @if or @show with optional @else if and @else branches.
// Retain selects @show's persistent, visibility-suspended branch lifecycle.
type IfNode struct {
	Branches []IfBranch
	ElseBody []Node
	Retain   bool
	Pos      Pos
}

func (*IfNode) isGXNode()       {}
func (n *IfNode) NodeLine() int { return n.Pos.Line }

type SwitchCase struct {
	Expr string
	Body []Node
	Pos  Pos
}

// SwitchNode represents `@switch expr { @case a: ... @default: ... }`.
type SwitchNode struct {
	Expr        string
	Cases       []SwitchCase
	DefaultBody []Node
	Pos         Pos
}

func (*SwitchNode) isGXNode()       {}
func (n *SwitchNode) NodeLine() int { return n.Pos.Line }

// ForNode represents `@for (item of itemsExpr; track keyExpr) { ... } @empty { ... }`.
type ForNode struct {
	ItemVar   string
	ItemsExpr string
	TrackExpr string
	Body      []Node
	EmptyBody []Node
	Pos       Pos
}

func (*ForNode) isGXNode()       {}
func (n *ForNode) NodeLine() int { return n.Pos.Line }

// KeyNode represents `@key expr { ... }`.
type KeyNode struct {
	KeyExpr string
	Body    []Node
	Pos     Pos
}

func (*KeyNode) isGXNode()       {}
func (n *KeyNode) NodeLine() int { return n.Pos.Line }

// LetNode represents `@let name [Type] = expr` template-local derived variable declarations.
type LetNode struct {
	Name     string
	TypeExpr string
	Expr     string
	Pos      Pos
}

func (*LetNode) isGXNode()       {}
func (n *LetNode) NodeLine() int { return n.Pos.Line }
