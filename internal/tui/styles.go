package tui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/zigai/zgod/internal/config"
)

const indicatorPillPaddingX = 1

type Styles struct {
	Prompt          lipgloss.Style
	Match           lipgloss.Style
	HeaderBar       lipgloss.Style
	Input           lipgloss.Style
	Footer          lipgloss.Style
	Border          lipgloss.Style
	Title           lipgloss.Style
	HelpKey         lipgloss.Style
	HelpDesc        lipgloss.Style
	Dimmed          lipgloss.Style
	Meta            lipgloss.Style
	ExitOK          lipgloss.Style
	ExitFail        lipgloss.Style
	ColumnHeader    lipgloss.Style
	ColumnHeaderBar lipgloss.Style
	SelectionBar    lipgloss.Style
	SelectedCmd     lipgloss.Style
	Cmd             lipgloss.Style

	FullLineFill         lipgloss.Style
	ExitOKFullLine       lipgloss.Style
	ExitFailFullLine     lipgloss.Style
	MetaFullLine         lipgloss.Style
	SelectedCmdFullLine  lipgloss.Style
	MatchFullLine        lipgloss.Style
	SelectionBarFullLine lipgloss.Style

	IndicatorActive   lipgloss.Style
	IndicatorInactive lipgloss.Style

	FooterHover   lipgloss.Style
	HelpKeyHover  lipgloss.Style
	HelpDescHover lipgloss.Style
	PreviewHeader lipgloss.Style
}

func NewStyles(theme config.ThemeConfig) Styles {
	matchStyle := newMatchStyle(theme)
	selectionBarStyle := newSelectionBarStyle(theme)
	selectedBg := theme.SelectedBg

	dimColor := lipgloss.Color("8")
	exitOK := lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Bold(true)
	exitFail := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Bold(true)
	meta := lipgloss.NewStyle().Foreground(dimColor)

	selectedCmd := lipgloss.NewStyle().Bold(true)
	if selectedBg == "" {
		selectedCmd = selectedCmd.Reverse(true)
	}

	helpKey := lipgloss.NewStyle().Foreground(lipgloss.Color("12")).Bold(true)
	helpDesc := lipgloss.NewStyle().Foreground(dimColor)

	matchFullLine := matchStyle
	if theme.MatchBg == "" {
		matchFullLine = fullLineStyle(matchStyle, selectedBg)
	}

	metaFullLine := fullLineStyle(meta, selectedBg)
	if selectedBg == "" {
		metaFullLine = lipgloss.NewStyle().Faint(true).Reverse(true)
	}

	return Styles{
		Prompt: lipgloss.NewStyle().
			Foreground(parseColor(theme.PromptColor)).
			Bold(true).
			PaddingRight(1),

		Match: matchStyle,

		HeaderBar: lipgloss.NewStyle().
			Padding(0, 1),

		Input: lipgloss.NewStyle(),

		Footer: lipgloss.NewStyle().
			Foreground(dimColor).
			Padding(0, 1),

		Border: lipgloss.NewStyle().
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(borderColor(theme)),

		Title: lipgloss.NewStyle().
			Foreground(parseColor(theme.PromptColor)).
			Bold(true).
			Padding(0, 2),

		HelpKey:  helpKey,
		HelpDesc: helpDesc,

		Dimmed: lipgloss.NewStyle().
			Foreground(dimColor),
		Meta:     meta,
		ExitOK:   exitOK,
		ExitFail: exitFail,
		ColumnHeader: lipgloss.NewStyle().
			Foreground(dimColor).
			Bold(true),
		ColumnHeaderBar: lipgloss.NewStyle().
			Foreground(dimColor),
		SelectionBar: selectionBarStyle,
		SelectedCmd:  selectedCmd,
		Cmd:          lipgloss.NewStyle(),

		FullLineFill:         fullLineStyle(lipgloss.NewStyle(), selectedBg),
		ExitOKFullLine:       fullLineStyle(exitOK, selectedBg),
		ExitFailFullLine:     fullLineStyle(exitFail, selectedBg),
		MetaFullLine:         metaFullLine,
		SelectedCmdFullLine:  fullLineStyle(selectedCmd, selectedBg),
		MatchFullLine:        matchFullLine,
		SelectionBarFullLine: fullLineStyle(selectionBarStyle, selectedBg),

		IndicatorActive: lipgloss.NewStyle().
			Bold(true).
			Reverse(true).
			Padding(0, indicatorPillPaddingX),
		IndicatorInactive: lipgloss.NewStyle().
			Foreground(dimColor).
			Padding(0, indicatorPillPaddingX),

		FooterHover:   lipgloss.NewStyle().Underline(true),
		HelpKeyHover:  helpKey.Underline(true),
		HelpDescHover: helpDesc.Underline(true),
		PreviewHeader: lipgloss.NewStyle().
			Foreground(dimColor).
			Bold(true),
	}
}

func fullLineStyle(style lipgloss.Style, selectedBg string) lipgloss.Style {
	if selectedBg == "" {
		return style.Reverse(true)
	}

	return style.Background(parseColor(selectedBg))
}

func borderColor(theme config.ThemeConfig) lipgloss.TerminalColor {
	switch {
	case theme.BorderColor != "":
		return parseColor(theme.BorderColor)
	case theme.ModeColor != "":
		return parseColor(theme.ModeColor)
	default:
		return lipgloss.Color("8")
	}
}

func newMatchStyle(theme config.ThemeConfig) lipgloss.Style {
	style := lipgloss.NewStyle().Foreground(parseColor(theme.MatchColor))
	if config.BoolDefault(theme.MatchBold, true) {
		style = style.Bold(true)
	}

	if config.BoolDefault(theme.MatchUnderline, true) {
		style = style.Underline(true)
	}

	if theme.MatchBg != "" {
		style = style.Background(parseColor(theme.MatchBg))
	}

	return style
}

func newSelectionBarStyle(theme config.ThemeConfig) lipgloss.Style {
	barColor := theme.SelectionBarColor
	if barColor == "" {
		barColor = "14"
	}

	return lipgloss.NewStyle().
		Foreground(parseColor(barColor)).
		Bold(true)
}

func parseColor(s string) lipgloss.TerminalColor {
	switch s {
	case "":
		return lipgloss.NoColor{}
	case "black":
		return lipgloss.Color("0")
	case "red":
		return lipgloss.Color("1")
	case "green":
		return lipgloss.Color("2")
	case "yellow":
		return lipgloss.Color("3")
	case "blue":
		return lipgloss.Color("4")
	case "magenta":
		return lipgloss.Color("5")
	case "cyan":
		return lipgloss.Color("6")
	case "white":
		return lipgloss.Color("7")
	case "gray":
		return lipgloss.Color("8")
	default:
		return lipgloss.Color(s)
	}
}
