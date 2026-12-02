package clients

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseClient(t *testing.T) {
	for _, info := range All() {
		if c, err := ParseClient(string(info.ID)); err != nil || c != info.ID {
			t.Errorf("ParseClient(%q) = %q, %v", info.ID, c, err)
		}
	}
	aliases := map[string]Client{"copilot": VSCode, "vs-code": VSCode, "gemini-cli": Gemini, "openai-codex": Codex, "lmstudio": LMStudio, "Claude-Desktop": ClaudeDesktop}
	for s, want := range aliases {
		if c, err := ParseClient(s); err != nil || c != want {
			t.Errorf("ParseClient(%q) = %q, %v; want %q", s, c, err, want)
		}
	}
	if _, err := ParseClient("chatgpt"); err == nil || !strings.Contains(err.Error(), "codex") {
		t.Errorf("chatgpt: %v", err)
	}
	if _, err := ParseClient("emacs"); err == nil || !strings.Contains(err.Error(), "claude-desktop") || !strings.Contains(err.Error(), "windsurf") {
		t.Errorf("unknown client: %v", err)
	}
}

func TestClientInfo(t *testing.T) {
	seen := map[Client]bool{}
	for _, info := range All() {
		if seen[info.ID] || info.Name == "" {
			t.Errorf("bad entry %+v", info)
		}
		seen[info.ID] = true
		if (info.CLI == "") == (info.Format.ServersKey == "") {
			t.Errorf("%s must be either a CLI client or a file client", info.ID)
		}
	}
	for _, c := range []Client{ClaudeDesktop, ClaudeCode, Codex, Cursor, VSCode, Windsurf, Gemini, LMStudio} {
		if !seen[c] {
			t.Errorf("%s missing from All()", c)
		}
	}
	if Lookup(VSCode).Format != VSCodeServers || Lookup(Codex).CLI != "codex" || Lookup(ClaudeCode).CLI != "claude" {
		t.Error("wrong client details")
	}
}

func TestConfigPath(t *testing.T) {
	cases := []struct {
		c    Client
		env  Env
		want string
	}{
		{ClaudeDesktop, Env{GOOS: "windows", Home: `C:\Users\me`, AppData: `C:\Users\me\AppData\Roaming`}, filepath.Join(`C:\Users\me\AppData\Roaming`, "Claude", "claude_desktop_config.json")},
		{ClaudeDesktop, Env{GOOS: "darwin", Home: "/Users/me"}, filepath.Join("/Users/me", "Library", "Application Support", "Claude", "claude_desktop_config.json")},
		{ClaudeDesktop, Env{GOOS: "linux", Home: "/home/me", ConfigHome: "/home/me/.config"}, filepath.Join("/home/me/.config", "Claude", "claude_desktop_config.json")},
		{Cursor, Env{GOOS: "windows", Home: `C:\Users\me`}, filepath.Join(`C:\Users\me`, ".cursor", "mcp.json")},
		{Cursor, Env{GOOS: "linux", Home: "/home/me"}, filepath.Join("/home/me", ".cursor", "mcp.json")},
		{VSCode, Env{GOOS: "windows", Home: `C:\Users\me`, AppData: `C:\Users\me\AppData\Roaming`}, filepath.Join(`C:\Users\me\AppData\Roaming`, "Code", "User", "mcp.json")},
		{VSCode, Env{GOOS: "darwin", Home: "/Users/me"}, filepath.Join("/Users/me", "Library", "Application Support", "Code", "User", "mcp.json")},
		{VSCode, Env{GOOS: "linux", Home: "/home/me", ConfigHome: "/home/me/.config"}, filepath.Join("/home/me/.config", "Code", "User", "mcp.json")},
		{Windsurf, Env{GOOS: "windows", Home: `C:\Users\me`}, filepath.Join(`C:\Users\me`, ".codeium", "windsurf", "mcp_config.json")},
		{Gemini, Env{GOOS: "darwin", Home: "/Users/me"}, filepath.Join("/Users/me", ".gemini", "settings.json")},
		{LMStudio, Env{GOOS: "linux", Home: "/home/me"}, filepath.Join("/home/me", ".lmstudio", "mcp.json")},
	}
	for _, tc := range cases {
		got, err := ConfigPath(tc.c, tc.env)
		if err != nil || got != tc.want {
			t.Errorf("ConfigPath(%s, %s) = %q, %v; want %q", tc.c, tc.env.GOOS, got, err, tc.want)
		}
	}
	for _, c := range []Client{ClaudeCode, Codex} {
		if _, err := ConfigPath(c, Env{GOOS: "linux", Home: "/h"}); err == nil {
			t.Errorf("%s has no file plugit edits", c)
		}
	}
	if _, err := ConfigPath(ClaudeDesktop, Env{GOOS: "windows"}); err == nil {
		t.Error("missing AppData accepted")
	}
}

func TestWriteWithBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "claude_desktop_config.json")
	if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 12, 17, 55, 0, 0, time.UTC)
	backup, err := WriteWithBackup(path, []byte("new\n"), now)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(backup); string(b) != "old\n" {
		t.Errorf("backup = %q", b)
	}
	if !strings.HasPrefix(filepath.Base(backup), "claude_desktop_config.json.plugit-backup-20261112T175500") {
		t.Errorf("backup name = %s", backup)
	}
	if b, _ := os.ReadFile(path); string(b) != "new\n" {
		t.Errorf("config = %q", b)
	}

	backup2, err := WriteWithBackup(path, []byte("newer\n"), now)
	if err != nil || backup2 == backup {
		t.Errorf("second backup = %q, %v", backup2, err)
	}

	fresh := filepath.Join(dir, "mcp.json")
	if b, err := WriteWithBackup(fresh, []byte("{}\n"), now); err != nil || b != "" {
		t.Errorf("fresh: backup=%q err=%v", b, err)
	}
	if _, err := WriteWithBackup(filepath.Join(dir, "absent", "x.json"), []byte("{}"), now); !errors.Is(err, ErrClientNotFound) {
		t.Errorf("missing dir: err = %v", err)
	}
}

