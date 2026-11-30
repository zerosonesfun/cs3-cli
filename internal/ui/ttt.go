package ui

import "strings"

// FormatTttBoard prints three rows, top first. Each row is three glyphs. Empty squares are "·".
func FormatTttBoard(rows []string) string {
	if len(rows) != 3 {
		return ""
	}
	var b strings.Builder
	for i, row := range rows {
		cells := []rune(row)
		parts := make([]string, len(cells))
		for j, r := range cells {
			parts[j] = string(r)
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(strings.Join(parts, " "))
	}
	return b.String()
}
