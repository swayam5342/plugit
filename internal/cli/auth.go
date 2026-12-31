package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/secrets"
)

const maxSecretBytes = 16 << 10

type keyringSetter interface {
	Set(service, key, value string) error
}

type authDeps struct {
	in         io.Reader
	out        io.Writer
	errOut     io.Writer
	readHidden func() ([]byte, error)
	ask        func(string) (string, error) // a line of text on the terminal; nil without one
	keyring    keyringSetter
	resolver   *secrets.Resolver
	sleep      func(context.Context, time.Duration) error
}

// authFlags are plugit auth's --type, --header and --param: how to send the
// credential of an API that has none yet.
type authFlags struct{ typ, header, param string }

func (f authFlags) set() bool { return f.typ != "" || f.header != "" || f.param != "" }

func newAuthCmd(g *globalFlags) *cobra.Command {
	var f authFlags
	cmd := &cobra.Command{
		Use:   "auth <name>",
		Short: "Set or rotate an API's credential in the OS keyring (prompted, never echoed)",
		Long: `Store an API's credential in the OS keyring item named by auth.secret in
its plugit.yaml (keyring:service/key). The value is read without echo, or from
stdin when it is not a terminal. For env: secrets, set the variable in the MCP
client's env block instead.

If the API has no credential yet (auth.type none), plugit auth sets one up in
its plugit.yaml, stored in keyring:plugit/api-<name>. --type picks how it is
sent: bearer, basic (user:password), header with --header NAME, or query
with --param NAME. --header NAME alone means --type header. Without --type,
plugit offers the ways the API's spec declares (and asks which); with none
declared, it uses bearer ("Authorization: Bearer <token>").

For auth.type oauth2: with flow client_credentials, store the client secret
(if it lives in the keyring) and check it by fetching a token; with flow
device_code, sign in in the browser and keep the refresh token in the
keyring (plugit/oauth-refresh-<name>).`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := g.paths()
			if err != nil {
				return err
			}
			d := authDeps{in: cmd.InOrStdin(), out: cmd.OutOrStdout(), errOut: cmd.ErrOrStderr(), keyring: secrets.OSKeyring{}, resolver: secrets.NewResolver()}
			if f, ok := cmd.InOrStdin().(*os.File); ok && term.IsTerminal(int(f.Fd())) { // #nosec G115 -- a file descriptor fits in int
				d.readHidden = func() ([]byte, error) { return term.ReadPassword(int(f.Fd())) } // #nosec G115 -- as above
			}
			d.ask = terminalAsk(cmd)
			return authAPI(cmd.Context(), p, args[0], f, d)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.typ, "type", "", "for an API with no credential yet: bearer (default), basic, header or query")
	fl.StringVar(&f.header, "header", "", "with --type header: the header to send the credential in")
	fl.StringVar(&f.param, "param", "", "with --type query: the query parameter to send the credential in")
	return cmd
}

// authAPI prompts for an API's credential and stores it in the keyring item
// its config names. An API with no credential gets one set up first (as f
// says, bearer by default), saved to plugit.yaml only once the keyring holds
// the value. The value is never echoed or included in errors.
func authAPI(ctx context.Context, p config.Paths, name string, f authFlags, d authDeps) error {
	cfg, err := config.LoadAPI(p, name)
	if err != nil {
		return err
	}
	setup := cfg.Auth.Type == config.AuthNone
	switch {
	case f.set() && !setup:
		return fmt.Errorf("API %s already has auth.type %s; --type, --header and --param only set up an API with none (edit its plugit.yaml to change it)", name, cfg.Auth.Type)
	case setup:
		if !f.set() {
			ok := false
			if f, ok, err = specAuthFlags(p, cfg, d); err != nil {
				return err
			}
			if !ok {
				_, err := fmt.Fprintf(d.out, "Nothing set up. Choose how %s's credential is sent with --type bearer, basic, header or query.\n", name)
				return err
			}
		}
		if cfg.Auth, err = newKeyringAuth(name, f); err != nil {
			return err
		}
		if _, err := config.MarshalAPI(cfg); err != nil { // refuse a header or endpoint that can't carry a credential before prompting
			return err
		}
		if _, err := fmt.Fprintf(d.errOut, "%s has no credential yet; it will be sent as %s, kept in %s.\n", name, sentAs(cfg.Auth), cfg.Auth.Secret); err != nil {
			return err
		}
	case cfg.Auth.Type == config.AuthOAuth2:
		return authOAuth(ctx, p, cfg, d)
	}
	ref, err := secrets.ParseSecretRef(cfg.Auth.Secret)
	if err != nil {
		return fmt.Errorf("auth.secret: %w", err)
	}
	if ref.Scheme != secrets.Keyring {
		return fmt.Errorf("auth.secret is %s, so there is nothing to store: set %s in the MCP client's env block, or change auth.secret to %s", ref, ref.Var, apiSecretRef(name))
	}
	if err := storeSecret(d, cfg, ref, credentialPrompt(cfg)); err != nil || !setup {
		return err
	}
	if err := config.SaveAPI(p, cfg); err != nil {
		return err
	}
	_, err = fmt.Fprintf(d.out, "Saved auth to %s's plugit.yaml. Reconnect your MCP client to use it.\n", name)
	return err
}

