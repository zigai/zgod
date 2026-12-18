<h1 align="center">zgod</h1>

<p align="center">
  <a href="https://github.com/zigai/zgod/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/zigai/zgod/ci.yml?branch=master&label=tests&labelColor=30363d" alt="tests"></a>
  <a href="https://github.com/zigai/zgod/releases/latest"><img src="https://img.shields.io/github/v/release/zigai/zgod?label=release&color=blue&logo=github&labelColor=30363d" alt="release"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/zigai/zgod?label=&logo=go&logoColor=white&labelColor=30363d" alt="go"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/zigai/zgod?label=license&labelColor=30363d" alt="license"></a>
</p>

<p align="center">
  Local shell history search and command suggestions, backed by SQLite.
</p>

<p align="center">
  <img src="assets/ui.png" alt="zgod interactive shell history search UI">
</p>

## Features

- **Match modes:** `fuzzy` / `regex` / `glob`
- **Autosuggestions (zsh):** inline ghost text ranked by frecency, repo, and transitions
- **Up-arrow history (zsh):** prefix cycling prioritized by directory and git repo
- **Filters:** current directory, deduplication, fail filter (`include`/`exclude`/`only`), and recording exclusion rules
- **Persistent storage:** local `SQLite` history with database import (`zgod import`)
- **Configurable UI:** prompt, colors, layout, multiline preview, and custom keybindings
- **Script output:** non-interactive search (`zgod search --json`) and suggestions (`zgod suggest`)
- **Supported shells:** `bash`, `zsh`, `fish`, and `powershell`

## Installation

### Quick install

**Unix (Linux/macOS):**

```sh
curl -fsSL https://raw.githubusercontent.com/zigai/zgod/master/install.sh | sh
```

**Windows:**

```powershell
irm https://raw.githubusercontent.com/zigai/zgod/master/install.ps1 | iex
```

### Go install

```sh
go install github.com/zigai/zgod@latest
```

### Prebuilt binaries

