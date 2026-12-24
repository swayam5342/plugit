package cli

import (
	"fmt"
	"io"
	"strings"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
)

// printAddSummary reports what add saved and what to do next: storing the
// credential (unless stored), a test call, installing it in a client.
func printAddSummary(w io.Writer, cfg *config.API, active core.Selected, hidden []string, stored bool) error {
	tools := active.Tools()
	writes := 0
	for _, t := range tools {
		if t.Safety != model.ReadOnly {
			writes++
		}
	}
	note := ""
	if writes > 0 && cfg.PolicyMode() == defaultMode {
		note = fmt.Sprintf(" (%d write tools are saved but not offered in read-only mode)", writes)
	}
	next := "  plugit install " + cfg.Name + "                         add it to Claude, Codex, Cursor, VS Code...\n"
	if !stored && cfg.Auth.Type != config.AuthNone && strings.HasPrefix(cfg.Auth.Secret, "keyring:") {
		next = "  plugit auth " + cfg.Name + "                          store the credential\n" + next
	}
	_, err := fmt.Fprintf(w, "Saved %s: %d tools, %s tokens, base URL %s%s.\n\nNext:\n%s  plugit try %s <tool>                       one test call\n",
		cfg.Name, len(tools), core.FormatTokens(core.EstimateTokens(active, hidden)), cfg.Endpoint, note, next, cfg.Name)
	return err
}
