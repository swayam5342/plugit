package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/secrets"
	"github.com/swayam5342/plugit/internal/tui"
)

const maxShownBody = 4 << 10

type tryFlags struct {
	args []string
	yes  bool
}

type tryDeps struct {
	runDeps
	out     io.Writer
	confirm func(question string) (bool, error)
	form    func(ctx context.Context, in tui.TryInput) error
}

func newTryCmd(g *globalFlags, info BuildInfo) *cobra.Command {
	var f tryFlags
	var toolset string
	cmd := &cobra.Command{
		Use:   "try <name> <tool>",
		Short: "Call one tool once and print the request and response (secrets redacted)",
		Long: `Call one tool of a saved API, as an MCP client would, and print the
outgoing request and the tool result. Secrets are redacted.

<tool> is a tool name or an operation key such as "GET /pets/{id}". Arguments
are --arg name=value; values for non-string parameters are read as JSON
(--arg limit=2, --arg tags='["a","b"]').

On a terminal, leaving out --arg opens the Try it screen: a form with one
field per parameter, which shows the request and response for each call.

The API's policy applies: denied tools are refused, and tools that need
confirmation ask for it on the terminal (or pass --yes).`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := g.paths()
			if err != nil {
				return err
			}
			d := tryDeps{
				runDeps: runDeps{
					stderr:   cmd.ErrOrStderr(),
					resolver: secrets.NewResolver(),
					keyring:  secrets.OSKeyring{},
					parse:    core.Load,
					info:     info,
				},
				out: cmd.OutOrStdout(),
			}
			d.confirm = terminalConfirm(cmd)
			if len(f.args) == 0 && d.confirm != nil {
				if out, ok := cmd.OutOrStdout().(*os.File); ok && term.IsTerminal(int(out.Fd())) { // #nosec G115 -- a file descriptor fits in int
					d.form = func(ctx context.Context, in tui.TryInput) error { return tui.RunTryIt(ctx, in, cmd.InOrStdin(), out) }
				}
			}
			return tryTool(cmd.Context(), serveSettings{paths: p, name: args[0], toolset: toolset}, args[1], f, d)
		},
	}
	cmd.Flags().StringArrayVar(&f.args, "arg", nil, "tool argument name=value (repeatable)")
	cmd.Flags().BoolVar(&f.yes, "yes", false, "confirm the call if the tool's policy asks for confirmation (never overrides deny)")
	cmd.Flags().StringVar(&toolset, "toolset", defaultToolset, "toolset the tool belongs to")
	return cmd
}

// tryTool makes one call. It returns an error when the call is refused,
// fails, or the result is an error, so the exit status reflects it.
func tryTool(ctx context.Context, s serveSettings, toolName string, f tryFlags, d tryDeps) error {
	logger := slog.New(slog.NewTextHandler(d.stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	a, err := loadActive(ctx, s, d.runDeps, logger)
	if err != nil {
		return err
	}
	// Build the server once, as serve would, so a setup error shows before
	// any call and its warnings show once; every call of the session uses it.
	srv, err := newServer(ctx, a)
	if err != nil {
		return err
	}
	defer func() { _ = srv.Close() }()
	raw, err := findTool(a.server.Selected.Tools(), toolName, a.toolset)
	if err != nil {
		return err
	}
	t := core.Prepare(raw, a.hidden)

	decision, reason := core.Decide(t.Safety, core.Mode(a.cfg.PolicyMode()), a.cfg.Toolsets[a.toolset].Tools[string(t.Key)].Policy)
	if decision == core.DecisionDeny {
		return fmt.Errorf("%s: denied by policy: %s (see policy.mode and the toolset's policy overrides in plugit.yaml)", t.Name, reason)
	}
	if d.form != nil && len(f.args) == 0 {
		confirm := ""
		if decision == core.DecisionConfirm && !f.yes {
			confirm = "This tool needs confirmation"
			if reason != "" {
				confirm = strings.ToUpper(reason[:1]) + reason[1:]
			}
		}
		// The form asks for the confirmation itself before it sends.
		return d.form(ctx, tui.TryInput{API: a.cfg.Name, Tool: raw, Hidden: a.hidden, Mode: a.cfg.PolicyMode(), Confirm: confirm,
			Describe: core.Describe,
			Send: func(ctx context.Context, values map[string]string) tui.TryResult {
				return formSend(ctx, a, srv, t, values)
			}})
	}

	if decision == core.DecisionConfirm {
		ok := f.yes
		if !ok && d.confirm == nil {
			return fmt.Errorf("%s: %s and needs confirmation: run it from a terminal, or pass --yes", t.Name, reason)
		}
		if !ok {
			badge, target := core.Describe(t)
			if ok, err = d.confirm(fmt.Sprintf("%s (%s %s) %s. Make this call?", t.Name, badge, target, reason)); err != nil {
				return err
			}
		}
		if !ok {
			return fmt.Errorf("%s: not confirmed; no call made", t.Name)
		}
	}

	r, err := callTool(ctx, srv, t, f.args, d.out)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(d.out, "←\n%s\n", tui.SafeText(r.Text)); err != nil {
		return err
	}
	if r.IsError {
		return fmt.Errorf("%s returned an error result", t.Name)
	}
	return nil
}

// callTool turns name=value arguments into a call of t (prepared) and makes
// it, writing the redacted request to reqOut. Policy has already been
// checked, and a confirmation asked for, so the call is Confirmed.
func callTool(ctx context.Context, srv *core.Server, t model.Tool, kv []string, reqOut io.Writer) (core.CallResult, error) {
	args, err := parseTryArgs(t, kv)
	if err != nil {
		return core.CallResult{}, fmt.Errorf("%s: %w", t.Name, err)
	}
	printed := false
	var werr error
	r, err := srv.Invoke(ctx, t.Name, args, core.InvokeOptions{Confirmed: true, Trace: func(req core.TracedRequest) {
		printed = true
		if werr == nil {
			werr = printRequest(reqOut, req)
		}
	}})
	if err != nil && r == (core.CallResult{}) {
		return r, err // the zero CallResult: refused before trying the call (Invoke's contract)
	}
	if werr != nil {
		return r, werr
	}
	if !printed {
		if _, err := fmt.Fprintln(reqOut, "→ (no request sent)"); err != nil {
			return r, err
		}
	}
	return r, nil
}

// formSend is the Try it screen's Send: field values as typed become
// name=value arguments, exactly as with --arg.
func formSend(ctx context.Context, a *active, srv *core.Server, t model.Tool, values map[string]string) tui.TryResult {
	kv := make([]string, 0, len(values))
	for _, k := range slices.Sorted(maps.Keys(values)) {
		kv = append(kv, k+"="+values[k])
	}
	var req bytes.Buffer
	r, err := callTool(ctx, srv, t, kv, &req)
	if err != nil {
		return tui.TryResult{Request: a.redact(req.String()), Err: a.redact(err.Error())}
	}
	return tui.TryResult{Request: req.String(), Status: r.Status, Response: r.Text, IsError: r.IsError}
}

func findTool(tools []model.Tool, name, toolset string) (model.Tool, error) {
	for _, t := range tools {
		if t.Name == name || string(t.Key) == name {
			return t, nil
		}
	}
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Name)
	}
	slices.Sort(names)
	shown := names[:min(len(names), 20)]
	more := ""
	if len(names) > len(shown) {
		more = fmt.Sprintf(" and %d more", len(names)-len(shown))
	}
	return model.Tool{}, fmt.Errorf("no tool %q in toolset %s (tools: %s%s)", name, toolset, strings.Join(shown, ", "), more)
}

