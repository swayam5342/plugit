// Package curate turns a parsed manifest and a Selection into the active
// toolset: which tools are served, under which names and
// descriptions, with which per-tool policy. It is pure: no I/O.
package curate

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/swayam5342/plugit/core/internal/naming"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/model"
)

// ErrNameConflict means the final tool names clash or don't fit.
var ErrNameConflict = errors.New("tool name conflict")

// Selected is one active tool.
type Selected struct {
	Tool     model.Tool
	Override policy.Override
}

// Override customizes one tool. Empty fields keep the generated value.
type Override struct {
	Name, Description, Policy, RateLimit string
	ResponseFields, LintIgnore           []string
}

// Selection says which tools a toolset serves: listed keys with their
// overrides, and the include_tags, methods and safety filters.
type Selection struct {
	Tools                        map[model.OpKey]Override
	IncludeTags, Methods, Safety []string
}

// Result is the active toolset.
type Result struct {
	Tools   []Selected
	Missing []model.OpKey
}

// Apply selects tools from all (a manifest's tools, already named with
// prefix) according to sel (SPEC §9 item 6):
//
//   - a tool is selected when its key is listed in sel.Tools;
//   - include_tags and methods narrow the selection, or, when no keys are
//     listed, select from the whole manifest;
//   - a toolset with neither selects nothing.
//
// A name override gets the prefix too (§9 item 7). Override descriptions are
// cleaned like spec text. Final names must be unique case-insensitively.
func Apply(all []model.Tool, sel Selection, prefix string) (Result, error) {
	res := Select(all, sel, prefix)
	if err := CheckNames(res.Tools); err != nil {
		return Result{}, err
	}
	return res, nil
}

// Select is Apply without the final name check: clashing or overlong
// names are returned as they are (lint reports them all).
func Select(all []model.Tool, sel Selection, prefix string) Result {
	var res Result
	listed := len(sel.Tools) > 0
	if !listed && len(sel.IncludeTags) == 0 && len(sel.Methods) == 0 && len(sel.Safety) == 0 {
		return res
	}

	present := make(map[model.OpKey]bool, len(all))
	for _, t := range all {
		present[t.Key] = true
		o, ok := sel.Tools[t.Key]
		if listed && !ok {
			continue
		}
		if !matchesFilters(t, sel) {
			continue
		}
		if o.Name != "" {
			t.Name = o.Name
			if prefix != "" {
				t.Name = prefix + "_" + o.Name
			}
		}
		if o.Description != "" {
			t.Description = naming.CleanText(o.Description, naming.DefaultMaxDescription)
		}
		res.Tools = append(res.Tools, Selected{Tool: t, Override: policy.Override(o.Policy)})
	}
	for key := range sel.Tools {
		if !present[key] {
			res.Missing = append(res.Missing, key)
		}
	}
	slices.Sort(res.Missing)
	return res
}

func matchesFilters(t model.Tool, sel Selection) bool {
	if len(sel.Safety) > 0 && !slices.ContainsFunc(sel.Safety, func(s string) bool {
		sf, ok := model.ParseSafety(s)
		return ok && sf == t.Safety
	}) {
		return false
	}
	if len(sel.Methods) > 0 && !slices.ContainsFunc(sel.Methods, func(m string) bool { return strings.EqualFold(m, t.Key.Method()) }) {
		return false
	}
	if len(sel.IncludeTags) > 0 && !slices.ContainsFunc(t.Tags, func(tag string) bool {
		return slices.ContainsFunc(sel.IncludeTags, func(want string) bool { return strings.EqualFold(tag, want) })
	}) {
		return false
	}
	return true
}

// CheckNames reports the first name that is too long with the prefix or
// clashes with another (ignoring case).
func CheckNames(tools []Selected) error {
	seen := make(map[string]model.Tool, len(tools))
	for _, s := range tools {
		n := s.Tool.Name
		if len(n) > naming.MaxNameLen {
			return fmt.Errorf("%w: %s: name %q is longer than %d characters with the prefix", ErrNameConflict, s.Tool.Key, n, naming.MaxNameLen)
		}
		if other, dup := seen[strings.ToLower(n)]; dup {
			return fmt.Errorf("%w: %s (%q) and %s (%q) have the same name (names are compared ignoring case); rename one",
				ErrNameConflict, other.Key, other.Name, s.Tool.Key, n)
		}
		seen[strings.ToLower(n)] = s.Tool
	}
	return nil
}
