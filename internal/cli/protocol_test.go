package cli

import (
	"strings"
	"testing"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
)

// A manifest naming a protocol this build has no impl for is refused at
// startup with a "needs a newer plugit" message: never a silent fallback or a
// panic.
func TestServeUnknownProtocolRefused(t *testing.T) {
	for _, name := range []model.Protocol{model.GRPC, "bogus"} {
		err := core.CheckProtocol(name)
		if err == nil {
			t.Fatalf("CheckProtocol(%q) must be refused at startup", name)
		}
		if !strings.Contains(err.Error(), string(name)) || !strings.Contains(err.Error(), newerPlugit) {
			t.Errorf("the refusal should name %q and say it needs a newer plugit: %v", name, err)
		}
	}
}

// newerPlugit is the phrase every refusal of an unbuilt protocol carries.
const newerPlugit = "may need a newer version of plugit"

// A config whose protocol disagrees with the manifest it is paired with (a hand
// edit, or a sync whose source changed format) is refused at load, naming both
// protocols and pointing at `plugit sync` — never silently reinterpreted.
func TestProtocolMustMatchManifest(t *testing.T) {
	cfg := &config.API{Name: "pets", Protocol: "graphql"}
	m := &model.Manifest{Protocol: model.REST}
	if _, err := checkProtocol(cfg, m); err == nil {
		t.Fatal("a config/manifest protocol mismatch must be refused")
	} else {
		for _, want := range []string{"graphql", string(model.REST), "plugit sync"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("refusal should mention %q: %v", want, err)
			}
		}
	}
	// The matching case is accepted.
	if _, err := checkProtocol(&config.API{Name: "pets", Protocol: string(model.REST)}, &model.Manifest{Protocol: model.REST}); err != nil {
		t.Errorf("matching protocols should load: %v", err)
	}
}
