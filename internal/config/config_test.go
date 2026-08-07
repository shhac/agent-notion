package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// isolate points config at a throwaway XDG dir so tests never touch the real
// config or keychain.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AGENT_NOTION_NO_KEYCHAIN", "1")
	return filepath.Join(dir, AppName, "config.json")
}

func TestReadMissingFileIsEmpty(t *testing.T) {
	isolate(t)
	if got := Read(); got.DefaultWorkspace != "" || got.Workspaces != nil {
		t.Fatalf("expected empty config, got %+v", got)
	}
}

func TestReadCorruptFileIsEmpty(t *testing.T) {
	path := isolate(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Read(); got.DefaultWorkspace != "" {
		t.Fatalf("corrupt file should read as empty, got %+v", got)
	}
}

func TestReadExistingTSConfig(t *testing.T) {
	path := isolate(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// A config.json as the TS binary writes it, with a keychain placeholder.
	raw := `{
  "default_workspace": "acme",
  "workspaces": {
    "acme": {
      "workspace_id": "ws-1",
      "workspace_name": "Acme",
      "bot_id": "bot-1",
      "auth_type": "oauth",
      "access_token": "__KEYCHAIN__",
      "refresh_token": "__KEYCHAIN__"
    }
  }
}
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := Read()
	if cfg.DefaultWorkspace != "acme" {
		t.Fatalf("default_workspace = %q", cfg.DefaultWorkspace)
	}
	ws, ok := cfg.Workspaces["acme"]
	if !ok {
		t.Fatal("workspace acme missing")
	}
	if ws.AuthType != AuthOAuth {
		t.Errorf("auth_type = %q", ws.AuthType)
	}
	if ws.AccessToken != KeychainPlaceholder {
		t.Errorf("access_token = %q, want placeholder", ws.AccessToken)
	}
}

func TestWriteThenReadRoundTrips(t *testing.T) {
	isolate(t)
	want := Config{
		DefaultWorkspace: "acme",
		Workspaces: map[string]Workspace{
			"acme": {
				WorkspaceID:   "ws-1",
				WorkspaceName: "Acme",
				BotID:         "bot-1",
				AuthType:      AuthInternalIntegration,
				AccessToken:   KeychainPlaceholder,
			},
		},
	}
	if err := Write(want); err != nil {
		t.Fatal(err)
	}

	got := Read()
	if got.DefaultWorkspace != want.DefaultWorkspace {
		t.Errorf("default_workspace = %q", got.DefaultWorkspace)
	}
	if got.Workspaces["acme"].AuthType != AuthInternalIntegration {
		t.Errorf("auth_type = %q", got.Workspaces["acme"].AuthType)
	}

	// File must be 0600 (secrets live here).
	info, err := os.Stat(Path())
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config mode = %o, want 600", perm)
	}
}

// Concurrent Update calls must not lose each other's entries.
//
// Before Update existed, every writer did Read() -> mutate -> Write() out of
// three separate calls. Two concurrent CLI invocations each built their write
// from a snapshot taken before the other landed, so all but the last were
// erased.
func TestConcurrentUpdatesDoNotLoseEntries(t *testing.T) {
	isolate(t)

	const writers = 20
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			alias := fmt.Sprintf("space-%02d", i)
			err := Update(func(c *Config) error {
				if c.Workspaces == nil {
					c.Workspaces = map[string]Workspace{}
				}
				c.Workspaces[alias] = Workspace{
					WorkspaceID: fmt.Sprintf("ws-%02d", i),
					BotID:       fmt.Sprintf("bot-%02d", i),
					AccessToken: KeychainPlaceholder,
				}
				return nil
			})
			if err != nil {
				t.Errorf("Update(%s): %v", alias, err)
			}
		}(i)
	}
	wg.Wait()

	got := Read()
	if len(got.Workspaces) != writers {
		t.Fatalf("%d of %d concurrent updates survived — updates were lost", len(got.Workspaces), writers)
	}
	for i := range writers {
		alias := fmt.Sprintf("space-%02d", i)
		if _, ok := got.Workspaces[alias]; !ok {
			t.Errorf("%s was lost from config.json", alias)
		}
	}
}

// A settings write and an auth write touch disjoint parts of one document, so
// each must preserve what the other just wrote.
func TestConcurrentSettingsAndWorkspaceWritesCoexist(t *testing.T) {
	isolate(t)

	const writers = 20
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			alias := fmt.Sprintf("space-%02d", i)
			err := Update(func(c *Config) error {
				if c.Workspaces == nil {
					c.Workspaces = map[string]Workspace{}
				}
				c.Workspaces[alias] = Workspace{WorkspaceID: fmt.Sprintf("ws-%02d", i)}
				return nil
			})
			if err != nil {
				t.Errorf("Update(%s): %v", alias, err)
			}
		}(i)
		go func(i int) {
			defer wg.Done()
			if err := UpdateSettings(func(s *Settings) { s.PageSize = 1 + i%100 }); err != nil {
				t.Errorf("UpdateSettings: %v", err)
			}
		}(i)
	}
	wg.Wait()

	got := Read()
	if len(got.Workspaces) != writers {
		t.Fatalf("%d of %d workspaces survived alongside the settings writes", len(got.Workspaces), writers)
	}
	if got.Settings == nil || got.Settings.PageSize == 0 {
		t.Error("settings were lost under concurrent workspace writes")
	}
}

// Update must not persist anything when the callback returns ErrSkipWrite, and
// must not report that as a failure — the deliberate no-op paths
// (SetDefaultWorkspace on an unknown alias, a refresh for a workspace that has
// since been removed) depend on it.
func TestUpdateSkipWriteLeavesFileUntouched(t *testing.T) {
	path := isolate(t)

	if err := Update(func(c *Config) error {
		c.DefaultWorkspace = "acme"
		return ErrSkipWrite
	}); err != nil {
		t.Fatalf("ErrSkipWrite should not surface as an error: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("config.json should not have been created, stat err = %v", err)
	}

	sentinel := errors.New("validation failed")
	if err := Update(func(c *Config) error {
		c.DefaultWorkspace = "acme"
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Errorf("Update error = %v, want %v", err, sentinel)
	}
	if got := Read().DefaultWorkspace; got != "" {
		t.Errorf("aborted update persisted %q", got)
	}
}
