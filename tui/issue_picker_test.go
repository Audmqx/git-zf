package tui

import (
	"strings"
	"testing"

	"github.com/piprim/git-zf/tracker"
)

func TestIssueTrackerPicker(t *testing.T) {
	t.Run("a single issue is picked without asking", func(t *testing.T) {
		selected := -1
		var branchType string
		f := Form(IssueTrackerPicker([]tracker.Issue{{ID: "42", Subject: "Answer"}}, &selected, []string{"feat"}, &branchType))
		f.Init()

		v := f.View()
		if strings.Contains(v, "Pick an issue") {
			t.Errorf("view asks to pick the only issue:\n%s", v)
		}
		for _, want := range []string{"Type:", "feat", "[42] Answer"} {
			if !strings.Contains(v, want) {
				t.Errorf("view misses %q:\n%s", want, v)
			}
		}
		if selected != 0 {
			t.Errorf("selected = %d, want 0", selected)
		}
	})

	t.Run("several issues are asked for", func(t *testing.T) {
		selected := -1
		var branchType string
		f := Form(IssueTrackerPicker([]tracker.Issue{{ID: "42"}, {ID: "43"}}, &selected, []string{"feat"}, &branchType))
		f.Init()

		if v := f.View(); !strings.Contains(v, "Pick an issue") {
			t.Errorf("view does not ask to pick an issue:\n%s", v)
		}
	})

	t.Run("no issue says so", func(t *testing.T) {
		selected := -1
		var branchType string
		f := Form(IssueTrackerPicker(nil, &selected, nil, &branchType))
		f.Init()

		if v := f.View(); !strings.Contains(v, "(no issues found)") {
			t.Errorf("view does not say no issue was found:\n%s", v)
		}
	})
}
