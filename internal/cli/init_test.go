package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitZshAutosuggestFollowsConfig(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh not available")
	}

	setCLITestHomes(t)

	// Sourcing the script reports the registered pre-redraw hooks and the line length limit
	// the editor applies.
	const probe = `unset ZGOD_SUGGEST_MAXLENGTH
source "$1"
zstyle -a zle-line-pre-redraw widgets hooks
print -rn -- "${hooks[*]}|${ZGOD_SUGGEST_MAXLENGTH-}"`

	for _, test := range []struct {
		name string
		set  []string
		want string
	}{
		{"default", nil, "1:__zgod_suggest_pre_redraw|200"},
		{"disabled", []string{"suggest.enable_autosuggest=false"}, "|"},
		{"custom max length", []string{"suggest.max_length=42"}, "1:__zgod_suggest_pre_redraw|42"},
		{"unlimited", []string{"suggest.max_length=0"}, "1:__zgod_suggest_pre_redraw|0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := []string{"init", "zsh", "--no-config"}
			for _, assignment := range test.set {
				args = append(args, "--set", assignment)
			}

			var out, diagnostics bytes.Buffer
			executeSuccessfully(t, args, "", &out, &diagnostics)

			scriptPath := filepath.Join(t.TempDir(), "init.zsh")
			if err := os.WriteFile(scriptPath, out.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}

			cmd := exec.CommandContext(t.Context(), "zsh", "-f", "-c", probe, "zsh", scriptPath)
			cmd.Stdin = strings.NewReader("")

			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("sourcing the init script failed: %v\n%s", err, output)
			}

			if got := string(output); got != test.want {
				t.Fatalf("hooks|max length = %q, want %q", got, test.want)
			}
		})
	}
}
