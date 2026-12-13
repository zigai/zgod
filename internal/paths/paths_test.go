package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func setConfigHome(t *testing.T, dir string) string {
	t.Helper()

	switch runtime.GOOS {
	case "windows":
		t.Setenv("APPDATA", dir)
	default:
		t.Setenv("XDG_CONFIG_HOME", dir)
	}

	return filepath.Join(dir, "zgod")
}

func setDataHome(t *testing.T, dir string) string {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", dir)
		return filepath.Join(dir, "zgod")
	}

	t.Setenv("XDG_DATA_HOME", dir)

	return filepath.Join(dir, "zgod")
}

func TestConfigDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "xdg-config")
	want := setConfigHome(t, dir)

	got, err := ConfigDir()
	if err != nil {
		t.Fatalf("ConfigDir() error: %v", err)
	}

	if got != want {
		t.Errorf("ConfigDir() = %q, want %q", got, want)
	}
}

func TestDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "xdg-data")
	want := setDataHome(t, dir)

	got, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir() error: %v", err)
	}

	if got != want {
		t.Errorf("DataDir() = %q, want %q", got, want)
	}
}

func TestEnsureDirs(t *testing.T) {
	dir := t.TempDir()
	configHome := filepath.Join(dir, "config")
	dataHome := filepath.Join(dir, "data")
	configDir := setConfigHome(t, configHome)
	dataDir := setDataHome(t, dataHome)

	if err := EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs() error: %v", err)
	}

	for _, path := range []string{configDir, dataDir} {
		info, err := os.Stat(path)
		if err != nil {
			t.Errorf("expected dir %s to exist: %v", path, err)
			continue
		}

		if !info.IsDir() {
			t.Errorf("%s is not a directory", path)
		}
	}
}

func TestEnsureParentDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config", "config.toml")

	if err := EnsureParentDir(path, 0o700); err != nil {
		t.Fatalf("EnsureParentDir() error: %v", err)
	}

	info, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("expected parent dir to exist: %v", err)
	}

	if !info.IsDir() {
		t.Fatalf("%s is not a directory", filepath.Dir(path))
	}
}

func TestExpandTilde(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("os.UserHomeDir() error: %v", err)
	}

	tests := []struct {
		input string
		want  string
	}{
		{"~/foo", filepath.Join(home, "foo")},
		{"/absolute/path", "/absolute/path"},
		{"relative", "relative"},
	}
	for _, tt := range tests {
		got, err := ExpandTilde(tt.input)
		if err != nil {
			t.Fatalf("ExpandTilde(%q) error: %v", tt.input, err)
		}

		if got != tt.want {
			t.Errorf("ExpandTilde(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestExpandTildeWindowsBackslash(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-specific path handling")
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("os.UserHomeDir() error: %v", err)
	}

	got, err := ExpandTilde(`~\foo`)
	if err != nil {
		t.Fatalf(`ExpandTilde("~\\foo") error: %v`, err)
	}

	want := filepath.Join(home, "foo")
	if got != want {
		t.Fatalf(`ExpandTilde("~\\foo") = %q, want %q`, got, want)
	}
}

func TestExpandTildeRejectsUserForm(t *testing.T) {
	_, err := ExpandTilde("~postgres/history.db")
	if err == nil {
		t.Fatal("ExpandTilde should reject unsupported ~user form")
	}

	if !strings.Contains(err.Error(), "unsupported tilde form") {
		t.Fatalf("ExpandTilde error = %v, want unsupported tilde form", err)
	}
}

func TestConfigFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg")

	got, err := ConfigFile()
	if err != nil {
		t.Fatalf("ConfigFile() error: %v", err)
	}

	if !strings.HasSuffix(got, "config.toml") {
		t.Errorf("ConfigFile() = %q, expected config.toml suffix", got)
	}
}

func TestDatabaseFile(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/tmp/xdg")

	got, err := DatabaseFile()
	if err != nil {
		t.Fatalf("DatabaseFile() error: %v", err)
	}

	if !strings.HasSuffix(got, "history.db") {
		t.Errorf("DatabaseFile() = %q, expected history.db suffix", got)
	}
}

func TestRelativeXDGHomesAreIgnored(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("XDG directories apply on Unix")
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "relative-config")
	t.Setenv("XDG_DATA_HOME", filepath.Join("relative", "data"))

	configDir, err := ConfigDir()
	if err != nil {
		t.Fatalf("ConfigDir() error: %v", err)
	}

	if want := filepath.Join(home, ".config", "zgod"); configDir != want {
		t.Fatalf("ConfigDir() = %q, want %q", configDir, want)
	}

	dataDir, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir() error: %v", err)
	}

	if want := filepath.Join(home, ".local", "share", "zgod"); dataDir != want {
		t.Fatalf("DataDir() = %q, want %q", dataDir, want)
	}
}
