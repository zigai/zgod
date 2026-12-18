package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/zigai/strata"
	"github.com/zigai/strata/codec"

	"github.com/zigai/zgod/internal/paths"
)

type InspectedFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Source string `json:"source,omitempty"`
	Kind   string `json:"-"`
}

type UnknownKey struct {
	Key        string
	Path       string
	Line       int
	Suggestion string
}

type Inspection struct {
	Files           []InspectedFile
	Config          Config
	Meta            *strata.Metadata
	LoadErr         error
	ValidateErr     error
	UnknownKeys     []UnknownKey
	HasConfigFile   bool
	ProblemPath     string
	PermissionPaths []string
}

type doctorConfig Config

func Inspect(opts LoadOptions) Inspection {
	result := Inspection{
		Files:           nil,
		Config:          Default(),
		Meta:            nil,
		LoadErr:         nil,
		ValidateErr:     nil,
		UnknownKeys:     nil,
		HasConfigFile:   false,
		ProblemPath:     "",
		PermissionPaths: nil,
	}

	files, candidatesErr := doctorConfigFiles(opts)
	result.Files = files

	for _, file := range files {
		if file.Status != "loaded" && file.Status != "invalid" && file.Status != "unreadable" {
			continue
		}

		result.HasConfigFile = true

		if file.Kind != "system" {
			result.PermissionPaths = append(result.PermissionPaths, file.Path)
		}

		if result.ProblemPath == "" &&
			(file.Status == "invalid" || file.Status == "unreadable") {
			result.ProblemPath = file.Path
		}
	}

	loadDoctorConfig(&result, opts, candidatesErr)

	if result.LoadErr != nil && result.ProblemPath == "" {
		result.ProblemPath = doctorExplicitPath(opts)
	}

	if result.Meta != nil {
		for _, unknown := range result.Meta.UnknownKeys() {
			result.UnknownKeys = append(result.UnknownKeys, UnknownKey{
				Key:        unknown.Key,
				Path:       unknown.Path,
				Line:       unknown.Line,
				Suggestion: unknown.Suggestion,
			})
		}
	}

	return result
}

func loadDoctorConfig(result *Inspection, opts LoadOptions, candidatesErr error) {
	if candidatesErr != nil {
		result.LoadErr = candidatesErr
		return
	}

	if err := ValidateOverrides(opts.Overrides); err != nil {
		result.LoadErr = err
		return
	}

	strataOpts, err := doctorStrataOptions(opts)
	if err != nil {
		result.LoadErr = err
		return
	}

	loaded, meta, loadErr := strata.LoadWithMetadata[doctorConfig](strataOpts...)
	if loadErr != nil {
		result.LoadErr = loadErr
		return
	}

	result.Config = Config(loaded)
	result.Meta = meta
	result.ValidateErr = result.Config.ValidateWith(meta)
}

func doctorConfigFiles(opts LoadOptions) ([]InspectedFile, error) {
	if opts.NoConfig {
		path, err := doctorUserConfigPath()
		if err != nil {
			return nil, err
		}

		return []InspectedFile{
			{Path: path, Status: "skipped", Source: "", Kind: "user"},
		}, nil
	}

	explicit, source := doctorExplicitPathWithSource(opts)
	if explicit != "" {
		expanded, err := paths.ExpandTilde(explicit)
		if err != nil {
			return []InspectedFile{
				{Path: explicit, Status: "invalid", Source: source, Kind: "explicit"},
			}, fmt.Errorf("expanding config path: %w", err)
		}

		file := doctorInspectFile(expanded)
		file.Source = source
		file.Kind = "explicit"

		return []InspectedFile{file}, nil
	}

	files := make([]InspectedFile, 0, 3)

	if systemPath := doctorSystemConfigPath(); systemPath != "" {
		file := doctorInspectFile(systemPath)
		file.Kind = "system"
		files = append(files, file)
	}

	userPath, err := doctorUserConfigPath()
	if err != nil {
		return nil, err
	}

	file := doctorInspectFile(userPath)
	file.Kind = "user"
	files = append(files, file)

	if !opts.NoLocalConfig {
		localFile := doctorInspectFile(".zgod.toml")
		localFile.Kind = "local"
		files = append(files, localFile)
	}

	return files, nil
}

