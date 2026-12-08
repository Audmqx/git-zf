package commit

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/piprim/git-zf/config"
)

// aiCfg is a customised form: two types, and one item of every kind, the two
// the form skips included.
func aiCfg() *config.AppConfig {
	return &config.AppConfig{
		CommitTypes: []config.CommitTypeOption{
			{Name: "feat", Desc: "A new feature"},
			{Name: "fix", Desc: "A bug fix"},
		},
		CommitMessage: config.CommitMessageConfig{
			Items: []config.CommitItem{
				{Name: "scope", Form: "input", Desc: "Scope (users, db, poll…):"},
				{Name: "subject", Form: "input", Required: true, Desc: "Concise description, no final dot:"},
				{
					Name: "kind", Form: "select", Required: true, Desc: "Kind of change",
					Options: []config.CommitItemOption{{Name: "api", Desc: "The public API"}, {Name: "ui", Desc: "The interface"}},
				},
				{Name: "body", Form: "multiline", Desc: "Motivation for the change:"},
				{Name: "odd", Form: "checkbox", Required: true, Desc: "ODD-DESC"},
				{Name: "none", Form: "select", Required: true, Desc: "NONE-DESC"},
			},
		},
	}
}

func TestAISchema(t *testing.T) {
	t.Parallel()

	properties := func(t *testing.T, cfg *config.AppConfig) map[string]any {
		t.Helper()

		p, ok := aiSchema(cfg)["properties"].(map[string]any)
		if !ok {
			t.Fatalf("no properties in %v", aiSchema(cfg))
		}

		return p
	}

	t.Run("custom types and items", func(t *testing.T) {
		t.Parallel()

		const want = `{"additionalProperties":false,"properties":{"body":{"type":"string"},` +
			`"kind":{"enum":["api","ui"],"type":"string"},"scope":{"type":"string"},"subject":{"type":"string"},` +
			`"type":{"enum":["feat","fix"],"type":"string"}},"required":["type","subject","kind"],"type":"object"}`

		got, err := json.Marshal(aiSchema(aiCfg()))
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		if string(got) != want {
			t.Errorf("schema =\n%s\nwant\n%s", got, want)
		}
	})

	t.Run("empty commit-types fall back to feat, as the form does", func(t *testing.T) {
		t.Parallel()

		cfg := aiCfg()
		cfg.CommitTypes = nil
		typ, _ := properties(t, cfg)["type"].(map[string]any)
		if !reflect.DeepEqual(typ["enum"], []string{"feat"}) {
			t.Errorf("type enum = %v, want [feat]", typ["enum"])
		}
	})

	t.Run("an item of unknown form is skipped", func(t *testing.T) {
		t.Parallel()

		if _, ok := properties(t, aiCfg())["odd"]; ok {
			t.Error("the schema has a property for an item the form skips")
		}
	})

	t.Run("a select without options is skipped", func(t *testing.T) {
		t.Parallel()

		if _, ok := properties(t, aiCfg())["none"]; ok {
			t.Error("the schema has a property with an empty enum")
		}
	})
}

func TestAIPrompt(t *testing.T) {
	t.Parallel()

	schema := []byte(`{"SCHEMAMARK":true}`)
	answers := map[string]any{"type": "fix", "scope": "", "body": "Refs #12", "odd": "ODD-VALUE"}
	got := string(aiPrompt(aiCfg(), schema, answers, "DIFFMARK"))

	t.Run("the order is instruction, schema, answers, diff", func(t *testing.T) {
		t.Parallel()

		last := -1
		for _, s := range []string{"Write a git commit message", "JSON schema:", "Current answers:", "Diff:", "DIFFMARK"} {
			i := strings.Index(got, s)
			if i <= last {
				t.Errorf("%q at %d, want after %d in:\n%s", s, i, last, got)
			}
			last = i
		}
		if !strings.HasSuffix(got, "DIFFMARK\n") {
			t.Errorf("the input does not end with the diff: …%q", got[max(0, len(got)-40):])
		}
	})

	t.Run("the writing rules are quoted", func(t *testing.T) {
		t.Parallel()

		for _, s := range []string{
			"- feat: A new feature", "- fix: A bug fix",
			"- scope: Scope (users, db, poll…):",
			"- subject (required): Concise description, no final dot:",
			"- kind (required): Kind of change; one of", "- api: The public API", "- ui: The interface",
			"- body: Motivation for the change:",
		} {
			if !strings.Contains(got, s) {
				t.Errorf("no %q in:\n%s", s, got)
			}
		}
	})

	t.Run("an item the form skips is not described", func(t *testing.T) {
		t.Parallel()

		for _, s := range []string{"ODD-DESC", "NONE-DESC", "ODD-VALUE"} {
			if strings.Contains(got, s) {
				t.Errorf("%q in:\n%s", s, got)
			}
		}
	})

	t.Run("the answers are sent", func(t *testing.T) {
		t.Parallel()

		if !strings.Contains(got, `"body":"Refs #12"`) || !strings.Contains(got, `"type":"fix"`) {
			t.Errorf("the current answers are not in:\n%s", got)
		}
	})

	t.Run("the schema is sent", func(t *testing.T) {
		t.Parallel()

		if !bytes.Contains([]byte(got), schema) {
			t.Errorf("the schema is not in:\n%s", got)
		}
	})
}