// credentialPrompt is the hidden prompt for cfg's credential.
func credentialPrompt(cfg *config.API) string {
	hint := ""
	if cfg.Auth.Type == config.AuthBasic {
		hint = " as user:password"
	}
	return fmt.Sprintf("Credential for %s%s (input hidden): ", cfg.Name, hint)
}

// apiSecretRef is where plugit auth keeps an API's credential. The "api-"
// prefix keeps it apart from OAuth refresh tokens (plugit/oauth-refresh-<api>):
// an API named oauth-refresh-pets must not overwrite the token of API pets.
func apiSecretRef(name string) string { return "keyring:plugit/api-" + name }

// leftoverCredential reports whether an API's default keyring item is
// already set: plugit remove leaves it, and a new API of that name would send
// it to another endpoint. A nil res or a keyring that can't be read is no.
func leftoverCredential(res *secrets.Resolver, name string) bool {
	if res == nil || res.Keyring == nil {
		return false
	}
	ref, err := secrets.ParseSecretRef(apiSecretRef(name))
	if err != nil {
		return false
	}
	_, err = res.Resolve(ref)
	return err == nil
}

// newKeyringAuth is the auth block plugit auth sets up for an API with none.
func newKeyringAuth(name string, f authFlags) (config.Auth, error) {
	ref := apiSecretRef(name)
	if _, err := secrets.ParseSecretRef(ref); err != nil {
		return config.Auth{}, fmt.Errorf("auth.secret: %w", err)
	}
	typ := cmp.Or(f.typ, "bearer")
	if f.typ == "" && f.header != "" {
		typ = "header"
	}
	switch {
	case typ == "header" && f.header == "":
		return config.Auth{}, errors.New("--type header needs --header NAME")
	case typ == "query" && f.param == "":
		return config.Auth{}, errors.New("--type query needs --param NAME")
	case f.header != "" && typ != "header":
		return config.Auth{}, fmt.Errorf("--header goes with --type header, not %s", safeName(typ))
	case f.param != "" && typ != "query":
		return config.Auth{}, fmt.Errorf("--param goes with --type query, not %s", safeName(typ))
	}
	return authBlock(typ, f.header+f.param, ref)
}

// authBlock is an auth block of type typ (bearer, basic, header or query)
// whose credential, at secret, goes in the header or query parameter name.
// Header names are checked here too, so add refuses a bad one before the
// picker rather than at save.
func authBlock(typ, name, secret string) (config.Auth, error) {
	a := config.Auth{Type: config.AuthType(typ), Secret: secret}
	switch a.Type {
	case config.AuthBearer, config.AuthBasic:
		if name != "" {
			return config.Auth{}, fmt.Errorf("auth type %s takes no header or parameter name", typ)
		}
	case config.AuthHeader:
		if name == "" {
			return config.Auth{}, errors.New("auth type header needs the header name")
		}
		if !headerNameRe.MatchString(name) || (core.IsForbiddenHeader(name) && !strings.EqualFold(name, "Authorization")) {
			return config.Auth{}, fmt.Errorf("auth.header %q: must be a valid header name other than an auth or hop-by-hop header like Host or Cookie", safeName(name))
		}
		a.Header = name
	case config.AuthQuery:
		if name == "" {
			return config.Auth{}, errors.New("auth type query needs the query parameter name")
		}
		a.Param = name
	default:
		return config.Auth{}, fmt.Errorf("auth type %q: use bearer, basic, header or query", safeName(typ))
	}
	return a, nil
}

