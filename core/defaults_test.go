package core

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/swayam5342/plugit/core/internal/httpx"
	"github.com/swayam5342/plugit/core/internal/isolate"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/internal/spec"
	"github.com/swayam5342/plugit/core/model"
)

// Every options struct is safe at its zero value (facade checklist c).
func TestZeroValueOptionsAreSafe(t *testing.T) {
	tool := protoFixtures[model.REST].tool
	write := model.Tool{Key: "POST /pets", Name: "addPet", Safety: model.Write, HTTP: &model.HTTPOp{Method: "POST", Path: "/pets"}}
	m := &model.Manifest{Protocol: model.REST, Tools: []model.Tool{tool, write}}
	sel, err := Select(m, Selection{Tools: map[model.OpKey]Override{tool.Key: {}, write.Key: {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	server := func(endpoint string) ServerConfig {
		return ServerConfig{Manifest: m, Selected: sel, Endpoint: endpoint}
	}

	t.Run("NetworkOptions", func(t *testing.T) {
		got, err := httpOptions(NetworkOptions{})
		want := httpx.Options{AllowPrivate: false, Timeout: 30 * time.Second, MaxResponseBytes: 1 << 20}
		if err != nil || got != want {
			t.Errorf("zero NetworkOptions = %+v, %v; want %+v", got, err, want)
		}
		cfg := server("http://api.example.test")
		cfg.Credentials = countingSource{new(int)}
		if _, _, err := build(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "https") {
			t.Errorf("a credential over plain http with zero NetworkOptions: err = %v, want refused", err)
		}
	})
	// A zero MaxSpecBytes is the 20 MiB spec cap, even for a .har path: only
	// an explicit MaxSpecBytes (MaxSpecBytes(source, format)) raises it.
	t.Run("NetworkOptions.MaxSpecBytes", func(t *testing.T) {
		for _, name := range []string{"spec.json", "capture.har"} {
			path := filepath.Join(t.TempDir(), name)
			f, err := os.Create(path) // #nosec G304 -- a test temp file
			if err != nil {
				t.Fatal(err)
			}
			err = f.Truncate(spec.DefaultMaxBytes + 1) // sparse: nothing is read before the size check
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := FetchSpec(t.Context(), path, NetworkOptions{}); !errors.Is(err, ErrSpecTooLarge) {
				t.Errorf("%s over 20 MiB with zero NetworkOptions: err = %v, want ErrSpecTooLarge", name, err)
			}
		}
	})
	t.Run("ServerConfig", func(t *testing.T) {
		mc, _, err := build(t.Context(), server("https://api.example.test"))
		if err != nil {
			t.Fatal(err)
		}
		if mc.Mode != policy.ReadOnly {
			t.Errorf("zero Mode = %q, want read-only", mc.Mode)
		}
		invoke := func(endpoint, name string) error {
			srv, err := NewServer(t.Context(), server(endpoint))
			if err != nil {
				return err
			}
			defer func() { _ = srv.Close() }()
			_, err = srv.Invoke(t.Context(), name, nil, InvokeOptions{})
			return err
		}
		if err := invoke("https://api.example.test", write.Name); err == nil || !strings.Contains(err.Error(), "denied") {
			t.Errorf("a write tool with zero Mode: err = %v, want denied", err)
		}
		if err := invoke("http://127.0.0.1:9", tool.Name); !errors.Is(err, ErrPrivateAddress) {
			t.Errorf("a loopback endpoint with zero Network: err = %v, want ErrPrivateAddress", err)
		}
	})
	t.Run("OAuthConfig", func(t *testing.T) {
		// The client secret and refresh token go to the token and device
		// endpoints: they must be https (http only to loopback), whatever
		// AllowInsecure says, as config requires; refused before any request.
		for _, o := range []OAuthConfig{
			{Flow: "client_credentials", TokenURL: "http://auth.example.test/token", ClientID: "c", ClientSecret: "test-secret-123"},
			{Flow: "device_code", TokenURL: "https://auth.example.test/token", DeviceURL: "http://auth.example.test/device", ClientID: "c"},
			{Flow: "client_credentials", ClientID: "c"},
			// config's other OAuth refusals (api_validate.go validateOAuth)
			{Flow: "implicit", TokenURL: "https://auth.example.test/token", ClientID: "c"},
			{Flow: "client_credentials", TokenURL: "https://auth.example.test/token"},
			{Flow: "client_credentials", TokenURL: "https://auth.example.test/token", ClientID: "a client"},
			{Flow: "client_credentials", TokenURL: "https://auth.example.test/token", ClientID: strings.Repeat("c", 257)},
			{Flow: "client_credentials", TokenURL: "https://auth.example.test/token", ClientID: "c", Scopes: []string{"read write"}},
			{Flow: "client_credentials", TokenURL: "https://auth.example.test/token", ClientID: "c", Scopes: []string{""}},
			{Flow: "client_credentials", TokenURL: "https://auth.example.test/token", DeviceURL: "https://auth.example.test/device", ClientID: "c"},
			{Flow: "device_code", TokenURL: "https://auth.example.test/token", ClientID: "c"},
		} {
			for _, insecure := range []bool{false, true} {
				o.Network.AllowInsecure = insecure
				cfg := server("https://api.example.test")
				cfg.Credentials = OAuthCredentials(o)
				_, _, err := build(t.Context(), cfg)
				if err == nil || strings.Contains(err.Error(), "auth.example.test") {
					t.Errorf("OAuth %+v: err = %v, want refused without echoing the URL", o, err)
				}
			}
		}
		for _, tokenURL := range []string{"https://auth.example.test/token", "http://127.0.0.1:8080/token", "http://localhost/token", "http://[::1]/token"} {
			cfg := server("https://api.example.test")
			cfg.Credentials = OAuthCredentials(OAuthConfig{Flow: "client_credentials", TokenURL: tokenURL, ClientID: "c"})
			if _, _, err := build(t.Context(), cfg); err != nil {
				t.Errorf("OAuth TokenURL %s: %v", tokenURL, err)
			}
		}
		cfg := server("https://api.example.test")
		cfg.Credentials = OAuthCredentials(OAuthConfig{Flow: "device_code", TokenURL: "https://auth.example.test/token",
			DeviceURL: "https://auth.example.test/device", ClientID: "c", Scopes: []string{"read", "offline_access"}})
		if _, _, err := build(t.Context(), cfg); err != nil {
			t.Errorf("a device_code config that config accepts: %v", err)
		}
	})
	t.Run("ParseRunner", func(t *testing.T) {
		r, err := runner(&ParseRunner{})
		exe, _ := os.Executable()
		if err != nil || r.Exe != exe || !slices.Equal(r.Args, []string{isolate.ChildArg}) || r.Timeout != 0 || r.MaxOutput != 0 {
			t.Errorf("zero ParseRunner = %+v, %v; want this program as a parse child with the default limits", r, err)
		}
	})
	t.Run("LoadOptions", func(t *testing.T) {
		t.Setenv("PLUGIT_PARSE_CHILD", "1") // a child parse fails with ErrNoChildHook; an in-process one succeeds
		for _, o := range []LoadOptions{{}, {Runner: &ParseRunner{}}} {
			if _, err := Load(t.Context(), []byte(`{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{}}`), o); !errors.Is(err, ErrNoChildHook) {
				t.Errorf("Load(%+v) = %v, want the child path (ErrNoChildHook under the marker)", o, err)
			}
		}
	})
}
