package config_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/piprim/git-zf/config"
)

func TestLoad_AICmd(t *testing.T) {
	t.Parallel()

	load := func(t *testing.T, blob string) *config.AppConfig {
		t.Helper()

		cfg, err := config.Load(writeTOML(t, blob))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}

		return cfg
	}

	t.Run("defaults", func(t *testing.T) {
		t.Parallel()

		cfg, err := config.Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.CommitMessage.AICmd != "" || cfg.CommitMessage.AIEnabled() {
			t.Errorf("AICmd = %q, AIEnabled = %v, want off", cfg.CommitMessage.AICmd, cfg.CommitMessage.AIEnabled())
		}
	})

	t.Run("config init shows the key", func(t *testing.T) {
		t.Parallel()

		if !bytes.Contains(config.DefaultTOML(), []byte(`ai-cmd = ""`)) {
			t.Error(`DefaultTOML has no ai-cmd = ""`)
		}
	})

	t.Run("config show shows the key", func(t *testing.T) {
		t.Parallel()

		cfg, err := config.Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		b, err := json.Marshal(cfg.CommitMessage)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		if !bytes.Contains(b, []byte(`"ai-cmd":""`)) {
			t.Errorf(`no "ai-cmd":"" in %s`, b)
		}
	})

	t.Run("a file sets it", func(t *testing.T) {
		t.Parallel()

		cfg := load(t, "[commit-message]\nai-cmd = \"claude -p\"\n")
		if cfg.CommitMessage.AICmd != "claude -p" || !cfg.CommitMessage.AIEnabled() {
			t.Errorf("AICmd = %q, AIEnabled = %v", cfg.CommitMessage.AICmd, cfg.CommitMessage.AIEnabled())
		}
		if len(cfg.CommitMessage.Items) != 4 {
			t.Errorf("Items len = %d, want 4: the key must not reset the items", len(cfg.CommitMessage.Items))
		}
	})

	t.Run("an unsplittable value loads", func(t *testing.T) {
		t.Parallel()

		if cfg := load(t, "[commit-message]\nai-cmd = \"claude 'oops\"\n"); !cfg.CommitMessage.AIEnabled() {
			t.Error("AIEnabled = false, want true")
		}
	})

	t.Run("blank is off", func(t *testing.T) {
		t.Parallel()

		if cfg := load(t, "[commit-message]\nai-cmd = \"   \"\n"); cfg.CommitMessage.AIEnabled() {
			t.Error("AIEnabled = true for a blank ai-cmd")
		}
	})
}

func TestAIArgs(t *testing.T) {
	t.Parallel()

	const schema = `{"a":"b c","d":"it's"}`

	for _, tc := range []struct {
		name, cmd string
		want      []string
	}{
		{"the schema is its own argument", "claude -p --json-schema {schema}", []string{"claude", "-p", "--json-schema", schema}},
		{"the schema inside an argument", "claude -p --json-schema={schema}", []string{"claude", "-p", "--json-schema=" + schema}},
		{"no placeholder", "agy --quiet", []string{"agy", "--quiet"}},
		{"a quoted script is one token", "sh -c 'cat >/dev/null; echo {}'", []string{"sh", "-c", "cat >/dev/null; echo {}"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := (&config.CommitMessageConfig{AICmd: tc.cmd}).AIArgs(schema)
			if err != nil {
				t.Fatalf("AIArgs: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("AIArgs = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("an unsplittable line is an error", func(t *testing.T) {
		t.Parallel()

		_, err := (&config.CommitMessageConfig{AICmd: "claude 'oops"}).AIArgs(schema)
		if err == nil || !strings.HasPrefix(err.Error(), "ai-cmd: ") {
			t.Errorf("err = %v, want an ai-cmd: error", err)
		}
	})

	t.Run("a comment alone is no command", func(t *testing.T) {
		t.Parallel()

		_, err := (&config.CommitMessageConfig{AICmd: "# only a comment"}).AIArgs(schema)
		if err == nil || err.Error() != "ai-cmd: no command" {
			t.Errorf("err = %v, want ai-cmd: no command", err)
		}
	})
}
