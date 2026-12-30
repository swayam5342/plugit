package cli

import (
	"context"
	"os"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/clients"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/tui"
)

type pickResult struct {
	toolset  config.Toolset
	mode     string
	harParam string // a HAR param pattern chosen with t; the selection is unsaved
}

type pickInput struct {
	api      string
	tools    []model.Tool // as loaded; the picker prepares them with hidden
	hidden   []string     // fixed and credential parameter names
	prefix   string
	mode     string
	selected config.Toolset
	lint     func(config.Toolset) []core.Finding
	format   string // the manifest's source format: "har" offers t
	status   string // a first status line, for a reopened picker
	dirty    bool   // the reopened picker holds unsaved work
	// harParams are the HAR param patterns recorded and pending: the t
	// chooser applies them to a path first.
	harParams []string
}

// runPicker runs the terminal picker (SPEC §2.3). The picker draws on
// stdout: add and edit are interactive commands, never MCP servers.
func runPicker(ctx context.Context, in pickInput) (pickResult, error) {
	res, err := tui.RunPicker(ctx, tui.PickerInput{
		API:       in.api,
		Tools:     in.tools,
		Hidden:    in.hidden,
		Prefix:    in.prefix,
		Mode:      in.mode,
		Selected:  in.selected,
		Lint:      in.lint,
		Describe:  core.Describe,
		Format:    in.format,
		Status:    in.status,
		Dirty:     in.dirty,
		HARParams: in.harParams,
	}, os.Stdin, os.Stdout)
	return pickResult{toolset: res.Toolset, mode: res.Mode, harParam: res.HARParam}, err
}

// chooseClients returns the interactive client chooser for install and
// uninstall, or nil when stdin isn't a terminal.
func chooseClients(cmd *cobra.Command) func([]clientOption) ([]clients.Client, error) {
	in, ok := cmd.InOrStdin().(*os.File)
	if !ok || !term.IsTerminal(int(in.Fd())) { // #nosec G115 -- a file descriptor fits in int
		return nil
	}
	verb := cmd.Name()
	return func(opts []clientOption) ([]clients.Client, error) {
		choices := make([]tui.Choice, len(opts))
		for i, o := range opts {
			choices[i] = tui.Choice{Label: o.Info.Name, Detail: o.Where}
			if o.Detected {
				choices[i].Note = "detected"
			}
		}
		idx, err := tui.RunChooser(cmd.Context(), "plugit "+verb, "Choose the MCP clients (space to tick, enter to confirm)", choices, in, os.Stdout)
		if err != nil {
			return nil, err
		}
		out := make([]clients.Client, len(idx))
		for i, j := range idx {
			out[i] = opts[j].Info.ID
		}
		return out, nil
	}
}

// initialSelection preselects everything the mode lists when that fits the
// default budget, and nothing otherwise (a 1,000-op spec starts empty).
func initialSelection(tools []model.Tool, mode string) config.Toolset {
	ts := config.Toolset{Tools: map[string]config.ToolOverride{}}
	var listable []model.Tool
	for _, t := range tools {
		if core.ModeLists(t.Safety, core.Mode(mode)) {
			listable = append(listable, t)
		}
	}
	if len(listable) > defaultMaxTools {
		return ts
	}
	for _, t := range listable {
		ts.Tools[string(t.Key)] = config.ToolOverride{}
	}
	return ts
}
