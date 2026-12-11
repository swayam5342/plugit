package har

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
	"github.com/swayam5342/plugit/core/internal/schema"
	"github.com/swayam5342/plugit/core/model"
)

var update = flag.Bool("update", false, "rewrite the HAR golden files")

const goldenDir = "../../../../../testdata/golden/har"

// listing renders a manifest in the openapi golden's tool-listing format:
// a header, then one line per tool (key, name, safety, params, issues).
func listing(m *model.Manifest) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "title: %s\nversion: %s\nspec: %s\nservers: %v\ntools: %d\n", m.Title, m.Version, m.SpecVersion, m.Endpoints, len(m.Tools))
	for _, w := range m.Warnings {
		fmt.Fprintf(&b, "warning: %s\n", w)
	}
	b.WriteString("\n")
	for _, tl := range m.Tools {
		tl = schema.Prepare(tl, schema.Options{})
		var params, issues []string
		for _, p := range tl.Params {
			s := p.Name + "@" + p.Bind.In.String()
			if p.Name != p.Bind.Upstream && p.Bind.Upstream != "" {
				s += "(" + p.Bind.Upstream + ")"
			}
			if p.Required {
				s += "*"
			}
			params = append(params, s)
		}
		for _, is := range tl.Issues {
			issues = append(issues, string(is.Kind))
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t[%s]", tl.Key, tl.Name, tl.Safety, strings.Join(params, " "))
		if len(issues) > 0 {
			fmt.Fprintf(&b, "\tissues=%s", strings.Join(issues, ","))
		}
		b.WriteString("\n")
	}
	return []byte(b.String())
}

func TestHARGolden(t *testing.T) {
	for _, tc := range []struct{ name, endpoint string }{
		{"chrome-petshop", "https://petstore.example.test/api/v3"},
		{"firefox-petshop", "https://petstore.example.test/api/v3"},
		{"multi-origin", apiEndpoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shapes := scrubOK(t, readFixture(t, formatsDir+"/har/"+tc.name+".har"), ingest.Options{Endpoint: tc.endpoint})
			m, err := Build(shapes, restutil.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if len(m.Tools) == 0 {
				t.Fatal("no tools")
			}
			got := listing(m)
			path := filepath.Join(goldenDir, tc.name+".txt")
			if *update {
				if err := os.MkdirAll(goldenDir, 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, got, 0o600); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(filepath.Clean(path))
			if err != nil {
				t.Fatalf("reading golden (run with -update to create it): %v", err)
			}
			if !bytes.Equal(got, bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
				t.Errorf("%s differs from golden; run `go test ./core/internal/protocol/rest/har -run HARGolden -update` and review the diff\n%s", path, got)
			}
		})
	}
}