// parseTryArgs turns --arg name=value into arguments. Values for parameters
// whose schema isn't plainly a string are read as JSON when they parse, so
// --arg limit=2 is a number but --arg id=007 for a string id stays "007".
func parseTryArgs(t model.Tool, in []string) (map[string]any, error) {
	out := make(map[string]any, len(in))
	for _, kv := range in {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("--arg: expected name=value, got %q", safeName(kv))
		}
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("--arg %s given twice", k)
		}
		out[k] = v
		if isStringParam(t, k) {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(v))
		dec.UseNumber()
		var j any
		if dec.Decode(&j) != nil || (stringOrNull(t, k) && j != nil) {
			continue
		}
		if _, err := dec.Token(); errors.Is(err, io.EOF) { // nothing after the value
			out[k] = j
		}
	}
	return out, nil
}

func isStringParam(t model.Tool, name string) bool {
	types := paramTypes(t, name)
	return len(types) == 1 && types["string"]
}

// stringOrNull reports a nullable string: null is JSON, anything else text.
func stringOrNull(t model.Tool, name string) bool {
	types := paramTypes(t, name)
	return len(types) == 2 && types["string"] && types["null"]
}

func paramTypes(t model.Tool, name string) map[string]bool {
	types := map[string]bool{}
	for _, p := range t.Params {
		if p.Name == name && !p.Hidden {
			addSchemaTypes(p.Schema, types)
			break
		}
	}
	return types
}

// addSchemaTypes adds the JSON types schema names, through anyOf and oneOf,
// or "" for a schema that names none.
func addSchemaTypes(schema json.RawMessage, types map[string]bool) {
	var s struct {
		Type  any               `json:"type"`
		AnyOf []json.RawMessage `json:"anyOf"`
		OneOf []json.RawMessage `json:"oneOf"`
	}
	_ = json.Unmarshal(schema, &s) // not an object: names no type
	switch typ := s.Type.(type) {
	case string:
		types[typ] = true
	case []any:
		for _, v := range typ {
			name, _ := v.(string)
			types[name] = true
		}
	default:
		subs := slices.Concat(s.AnyOf, s.OneOf)
		if len(subs) == 0 {
			types[""] = true
		}
		for _, sub := range subs {
			addSchemaTypes(sub, types)
		}
	}
}

// printRequest writes req (already redacted) as try shows it: the method
// and URL, the headers, and the body up to maxShownBody bytes.
func printRequest(w io.Writer, req core.TracedRequest) error {
	var b strings.Builder
	fmt.Fprintf(&b, "→ %s %s\n", req.Method, req.URL)
	for _, k := range slices.Sorted(maps.Keys(req.Header)) {
		for _, v := range req.Header[k] {
			fmt.Fprintf(&b, "  %s: %s\n", k, v)
		}
	}
	if data := req.Body; len(data) > 0 {
		fmt.Fprintf(&b, "\n%s\n", bytes.TrimRight(data[:min(len(data), maxShownBody)], "\n"))
		if len(data) > maxShownBody {
			b.WriteString("[body truncated]\n")
		}
	}
	_, err := io.WriteString(w, tui.SafeText(b.String()))
	return err
}
