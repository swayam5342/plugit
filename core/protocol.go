package core

import (
	"cmp"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"

	"github.com/swayam5342/plugit/core/internal/mcpserver"
	"github.com/swayam5342/plugit/core/internal/naming"
	"github.com/swayam5342/plugit/core/internal/protocol"
	"github.com/swayam5342/plugit/core/internal/protocol/graphql"
	"github.com/swayam5342/plugit/core/internal/protocol/rest"
	"github.com/swayam5342/plugit/core/model"
)

// This file is the facade's protocol switch (SPEC §3.7 P5): resolveProto
// and Describe name every protocol this build serves, and
// protocol_sites_test.go checks both for every protocol in the P3 table.

// resolveProto builds the serving protocol for a manifest's protocol, with
// the fixed params bound to its target. An unbuilt protocol is refused with
// ErrProtocolUnsupported; "" is a pre-field manifest, which is REST.
func resolveProto(name model.Protocol, fixed []Fixed, endpoint *url.URL, userAgent string) (protocol.Protocol, error) {
	switch name {
	case "", model.REST:
		tg := rest.Target{BaseURL: endpoint, UserAgent: userAgent}
		for _, f := range fixed {
			in, err := fixedIn(model.REST, f, "query")
			if err != nil {
				return nil, err
			}
			loc := map[string]model.Location{"query": model.InQuery, "header": model.InHeader, "cookie": model.InCookie}[in]
			tg.Fixed = append(tg.Fixed, rest.Fixed{Name: f.Name, In: loc, Value: f.Value, Secret: f.Secret})
		}
		return rest.REST{Target: tg}, nil
	case model.GraphQL:
		tg := graphql.Target{UserAgent: userAgent}
		for _, f := range fixed {
			in, err := fixedIn(model.GraphQL, f, "variable")
			if err != nil {
				return nil, err
			}
			loc := model.InVariable
			if in == "header" {
				loc = model.InHeader
			}
			tg.Fixed = append(tg.Fixed, graphql.Fixed{Name: f.Name, In: loc, Value: f.Value, Secret: f.Secret})
		}
		return graphql.GraphQL{Target: tg}, nil
	default:
		return nil, fmt.Errorf("%w %q: this build can't serve it; it may need a newer version of plugit", model.ErrProtocolUnsupported, name)
	}
}

// fixedIn checks a fixed param and returns its location (def when unset).
func fixedIn(p model.Protocol, f Fixed, def string) (string, error) {
	in := cmp.Or(f.In, def)
	switch {
	case f.Name == "":
		return "", fmt.Errorf("fixed param: no Name")
	case !model.FixedInAllowed(p, in):
		return "", fmt.Errorf("fixed param %s: In %q isn't a %s location", naming.CleanText(f.Name, 40), naming.CleanText(in, 20), p)
	case naming.HasControl(f.Name) || naming.HasControl(f.Value):
		return "", fmt.Errorf("fixed param %s: control characters", naming.CleanText(f.Name, 40))
	}
	return in, nil
}

// Describe is a tool's badge and target for display: REST "GET" "/pets",
// GraphQL "query" "user". A tool of a protocol this build doesn't serve
// shows no badge and its key.
func Describe(t model.Tool) (badge, target string) {
	switch {
	case t.HTTP != nil:
		return rest.REST{}.Describe(t)
	case t.GraphQL != nil:
		return graphql.GraphQL{}.Describe(t)
	}
	return "", string(t.Key)
}

// checkFixedVariables checks GraphQL fixed variables against the tools: a
// variable a tool declares as an input object or list is refused (a fixed
// value is one scalar), and a tool that doesn't declare some of them gets
// one warning naming them, since they aren't sent with it.
func checkFixedVariables(tools []mcpserver.Tool, fixed []Fixed, logger *slog.Logger) error {
	for _, mt := range tools {
		var missing []string
		for _, f := range fixed {
			if f.In == "header" {
				continue
			}
			i := slices.IndexFunc(mt.Tool.Params, func(p model.Param) bool {
				return p.Bind.In == model.InVariable && p.Bind.Upstream == f.Name
			})
			if i < 0 {
				missing = append(missing, f.Name)
				continue
			}
			if typ := graphql.SchemaType(mt.Tool.Params[i].Schema); typ == "object" || typ == "array" {
				return fmt.Errorf("fixed variable %q: tool %s declares it as an %s, and a fixed value can only set a scalar; remove it from fixed",
					f.Name, mt.Tool.Key, typ)
			}
		}
		if len(missing) > 0 {
			logger.Warn("tool does not declare these fixed variables, so they are not sent with it",
				"tool", string(mt.Tool.Key), "fixed_variables", strings.Join(missing, ", "))
		}
	}
	return nil
}
