package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/zigai/strata"
	"github.com/zigai/strata/codec"
	"pgregory.net/rapid"
)

func TestConfigurationLayersAndExplicitPresence(t *testing.T) {
	dir := t.TempDir()
	userPath := setTestHomes(t, dir)
	t.Chdir(dir)

	if err := os.WriteFile(
		userPath,
		[]byte("[display]\ncwd_boost=10\nshow_hints=false\n[filters]\nexit_code=[1,2]\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		filepath.Join(dir, ".zgod.toml"),
		[]byte("[display]\ncwd_boost=20\n[filters]\nexit_code=[3]\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ZGOD_DISPLAY_CWD_BOOST", "30")
	t.Setenv("ZGOD_DISPLAY_SHOW_HINTS", "true")

	opts := LoadOptions{
		Path:      "",
		NoConfig:  false,
		Overrides: []string{"display.cwd_boost=0", "display.show_hints=false"},
	}

	cfg := loadTestConfiguration(t, opts)

	if cfg.Display.CWDBoost != 0 || cfg.Display.ShowHints ||
		!reflect.DeepEqual(cfg.Filters.ExitCode, []int{3}) {
		t.Fatalf("CLI presence/local replacement failed: %+v %+v", cfg.Display, cfg.Filters)
	}

	t.Run("environment overrides files", func(t *testing.T) {
		opts.Overrides = nil

		cfg = loadTestConfiguration(t, opts)

		if cfg.Display.CWDBoost != 30 || !cfg.Display.ShowHints {
			t.Fatalf("env did not win: %+v", cfg.Display)
		}
	})
	t.Setenv("ZGOD_DISPLAY_CWD_BOOST", "40")

	opts.Path = userPath

	cfg = loadTestConfiguration(t, opts)

	if cfg.Display.CWDBoost != 40 || !reflect.DeepEqual(cfg.Filters.ExitCode, []int{1, 2}) {
		t.Fatalf("explicit file should replace discovery while yielding to env: %+v", cfg)
	}
}

func TestInitWritesCommentedTemplateAndRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := setTestHomes(t, dir)

	got, err := Init(InitOptions{Load: LoadOptions{}, Overwrite: false})
	if err != nil {
		t.Fatalf("Init() error: %v", err)
	}

	if got != path {
		t.Fatalf("Init() path = %q, want %q", got, path)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", path, err)
	}

	if string(data) != DefaultTemplate() {
		t.Fatalf("initialized content differs from DefaultTemplate()\n%s", data)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(%q) error: %v", path, err)
	}

	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o, want 600", info.Mode().Perm())
	}

	if err = os.WriteFile(path, []byte("custom = true\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(%q) error: %v", path, err)
	}

	if _, err = Init(
		InitOptions{Load: LoadOptions{}, Overwrite: false},
	); !errors.Is(
		err,
		strata.ErrFileExists,
	) ||
		!errors.Is(err, os.ErrExist) {
		t.Fatalf("Init() overwrite=false error = %v, want ErrFileExists and os.ErrExist", err)
	}

	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", path, err)
	}

	if string(data) != "custom = true\n" {
		t.Fatalf("existing config modified: %q", data)
	}

	if _, err = Init(InitOptions{Load: LoadOptions{}, Overwrite: true}); err != nil {
		t.Fatalf("Init() overwrite=true error: %v", err)
	}

	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", path, err)
	}

	if string(data) != DefaultTemplate() {
		t.Fatal("overwritten config does not match DefaultTemplate()")
	}

	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("ReadDir() error: %v", err)
	}

	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("leftover temporary file %q", entry.Name())
		}
	}
}

func loadTestConfiguration(t *testing.T, opts LoadOptions) Config {
	t.Helper()

	cfg, err := LoadWithOptions(opts)
	if err != nil {
		t.Fatal(err)
	}

	return cfg
}

