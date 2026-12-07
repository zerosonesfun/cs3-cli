package ui

import "testing"

func TestMarkupSegments(t *testing.T) {
	segs := markupSegments("hello ||secret|| **bold** *i* __u__ ~~s~~")
	want := []markupSegment{
		{markupPlain, "hello "},
		{markupSpoiler, "secret"},
		{markupPlain, " "},
		{markupBold, "bold"},
		{markupPlain, " "},
		{markupItalic, "i"},
		{markupPlain, " "},
		{markupUnderline, "u"},
		{markupPlain, " "},
		{markupStrike, "s"},
	}
	if len(segs) != len(want) {
		t.Fatalf("len=%d want %d (%+v)", len(segs), len(want), segs)
	}
	for i := range want {
		if segs[i] != want[i] {
			t.Fatalf("[%d]=%+v want %+v", i, segs[i], want[i])
		}
	}
}

func TestFormatMarkupStripsSpoilers(t *testing.T) {
	out := FormatMarkup("see ||spoiler|| end")
	if out != "see spoiler end" {
		t.Fatalf("got %q", out)
	}
}

func TestMarkupLeavesSnakeAndClick(t *testing.T) {
	s := "c/foo and snake_case"
	segs := markupSegments(s)
	if len(segs) != 1 || segs[0].kind != markupPlain || segs[0].text != s {
		t.Fatalf("got %+v", segs)
	}
}

func TestMarkupUnclosedStaysLiteral(t *testing.T) {
	s := "unclosed ||nope"
	segs := markupSegments(s)
	if len(segs) != 1 || segs[0].text != s {
		t.Fatalf("got %+v", segs)
	}
}

func TestMarkupPreservesMarkdownLink(t *testing.T) {
	s := `see [**bold**](https://example.com) ok`
	segs := markupSegments(s)
	if len(segs) != 1 || segs[0].kind != markupPlain || segs[0].text != s {
		t.Fatalf("got %+v", segs)
	}
}

func TestFormatBodyPlainNoANSI(t *testing.T) {
	out := FormatBodyPlain("**bold** ||x||")
	if out != "bold x" {
		t.Fatalf("got %q", out)
	}
}
