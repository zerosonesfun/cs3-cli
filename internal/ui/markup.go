package ui

import (
	"os"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/term"
)

type markupKind string

const (
	markupPlain     markupKind = "plain"
	markupSpoiler   markupKind = "spoiler"
	markupBold      markupKind = "bold"
	markupItalic    markupKind = "italic"
	markupUnderline markupKind = "underline"
	markupStrike    markupKind = "strike"
)

type markupSegment struct {
	kind markupKind
	text string
}

type markupCandidate struct {
	kind  markupKind
	pos   int
	len   int
	inner string
	prio  int
}

var (
	reMarkupSpoiler   = regexp.MustCompile(`(?s)\|\|(.+?)\|\|`)
	reMarkupBold      = regexp.MustCompile(`(?s)\*\*(.+?)\*\*`)
	reMarkupUnderline = regexp.MustCompile(`(?s)__(.+?)__`)
	reMarkupStrike    = regexp.MustCompile(`(?s)~~(.+?)~~`)
	reMarkupMdLink    = regexp.MustCompile(`\[([^\]\n]+)\]\(((?:https?://|www\.)[^\s)]+)\)`)
)

// FormatBody applies emojicon then inline markup for post/comment display.
func FormatBody(s string) string {
	return FormatMarkup(Emojicon(s))
}

// FormatBodyPlain strips markup markers (no ANSI). Safe to Truncate.
func FormatBodyPlain(s string) string {
	return stripMarkup(Emojicon(s))
}

func stripMarkup(s string) string {
	segs := markupSegments(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, seg := range segs {
		b.WriteString(seg.text)
	}
	return b.String()
}

// FormatMarkup reveals spoilers and applies ANSI emphasis on a TTY.
func FormatMarkup(s string) string {
	segs := markupSegments(s)
	useANSI := term.IsTerminal(int(os.Stdout.Fd()))
	var b strings.Builder
	b.Grow(len(s))
	for _, seg := range segs {
		switch seg.kind {
		case markupBold:
			if useANSI {
				b.WriteString("\033[1m")
				b.WriteString(seg.text)
				b.WriteString("\033[22m")
			} else {
				b.WriteString(seg.text)
			}
		case markupItalic:
			if useANSI {
				b.WriteString("\033[3m")
				b.WriteString(seg.text)
				b.WriteString("\033[23m")
			} else {
				b.WriteString(seg.text)
			}
		case markupUnderline:
			if useANSI {
				b.WriteString("\033[4m")
				b.WriteString(seg.text)
				b.WriteString("\033[24m")
			} else {
				b.WriteString(seg.text)
			}
		case markupStrike:
			if useANSI {
				b.WriteString("\033[9m")
				b.WriteString(seg.text)
				b.WriteString("\033[29m")
			} else {
				b.WriteString(seg.text)
			}
		default:
			// plain + spoiler: inner text only
			b.WriteString(seg.text)
		}
	}
	return b.String()
}

func markupSegments(text string) []markupSegment {
	if text == "" {
		return []markupSegment{{kind: markupPlain, text: ""}}
	}
	specs := []struct {
		kind markupKind
		re   *regexp.Regexp
		prio int
	}{
		{markupSpoiler, reMarkupSpoiler, 5},
		{markupBold, reMarkupBold, 4},
		{markupUnderline, reMarkupUnderline, 4},
		{markupStrike, reMarkupStrike, 4},
	}
	var candidates []markupCandidate
	for _, spec := range specs {
		matches := spec.re.FindAllStringSubmatchIndex(text, -1)
		for _, m := range matches {
			if len(m) < 4 {
				continue
			}
			inner := text[m[2]:m[3]]
			if inner == "" {
				continue
			}
			candidates = append(candidates, markupCandidate{
				kind:  spec.kind,
				pos:   m[0],
				len:   m[1] - m[0],
				inner: inner,
				prio:  spec.prio,
			})
		}
	}
	candidates = append(candidates, italicCandidates(text)...)
	if len(candidates) == 0 {
		return []markupSegment{{kind: markupPlain, text: text}}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.pos != b.pos {
			return a.pos < b.pos
		}
		if a.len != b.len {
			return a.len > b.len
		}
		return a.prio > b.prio
	})
	var blocked []markupCandidate
	for _, m := range reMarkupMdLink.FindAllStringSubmatchIndex(text, -1) {
		if len(m) < 2 {
			continue
		}
		blocked = append(blocked, markupCandidate{pos: m[0], len: m[1] - m[0]})
	}
	var taken []markupCandidate
	for _, ev := range candidates {
		end := ev.pos + ev.len
		overlap := false
		for _, t := range blocked {
			tEnd := t.pos + t.len
			if ev.pos < tEnd && end > t.pos {
				overlap = true
				break
			}
		}
		if !overlap {
			taken = append(taken, ev)
			blocked = append(blocked, ev)
		}
	}
	sort.Slice(taken, func(i, j int) bool { return taken[i].pos < taken[j].pos })
	var out []markupSegment
	offset := 0
	for _, ev := range taken {
		if ev.pos > offset {
			out = append(out, markupSegment{kind: markupPlain, text: text[offset:ev.pos]})
		}
		out = append(out, markupSegment{kind: ev.kind, text: ev.inner})
		offset = ev.pos + ev.len
	}
	if offset < len(text) {
		out = append(out, markupSegment{kind: markupPlain, text: text[offset:]})
	}
	if len(out) == 0 {
		return []markupSegment{{kind: markupPlain, text: text}}
	}
	return out
}

// RE2 has no lookbehind; find single-* pairs that are not part of **.
func italicCandidates(text string) []markupCandidate {
	var out []markupCandidate
	i := 0
	for i < len(text) {
		if text[i] != '*' {
			i++
			continue
		}
		if i+1 < len(text) && text[i+1] == '*' {
			i += 2
			continue
		}
		open := i
		j := i + 1
		for j < len(text) {
			if text[j] != '*' {
				j++
				continue
			}
			if j+1 < len(text) && text[j+1] == '*' {
				j += 2
				continue
			}
			inner := text[open+1 : j]
			if inner != "" {
				out = append(out, markupCandidate{
					kind:  markupItalic,
					pos:   open,
					len:   j + 1 - open,
					inner: inner,
					prio:  2,
				})
			}
			i = j + 1
			break
		}
		if j >= len(text) {
			i = open + 1
		}
	}
	return out
}
