package window

import "testing"

// The name of a menu item arrives with its shortcut column attached, and that
// column is not part of the thing being clicked. Everything else is left alone:
// a tab in a real name is not an accelerator, and truncating it would invent a
// label the person never saw.
func TestMenuLabelDropsTheShortcutColumn(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Search with Bing...\tCtrl+E", "Search with Bing..."},
		{"Save\tCtrl+S", "Save"},
		{"Paste special\tCtrl+Shift+V", "Paste special"},
		{"Undo\tCtrl+Z", "Undo"},
		{"Full screen\tF11", "Full screen"},
		{"Edit", "Edit"},
		{"Text Editor", "Text Editor"},
		// Not accelerators: a tab inside a real name stays, because dropping it
		// would cut the name to something nobody wrote.
		{"Note\tInvoice 2026", "Note\tInvoice 2026"},
		{"Q1\tRevenue\tCosts", "Q1\tRevenue\tCosts"},
		{"\tCtrl+E", "\tCtrl+E"},
		{"A really long menu label that happens to end in a tab\t", "A really long menu label that happens to end in a tab\t"},
	}
	for _, c := range cases {
		if got := MenuLabel(c.in); got != c.want {
			t.Fatalf("MenuLabel(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
