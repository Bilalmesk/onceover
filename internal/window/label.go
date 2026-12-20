package window

import (
	"regexp"
	"strings"
)

// A Windows menu item's text is its label and its accelerator, separated by a
// tab: "Search with Bing...\tCtrl+E". Windows draws everything after the tab
// right-aligned as the shortcut column, so for a menu item the label cannot
// contain a tab - the tab is the separator, not a character in the name.
//
// Other controls can carry a tab in a real name in principle (a list item whose
// columns were joined, a document title someone typed), so the part after the
// tab is only dropped when it reads as an accelerator: modifier names joined by
// plus signs and one short key, which is exactly what Windows puts there. A
// tail that is anything else is left alone, because a name with a tab in it is
// not a shortcut and truncating it would be inventing a label.
var accelerator = regexp.MustCompile(`^((?i:ctrl|control|shift|alt|win)\+)*[A-Za-z0-9]{1,4}$`)

// MenuLabel is a control's name without the shortcut column.
func MenuLabel(name string) string {
	i := strings.IndexByte(name, '\t')
	if i < 0 {
		return name
	}
	label := strings.TrimSpace(name[:i])
	tail := strings.TrimSpace(name[i+1:])
	if label == "" || !accelerator.MatchString(tail) {
		return name
	}
	return label
}
