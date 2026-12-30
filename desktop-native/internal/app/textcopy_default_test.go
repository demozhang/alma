package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestTextCopyByDefault guards the global switch New() turns on, as every
// launch does (desktop and Web): an ordinary Text copies without
// Selectable(), through the shared window selection.
func TestTextCopyByDefault(t *testing.T) {
	New() // turns ui.SetTextSelectableByDefault(true) on
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Text(c, "copy me by default")
	}, 400, 300)
	tt.Frame()
	tt.Frame()
	r, ok := tt.Find("copy me by default")
	if !ok {
		t.Fatal("text not built")
	}
	tt.Press(r.X+2, r.Y+r.H/2)
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Release(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); !strings.Contains(got, "copy me by default") {
		t.Fatalf("copied %q after a drag", got)
	}
}
