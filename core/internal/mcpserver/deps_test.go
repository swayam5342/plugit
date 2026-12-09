package mcpserver

import (
	"net/url"
	"testing"

	"github.com/swayam5342/plugit/core/internal/protocol"
	"github.com/swayam5342/plugit/core/internal/protocol/rest"
	"github.com/swayam5342/plugit/core/internal/redact"
)

// testDeps builds what New requires for a REST target the way serve and run
// do (cli.resolveProto and the cli redactor): the REST protocol over target,
// target.BaseURL as the pinned endpoint, and a redactor over the target's
// secret fixed values. Callers with a credential add its values with
// red.With(cred.SecretValues()...), giving the same list production builds
// (Credential.SecretValues plus resolvedFixed.secretValues).
func testDeps(t *testing.T, target rest.Target) (protocol.Protocol, *url.URL, *redact.Redactor) {
	t.Helper()
	if target.BaseURL == nil {
		t.Fatal("testDeps needs a target BaseURL: it is the pinned endpoint")
	}
	return rest.REST{Target: target}, target.BaseURL, redact.New(redact.Options{Secrets: fixedSecretValues(target.Fixed)})
}

// fixedSecretValues mirrors cli's resolvedFixed.secretValues: every non-empty
// secret value, in order, each followed by its bare token when it is written
// "<scheme> <token>" (redact.SchemeToken).
func fixedSecretValues(fixed []rest.Fixed) []string {
	var out []string
	for _, f := range fixed {
		if f.Secret && f.Value != "" {
			out = append(out, f.Value)
			if tok := redact.SchemeToken(f.Value); tok != "" {
				out = append(out, tok)
			}
		}
	}
	return out
}
