package tui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/zigai/zgod/internal/config"
)

const (
	indicatorPillPaddingX = 1
	footerHoverBg         = "240"
)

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
	ExitOk          lipgloss.Style
	ExitFail        lipgloss.Style
	ColumnHeader    lipgloss.Style
	ColumnHeaderBar lipgloss.Style
	SelectionBar    lipgloss.Style
	SelectedCmd     lipgloss.Style
	Cmd             lipgloss.Style

	FullLineFill         lipgloss.Style
	ExitOkFullLine       lipgloss.Style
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
	selectedBg := parseColor(theme.SelectedBg)
	hoverBg := lipgloss.Color(footerHoverBg)

	exitOk := lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Bold(true)
	exitFail := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Bold(true)
	meta := lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	selectedCmd := lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Bold(true)
	helpKey := lipgloss.NewStyle().Foreground(lipgloss.Color("12")).Bold(true)
	helpDesc := lipgloss.NewStyle().Foreground(lipgloss.Color("245"))

	matchFullLine := matchStyle
	if theme.MatchBg == "" {
		matchFullLine = matchStyle.Background(selectedBg)
	}

	return Styles{
		Prompt: lipgloss.NewStyle().
			Foreground(parseColor(theme.PromptColor)).
			Bold(true).
			PaddingRight(1),

		Match: matchStyle,

		HeaderBar: lipgloss.NewStyle().
			Foreground(lipgloss.Color("252")).
			Padding(0, 1),

		Input: lipgloss.NewStyle().
			Foreground(lipgloss.Color("252")),

		Footer: lipgloss.NewStyle().
			Foreground(lipgloss.Color("245")).
			Padding(0, 1),

		Border: lipgloss.NewStyle().
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(borderColor(theme)),

		Title: lipgloss.NewStyle().
			Foreground(parseColor(theme.PromptColor)).
			Bold(true).
			Background(lipgloss.Color("236")).
			Padding(0, 2),

		HelpKey:  helpKey,
		HelpDesc: helpDesc,

		Dimmed: lipgloss.NewStyle().
			Foreground(lipgloss.Color("240")),
		Meta:     meta,
		ExitOk:   exitOk,
		ExitFail: exitFail,
		ColumnHeader: lipgloss.NewStyle().
			Foreground(lipgloss.Color("244")).
			Bold(true),
		ColumnHeaderBar: lipgloss.NewStyle().
			Foreground(lipgloss.Color("244")),
		SelectionBar: selectionBarStyle,
		SelectedCmd:  selectedCmd,
		Cmd: lipgloss.NewStyle().
			Foreground(lipgloss.Color("250")),

		FullLineFill:         lipgloss.NewStyle().Background(selectedBg),
		ExitOkFullLine:       exitOk.Background(selectedBg),
		ExitFailFullLine:     exitFail.Background(selectedBg),
		MetaFullLine:         meta.Background(selectedBg),
		SelectedCmdFullLine:  selectedCmd.Background(selectedBg),
		MatchFullLine:        matchFullLine,
		SelectionBarFullLine: selectionBarStyle.Background(selectedBg),

		IndicatorActive: lipgloss.NewStyle().
			Background(lipgloss.Color("238")).
			Bold(true).
			Padding(0, indicatorPillPaddingX),
		IndicatorInactive: lipgloss.NewStyle().
			Foreground(lipgloss.Color("243")).
			Background(lipgloss.Color("235")).
			Padding(0, indicatorPillPaddingX),

		FooterHover:   lipgloss.NewStyle().Background(hoverBg),
		HelpKeyHover:  helpKey.Background(hoverBg),
		HelpDescHover: helpDesc.Background(hoverBg),
		PreviewHeader: lipgloss.NewStyle().
			Foreground(lipgloss.Color("245")).
			Bold(true),
	}
}

func borderColor(theme config.ThemeConfig) lipgloss.TerminalColor {
	switch {
	case theme.BorderColor != "":
		return parseColor(theme.BorderColor)
	case theme.ModeColor != "":
		return parseColor(theme.ModeColor)
	default:
		return lipgloss.Color("240")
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