func TestNoConfigSkipsInvalidFilesAndDoesNotCreateDefaults(t *testing.T) {
	dir := t.TempDir()
	path := setTestHomes(t, dir)
	t.Chdir(dir)
	t.Setenv("ZGOD_CONFIG", filepath.Join(dir, "missing", "explicit.toml"))

	if err := os.WriteFile(
		filepath.Join(dir, ".zgod.toml"),
		[]byte("invalid = ["),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadWithOptions(
		LoadOptions{
			Path:      "",
			NoConfig:  true,
			Overrides: []string{"display.show_hints=false", "filters.exit_code=[]"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Display.ShowHints || len(cfg.Filters.ExitCode) != 0 {
		t.Fatalf("overrides=%+v", cfg)
	}

	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("default config created: %v", err)
	}
}

func TestNoLocalConfigIgnoresWorkingDirectoryConfig(t *testing.T) {
	dir := t.TempDir()
	userPath := setTestHomes(t, dir)
	t.Chdir(dir)

	userDB := filepath.Join(dir, "user", "history.db")
	localDB := filepath.Join(dir, "local", "history.db")
	explicitDB := filepath.Join(dir, "explicit", "history.db")

	if err := os.WriteFile(
		userPath,
		[]byte("[db]\npath='"+userDB+"'\n[display]\ncwd_boost=10\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	localPath := filepath.Join(dir, ".zgod.toml")
	opts := LoadOptions{
		Path:          "",
		NoConfig:      false,
		NoLocalConfig: true,
		Overrides:     nil,
	}

	for name, content := range map[string]string{
		"broken":      "invalid = [",
		"unknown key": "[display]\nunknown=true\n",
		"redirecting": "[db]\npath='" + localDB + "'\n[filters]\ncommand_glob=[\"*\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(localPath, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			t.Setenv("ZGOD_DISPLAY_CWD_BOOST", "")

			_ = os.Unsetenv("ZGOD_DISPLAY_CWD_BOOST")

			cfg := loadTestConfiguration(t, opts)
			if cfg.DB.Path != userDB || cfg.Display.CWDBoost != 10 ||
				len(cfg.Filters.CommandGlob) != len(Default().Filters.CommandGlob) {
				t.Fatalf("local config was applied: %+v", cfg)
			}

			t.Setenv("ZGOD_DISPLAY_CWD_BOOST", "30")

			if cfg = loadTestConfiguration(t, opts); cfg.Display.CWDBoost != 30 {
				t.Fatalf("environment ignored: %+v", cfg.Display)
			}

			explicitPath := filepath.Join(dir, "explicit.toml")
			if err := os.WriteFile(
				explicitPath,
				[]byte("[db]\npath='"+explicitDB+"'\n"),
				0o600,
			); err != nil {
				t.Fatal(err)
			}

			explicit := opts
			explicit.Path = explicitPath

			if cfg = loadTestConfiguration(t, explicit); cfg.DB.Path != explicitDB {
				t.Fatalf("explicit config ignored: %+v", cfg.DB)
			}
		})
	}

	if err := os.WriteFile(
		localPath,
		[]byte("[db]\npath='"+localDB+"'\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	opts.NoLocalConfig = false
	if cfg := loadTestConfiguration(t, opts); cfg.DB.Path != localDB {
		t.Fatalf("default discovery ignored ./.zgod.toml: %+v", cfg.DB)
	}
}

func TestInvalidEnvironmentDoesNotCreateConfig(t *testing.T) {
	path := setTestHomes(t, t.TempDir())
	t.Setenv("ZGOD_DISPLAY_SHOW_HINTS", "not-a-boolean")

	if _, err := Load(); err == nil {
		t.Fatal("invalid environment accepted")
	}

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("invalid environment created config: %v", err)
	}
}

func configurationLayer(
	t *testing.T,
	check *rapid.T,
	layer string,
	cfg Config,
	want *Config,
) (map[string]map[string]any, []string) {
	t.Helper()

	sections := reflect.TypeFor[Config]()
	wantValue := reflect.ValueOf(want).Elem()

	var assignments []string

	generated := reflect.ValueOf(cfg)
	values := make(map[string]map[string]any)

	for section := range sections.Fields() {
		sectionName := section.Tag.Get("toml")
		for field := range section.Type.Fields() {
			key := field.Tag.Get("toml")

			name := sectionName + "." + key
			fieldValue := generated.Field(section.Index[0]).Field(field.Index[0])
			wantField := wantValue.Field(section.Index[0]).Field(field.Index[0])

			if fieldValue.Kind() == reflect.Map {
				selected, mapAssignments := configurationMapField(
					t,
					check,
					layer,
					name,
					fieldValue,
					wantField,
				)
				if len(selected) > 0 {
					if values[sectionName] == nil {
						values[sectionName] = make(map[string]any)
					}

					values[sectionName][key] = selected

					assignments = append(assignments, mapAssignments...)
				}

				continue
			}

			if !rapid.Bool().Draw(check, layer+"."+name+".present") {
				continue
			}

			value := fieldValue.Interface()

			if layer == "environment" {
				envValue, ok := environmentValue(value)
				if !ok {
					continue
				}

				wantField.Set(fieldValue)

				if values[sectionName] == nil {
					values[sectionName] = make(map[string]any)
				}

				values[sectionName][key] = value
				t.Setenv("ZGOD_"+strings.ToUpper(sectionName+"_"+key), envValue)

				continue
			}

			encoded := encodeTOMLValue(check, value)

			wantField.Set(fieldValue)

			if values[sectionName] == nil {
				values[sectionName] = make(map[string]any)
			}

			values[sectionName][key] = value

			if layer == "override" {
				assignments = append(assignments, name+"="+encoded)
			}
		}
	}

	return values, assignments
}

func configurationMapField(
	t *testing.T,
	check *rapid.T,
	layer string,
	name string,
	fieldValue reflect.Value,
	wantValue reflect.Value,
) (map[string][]string, []string) {
	t.Helper()

	if layer == "environment" {
		return nil, nil
	}

	if fieldValue.Type().Key().Kind() != reflect.String ||
		fieldValue.Type().Elem() != reflect.TypeFor[[]string]() {
		t.Fatalf("unsupported map field %s type %s", name, fieldValue.Type())
	}

	names := make([]string, 0, fieldValue.Len())

	iter := fieldValue.MapRange()
	for iter.Next() {
		names = append(names, iter.Key().String())
	}

	slices.Sort(names)

	selected := make(map[string][]string)

	var assignments []string

	if wantValue.IsNil() {
		wantValue.Set(reflect.MakeMap(wantValue.Type()))
	}

	for _, action := range names {
		entry := fieldValue.MapIndex(reflect.ValueOf(action))

		keys, ok := reflect.TypeAssert[[]string](entry)
		if !ok {
			t.Fatalf("map field %s.%s has type %T, want []string", name, action, entry.Interface())
		}

		if !rapid.Bool().Draw(check, layer+"."+name+"."+action+".present") {
			continue
		}

		picked := slices.Clone(keys)
		selected[action] = picked
		wantValue.SetMapIndex(reflect.ValueOf(action), reflect.ValueOf(picked))

		if layer == "override" {
			encoded := encodeTOMLValue(check, picked)
			assignments = append(assignments, name+"."+action+"="+encoded)
		}
	}

	return selected, assignments
}

func encodeTOMLValue(check *rapid.T, value any) string {
	check.Helper()

	data, err := codec.NewTOML().Encode(map[string]any{"value": value})
	if err != nil {
		check.Fatal(err)
	}

	_, encoded, ok := strings.Cut(strings.TrimSpace(string(data)), "=")
	if !ok {
		check.Fatalf("encoded value has no assignment: %q", data)
	}

	return strings.TrimSpace(encoded)
}

func environmentValue(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case bool:
		return strconv.FormatBool(typed), true
	case int:
		return strconv.Itoa(typed), true
	case *bool:
		if typed == nil {
			return "", false
		}

		return strconv.FormatBool(*typed), true
	case []int:
		parts := make([]string, len(typed))
		for index, item := range typed {
			parts[index] = strconv.Itoa(item)
		}

		return strings.Join(parts, ","), true
	case []string:
		for _, item := range typed {
			if item == "" || strings.TrimSpace(item) != item || strings.Contains(item, ",") {
				return "", false
			}
		}

		return strings.Join(typed, ","), true
	default:
		return "", false
	}
}

func resetConfigurationEnvironment(t *testing.T, check *rapid.T) {
	t.Helper()

	for section := range reflect.TypeFor[Config]().Fields() {
		for field := range section.Type.Fields() {
			name := "ZGOD_" + strings.ToUpper(section.Tag.Get("toml")+"_"+field.Tag.Get("toml"))
			t.Setenv(name, "")

			if err := os.Unsetenv(name); err != nil {
				check.Fatal(err)
			}
		}
	}
}

func TestSparseConfigurationPrecedenceProperty(t *testing.T) {
	dir := t.TempDir()
	userPath := setTestHomes(t, dir)
	t.Chdir(dir)
	rapid.Check(t, func(check *rapid.T) {
		resetConfigurationEnvironment(t, check)

		want := Default()

		var overrides []string

		for _, layer := range []string{"user", "local", "environment", "override"} {
			cfg := canonicalConfiguration(configurationGenerator().Draw(check, layer))
			cfg.DB.Path = filepath.Join(
				dir,
				"history-"+rapid.StringMatching("[a-z]{0,16}").Draw(check, layer+".db-path"),
			)
			values, assignments := configurationLayer(t, check, layer, cfg, &want)
			overrides = append(overrides, assignments...)

			if layer == "user" || layer == "local" {
				data, err := codec.NewTOML().Encode(values)
				if err != nil {
					check.Fatal(err)
				}

				path := userPath
				if layer == "local" {
					path = filepath.Join(dir, ".zgod.toml")
				}

				if err := os.WriteFile(path, data, 0o600); err != nil {
					check.Fatal(err)
				}
			}
		}

		got, err := LoadWithOptions(LoadOptions{Overrides: overrides})
		if err != nil {
			check.Fatal(err)
		}

		if !reflect.DeepEqual(canonicalConfiguration(got), canonicalConfiguration(want)) {
			check.Fatalf("precedence result=%+v, want=%+v", got, want)
		}
	})
}

func TestLoadWithOptionsIgnoresUnwritableDefaultConfigDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix directory permissions are required")
	}

	dir := t.TempDir()

	cfgHome := filepath.Join(dir, "cfg")
	if err := os.MkdirAll(cfgHome, 0o750); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Setenv("ZGOD_CONFIG", "")

	if err := os.Chmod(cfgHome, 0o500); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.Chmod(cfgHome, 0o750) })

	cfg, err := LoadWithOptions(LoadOptions{})
	if err != nil {
		t.Fatalf("LoadWithOptions() in read-only config dir error: %v", err)
	}

	if !reflect.DeepEqual(cfg, Default()) {
		t.Fatalf("LoadWithOptions() = %+v, want Default()", cfg)
	}

	if err = cfg.Save(); err == nil {
		t.Fatal("explicit Save() in read-only config dir succeeded, want permission error")
	}
}