Download the latest binaries from the [GitHub Releases page](https://github.com/zigai/zgod/releases/latest).

### Build from source

```sh
git clone https://github.com/zigai/zgod.git
cd zgod
go build -o zgod .
```

## Setup

### Automatic

```sh
zgod install bash   # or zsh, fish, powershell
```

### Manual

If you prefer manual setup, add the snippet for your shell to your shell config file.

**Bash** (`~/.bashrc`)

```bash
if command -v zgod >/dev/null 2>&1; then eval "$(zgod init bash)"; fi
```

**zsh** (`~/.zshrc`)

```zsh
if command -v zgod >/dev/null 2>&1; then eval "$(zgod init zsh)"; fi
```

**Fish** (`~/.config/fish/conf.d/zgod.fish`)

```fish
type -q zgod; and zgod init fish | source
```

**PowerShell** (`$PROFILE`)

```powershell
if (Get-Command zgod -ErrorAction SilentlyContinue) { Invoke-Expression (& zgod init powershell) }
```

## Keybindings

Search and global keys:

| Key                          | Action                                                         |
| ---------------------------- | -------------------------------------------------------------- |
| `enter`                      | Accept selection                                               |
| `esc`                        | Cancel search                                                  |
| `ctrl+c`                     | Exit immediately (`global.interrupt`)                          |
| `up` / `ctrl+p`              | Move selection up                                              |
| `down` / `ctrl+n` / `ctrl+r` | Move selection down                                            |
| `pgup` / `pgdown`            | Move up or down one page                                       |
| `home` / `end`               | Jump to first or last result                                   |
| `ctrl+s`                     | Cycle match mode (fuzzy / regex / glob)                        |
| `alt+f` / `alt+r` / `alt+g`  | Fuzzy / regex / glob mode                                      |
| `ctrl+d`                     | Cancel when query is empty, else delete forward                |
| `alt+d`                      | Toggle current directory filter                                |
| `ctrl+g`                     | Toggle deduplication                                           |
| `ctrl+f`                     | Cycle fail filter (include / exclude / only)                   |
| `alt+t`                      | Cycle date sort (off / newest / oldest)                        |
| `alt+p`                      | Open scrollable multiline preview                              |
| `f1`                         | Open scrollable help                                           |
| `alt+1` … `alt+9`, `alt+0`   | Accept visible result 1-10                                     |

Help and preview overlays:

| Key                                    | Action                                   |
| -------------------------------------- | ---------------------------------------- |
| `esc` / `q` / `f1`                     | Close help                               |
| `esc` / `q` / `alt+p`                  | Close preview                            |
| `up` / `k` / `ctrl+p`                  | Scroll up                                |
| `down` / `j` / `ctrl+n`                | Scroll down                              |
| `pgup` / `ctrl+b`, `pgdown` / `ctrl+f` | Scroll by page (`space` also pages down) |
| `ctrl+u` / `ctrl+d`                    | Scroll up or down half a page            |
| `home` / `g g`                         | Jump to top                              |
| `end` / `G`                            | Jump to bottom                           |
| `u`                                    | Toggle showing unbound actions in help   |
| `tab`                                  | Cycle scope filter in help               |
| `enter`                                | Accept previewed command                 |
| `y`                                    | Copy previewed command to clipboard      |

Query editing uses readline-style bindings (`left`/`right`, `ctrl+a`/`ctrl+e`, `ctrl+w`, `alt+left`/`alt+right`, `ctrl+u`/`ctrl+k`, `backspace`/`delete`, `ctrl+v`). Run `zgod config keys` to list every bound and unbound action.

## Configuration

```toml
[db]
path = ""  # default: platform-specific history path; custom paths must be absolute or use ~/

[filters]
ignore_space = true       # skip commands starting with a space
exit_code = [130]         # exit codes to skip, e.g. 130 = Ctrl+C
command_glob = []         # command glob patterns to skip, e.g. ["cd *", "ls", "exit"]
command_regex = []        # command regex patterns to skip, e.g. ["^sudo "]
directory_glob = []       # directory glob patterns to skip, e.g. ["/tmp/**"]
directory_regex = []      # directory regex patterns to skip, e.g. ["^/tmp"]
max_command_length = 0    # skip commands longer than this in characters (0 = disabled)

[theme]
prompt = "> "
prompt_color = "cyan"
match_color = "yellow"
match_bold = true
match_underline = true
match_bg = ""
selected_bg = ""
selected_fg = ""
selection_bar_show = true
selection_bar_char = "▌ "
selection_bar_color = "14"
selection_full_line = true
mode_color = "gray"
border_color = ""

[display]
time_format = "relative"        # relative | absolute
duration_format = "auto"        # auto | ms | s
show_hints = true               # show footer hints
show_directory = false          # show directory column in search results
instant_execute = false         # execute accepted command immediately
enable_fuzzy = true             # enable fuzzy match mode
enable_regex = true             # enable regex match mode
enable_glob = true              # enable glob match mode
cwd_boost = 50                  # ranking boost for commands from current directory
default_scope = "normal"        # normal | cwd
default_mode = "fuzzy"          # fuzzy | regex | glob
default_fail_filter = "include" # include | exclude | only
startup_limit = 10000           # max history entries loaded at startup
hide_multiline = false          # hide multiline commands from results
multiline_preview = "popup"     # popup | preview_pane | expand | collapsed
multiline_collapse = " "        # symbol to replace newlines in collapsed view
nerd_font = true                # use nerd font icon for navigation by default

# Arrays list alternative bindings; [] unbinds an action.
# Space-separated strokes define a sequence, e.g. ["g g"].
# Run `zgod config keys --format toml` for every available action (including unbound ones),
# and `zgod config init` to write the default config file.

[keys.global]
interrupt = ["ctrl+c"]

[keys.search]
move_up = ["up", "ctrl+p"]
move_down = ["down", "ctrl+n", "ctrl+r"]
accept = ["enter"]
cancel = ["esc"]
delete_char_or_cancel = ["ctrl+d"] # cancel when query is empty, else delete forward
mode_next = ["ctrl+s"]
mode_fuzzy = ["alt+f"]
mode_regex = ["alt+r"]
mode_glob = ["alt+g"]
cwd_toggle = ["alt+d"]
dedupe_toggle = ["ctrl+g"]
fails_next = ["ctrl+f"]
sort_next = ["alt+t"]
help_open = ["f1"]
preview_open = ["alt+p"]
select_1 = ["alt+1"] # alt+1..alt+9 and alt+0 accept visible results
select_0 = ["alt+0"]

[keys.help]
close = ["esc", "q", "f1"]
scroll_up = ["up", "k", "ctrl+p"]
scroll_down = ["down", "j", "ctrl+n"]
scroll_top = ["home", "g g"]
toggle_unbound = ["u"]
cycle_scope_filter = ["tab"]

[keys.preview]
close = ["esc", "q", "alt+p"]
scroll_up = ["up", "k", "ctrl+p"]
scroll_top = ["home", "g g"]
accept = ["enter"]
copy = ["y"]

[suggest]
enable_up_arrow = true
enable_autosuggest = true
use_repo_root = true            # prioritize history from the current git repository
max_length = 200
exclude_global = ["cd *"]
```

The config file is at `~/.config/zgod/config.toml` (`%APPDATA%\zgod\config.toml` on Windows).

## License

[MIT](LICENSE)
