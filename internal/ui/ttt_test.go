package ui

import "testing"

func TestFormatTttBoard(t *testing.T) {
	got := FormatTttBoard([]string{"X·O", "·X·", "O··"})
	want := "X · O\n· X ·\nO · ·"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if FormatTttBoard([]string{"X·O"}) != "" {
		t.Fatal("expected empty output for a short board")
	}
}
