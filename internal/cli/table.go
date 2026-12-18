package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/term"
)

const (
	defaultTableWidth       = 80
	tableColumnGap          = 2
	minTruncatedColumnWidth = 16
)

type tableAlignment int

const (
	// tableAlignmentLeft is the default alignment.
	tableAlignmentLeft tableAlignment = iota
	tableAlignmentRight
)

type tableColumn struct {
	Header      string
	Alignment   tableAlignment
	Truncatable bool
}

type tableOptions struct {
	MaxWidth     int
	EmptyMessage string
}

func ttyWidth(output io.Writer) (int, bool) {
	file, ok := output.(*os.File)
	if !ok {
		return 0, false
	}

	width, _, err := term.GetSize(file.Fd())
	if err != nil || width <= 0 {
		return 0, false
	}

	return width, true
}

func terminalWidth(output io.Writer) int {
	if width, ok := ttyWidth(output); ok {
		return width
	}

	return defaultTableWidth
}

func writeTable(
	output io.Writer,
	columns []tableColumn,
	rows [][]string,
	opts tableOptions,
) error {
	if len(rows) == 0 {
		message := opts.EmptyMessage
		if message == "" {
			message = "No results found."
		}

		if !strings.HasSuffix(message, "\n") {
			message += "\n"
		}

		if _, err := io.WriteString(output, message); err != nil {
			return fmt.Errorf("writing empty table notice: %w", err)
		}

		return nil
	}

	widths := tableColumnWidths(columns, rows)
	widths = shrinkTableWidths(widths, columns, opts.MaxWidth)

	headerCells := make([]string, len(columns))
	for index, column := range columns {
		headerCells[index] = column.Header
	}

	if _, err := fmt.Fprintln(output, formatTableRow(columns, widths, headerCells)); err != nil {
		return fmt.Errorf("writing table header: %w", err)
	}

	if _, err := fmt.Fprintln(output, strings.Repeat("─", tableWidth(widths))); err != nil {
		return fmt.Errorf("writing table rule: %w", err)
	}

	for _, row := range rows {
		if _, err := fmt.Fprintln(output, formatTableRow(columns, widths, row)); err != nil {
			return fmt.Errorf("writing table row: %w", err)
		}
	}

	return nil
}

func tableColumnWidths(columns []tableColumn, rows [][]string) []int {
	widths := make([]int, len(columns))
	for index, column := range columns {
		widths[index] = lipgloss.Width(sanitizeTableCell(column.Header))
	}

	for _, row := range rows {
		for index := range columns {
			if index >= len(row) {
				continue
			}

			cell := sanitizeTableCell(row[index])
			widths[index] = max(widths[index], lipgloss.Width(cell))
		}
	}

	return widths
}

func shrinkTableWidths(widths []int, columns []tableColumn, maxWidth int) []int {
	if maxWidth <= 0 || len(columns) == 0 {
		return widths
	}

	excess := tableWidth(widths) - maxWidth
	for excess > 0 {
		candidate := -1

		for index, column := range columns {
			if !column.Truncatable {
				continue
			}

			if widths[index] <= minimumColumnWidth(widths[index], column.Header) {
				continue
			}

			if candidate == -1 || widths[index] > widths[candidate] {
				candidate = index
			}
		}

		if candidate == -1 {
			break
		}

		widths[candidate]--
		excess--
	}

	return widths
}

func minimumColumnWidth(current int, header string) int {
	floor := max(minTruncatedColumnWidth, lipgloss.Width(sanitizeTableCell(header)))
	if current < floor {
		return current
	}

	return floor
}

func tableWidth(widths []int) int {
	total := 0
	for _, width := range widths {
		total += width
	}

	if len(widths) > 1 {
		total += tableColumnGap * (len(widths) - 1)
	}

	return total
}

func formatTableRow(columns []tableColumn, widths []int, cells []string) string {
	parts := make([]string, len(columns))
	for index, column := range columns {
		cell := ""
		if index < len(cells) {
			cell = sanitizeTableCell(cells[index])
		}

		cell = truncateTableCell(cell, widths[index])
		parts[index] = padTableCell(cell, widths[index], column.Alignment)
	}

	return strings.TrimRight(strings.Join(parts, strings.Repeat(" ", tableColumnGap)), " ")
}

func sanitizeTableCell(value string) string {
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ").Replace(value)
}

func truncateTableCell(value string, width int) string {
	if lipgloss.Width(value) <= width {
		return value
	}

	const ellipsis = "…"

	if width <= 0 {
		return ""
	}

	if width == 1 {
		return ellipsis
	}

	target := width - 1

	var builder strings.Builder

	used := 0

	for _, r := range value {
		runeWidth := lipgloss.Width(string(r))
		if used+runeWidth > target {
			break
		}

		builder.WriteRune(r)

		used += runeWidth
	}

	builder.WriteString(ellipsis)

	return builder.String()
}

func padTableCell(value string, width int, alignment tableAlignment) string {
	padding := width - lipgloss.Width(value)
	if padding <= 0 {
		return value
	}

	if alignment == tableAlignmentRight {
		return strings.Repeat(" ", padding) + value
	}

	return value + strings.Repeat(" ", padding)
}
