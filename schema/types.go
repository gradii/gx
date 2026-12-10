package schema

// ListItem describes one selectable entry in ItemList.
type ListItem struct {
	ID       string
	Text     string
	Icon     string
	Tooltip  string
	Disabled bool
}

func EqualListItems(a, b []ListItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func EqualStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type TreeColumn struct {
	Title    string
	Expand   bool
	MinWidth int
}

type TreeButton struct {
	ID       int
	Icon     string
	Tooltip  string
	Disabled bool
}

type TreeRow struct {
	Key        string
	Cells      []string
	Icon       string
	Tooltip    string
	Collapsed  bool
	Selectable bool
	Buttons    []TreeButton
	Children   []TreeRow
}

type TreeSpec struct {
	Columns             []TreeColumn
	HideRoot            bool
	ColumnTitlesVisible bool
	SelectedKey         string
	Rows                []TreeRow
}

func EqualTreeSpec(a, b TreeSpec) bool {
	if a.HideRoot != b.HideRoot ||
		a.ColumnTitlesVisible != b.ColumnTitlesVisible ||
		a.SelectedKey != b.SelectedKey ||
		len(a.Columns) != len(b.Columns) ||
		len(a.Rows) != len(b.Rows) {
		return false
	}
	for i := range a.Columns {
		if a.Columns[i] != b.Columns[i] {
			return false
		}
	}
	return equalTreeRows(a.Rows, b.Rows)
}

func equalTreeRows(a, b []TreeRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		ra, rb := &a[i], &b[i]
		if ra.Key != rb.Key ||
			ra.Icon != rb.Icon ||
			ra.Tooltip != rb.Tooltip ||
			ra.Collapsed != rb.Collapsed ||
			ra.Selectable != rb.Selectable ||
			len(ra.Cells) != len(rb.Cells) ||
			len(ra.Buttons) != len(rb.Buttons) {
			return false
		}
		for j := range ra.Cells {
			if ra.Cells[j] != rb.Cells[j] {
				return false
			}
		}
		for j := range ra.Buttons {
			if ra.Buttons[j] != rb.Buttons[j] {
				return false
			}
		}
		if !equalTreeRows(ra.Children, rb.Children) {
			return false
		}
	}
	return true
}

// KeyEvent carries normalized keyboard press details.
type KeyEvent struct {
	Key   string // "Escape", "Enter", "ArrowUp", "ArrowDown", "Home", "End", "Tab", ...
	Shift bool
	Ctrl  bool
	Alt   bool
	Meta  bool
}

// MetaLinkEvent carries clicked/hovered richtext.Link payloads.
type MetaLinkEvent struct {
	Kind    string
	Payload string
}

// TreeCollapseEvent carries a native Tree row collapse toggle.
type TreeCollapseEvent struct {
	Key       string
	Collapsed bool
}

// TreeButtonEvent carries an inline Tree row action button click.
type TreeButtonEvent struct {
	Key      string
	Column   int
	ButtonID int
}
