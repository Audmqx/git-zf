package commit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/piprim/git-zf/config"
	"github.com/piprim/git-zf/git"
	"github.com/piprim/git-zf/internal/pkg"
	"github.com/piprim/git-zf/tui"
)

// needSh skips a test whose command is a `sh -c` line where there is no sh.
func needSh(t *testing.T) {
	t.Helper()

	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not on PATH")
	}
}

// fakeAISource is a repository that has diff to show, in dir.
type fakeAISource struct {
	dir     string
	diff    string
	diffErr error
	// diffBlocks makes Diff wait for its context: given the wrong one, it
	// fails the case instead of hanging it.
	diffBlocks bool
	errBuf     *bytes.Buffer
	io         *pkg.IO
	gotOpts    []git.DiffOptions
}

func (f *fakeAISource) Diff(ctx context.Context, opts git.DiffOptions) (string, error) {
	f.gotOpts = append(f.gotOpts, opts)

	if f.diffBlocks {
		select {
		case <-ctx.Done():
			return "", ctx.Err() //nolint:wrapcheck // a test double
		case <-time.After(3 * time.Second):
			return "", errors.New("never cancelled")
		}
	}

	return f.diff, f.diffErr
}

func (f *fakeAISource) WorkingTreeRoot() string { return f.dir }
func (f *fakeAISource) IO() *pkg.IO             { return f.io }

// aiRig is a form of two types and two items, a repository whose diff is
// DIFFMARK, and a filler with short delays that no signal interrupts.
func aiRig(t *testing.T, aiCmd string) (*config.AppConfig, *fakeAISource, *aiFiller) {
	t.Helper()
	needSh(t)

	cfg := &config.AppConfig{
		CommitTypes: []config.CommitTypeOption{{Name: "feat"}, {Name: "fix"}},
		CommitMessage: config.CommitMessageConfig{
			Template: "{{.type}}: {{.subject}}{{with .footer}}\n\n{{.}}{{end}}",
			Items: []config.CommitItem{
				{Name: "subject", Form: "input"},
				{Name: "footer", Form: "multiline"},
			},
			AICmd: aiCmd,
		},
	}
	errBuf := &bytes.Buffer{}
	src := &fakeAISource{dir: t.TempDir(), diff: "DIFFMARK\n", errBuf: errBuf, io: &pkg.IO{Err: errBuf}}

	return cfg, src, &aiFiller{
		src:       src,
		timeout:   5 * time.Second,
		waitDelay: 100 * time.Millisecond,
		interrupt: context.WithCancel,
	}
}

// cancelAfter is an interrupt context whose ctrl+c comes after d.
func cancelAfter(d time.Duration) func(context.Context) (context.Context, context.CancelFunc) {
	return func(ctx context.Context) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(ctx)
		timer := time.AfterFunc(d, cancel)

		return ctx, func() {
			timer.Stop()
			cancel()
		}
	}
}

func aiAnswers() map[string]any {
	return map[string]any{"type": "feat", "subject": "old", "footer": "Refs #12"}
}

// The commands of the tests: shlex keeps a single-quoted script whole, and
// sh prints the JSON between the double quotes.
const (
	aiSaysFromAI  = `sh -c 'cat > stdin.txt; echo "{\"type\":\"fix\",\"subject\":\"from ai\"}"'`
	aiSaysX       = `sh -c 'echo "{\"subject\":\"x\"}"'`
	aiTouchesRan  = `sh -c 'touch ran'`
	aiFailsColour = `sh -c 'printf "\033[31mboom\033[0m\nsecond\n" >&2; exit 3'`
)