// addCredential is add's auth block and fixed parameters. Without --auth it
// is credentialConfig (a --header is the credential); with --auth TYPE[:NAME]
// the credential is that, kept at --secret (default keyring:plugit/api-<name>),
// and every --header is a fixed header.
func addCredential(s addSettings) (config.Auth, []config.Fixed, error) {
	if s.auth == "" {
		if s.secret != "" {
			return config.Auth{}, nil, errors.New("--secret goes with --auth TYPE")
		}
		return credentialConfig(s.headers, s.fixed)
	}
	secret := cmp.Or(s.secret, apiSecretRef(s.name))
	if _, err := secrets.ParseSecretRef(secret); err != nil {
		return config.Auth{}, nil, fmt.Errorf("--secret: %w", err)
	}
	typ, name, _ := strings.Cut(s.auth, ":")
	auth, err := authBlock(typ, name, secret)
	if err != nil {
		return config.Auth{}, nil, fmt.Errorf("--auth: %w", err)
	}
	headers, err := parseHeaderFlags(s.headers)
	if err != nil {
		return config.Auth{}, nil, err
	}
	_, rest, err := credentialConfig(nil, s.fixed)
	if err != nil {
		return config.Auth{}, nil, err
	}
	fixed := make([]config.Fixed, 0, len(headers)+len(rest))
	for _, h := range headers {
		fixed = append(fixed, config.Fixed{Name: h.name, In: "header", Value: h.ref.String()})
	}
	return auth, append(fixed, rest...), nil
}

func sentAs(a config.Auth) string {
	switch a.Type {
	case config.AuthHeader:
		return a.Header + ": <token>"
	case config.AuthQuery:
		return "the query parameter " + a.Param + "=<token>"
	case config.AuthBasic:
		return "Authorization: Basic <user:password>"
	}
	return "Authorization: Bearer <token>"
}

// storeSecret reads a secret without echo and stores it in ref's keyring
// item. The value is never echoed or included in errors.
func storeSecret(d authDeps, cfg *config.API, ref secrets.Ref, prompt string) error {
	name := cfg.Name
	secret, err := readSecret(d, prompt)
	if err != nil {
		return err
	}
	switch {
	case secret == "":
		return errors.New("empty credential; nothing stored")
	case strings.ContainsFunc(secret, isControl):
		return errors.New("the credential contains control characters; nothing stored")
	case cfg.Auth.Type == config.AuthBasic && !strings.Contains(secret, ":"):
		return errors.New("basic auth credentials look like user:password; nothing stored")
	}
	if err := d.keyring.Set(ref.Service, ref.Key, secret); err != nil {
		return fmt.Errorf("%w: could not store %s", secrets.ErrKeyring, ref)
	}
	_, err = fmt.Fprintf(d.out, "Stored the credential for %s in %s.\n", name, ref)
	return err
}

func readSecret(d authDeps, prompt string) (string, error) {
	if d.readHidden != nil {
		if _, err := io.WriteString(d.errOut, prompt); err != nil {
			return "", err
		}
		b, err := d.readHidden()
		_, _ = io.WriteString(d.errOut, "\n")
		if err != nil {
			return "", fmt.Errorf("reading the credential: %w", err)
		}
		if len(b) > maxSecretBytes {
			return "", fmt.Errorf("credential too long (over %d bytes)", maxSecretBytes)
		}
		return string(b), nil
	}
	line, err := bufio.NewReaderSize(io.LimitReader(d.in, maxSecretBytes+2), 4096).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("reading the credential: %w", err)
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if len(line) > maxSecretBytes {
		return "", fmt.Errorf("credential too long (over %d bytes)", maxSecretBytes)
	}
	return line, nil
}

func isControl(r rune) bool { return r < ' ' || r == 0x7f }
