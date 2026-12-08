package commit

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"

	"github.com/piprim/git-zf/git"
	"github.com/piprim/git-zf/tui"
)

// aiCall is one form the loop opened.
type aiCall struct {
	form     *huh.Form
	classify func() (bool, bool)
	ai       bool
}

// aiScript is the user of the loop's tests: one step per form opened, which
// may act on the form before it says how the form ended.
type aiScript struct {
	steps []func(*huh.Form) *stubFormRunner
	calls []aiCall
}

func (s *aiScript) run(form *huh.Form, _ []git.StatusEntry, classify func() (bool, bool), ai bool) (formRunner, error) {
	i := len(s.calls)
	s.calls = append(s.calls, aiCall{form: form, classify: classify, ai: ai})
	if i >= len(s.steps) {
		return nil, errors.New("the form was opened once too many")
	}

	return s.steps[i](form), nil
}

func (s *aiScript) aiArgs() []bool {
	out := make([]bool, len(s.calls))
	for i, c := range s.calls {
		out[i] = c.ai
	}

	return out
}

// The ways a form ends.
func generates(*huh.Form) *stubFormRunner { return &stubFormRunner{wantAIVal: true} }
func submits(*huh.Form) *stubFormRunner   { return &stubFormRunner{} }
func history(*huh.Form) *stubFormRunner   { return &stubFormRunner{wantHistoryVal: true} }

// typeSubject types s at the end of the subject, the field after the type.
func typeSubject(form *huh.Form, s string) {
	form.Init()
	form.NextField()
	form.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
}

// answerAll says yes to --all, the field after the author on page two.
func answerAll(form *huh.Form) {
	form.Init()
	form.NextGroup()
	form.NextField()
	form.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
}

const (
	aiSaysSubject = `sh -c 'echo "{\"subject\":\"from ai\"}"'`
	aiSavesStdin  = `sh -c 'cat > stdin.txt; echo boom >&2; exit 3'`
)