func TestAIFill(t *testing.T) {
	t.Parallel()

	// fill runs one generation on the rig's answers and fails the case when
	// it is not back within 2 s.
	fill := func(t *testing.T, cfg *config.AppConfig, g *aiFiller, opts tui.CommitOption) (map[string]any, error) {
		t.Helper()

		start := time.Now()
		got, err := g.fill(t.Context(), cfg, aiAnswers(), opts)
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("fill took %v, want under 2s", d)
		}

		return got, err
	}
	ran := func(t *testing.T, src *fakeAISource) bool {
		t.Helper()

		_, err := os.Stat(filepath.Join(src.dir, "ran"))

		return err == nil
	}
	read := func(t *testing.T, src *fakeAISource, name string) string {
		t.Helper()

		b, err := os.ReadFile(filepath.Join(src.dir, name))
		if err != nil {
			t.Fatalf("the command did not run in the tree root: %v", err)
		}

		return string(b)
	}

	t.Run("the answer fills the form's fields", func(t *testing.T) {
		t.Parallel()

		cfg, src, g := aiRig(t, aiSaysFromAI)
		got, err := fill(t, cfg, g, tui.CommitOption{})
		if err != nil {
			t.Fatalf("fill: %v", err)
		}
		if want := map[string]any{"type": "fix", "subject": "from ai", "footer": "Refs #12"}; !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}

		stdin, last := read(t, src, "stdin.txt"), -1
		for _, s := range []string{"JSON schema:", `"footer":"Refs #12"`, "DIFFMARK"} {
			i := strings.Index(stdin, s)
			if i <= last {
				t.Errorf("%q at %d, want after %d in:\n%s", s, i, last, stdin)
			}
			last = i
		}
	})

	for name, arg := range map[string]string{"": "{schema}", "--s=": "--s={schema}"} {
		t.Run("{schema} is one argument, written as "+arg, func(t *testing.T) {
			t.Parallel()

			cfg, src, g := aiRig(t, `sh -c 'printf %s "$1" > schema.txt; echo "{\"subject\":\"x\"}"' sh `+arg)
			if _, err := fill(t, cfg, g, tui.CommitOption{}); err != nil {
				t.Fatalf("fill: %v", err)
			}
			want, err := json.Marshal(aiSchema(cfg))
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if got := read(t, src, "schema.txt"); got != name+string(want) {
				t.Errorf("schema argument = %q, want %q", got, name+string(want))
			}
		})
	}

	t.Run("the toggles reach the diff", func(t *testing.T) {
		t.Parallel()

		cfg, src, g := aiRig(t, aiSaysX)
		opts := tui.CommitOption{CommitOptions: git.CommitOptions{All: true, Amend: true, IncludeUntracked: true}}
		if _, err := fill(t, cfg, g, opts); err != nil {
			t.Fatalf("fill: %v", err)
		}
		if want := (git.DiffOptions{All: true, Amend: true, IncludeUntracked: true}); len(src.gotOpts) != 1 || src.gotOpts[0] != want {
			t.Errorf("Diff got %+v, want one call with %+v", src.gotOpts, want)
		}
	})

	t.Run("a merge asks for the staged diff", func(t *testing.T) {
		t.Parallel()

		cfg, src, g := aiRig(t, aiSaysX)
		if _, err := fill(t, cfg, g, tui.CommitOption{MergeOnly: true}); err != nil {
			t.Fatalf("fill: %v", err)
		}
		if len(src.gotOpts) != 1 || !src.gotOpts[0].StagedOnly {
			t.Errorf("Diff got %+v, want StagedOnly", src.gotOpts)
		}
	})

	t.Run("an unsplittable ai-cmd", func(t *testing.T) {
		t.Parallel()

		cfg, src, g := aiRig(t, "claude 'oops")
		_, err := fill(t, cfg, g, tui.CommitOption{})
		if err == nil || !strings.HasPrefix(err.Error(), "ai-cmd: ") {
			t.Errorf("err = %v, want an ai-cmd: error", err)
		}
		if len(src.gotOpts) != 0 {
			t.Error("the diff was computed for a command that cannot run")
		}
	})

	// reason is a case that fails with exactly these words.
	type reason struct {
		name, cmd, want string
		arrange         func(*fakeAISource, *aiFiller)
		notRun          bool // the command must not have run (it would touch ran)
	}
	for _, tc := range []reason{
		{
			name: "the diff fails", cmd: aiTouchesRan, want: "diff: boom", notRun: true,
			arrange: func(src *fakeAISource, _ *aiFiller) { src.diffErr = errors.New("boom") },
		},
		{
			name: "a cancel during the diff", cmd: aiTouchesRan, want: "cancelled", notRun: true,
			arrange: func(src *fakeAISource, g *aiFiller) {
				src.diffBlocks, g.interrupt = true, cancelAfter(50*time.Millisecond)
			},
		},
		{
			name: "a cancel that lands just after git died", cmd: aiTouchesRan, want: "cancelled", notRun: true,
			arrange: func(src *fakeAISource, g *aiFiller) {
				src.diffErr, g.interrupt = errors.New("signal: interrupt"), cancelAfter(20*time.Millisecond)
			},
		},
		{
			name: "an empty diff runs nothing", cmd: aiTouchesRan, want: "nothing to describe", notRun: true,
			arrange: func(src *fakeAISource, _ *aiFiller) { src.diff = "" },
		},
		{
			name: "a blank diff runs nothing", cmd: aiTouchesRan, want: "nothing to describe", notRun: true,
			arrange: func(src *fakeAISource, _ *aiFiller) { src.diff = " \n" },
		},
		{name: "non-zero exit with coloured stderr", cmd: aiFailsColour, want: "sh: exit status 3: boom"},
		{name: "non-zero exit with no stderr", cmd: `sh -c 'exit 4'`, want: "sh: exit status 4"},
		{
			name: "a timeout", cmd: "sleep 5", want: "sleep: timed out after 50ms",
			arrange: func(_ *fakeAISource, g *aiFiller) { g.timeout = 50 * time.Millisecond },
		},
		{
			name: "a cancel", cmd: "sleep 5", want: "cancelled",
			arrange: func(_ *fakeAISource, g *aiFiller) { g.interrupt = cancelAfter(50 * time.Millisecond) },
		},
		{
			name: "a cancel that lands just after the command died", cmd: `sh -c 'exit 130'`, want: "cancelled",
			arrange: func(_ *fakeAISource, g *aiFiller) { g.interrupt = cancelAfter(20 * time.Millisecond) },
		},
		{
			// The command exited 0 and its answer is whole, but the user
			// gave up while a leftover child still held the pipes.
			name: "a cancel while a grandchild keeps the pipes open", want: "cancelled",
			cmd: `sh -c 'echo "{\"subject\":\"x\"}"; sleep 5 &'`,
			arrange: func(_ *fakeAISource, g *aiFiller) {
				g.waitDelay, g.interrupt = 400*time.Millisecond, cancelAfter(150*time.Millisecond)
			},
		},
		{
			name: "an error envelope", want: "the command reported an error: Credit balance is too low",
			cmd: `sh -c 'echo "{\"is_error\":true,\"result\":\"Credit balance is too low\"}"'`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg, src, g := aiRig(t, tc.cmd)
			if tc.arrange != nil {
				tc.arrange(src, g)
			}
			got, err := fill(t, cfg, g, tui.CommitOption{})
			if err == nil || err.Error() != tc.want {
				t.Errorf("got %v, %v; want the error %q", got, err, tc.want)
			}
			if tc.notRun && ran(t, src) {
				t.Error("the command ran")
			}
		})
	}

	t.Run("the command does not exist", func(t *testing.T) {
		t.Parallel()

		cfg, _, g := aiRig(t, "/nonexistent/zf-ai")
		if _, err := fill(t, cfg, g, tui.CommitOption{}); err == nil || !strings.Contains(err.Error(), "zf-ai") {
			t.Errorf("err = %v, want one naming zf-ai", err)
		}
	})

	t.Run("a huge stderr line is cut", func(t *testing.T) {
		t.Parallel()

		cfg, _, g := aiRig(t, `sh -c 'head -c 300000 /dev/zero | tr "\0" x >&2; exit 1'`)
		_, err := fill(t, cfg, g, tui.CommitOption{})
		if err == nil || !strings.HasPrefix(err.Error(), "sh: exit status 1: xxx") {
			t.Fatalf("err = %.80v, want the exit status and the start of stderr", err)
		}
		if n := utf8.RuneCountInString(err.Error()); n > aiErrLineMax+40 {
			t.Errorf("the reason is %d runes long, want at most %d", n, aiErrLineMax+40)
		}
	})

	t.Run("a grandchild that keeps the pipes open", func(t *testing.T) {
		t.Parallel()

		cfg, _, g := aiRig(t, `sh -c 'echo "{\"subject\":\"x\"}"; sleep 5 &'`)
		got, err := fill(t, cfg, g, tui.CommitOption{})
		if err != nil || got["subject"] != "x" {
			t.Errorf("got %v, %v; want the answer already printed", got, err)
		}
	})

	for name, cmd := range map[string]string{
		"no JSON":             `sh -c 'echo hello'`,
		"stdout over the cap": `sh -c 'head -c 2000000 /dev/zero | tr "\0" x'`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg, _, g := aiRig(t, cmd)
			if got, err := fill(t, cfg, g, tui.CommitOption{}); !errors.Is(err, errAINoJSON) {
				t.Errorf("got %v, %v; want errAINoJSON", got, err)
			}
		})
	}

	for name, cmd := range map[string]string{
		"an empty object":    `sh -c 'echo "{}"'`,
		"unknown keys alone": `sh -c 'echo "{\"nope\":\"x\"}"'`,
	} {
		t.Run(name+" is no usable field", func(t *testing.T) {
			t.Parallel()

			cfg, _, g := aiRig(t, cmd)
			if got, err := fill(t, cfg, g, tui.CommitOption{}); !errors.Is(err, errAINoField) {
				t.Errorf("got %v, %v; want errAINoField", got, err)
			}
		})
	}

	t.Run("the values the form already holds are a success", func(t *testing.T) {
		t.Parallel()

		cfg, _, g := aiRig(t, `sh -c 'echo "{\"type\":\"feat\",\"subject\":\"old\"}"'`)
		got, err := fill(t, cfg, g, tui.CommitOption{})
		if err != nil || !reflect.DeepEqual(got, aiAnswers()) {
			t.Errorf("got %v, %v; want the answers, nil", got, err)
		}
	})
}