// symlinkOrSkip creates link -> target, skipping the test where the OS
// refuses (Windows without Developer Mode or admin rights).
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create symlinks here (needs Developer Mode or admin rights): %v", err)
		}
		t.Fatal(err)
	}
}

func TestWriteThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "dotfiles")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(realDir, "claude_desktop_config.json")
	if err := os.WriteFile(target, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "claude_desktop_config.json")
	symlinkOrSkip(t, target, link)

	now := time.Date(2026, 11, 12, 17, 55, 0, 0, time.UTC)
	backup, err := WriteWithBackup(link, []byte("new\n"), now)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("link replaced by a regular file (mode %v)", fi.Mode())
	}
	if b, _ := os.ReadFile(target); string(b) != "new\n" {
		t.Errorf("target = %q", b)
	}
	resolvedDir, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Dir(backup); got != resolvedDir {
		t.Errorf("backup dir = %s, want next to the target in %s", got, resolvedDir)
	}
	if b, _ := os.ReadFile(backup); string(b) != "old\n" {
		t.Errorf("backup = %q", b)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "*.plugit-backup-*")); len(matches) != 0 {
		t.Errorf("backup written next to the link: %v", matches)
	}
}

func TestDanglingSymlinkRefused(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "gone", "claude_desktop_config.json")
	link := filepath.Join(dir, "claude_desktop_config.json")
	symlinkOrSkip(t, missing, link)

	now := time.Date(2026, 11, 12, 17, 55, 0, 0, time.UTC)
	_, err := WriteWithBackup(link, []byte("new\n"), now)
	want := link + " is a symlink to a missing file; fix or remove the link, then retry"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if strings.Contains(err.Error(), missing) {
		t.Errorf("error leaks the link's contents: %v", err)
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link changed: %v %v", fi, err)
	}
	if got, err := os.Readlink(link); err != nil || got != missing {
		t.Errorf("link now points to %q (%v)", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("dir holds %d entries, want only the link", len(entries))
	}
	if _, err := os.Lstat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("target was created: %v", err)
	}
}

// A link that resolves to neither a file nor a missing one (here a loop,
// a -> b -> a) is refused as unresolvable, not as dangling, and left alone.
func TestSymlinkLoopRefused(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "claude_desktop_config.json")
	b := filepath.Join(dir, "other.json")
	symlinkOrSkip(t, b, a)
	symlinkOrSkip(t, a, b)

	_, err := WriteWithBackup(a, []byte("new"), time.Date(2026, 11, 12, 17, 55, 0, 0, time.UTC))
	want := a + " is a symlink that can't be resolved: "
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("err = %v, want it to start with %q", err, want)
	}
	if got, err := os.Readlink(a); err != nil || got != b {
		t.Errorf("link now points to %q (%v)", got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Errorf("dir holds %d entries (%v), want only the two links", len(entries), err)
	}
}

func TestReadConfig(t *testing.T) {
	dir := t.TempDir()
	if b, existed, err := ReadConfig(filepath.Join(dir, "absent.json")); err != nil || existed || b != nil {
		t.Errorf("absent: %q %v %v", b, existed, err)
	}
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, make([]byte, MaxConfigBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadConfig(big); err == nil {
		t.Error("oversized config accepted")
	}
}

func TestCLICommands(t *testing.T) {
	e := Entry{Command: `C:\Program Files\plugit\plugit.exe`, Args: []string{"serve", "pets", "--toolset", "ro"}}
	tail := []string{"--", `C:\Program Files\plugit\plugit.exe`, "serve", "pets", "--toolset", "ro"}
	cases := []struct {
		c       Client
		add, rm []string
	}{
		{ClaudeCode, append([]string{"mcp", "add", "--scope", "user", "pets"}, tail...), []string{"mcp", "remove", "--scope", "user", "pets"}},
		{Codex, append([]string{"mcp", "add", "pets"}, tail...), []string{"mcp", "remove", "pets"}},
	}
	for _, tc := range cases {
		if add := Lookup(tc.c).AddArgs("pets", e); !slices.Equal(add, tc.add) {
			t.Errorf("%s add = %q", tc.c, add)
		}
		if rm := Lookup(tc.c).RemoveArgs("pets"); !slices.Equal(rm, tc.rm) {
			t.Errorf("%s remove = %q", tc.c, rm)
		}
	}
}

// npm installs claude as a .cmd shim, and cmd.exe re-parses its arguments:
// refuse anything cmd would interpret rather than risk running it.
func TestCheckShimArgs(t *testing.T) {
	ok := []string{"mcp", "add", "pets", `C:\Program Files\plugit\plugit.exe`, "serve"}
	if err := CheckShimArgs(`C:\npm\claude.cmd`, ok); err != nil {
		t.Errorf("plain args refused: %v", err)
	}
	for _, bad := range []string{`C:\a&b\plugit.exe`, "100%", `say"hi"`, "a|b", "a^b", "a<b", "a>b", "wow!", "line\nbreak"} {
		if err := CheckShimArgs(`C:\npm\claude.CMD`, []string{bad}); err == nil {
			t.Errorf("%q accepted for a .cmd shim", bad)
		}
		if err := CheckShimArgs(`C:\bin\claude.exe`, []string{bad}); err != nil && !strings.Contains(bad, "\n") {
			t.Errorf("%q refused for a real executable: %v", bad, err)
		}
	}
}
