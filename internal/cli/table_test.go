package cli

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestTableRendersThinRuleWithoutVerticalBorders(t *testing.T) {
	var output strings.Builder

	err := writeTable(
		&output,
		[]tableColumn{
			{Header: "NAME", Alignment: tableAlignmentLeft, Truncatable: false},
			{Header: "COUNT", Alignment: tableAlignmentRight, Truncatable: false},
		},
		[][]string{{"alpha", "2"}, {"beta", "15"}},
		tableOptions{MaxWidth: 0, EmptyMessage: ""},
	)
	if err != nil {
		t.Fatalf("writeTable() error: %v", err)
	}

	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines = %q, want header, rule, and 2 rows", lines)
	}

	rule := lines[1]
	if strings.Trim(rule, "─") != "" || lipgloss.Width(rule) < 2 {
		t.Fatalf("rule line = %q, want continuous thin rule", rule)
	}

	if strings.ContainsAny(output.String(), "│┼|") {
		t.Fatalf("output contains vertical border:\n%s", output.String())
	}

	if got := lipgloss.Width(rule); got != lipgloss.Width(lines[0]) {
		t.Fatalf("rule width = %d, want header width %d", got, lipgloss.Width(lines[0]))
	}
}

func TestTableAlignsNumbersRight(t *testing.T) {
	var output strings.Builder

	err := writeTable(
		&output,
		[]tableColumn{
			{Header: "NAME", Alignment: tableAlignmentLeft, Truncatable: false},
			{Header: "COUNT", Alignment: tableAlignmentRight, Truncatable: false},
		},
		[][]string{{"a", "1"}, {"b", "200"}},
		tableOptions{MaxWidth: 0, EmptyMessage: ""},
	)
	if err != nil {
		t.Fatalf("writeTable() error: %v", err)
	}

	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if got, want := lines[2], "a"+strings.Repeat(" ", 9)+"1"; got != want {
		t.Fatalf("row = %q, want %q", got, want)
	}

	if got, want := lines[3], "b"+strings.Repeat(" ", 7)+"200"; got != want {
		t.Fatalf("row = %q, want %q", got, want)
	}
}

func TestTableTruncatesNarrowColumnsWithEllipsis(t *testing.T) {
	longValue := strings.Repeat("x", 60)

	var output strings.Builder

	err := writeTable(
		&output,
		[]tableColumn{
			{Header: "KEY", Alignment: tableAlignmentLeft, Truncatable: false},
			{Header: "VALUE", Alignment: tableAlignmentLeft, Truncatable: true},
		},
		[][]string{{"k", longValue}},
		tableOptions{MaxWidth: 24, EmptyMessage: ""},
	)
	if err != nil {
		t.Fatalf("writeTable() error: %v", err)
	}

	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	row := lines[2]

	if !strings.Contains(row, "…") || strings.Contains(row, longValue) {
		t.Fatalf("row = %q, want ellipsis-truncated value", row)
	}

	if width := lipgloss.Width(row); width > 24 {
		t.Fatalf("row width = %d, want <= 24: %q", width, row)
	}
}

func TestTableNoTruncatePreservesLongValues(t *testing.T) {
	longValue := strings.Repeat("value-", 30)

	var output strings.Builder

	err := writeTable(
		&output,
		[]tableColumn{
			{Header: "KEY", Alignment: tableAlignmentLeft, Truncatable: false},
			{Header: "VALUE", Alignment: tableAlignmentLeft, Truncatable: true},
			{Header: "SOURCE", Alignment: tableAlignmentLeft, Truncatable: false},
		},
		[][]string{{"theme.prompt", longValue, "default"}},
		tableOptions{MaxWidth: 0, EmptyMessage: ""},
	)
	if err != nil {
		t.Fatalf("writeTable() error: %v", err)
	}

	if !strings.Contains(output.String(), longValue) {
		t.Fatalf("output missing full value:\n%s", output.String())
	}

	if strings.Contains(output.String(), "…") {
		t.Fatalf("output contains ellipsis with no-truncate:\n%s", output.String())
	}
}

func TestTableEmptyState(t *testing.T) {
	var output strings.Builder

	err := writeTable(
		&output,
		[]tableColumn{{Header: "SCOPE", Alignment: tableAlignmentLeft, Truncatable: false}},
		nil,
		tableOptions{MaxWidth: 80, EmptyMessage: "No keybindings found."},
	)
	if err != nil {
		t.Fatalf("writeTable() error: %v", err)
	}

	if got, want := output.String(), "No keybindings found.\n"; got != want {
		t.Fatalf("empty state = %q, want %q", got, want)
	}
}

func TestTableLongValueDoesNotPushSourceOffScreen(t *testing.T) {
	longValue := strings.Repeat("x", 500)

	var output strings.Builder

	err := writeTable(
		&output,
		[]tableColumn{
			{Header: "KEY", Alignment: tableAlignmentLeft, Truncatable: false},
			{Header: "VALUE", Alignment: tableAlignmentLeft, Truncatable: true},
			{Header: "SOURCE", Alignment: tableAlignmentLeft, Truncatable: false},
		},
		[][]string{{"theme.prompt", longValue, "default"}},
		tableOptions{MaxWidth: 80, EmptyMessage: ""},
	)
	if err != nil {
		t.Fatalf("writeTable() error: %v", err)
	}

	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	row := lines[2]

	if !strings.Contains(row, "…") {
		t.Fatalf("row = %q, want ellipsis-truncated value", row)
	}

	if !strings.HasSuffix(row, "default") {
		t.Fatalf("row = %q, want SOURCE column visible at end", row)
	}

	if width := lipgloss.Width(row); width > 80 {
		t.Fatalf("row width = %d, want <= 80: %q", width, row)
	}
}

func TestTableSanitizesMultilineCells(t *testing.T) {
	var output strings.Builder

	err := writeTable(
		&output,
		[]tableColumn{
			{Header: "KEY", Alignment: tableAlignmentLeft, Truncatable: false},
			{Header: "VALUE", Alignment: tableAlignmentLeft, Truncatable: false},
		},
		[][]string{{"prompt", "line one\nline\ttwo"}},
		tableOptions{MaxWidth: 0, EmptyMessage: ""},
	)
	if err != nil {
		t.Fatalf("writeTable() error: %v", err)
	}

	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %q, want header, rule, and single row", lines)
	}

	if !strings.Contains(lines[2], "line one line two") {
		t.Fatalf("row = %q, want sanitized whitespace", lines[2])
	}
}
