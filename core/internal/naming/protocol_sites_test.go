package naming

import (
	"maps"
	"slices"
	"testing"

	"github.com/swayam5342/plugit/core/model"
)

// protocolSites is every function in this package that branches on a
// protocol or on a tool's op shape, keyed "dir/file.go:Func" from the module
// root (internal/archtest's TestNoUnregisteredProtocolBranch keeps it
// complete). TestProtocolSites runs each Check for every protocol in the P3
// table; an entry without one says why its branch is neutral.
var protocolSites = map[string]struct {
	Neutral string                               // why a boolean branch is safe
	Check   func(t *testing.T, p model.Protocol) // nil only when Neutral != ""
}{
	"core/internal/naming/naming.go:AssignInOrder": {Neutral: "falls back to method_path only when a candidate has no OperationID; GraphQL passes the root field as OperationID, and no format produces gRPC tools in this build (M11 must pass one)"},
}

func TestProtocolSites(t *testing.T) {
	for _, site := range slices.Sorted(maps.Keys(protocolSites)) {
		s := protocolSites[site]
		if (s.Check == nil) == (s.Neutral == "") {
			t.Errorf("%s: give it exactly one of a Check or a Neutral reason", site)
			continue
		}
		if s.Check == nil {
			continue
		}
		t.Run(site, func(t *testing.T) {
			for _, p := range model.Protocols() {
				t.Run(string(p), func(t *testing.T) { s.Check(t, p) })
			}
		})
	}
}
