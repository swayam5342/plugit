package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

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
	keyring    keyringSetter
	resolver   *secrets.Resolver
	sleep      func(context.Context, time.Duration) error
}

func newAuthCmd(g *globalFlags) *cobra.Command {
	var header string
	cmd := &cobra.Command{
		Use:   "auth <name>",
		Short: "Set or rotate an API's credential in the OS keyring (prompted, never echoed)",
		Long: `Store an API's credential in the OS keyring item named by auth.secret in
its plugit.yaml (keyring:service/key). The value is read without echo, or from
stdin when it is not a terminal. For env: secrets, set the variable in the MCP
client's env block instead.

If the API has no credential yet (auth.type none), plugit auth sets one up in
its plugit.yaml, stored in keyring:plugit/api-<name>: sent as
"Authorization: Bearer <token>", or in the header --header names
(e.g. --header X-Api-Key).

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
			return authAPI(cmd.Context(), p, args[0], header, d)
		},
	}
	cmd.Flags().StringVar(&header, "header", "", "for an API with no credential yet: send it in this header instead of Authorization: Bearer")
	return cmd
}

// authAPI prompts for an API's credential and stores it in the keyring item
// its config names. An API with no credential gets one set up first (bearer,
// or the named header), saved to plugit.yaml only once the keyring holds the
// value. The value is never echoed or included in errors.
func authAPI(ctx context.Context, p config.Paths, name, header string, d authDeps) error {
	cfg, err := config.LoadAPI(p, name)
	if err != nil {
		return err
	}
	setup := cfg.Auth.Type == config.AuthNone
	switch {
	case header != "" && !setup:
		return fmt.Errorf("API %s already has auth.type %s; --header only sets up an API with none (edit its plugit.yaml to change it)", name, cfg.Auth.Type)
	case setup:
		if cfg.Auth, err = newKeyringAuth(name, header); err != nil {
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
	hint := ""
	if cfg.Auth.Type == config.AuthBasic {
		hint = " as user:password"
	}
	if err := storeSecret(d, cfg, ref, fmt.Sprintf("Credential for %s%s (input hidden): ", name, hint)); err != nil || !setup {
		return err
	}
	if err := config.SaveAPI(p, cfg); err != nil {
		return err
	}
	_, err = fmt.Fprintf(d.out, "Saved auth to %s's plugit.yaml. Reconnect your MCP client to use it.\n", name)
	return err
}

// apiSecretRef is where plugit auth keeps an API's credential. The "api-"
// prefix keeps it apart from OAuth refresh tokens (plugit/oauth-refresh-<api>):
// an API named oauth-refresh-pets must not overwrite the token of API pets.
func apiSecretRef(name string) string { return "keyring:plugit/api-" + name }

// newKeyringAuth is the auth block plugit auth sets up for an API with none.
func newKeyringAuth(name, header string) (config.Auth, error) {
	ref := apiSecretRef(name)
	if _, err := secrets.ParseSecretRef(ref); err != nil {
		return config.Auth{}, fmt.Errorf("auth.secret: %w", err)
	}
	if header == "" {
		return config.Auth{Type: config.AuthBearer, Secret: ref}, nil
	}
	return config.Auth{Type: config.AuthHeader, Header: header, Secret: ref}, nil
}

func sentAs(a config.Auth) string {
	if a.Type == config.AuthHeader {
		return a.Header + ": <token>"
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