func doctorInspectFile(path string) InspectedFile {
	file := InspectedFile{Path: path, Status: "not_found", Source: "", Kind: ""}

	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return file
	}

	if err != nil {
		file.Status = "unreadable"

		return file
	}

	if info.IsDir() || !info.Mode().IsRegular() {
		file.Status = "invalid"

		return file
	}

	data, err := os.ReadFile(path)
	if err != nil {
		file.Status = "unreadable"

		return file
	}

	var cfg Config
	if err = codec.NewTOML().Decode(data, &cfg); err != nil {
		file.Status = "invalid"

		return file
	}

	file.Status = "loaded"

	return file
}

func doctorExplicitPath(opts LoadOptions) string {
	path, _ := doctorExplicitPathWithSource(opts)
	return path
}

func doctorExplicitPathWithSource(opts LoadOptions) (string, string) {
	if opts.Path != "" {
		return opts.Path, "--config"
	}

	if path := os.Getenv("ZGOD_CONFIG"); path != "" {
		return path, "ZGOD_CONFIG"
	}

	return "", ""
}

func doctorUserConfigPath() (string, error) {
	dir, err := paths.ConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolving config directory: %w", err)
	}

	return filepath.Join(dir, "config.toml"), nil
}

func doctorSystemConfigPath() string {
	if runtime.GOOS == "windows" {
		programData := os.Getenv("ProgramData")
		if programData == "" {
			programData = `C:\ProgramData`
		}

		path := filepath.Join(programData, AppName, "config.toml")

		//nolint:gosec // read-only probe of a fixed system config location
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}

		return ""
	}

	dirs := os.Getenv("XDG_CONFIG_DIRS")

	candidates := []string{"/etc/xdg"}
	if dirs != "" {
		candidates = strings.Split(dirs, ":")
	}

	for _, dir := range candidates {
		trimmed := strings.TrimSpace(dir)
		if trimmed == "" || !filepath.IsAbs(trimmed) {
			continue
		}

		path := filepath.Join(trimmed, AppName, "config.toml")

		//nolint:gosec // read-only probe of a fixed system config location
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}

	return ""
}

func doctorStrataOptions(opts LoadOptions) ([]strata.Option, error) {
	strataOpts := []strata.Option{
		strata.WithDefaults[doctorConfig](doctorConfig(Default())),
	}

	if opts.NoConfig {
		strataOpts = append(
			strataOpts,
			strata.WithoutFileDiscovery(),
			strata.WithEnvPrefix(EnvPrefix),
		)

		return appendDoctorOverrides(strataOpts, opts.Overrides), nil
	}

	strataOpts = append(strataOpts, strata.WithFormats("toml"), strata.WithEnvPrefix(EnvPrefix))

	explicit := opts.Path
	if explicit == "" {
		explicit = os.Getenv("ZGOD_CONFIG")
	}

	if explicit != "" {
		expanded, err := paths.ExpandTilde(explicit)
		if err != nil {
			return nil, fmt.Errorf("expanding config path: %w", err)
		}

		strataOpts = append(strataOpts, strata.WithoutFileDiscovery(), strata.WithPath(expanded))

		return appendDoctorOverrides(strataOpts, opts.Overrides), nil
	}

	strataOpts = append(strataOpts, strata.WithAppName(AppName))
	if !opts.NoLocalConfig {
		strataOpts = append(strataOpts, strata.WithOptionalPath(".zgod.toml"))
	}

	return appendDoctorOverrides(strataOpts, opts.Overrides), nil
}

func appendDoctorOverrides(strataOpts []strata.Option, overrides []string) []strata.Option {
	if len(overrides) == 0 {
		return strataOpts
	}

	return append(strataOpts, strata.WithContribution[doctorConfig](
		func(cfg *doctorConfig, rec *strata.Recorder) error {
			for _, assignment := range overrides {
				key, rawValue, err := splitAssignment(assignment)
				if err != nil {
					return err
				}

				if err = codec.NewTOML().Decode([]byte(assignment), cfg); err != nil {
					return fmt.Errorf("%w: --set %s: %w", errInvalidSetting, key, err)
				}

				rec.Record(strata.Origin{
					Key:      key,
					Source:   strata.SourceFlag,
					Path:     "--set",
					Line:     0,
					RawValue: rawValue,
					IsSecret: false,
				})
			}

			return nil
		},
	))
}
