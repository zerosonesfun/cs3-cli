package ui

import (
	"fmt"
	"strings"
)

// FormatChessBoard prints rank 8 first with a file footer. Rows are eight glyphs each, empty squares are "·".
func FormatChessBoard(rows []string) string {
	if len(rows) != 8 {
		return ""
	}
	var b strings.Builder
	for i, row := range rows {
		cells := []rune(row)
		parts := make([]string, len(cells))
		for j, r := range cells {
			parts[j] = string(r)
		}
		fmt.Fprintf(&b, "%d  %s\n", 8-i, strings.Join(parts, " "))
	}
	b.WriteString("   a b c d e f g h")
	return b.String()
}
