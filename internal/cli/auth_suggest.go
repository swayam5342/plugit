package cli

import (
	"cmp"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/secrets"
)

// authOption is one of the spec's auth suggestions that plugit can set up
// for an API as it stands.
type authOption struct {
	name  string // the scheme's name in the spec, cleaned
	flags authFlags
	auth  config.Auth
}

// authOptions splits the spec's auth suggestions into those cfg can use,
// each checked like any auth block (the endpoint's transport included), and
// a note on each of the rest. The spec picks only how the credential is
// sent: the secret is the user's, kept in keyring:plugit/api-<name>.
func authOptions(cfg *config.API, schemes []model.AuthScheme) (opts []authOption, notes []string) {
	for _, s := range schemes {
		name := core.CleanText(s.Name, 64)
		var f authFlags
		switch s.Type {
		case model.AuthSchemeBearer, model.AuthSchemeBasic:
			f = authFlags{typ: s.Type}
		case model.AuthSchemeHeader:
			f = authFlags{typ: s.Type, header: s.Header}
		case model.AuthSchemeQuery:
			f = authFlags{typ: s.Type, param: s.Param}
		case model.AuthSchemeOAuth2:
			notes = append(notes, fmt.Sprintf("the spec's auth scheme %q is OAuth2 (%s flow): set it up with auth.type oauth2 in %s's plugit.yaml", name, core.CleanText(s.Flow, 40), cfg.Name))
			continue
		default:
			notes = append(notes, fmt.Sprintf("the spec's auth scheme %q isn't one plugit can send: %s", name, cmp.Or(core.CleanText(s.Note, 200), "unsupported")))
			continue
		}
		a, err := newKeyringAuth(cfg.Name, f)
		if err == nil {
			c := *cfg
			c.Auth = a
			_, err = config.MarshalAPI(&c)
		}
		if err != nil {
			notes = append(notes, fmt.Sprintf("the spec's auth scheme %q can't be used here: %v", name, err))
			continue
		}
		opts = append(opts, authOption{name: name, flags: f, auth: a})
	}
	return opts, notes
}

// chooseAuth asks which suggestion to use: one is a [Y/n] question (Enter
// accepts), several a numbered list (Enter is 1, 0 is none). Any other
// answer is no.
func chooseAuth(ask func(string) (string, error), w io.Writer, opts []authOption) (authOption, bool, error) {
	if len(opts) == 1 {
		a, err := ask(fmt.Sprintf("The spec says to send the credential as %s (scheme %q). Use it? [Y/n] ", sentAs(opts[0].auth), opts[0].name))
		if err != nil {
			return authOption{}, false, err
		}
		switch strings.ToLower(a) {
		case "", "y", "yes":
			return opts[0], true, nil
		}
		return authOption{}, false, nil
	}
	if _, err := fmt.Fprintln(w, "The spec declares these ways to send the credential:"); err != nil {
		return authOption{}, false, err
	}
	for i, o := range opts {
		if _, err := fmt.Fprintf(w, "  %d. %s (scheme %q)\n", i+1, sentAs(o.auth), o.name); err != nil {
			return authOption{}, false, err
		}
	}
	if _, err := fmt.Fprintln(w, "  0. none"); err != nil {
		return authOption{}, false, err
	}
	a, err := ask("Which one? [1] ")
	if err != nil {
		return authOption{}, false, err
	}
	n, err := strconv.Atoi(cmp.Or(a, "1"))
	if err != nil || n < 1 || n > len(opts) {
		return authOption{}, false, nil
	}
	return opts[n-1], true, nil
}

// pasteSafeRe matches names that mean the same in every shell.
var pasteSafeRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// authCommand is the plugit auth command line that sets up o. The name is
// the spec's, and header names may hold shell metacharacters (` & | $). No
// quoting works in every shell, so such a name is left as NAME to fill in.
func authCommand(api string, o authOption) string {
	cmd := "plugit auth " + api + " --type " + o.flags.typ
	arg := func(flag, name string) {
		if name == "" {
			return
		}
		if !pasteSafeRe.MatchString(name) {
			name = "NAME"
		}
		cmd += " " + flag + " " + name
	}
	arg("--header", o.flags.header)
	arg("--param", o.flags.param)
	return cmd
}

func printNotes(w io.Writer, notes []string) {
	for _, n := range notes {
		_, _ = fmt.Fprintf(w, "note: %s\n", n)
	}
}

// addSpecAuth offers the spec's auth for an API add is saving with none.
// Without a terminal it applies nothing and prints the plugit auth command
// for the first suggestion. It returns the auth block to save (cfg's when
// nothing was chosen) and whether one was chosen.
func addSpecAuth(d addDeps, cfg *config.API, schemes []model.AuthScheme) (config.Auth, bool, error) {
	opts, notes := authOptions(cfg, schemes)
	printNotes(d.stderr, notes)
	if len(opts) == 0 {
		return cfg.Auth, false, nil
	}
	if d.ask == nil {
		_, err := fmt.Fprintf(d.stderr, "hint: the spec says to send the credential as %s; set it up with: %s\n", sentAs(opts[0].auth), authCommand(cfg.Name, opts[0]))
		return cfg.Auth, false, err
	}
	o, ok, err := chooseAuth(d.ask, d.stderr, opts)
	if err != nil || !ok {
		return cfg.Auth, false, err
	}
	return o.auth, true, nil
}

// storeAddCredential asks for the credential of an API add just saved with
// auth from the spec, and stores it. On failure it warns and leaves it to
// plugit auth (the config is saved either way). It reports whether the
// credential was stored.
func storeAddCredential(d addDeps, cfg *config.API) bool {
	if d.readHidden == nil || d.keyring == nil {
		return false
	}
	ref, err := secrets.ParseSecretRef(cfg.Auth.Secret)
	if err == nil {
		ad := authDeps{out: d.out, errOut: d.stderr, readHidden: d.readHidden, keyring: d.keyring}
		err = storeSecret(ad, cfg, ref, credentialPrompt(cfg))
	}
	if err != nil {
		_, _ = fmt.Fprintf(d.stderr, "warning: %v\n", err)
		return false
	}
	return true
}

// specAuthFlags is how plugit auth sets up an API with no credential and no
// flags: the suggestion the user picks from manifest.json, or bearer when
// there is none. Without a terminal it doesn't guess: the error names the
// command. ok is false when the user declined every suggestion.
func specAuthFlags(p config.Paths, cfg *config.API, d authDeps) (f authFlags, ok bool, err error) {
	path, err := p.Manifest(cfg.Name)
	if err != nil {
		return authFlags{}, false, err
	}
	opts, notes := authOptions(cfg, config.ReadManifestAuth(path))
	printNotes(d.errOut, notes)
	switch {
	case len(opts) == 0:
		return authFlags{}, true, nil
	case d.ask == nil:
		return authFlags{}, false, fmt.Errorf("the spec says to send %s's credential as %s: run %s (or choose with --type bearer, basic, header or query)", cfg.Name, sentAs(opts[0].auth), authCommand(cfg.Name, opts[0]))
	}
	o, ok, err := chooseAuth(d.ask, d.errOut, opts)
	return o.flags, ok, err
}
