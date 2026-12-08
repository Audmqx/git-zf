package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"

	"github.com/piprim/git-zf/git"
)

func newTestRunner() *FormRunner {
	form := huh.NewForm(huh.NewGroup(huh.NewInput().Title("test")))
	return &FormRunner{form: form}
}

func TestFormRunner(t *testing.T) {
	t.Parallel()

	t.Run("WantHistory is false before any key press", func(t *testing.T) {
		t.Parallel()

		if newTestRunner().WantHistory() {
			t.Error("WantHistory() = true, want false before any key press")
		}
	})

	t.Run("ctrl+r sets WantHistory and returns quit cmd", func(t *testing.T) {
		t.Parallel()

		r := newTestRunner()
		model, cmd := r.Update(tea.KeyMsg{Type: tea.KeyCtrlR})

		if !r.WantHistory() {
			t.Error("WantHistory() = false, want true after ctrl+r")
		}
		if model != r {
			t.Error("Update must return the same *FormRunner pointer")
		}
		if cmd == nil {
			t.Error("Update must return a non-nil cmd (tea.Quit) on ctrl+r")
		}
	})

	t.Run("WantHistory state does not leak between independent runner instances", func(t *testing.T) {
		t.Parallel()

		r1 := newTestRunner()
		r2 := newTestRunner()

		r1.Update(tea.KeyMsg{Type: tea.KeyCtrlR})

		if r2.WantHistory() {
			t.Error("r2.WantHistory() = true — mutation leaked between runners")
		}
	})

	t.Run("non-history key leaves WantHistory false", func(t *testing.T) {
		t.Parallel()

		r := newTestRunner()
		r.Update(tea.KeyMsg{Type: tea.KeyEsc})

		if r.WantHistory() {
			t.Error("WantHistory() = true after esc, want false")
		}
	})
}

func TestFormRunnerView(t *testing.T) {
	t.Parallel()

	t.Run("View without entries renders only the form", func(t *testing.T) {
		t.Parallel()

		r := newTestRunner() // entries is nil → no panel
		if r.View() != r.form.View() {
			t.Error("View() should equal form.View() when there is no panel")
		}
	})

	t.Run("View with entries includes the panel content", func(t *testing.T) {
		t.Parallel()

		r := newTestRunner()
		r.entries = []git.StatusEntry{{XY: " M", Path: "PANEL-MARKER"}}
		r.classifyFn = func() (bool, bool) { return false, false }
		if !strings.Contains(r.View(), "PANEL-MARKER") {
			t.Errorf("View() should contain the panel path; got:\n%s", r.View())
		}
	})

	t.Run("View reflects the live --all value", func(t *testing.T) {
		t.Parallel()

		all := false
		r := newTestRunner()
		r.entries = []git.StatusEntry{{XY: " M", Path: "plop"}}
		r.classifyFn = func() (bool, bool) { return all, false }

		if !strings.Contains(r.View(), "Changes not staged for commit:") {
			t.Errorf("all=false: expected a 'not staged' section; got:\n%s", r.View())
		}

		all = true
		if strings.Contains(r.View(), "Changes not staged for commit:") {
			t.Errorf("all=true: 'not staged' section should be gone; got:\n%s", r.View())
		}
		if !strings.Contains(r.View(), "Changes to be committed:") {
			t.Errorf("all=true: change should move under 'to be committed'; got:\n%s", r.View())
		}
	})

	t.Run("View reflects the live --include-untracked value", func(t *testing.T) {
		t.Parallel()

		iu := false
		r := newTestRunner()
		r.entries = []git.StatusEntry{{XY: "??", Path: "notes.md"}}
		r.classifyFn = func() (bool, bool) { return false, iu }

		if !strings.Contains(r.View(), "Untracked files:") {
			t.Errorf("includeUntracked=false: expected an 'Untracked files:' section; got:\n%s", r.View())
		}

		iu = true
		if strings.Contains(r.View(), "Untracked files:") {
			t.Errorf("includeUntracked=true: 'Untracked files:' section should be gone; got:\n%s", r.View())
		}
		if !strings.Contains(r.View(), "new file: notes.md") {
			t.Errorf("includeUntracked=true: untracked file should move under 'to be committed'; got:\n%s", r.View())
		}
	})

	t.Run("no panel once the form is done (quitting/aborted)", func(t *testing.T) {
		t.Parallel()

		r := newTestRunner()
		r.entries = []git.StatusEntry{{XY: " M", Path: "plop"}}
		r.classifyFn = func() (bool, bool) { return false, false }

		// Precondition: while the form is active, the panel is attached.
		if !strings.Contains(r.View(), "Current Git Status") {
			t.Fatalf("active form should show the panel; got:\n%s", r.View())
		}

		// ctrl+c aborts the huh form → its View() becomes empty.
		r.Update(tea.KeyMsg{Type: tea.KeyCtrlC})

		if got := r.View(); got != r.form.View() {
			t.Errorf("after the form is done, View() must be the (empty) form view, not the panel; got:\n%q", got)
		}
		if strings.Contains(r.View(), "Current Git Status") {
			t.Errorf("panel must not linger after the form closes; got:\n%s", r.View())
		}
	})

	t.Run("WindowSizeMsg caps the panel height so the form stays on-screen", func(t *testing.T) {
		t.Parallel()

		r := newTestRunner()
		for i := range 50 {
			r.entries = append(r.entries, git.StatusEntry{XY: "M ", Path: fmt.Sprintf("file%02d.go", i)})
		}
		r.classifyFn = func() (bool, bool) { return false, false }
		r.reserveWidth = StatusPanelReserveWidth(r.entries)
		const height = 10

		r.Update(tea.WindowSizeMsg{Width: 120, Height: height})

		view := r.View()
		// bubbletea drops the TOP lines of an over-tall inline view, which is where
		// the form lives; the panel must therefore never exceed the terminal height.
		if h := lipgloss.Height(view); h > height {
			t.Errorf("combined view height = %d, want <= %d (form would scroll off-screen)", h, height)
		}
		if !strings.Contains(view, "more") {
			t.Errorf("truncated panel should say how many entries are hidden; got:\n%s", view)
		}
		if strings.Contains(view, "file49.go") || !strings.Contains(view, "file00.go") {
			t.Errorf("truncation should keep the first entries and drop the last; got:\n%s", view)
		}
	})

	t.Run("WindowSizeMsg reserves room so the panel stays on-screen", func(t *testing.T) {
		t.Parallel()

		r := newTestRunner()
		r.entries = []git.StatusEntry{{XY: " M", Path: "some/longish/path/to/plop.go"}}
		r.classifyFn = func() (bool, bool) { return false, false }
		r.reserveWidth = StatusPanelReserveWidth(r.entries)
		const total = 120

		r.Update(tea.WindowSizeMsg{Width: total, Height: 30})

		// The form must be sized to leave room for the widest panel + gap...
		if formW := lipgloss.Width(r.form.View()); formW > total-r.reserveWidth-panelGap {
			t.Errorf("form width = %d, want <= %d (must reserve %d cols for panel+gap)",
				formW, total-r.reserveWidth-panelGap, r.reserveWidth+panelGap)
		}
		// ...so the combined side-by-side view fits within the terminal width.
		if w := lipgloss.Width(r.View()); w > total {
			t.Errorf("combined view width = %d, want <= %d (panel would be off-screen)", w, total)
		}
	})
}