func TestAIStep(t *testing.T) {
	t.Parallel()

	t.Run("a failure is one warning line and the answers as they were", func(t *testing.T) {
		t.Parallel()

		cfg, src, g := aiRig(t, aiFailsColour)
		got := g.step(t.Context(), cfg, aiAnswers(), tui.CommitOption{})
		if !reflect.DeepEqual(got, aiAnswers()) {
			t.Errorf("got %v, want the answers untouched", got)
		}
		if want := "warning: ai: sh: exit status 3: boom\n"; src.errBuf.String() != want {
			t.Errorf("Err = %q, want %q", src.errBuf.String(), want)
		}
	})

	t.Run("a success writes nothing", func(t *testing.T) {
		t.Parallel()

		cfg, src, g := aiRig(t, aiSaysX)
		got := g.step(t.Context(), cfg, aiAnswers(), tui.CommitOption{})
		if got["subject"] != "x" || src.errBuf.Len() != 0 {
			t.Errorf("got %v, Err = %q", got, src.errBuf.String())
		}
	})

	t.Run("a reason cannot forge a second line", func(t *testing.T) {
		t.Parallel()

		cfg, src, g := aiRig(t, aiSaysX)
		src.diffErr = errors.New("a\nb\x1b[2J")
		g.step(t.Context(), cfg, aiAnswers(), tui.CommitOption{})
		if want := "warning: ai: diff: a b[2J\n"; src.errBuf.String() != want {
			t.Errorf("Err = %q, want %q", src.errBuf.String(), want)
		}
	})
}

func TestNewAIFiller(t *testing.T) {
	t.Parallel()

	on := &config.AppConfig{CommitMessage: config.CommitMessageConfig{AICmd: "agent --print"}}

	t.Run("nil without a source", func(t *testing.T) {
		t.Parallel()

		if newAIFiller(nil, on) != nil {
			t.Error("a filler without a repository")
		}
	})

	for name, cmd := range map[string]string{"empty": "", "blank": "  \t"} {
		t.Run("nil for an "+name+" ai-cmd", func(t *testing.T) {
			t.Parallel()

			cfg := &config.AppConfig{CommitMessage: config.CommitMessageConfig{AICmd: cmd}}
			if newAIFiller(&fakeAISource{}, cfg) != nil {
				t.Error("a filler with the feature off")
			}
		})
	}

	t.Run("the production delays and interrupt", func(t *testing.T) {
		t.Parallel()

		g := newAIFiller(&fakeAISource{}, on)
		if g == nil || g.timeout != aiTimeout || g.waitDelay != aiWaitDelay || g.interrupt == nil {
			t.Errorf("filler = %+v", g)
		}
	})
}
