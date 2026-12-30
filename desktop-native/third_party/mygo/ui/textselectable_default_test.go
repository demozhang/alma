package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/internal/l10n"
)

// TestTextSelectableByDefault guards the app's global switch: every
// ordinary Text is selectable and copyable without Selectable(), while
// controls and Unselectable keep their interaction.
func TestTextSelectableByDefault(t *testing.T) {
	SetTextSelectableByDefault(true)
	defer SetTextSelectableByDefault(false)

	var first, second, unsel, own *state
	clicked := 0
	tt := coreNewTester(func(c *context) {
		coreColumn(c).Children(func() {
			first = coreText(c, "first paragraph alpha beta").st
			second = coreText(c, "second paragraph gamma").st
			unsel = coreText(c, "never selected").Unselectable().st
			btn := coreBox(c)
			btn.flags |= flagClickable
			btn.Children(func() { coreText(c, "button label") })
			if btn.Clicked() {
				clicked++
			}
			own = coreText(c, "own selection").Selectable().st
		})
	}, 400, 300)
	tt.Frame()
	tt.Frame()
	if first.textScope != 1 || first.flags&flagSelectable == 0 {
		t.Fatalf("ordinary text: textScope %v, flags %v; want the root's scope, selectable", first.textScope, first.flags)
	}
	if second.textScope != first.textScope {
		t.Fatalf("paragraphs share one scope: %v vs %v", first.textScope, second.textScope)
	}
	if unsel.textScope != 0 || unsel.flags&flagSelectable != 0 {
		t.Fatalf("Unselectable text: textScope %v, flags %v; want none", unsel.textScope, unsel.flags)
	}
	if own.textScope != 0 {
		t.Fatalf("a paragraph's own Selectable keeps its own selection: textScope %v, want 0", own.textScope)
	}

	// Drag within a paragraph, then copy.
	drag := func(a, b string) {
		t.Helper()
		ra, ok := tt.Find(a)
		if !ok {
			t.Fatalf("no %q in %q", a, tt.Texts())
		}
		rb, ok := tt.Find(b)
		if !ok {
			t.Fatalf("no %q in %q", b, tt.Texts())
		}
		tt.Press(ra.X+4, ra.Y+ra.H/2)
		tt.Move(rb.X+rb.W/2, rb.Y+rb.H/2)
		tt.Release(rb.X+rb.W/2, rb.Y+rb.H/2)
		tt.Frame()
	}
	drag("first paragraph alpha beta", "first paragraph alpha beta")
	tt.Key(Cmd, KeyC)
	if got := tt.Clipboard(); !strings.Contains(got, "paragraph alpha") {
		t.Fatalf("Cmd+C after a drag: %q", got)
	}
	// Select All takes the window's whole text, in build order.
	tt.Key(Cmd, KeyA)
	tt.Key(Cmd, KeyC)
	got := tt.Clipboard()
	if !strings.Contains(got, "first paragraph alpha beta") || !strings.Contains(got, "second paragraph gamma") {
		t.Fatalf("Select All: %q", got)
	}
	if strings.Contains(got, "never selected") || strings.Contains(got, "button label") {
		t.Fatalf("Select All took control text: %q", got)
	}

	// A drag across paragraphs selects both.
	drag("first paragraph alpha beta", "second paragraph gamma")
	tt.Key(Cmd, KeyC)
	got = tt.Clipboard()
	if !strings.Contains(got, "alpha beta") || !strings.Contains(got, "second") {
		t.Fatalf("cross-paragraph drag: %q", got)
	}

	// Double-click selects a word; a third click the line.
	ra, _ := tt.Find("second paragraph gamma")
	tt.Press(ra.X+4, ra.Y+ra.H/2)
	tt.Release(ra.X+4, ra.Y+ra.H/2)
	tt.Press(ra.X+4, ra.Y+ra.H/2)
	tt.Release(ra.X+4, ra.Y+ra.H/2)
	tt.Frame()
	tt.Key(Cmd, KeyC)
	if got := tt.Clipboard(); got != "second" {
		t.Fatalf("double-click word: %q", got)
	}
	tt.Press(ra.X+4, ra.Y+ra.H/2)
	tt.Release(ra.X+4, ra.Y+ra.H/2)
	tt.Press(ra.X+4, ra.Y+ra.H/2)
	tt.Release(ra.X+4, ra.Y+ra.H/2)
	tt.Press(ra.X+4, ra.Y+ra.H/2)
	tt.Release(ra.X+4, ra.Y+ra.H/2)
	tt.Frame()
	tt.Key(Cmd, KeyC)
	if got := tt.Clipboard(); got != "second paragraph gamma" {
		t.Fatalf("triple-click line: %q", got)
	}

	// The context menu has Copy and Select All, in the language shown.
	tt.RightClickAt(ra.X+ra.W/2, ra.Y+ra.H/2)
	tt.Frame()
	texts := l10n.In(tt.rt.lang)
	m := tt.Menu()
	if !slices.Contains(m, texts.Copy()) || !slices.Contains(m, texts.SelectAll()) {
		t.Fatalf("context menu on ordinary text: %v, want Copy and Select All", m)
	}
	tt.CloseMenu()

	// Unselectable text selects nothing.
	ru, _ := tt.Find("never selected")
	tt.Press(ru.X+4, ru.Y+ru.H/2)
	tt.Move(ru.X+ru.W/2, ru.Y+ru.H/2)
	tt.Release(ru.X+ru.W/2, ru.Y+ru.H/2)
	tt.Frame()
	if tt.rt.textSelectionIncludes(unsel.id) {
		t.Fatal("Unselectable text joined the selection")
	}

	// A button's label keeps the button's click.
	if err := tt.Click("button label"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if clicked != 1 {
		t.Fatalf("button clicked %d times, want 1", clicked)
	}
}

// TestTextSelectableByDefaultInput keeps a text input editing itself while
// the switch is on.
func TestTextSelectableByDefaultInput(t *testing.T) {
	SetTextSelectableByDefault(true)
	defer SetTextSelectableByDefault(false)

	value := ""
	tt := coreNewTester(func(c *context) {
		coreColumn(c).Children(func() {
			coreTextInput(c, &value)
		})
	}, 400, 300)
	tt.Frame()
	tt.Frame()
	tt.ClickAt(6, 6)
	tt.Type("typed")
	tt.Frame()
	if value != "typed" {
		t.Fatalf("input value %q after typing, want %q", value, "typed")
	}
	if tt.rt.selection.scope != 0 {
		t.Fatalf("typing in the input made a text selection: scope %v", tt.rt.selection.scope)
	}
}

// TestTextSelectableByDefaultOff keeps the package's default: without the
// switch, ordinary text stays unselectable, as before.
func TestTextSelectableByDefaultOff(t *testing.T) {
	var st *state
	tt := coreNewTester(func(c *context) {
		coreColumn(c).Children(func() {
			st = coreText(c, "plain text").st
		})
	}, 400, 300)
	tt.Frame()
	tt.Frame()
	if st.textScope != 0 || st.flags&flagSelectable != 0 {
		t.Fatalf("without the switch: textScope %v, flags %v; want none", st.textScope, st.flags)
	}
}