// quits reports whether cmd ends the program. It is run with a deadline:
// huh may answer a key with a command that blocks (a cursor blink).
func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		if batch, ok := msg.(tea.BatchMsg); ok {
			return slices.ContainsFunc(batch, quits)
		}
		_, ok := msg.(tea.QuitMsg)

		return ok
	case <-time.After(200 * time.Millisecond):
		return false
	}
}

func TestFormRunner_AI(t *testing.T) {
	t.Parallel()

	ctrlG := tea.KeyMsg{Type: tea.KeyCtrlG}

	t.Run("ctrl+g is left to the form when AI is off", func(t *testing.T) {
		t.Parallel()

		r := newTestRunner()
		r.Init()
		_, cmd := r.Update(ctrlG)

		if r.WantAI() {
			t.Error("WantAI() = true with AI off")
		}
		if r.form.State != huh.StateNormal {
			t.Errorf("form state = %v, want normal", r.form.State)
		}
		// WantAI and the state do not tell a quit from a key left to huh.
		if quits(cmd) {
			t.Error("ctrl+g quits the form with AI off: it would be read as a submit")
		}
	})

	t.Run("ctrl+g sets WantAI and quits when AI is on", func(t *testing.T) {
		t.Parallel()

		r := newTestRunner()
		r.ai = true
		r.Init()
		model, cmd := r.Update(ctrlG)

		if !r.WantAI() || r.WantHistory() {
			t.Errorf("WantAI = %v, WantHistory = %v, want true, false", r.WantAI(), r.WantHistory())
		}
		if !quits(cmd) {
			t.Error("ctrl+g does not quit the form")
		}
		if model != r {
			t.Error("Update must return the same *FormRunner pointer")
		}
	})

	t.Run("ctrl+r keeps its meaning with AI on", func(t *testing.T) {
		t.Parallel()

		r := newTestRunner()
		r.ai = true
		r.Init()
		_, cmd := r.Update(tea.KeyMsg{Type: tea.KeyCtrlR})

		if !r.WantHistory() || r.WantAI() || !quits(cmd) {
			t.Errorf("WantHistory = %v, WantAI = %v, quits = %v", r.WantHistory(), r.WantAI(), quits(cmd))
		}
	})

	for name, field := range map[string]func(*string) huh.Field{
		"the text typed in an input before the key is in its value": func(v *string) huh.Field {
			return huh.NewInput().Value(v)
		},
		"the text typed in a multiline field before the key is in its value": func(v *string) huh.Field {
			return huh.NewText().Value(v)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var v string
			r := &FormRunner{form: huh.NewForm(huh.NewGroup(field(&v))), ai: true}
			r.Init() // an unfocused field drops the keys
			r.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("half a subj")})
			r.Update(ctrlG)

			if v != "half a subj" || !r.WantAI() {
				t.Errorf("value = %q, WantAI = %v", v, r.WantAI())
			}
		})
	}
}
