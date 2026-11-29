package ui

import "testing"

func TestFormatChessBoardStartPosition(t *testing.T) {
	rows := []string{
		"♜♞♝♛♚♝♞♜",
		"♟♟♟♟♟♟♟♟",
		"········",
		"········",
		"········",
		"········",
		"♙♙♙♙♙♙♙♙",
		"♖♘♗♕♔♗♘♖",
	}
	want := "8  ♜ ♞ ♝ ♛ ♚ ♝ ♞ ♜\n" +
		"7  ♟ ♟ ♟ ♟ ♟ ♟ ♟ ♟\n" +
		"6  · · · · · · · ·\n" +
		"5  · · · · · · · ·\n" +
		"4  · · · · · · · ·\n" +
		"3  · · · · · · · ·\n" +
		"2  ♙ ♙ ♙ ♙ ♙ ♙ ♙ ♙\n" +
		"1  ♖ ♘ ♗ ♕ ♔ ♗ ♘ ♖\n" +
		"   a b c d e f g h"
	if got := FormatChessBoard(rows); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestFormatChessBoardRejectsBadRows(t *testing.T) {
	if got := FormatChessBoard([]string{"········"}); got != "" {
		t.Fatalf("expected empty output, got %q", got)
	}
}
