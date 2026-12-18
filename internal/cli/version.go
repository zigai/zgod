package cli

import (
	"fmt"
	"runtime/debug"
)

const shortCommitLen = 7

var buildDate = ""

func versionText() string {
	info, _ := debug.ReadBuildInfo()

	return formatVersion(version, commit, dirty, buildDate, info)
}

func formatVersion(v string, c string, modified string, date string, info *debug.BuildInfo) string {
	if info != nil {
		if v == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = info.Main.Version
		}

		for _, setting := range info.Settings {
			switch {
			case setting.Key == "vcs.revision" && c == "none":
				c = setting.Value[:min(shortCommitLen, len(setting.Value))]
			case setting.Key == "vcs.modified" && modified == "":
				modified = setting.Value
			}
		}
	}

	if modified == "true" {
		c += ", dirty"
	}

	if date != "" {
		return fmt.Sprintf("zgod %s (%s, %s)", v, c, date)
	}

	return fmt.Sprintf("zgod %s (%s)", v, c)
}