func TestFillOutForm_AI(t *testing.T) {
	t.Parallel()

	// rig is aiRig with a subject already in the form, as minimalCfg has.
	type rig struct {
		src *fakeAISource
		hs  *fakeHistoryStore
		// fill runs the loop on script; noAI runs it with the key off.
		fill func(*aiScript, tui.CommitOption, map[string]any) ([]byte, tui.CommitOption)
		noAI func(*aiScript) ([]byte, tui.CommitOption)
	}
	newRig := func(t *testing.T, aiCmd string) rig {
		t.Helper()

		cfg, src, g := aiRig(t, aiCmd)
		cfg.CommitMessage.Items[0].Value = "my change"
		hs := &fakeHistoryStore{}
		loop := func(s *aiScript, defaults tui.CommitOption, prefill map[string]any, ai *aiFiller) ([]byte, tui.CommitOption) {
			t.Helper()

			if prefill == nil {
				prefill = map[string]any{"type": "feat"}
			}
			msg, opts, err := fillOutFormWith(t.Context(), s.run, cfg, defaults, hs, prefill, nil, ai)
			if err != nil {
				t.Fatalf("fillOutFormWith: %v", err)
			}

			return msg, opts
		}

		return rig{
			src: src, hs: hs,
			fill: func(s *aiScript, defaults tui.CommitOption, prefill map[string]any) ([]byte, tui.CommitOption) {
				t.Helper()

				return loop(s, defaults, prefill, g)
			},
			noAI: func(s *aiScript) ([]byte, tui.CommitOption) {
				t.Helper()

				return loop(s, tui.CommitOption{}, nil, nil)
			},
		}
	}
	steps := func(steps ...func(*huh.Form) *stubFormRunner) *aiScript { return &aiScript{steps: steps} }

	t.Run("the form reopens filled with the generated message", func(t *testing.T) {
		t.Parallel()

		r, s := newRig(t, aiSaysSubject), steps(generates, submits)
		msg, _ := r.fill(s, tui.CommitOption{}, nil)
		if len(s.calls) != 2 || string(msg) != "feat: from ai" {
			t.Errorf("%d forms, message %q; want 2, feat: from ai", len(s.calls), msg)
		}
		if r.src.errBuf.Len() != 0 {
			t.Errorf("Err = %q, want nothing", r.src.errBuf.String())
		}
	})

	t.Run(`the key is off for the "no history" note`, func(t *testing.T) {
		t.Parallel()

		r, s := newRig(t, aiSaysSubject), steps(history, submits, generates, submits)
		r.fill(s, tui.CommitOption{}, nil)
		if want := []bool{true, false, true, true}; !slices.Equal(s.aiArgs(), want) {
			t.Errorf("ai of each form = %v, want %v", s.aiArgs(), want)
		}
	})

	t.Run("the key is off for the history picker", func(t *testing.T) {
		t.Parallel()

		var pickerView string
		picker := func(form *huh.Form) *stubFormRunner {
			form.Init()
			pickerView = form.View()

			return &stubFormRunner{} // "New blank commit"
		}
		r, s := newRig(t, aiSaysSubject), steps(history, picker, generates, submits)
		r.hs.rows = []HistoryRow{{Payload: []byte(`{"type":"feat","subject":"prev"}`), CreatedAt: time.Now()}}
		r.fill(s, tui.CommitOption{}, nil)

		if !strings.Contains(pickerView, "Pick a past commit:") {
			t.Errorf("the second form is not the picker:\n%s", pickerView)
		}
		if want := []bool{true, false, true, true}; !slices.Equal(s.aiArgs(), want) {
			t.Errorf("ai of each form = %v, want %v", s.aiArgs(), want)
		}
	})

	t.Run("the key is off without a filler", func(t *testing.T) {
		t.Parallel()

		r, s := newRig(t, aiSaysSubject), steps(submits)
		r.noAI(s)
		if want := []bool{false}; !slices.Equal(s.aiArgs(), want) {
			t.Errorf("ai of each form = %v, want %v", s.aiArgs(), want)
		}
	})

	t.Run("a ctrl+g reported with the key off never submits", func(t *testing.T) {
		t.Parallel()

		r, s := newRig(t, aiSaysSubject), steps(generates, submits)
		r.noAI(s)
		if len(s.calls) != 2 || len(r.hs.inserts) != 1 {
			t.Errorf("%d forms, %d messages saved; want 2, 1", len(s.calls), len(r.hs.inserts))
		}
	})

	t.Run("the text typed mid-field is sent and kept", func(t *testing.T) {
		t.Parallel()

		typed := func(form *huh.Form) *stubFormRunner {
			typeSubject(form, " typed")

			return generates(form)
		}
		r, s := newRig(t, aiSavesStdin), steps(typed, submits)
		msg, _ := r.fill(s, tui.CommitOption{}, nil)

		stdin, err := os.ReadFile(filepath.Join(r.src.dir, "stdin.txt"))
		if err != nil {
			t.Fatalf("the command did not run: %v", err)
		}
		if !strings.Contains(string(stdin), `"subject":"my change typed"`) {
			t.Errorf("the typed subject was not sent:\n%s", stdin)
		}
		if string(msg) != "feat: my change typed" {
			t.Errorf("message = %q, want feat: my change typed", msg)
		}
		if w := r.src.errBuf.String(); !strings.HasPrefix(w, "warning: ai: ") || strings.Count(w, "\n") != 1 {
			t.Errorf("Err = %q, want one warning line", w)
		}
	})

	toggled := func(form *huh.Form) *stubFormRunner {
		answerAll(form)

		return generates(form)
	}

	t.Run("a failing command gives the toggles back", func(t *testing.T) {
		t.Parallel()

		r, s := newRig(t, aiSavesStdin), steps(toggled, submits)
		_, opts := r.fill(s, tui.CommitOption{}, nil)
		if len(s.calls) != 2 {
			t.Fatalf("%d forms, want 2", len(s.calls))
		}
		if all, untracked := s.calls[1].classify(); !all || untracked || !opts.All {
			t.Errorf("reopened with --all = %v, untracked = %v; returned All = %v", all, untracked, opts.All)
		}
	})

	t.Run("the diff follows the toggles as they stand at the key", func(t *testing.T) {
		t.Parallel()

		r, s := newRig(t, aiSaysSubject), steps(toggled, submits)
		r.fill(s, tui.CommitOption{}, nil)
		if len(r.src.gotOpts) != 1 || !r.src.gotOpts[0].All {
			t.Errorf("Diff got %+v, want All", r.src.gotOpts)
		}
	})

	t.Run("the toggles survive the history detour", func(t *testing.T) {
		t.Parallel()

		toggledHistory := func(form *huh.Form) *stubFormRunner {
			answerAll(form)

			return history(form)
		}
		r, s := newRig(t, aiSaysSubject), steps(toggledHistory, submits, submits)
		r.fill(s, tui.CommitOption{}, nil)
		if len(s.calls) != 3 {
			t.Fatalf("%d forms, want 3", len(s.calls))
		}
		if all, untracked := s.calls[2].classify(); !all || untracked {
			t.Errorf("reopened with --all = %v, untracked = %v", all, untracked)
		}
	})

	t.Run("a prefilled footer survives", func(t *testing.T) {
		t.Parallel()

		r, s := newRig(t, aiSaysSubject), steps(generates, submits)
		msg, _ := r.fill(s, tui.CommitOption{}, map[string]any{"type": "feat", "footer": "Refs #12"})
		if string(msg) != "feat: from ai\n\nRefs #12" {
			t.Errorf("message = %q", msg)
		}
	})

	t.Run("a second generation returning what the form holds", func(t *testing.T) {
		t.Parallel()

		r, s := newRig(t, aiSaysSubject), steps(generates, generates, submits)
		msg, _ := r.fill(s, tui.CommitOption{}, nil)
		if len(s.calls) != 3 || string(msg) != "feat: from ai" || r.src.errBuf.Len() != 0 {
			t.Errorf("%d forms, message %q, Err = %q", len(s.calls), msg, r.src.errBuf.String())
		}
	})

	t.Run("MergeOnly survives", func(t *testing.T) {
		t.Parallel()

		r, s := newRig(t, aiSaysSubject), steps(generates, submits)
		r.fill(s, tui.CommitOption{MergeOnly: true, Authors: []string{"Ann <a@x>"}}, nil)
		if len(s.calls) != 2 {
			t.Fatalf("%d forms, want 2", len(s.calls))
		}
		view := optionsPageView(t, s.calls[1].form)
		if !strings.Contains(view, "--signoff") || strings.Contains(view, "--amend") {
			t.Errorf("the reopened form has not the merge options:\n%s", view)
		}
		if len(r.src.gotOpts) != 1 || !r.src.gotOpts[0].StagedOnly {
			t.Errorf("Diff got %+v, want StagedOnly", r.src.gotOpts)
		}
	})

	t.Run("Skip survives", func(t *testing.T) {
		t.Parallel()

		r, s := newRig(t, aiSaysSubject), steps(generates, submits)
		_, opts := r.fill(s, tui.CommitOption{Skip: true, CommitOptions: git.CommitOptions{All: true}}, nil)
		if !opts.Skip || !opts.All {
			t.Errorf("opts = %+v, want Skip and All", opts)
		}
	})
}