func TestParseAIOutput(t *testing.T) {
	t.Parallel()

	const (
		fence = "```"
		p     = `{"type":"fix","subject":"y"}`
		// b is a message whose body holds a code block, as a real answer
		// writes it: the newlines are JSON escapes.
		b = `{"type":"fix","subject":"y","body":"Example:\n` + fence + `\nfoo()\n` + fence + `"}`
	)
	wantP := map[string]any{"type": "fix", "subject": "y"}
	wantB := map[string]any{"type": "fix", "subject": "y", "body": "Example:\n" + fence + "\nfoo()\n" + fence}

	quoted := func(s string) string {
		q, err := json.Marshal(s)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}

		return string(q)
	}
	pretty, err := json.MarshalIndent(wantB, "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent: %v", err)
	}

	for _, tc := range []struct {
		name, out string
		want      map[string]any
	}{
		{"the object itself", p, wantP},
		{"surrounding whitespace", "\n  " + p + "\n\n", wantP},
		{"an envelope with structured_output", `{"type":"result","is_error":false,"result":"","structured_output":` + p + `}`, wantP},
		{"an envelope whose result is the object as a string", `{"type":"result","result":` + quoted(p) + `}`, wantP},
		{
			"an envelope whose result holds the object in a fence",
			`{"type":"result","result":` + quoted(fence+"json\n"+p+"\n"+fence) + `}`, wantP,
		},
		{"a fenced object", fence + "json\n" + p + "\n" + fence, wantP},
		{"a fence with prose around it", "Here it is:\n" + fence + "\n" + p + "\n" + fence + "\nDone.", wantP},
		{"a body holding a fence, raw", b, wantB},
		{"a body holding a fence, fenced", fence + "json\n" + b + "\n" + fence, wantB},
		{"a body holding a fence, in an envelope", `{"type":"result","result":` + quoted(b) + `}`, wantB},
		{"a body holding a fence, pretty-printed in a fence", fence + "json\n" + string(pretty) + "\n" + fence, wantB},
		{"an empty error member is no error", `{"error":"","type":"fix"}`, map[string]any{"error": "", "type": "fix"}},
		{"a null error member is no error", `{"error":null,"type":"fix"}`, map[string]any{"error": nil, "type": "fix"}},
		{
			"a result that is prose leaves the object itself",
			`{"type":"result","result":"Sure, here is a message"}`,
			map[string]any{"type": "result", "result": "Sure, here is a message"},
		},
		{"an empty object", `{}`, map[string]any{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseAIOutput([]byte(tc.out))
			if err != nil {
				t.Fatalf("parseAIOutput: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}

	for name, out := range map[string]string{
		"a fence never closed":         fence + "json\n" + p + " " + fence,
		"null":                         "null",
		"prose":                        "not json",
		"an array":                     "[1,2]",
		"a string":                     `"text"`,
		"nothing":                      "",
		"an object followed by a word": p + "trailing",
		"a fence holding prose":        fence + "\nnot json\n" + fence,
	} {
		t.Run(name+" is no JSON object", func(t *testing.T) {
			t.Parallel()

			if got, err := parseAIOutput([]byte(out)); !errors.Is(err, errAINoJSON) {
				t.Errorf("got %v, %v; want errAINoJSON", got, err)
			}
		})
	}

	for _, tc := range []struct{ name, out, want string }{
		{
			"is_error with a plain-text result", `{"is_error":true,"result":"Credit balance is too low"}`,
			"the command reported an error: Credit balance is too low",
		},
		{"an error string", `{"error":"rate limited"}`, "the command reported an error: rate limited"},
		{"an error object", `{"error":{"message":"overloaded"}}`, "the command reported an error: overloaded"},
		{"an error with no text", `{"is_error":true}`, "the command reported an error"},
		{
			"an error text cannot forge a line or colour the terminal",
			`{"error":"a\u001b[31mb\nsecond"}`, "the command reported an error: ab",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseAIOutput([]byte(tc.out))
			if err == nil || err.Error() != tc.want {
				t.Errorf("got %v, %v; want the error %q", got, err, tc.want)
			}
		})
	}
}

func TestOverlayAI(t *testing.T) {
	t.Parallel()

	cfg := func() *config.AppConfig {
		return &config.AppConfig{
			CommitTypes: []config.CommitTypeOption{{Name: "feat"}, {Name: "fix"}},
			CommitMessage: config.CommitMessageConfig{Items: []config.CommitItem{
				{Name: "subject", Form: "input"},
				{Name: "kind", Form: "select", Options: []config.CommitItemOption{{Name: "api"}, {Name: "ui"}}},
				{Name: "body", Form: "multiline"},
				{Name: "footer", Form: "multiline"},
				{Name: "odd", Form: "checkbox"},
			}},
		}
	}
	answers := func() map[string]any {
		return map[string]any{
			"type": "feat", "subject": "old", "kind": "api", "body": "", "footer": "Refs #12", "odd": "kept",
		}
	}
	// with is the answers with some fields changed.
	with := func(kv ...string) map[string]any {
		m := answers()
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}

		return m
	}

	for _, tc := range []struct {
		name    string
		payload map[string]any
		want    map[string]any
		used    bool
	}{
		{"a value replaces the current one", map[string]any{"subject": "new"}, with("subject", "new"), true},
		{
			"a prefilled footer survives an empty value",
			map[string]any{"subject": "new", "footer": ""}, with("subject", "new"), true,
		},
		{
			"a prefilled footer survives a whitespace-only value",
			map[string]any{"subject": "new", "footer": " \n\t "}, with("subject", "new"), true,
		},
		{"an unknown type keeps the prior one", map[string]any{"type": "nope", "subject": "new"}, with("subject", "new"), true},
		{"a type is trimmed", map[string]any{"type": "fix\n"}, with("type", "fix"), true},
		{"an unknown select option keeps the prior one", map[string]any{"kind": "cli"}, answers(), false},
		{"a select option", map[string]any{"kind": "ui"}, with("kind", "ui"), true},
		{
			"control characters are stripped",
			map[string]any{"subject": "a\x1b[31mb\x07c"}, with("subject", "a[31mbc"), true,
		},
		{"a newline in an input field is a space", map[string]any{"subject": "two\nlines"}, with("subject", "two lines"), true},
		{"a multiline field keeps its newlines", map[string]any{"body": "l1\r\nl2\x1b[0m"}, with("body", "l1\nl2[0m"), true},
		{"a value that is not a string is ignored", map[string]any{"subject": 7, "body": nil}, answers(), false},
		{"an empty payload", map[string]any{}, answers(), false},
		{"an unknown key", map[string]any{"unknown": "x"}, answers(), false},
		{"an item the form skips is never written", map[string]any{"odd": "x"}, answers(), false},
		{"the values the form already holds count", answers(), answers(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			before := answers()
			got, used := overlayAI(cfg(), before, tc.payload)
			if !reflect.DeepEqual(got, tc.want) || used != tc.used {
				t.Errorf("got %v, %v; want %v, %v", got, used, tc.want, tc.used)
			}
			if !reflect.DeepEqual(before, answers()) {
				t.Errorf("the answers were modified: %v", before)
			}
		})
	}

	t.Run("feat counts when commit-types is empty", func(t *testing.T) {
		t.Parallel()

		c := cfg()
		c.CommitTypes = nil
		if got, used := overlayAI(c, map[string]any{}, map[string]any{"type": "feat"}); !used || got["type"] != "feat" {
			t.Errorf("got %v, %v", got, used)
		}
	})
}
