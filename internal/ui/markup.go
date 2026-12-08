package ui

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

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

var reMarkupMdLink = regexp.MustCompile(`\[([^\]\n]+)\]\(((?:https?://|www\.)[^\s)]+)\)`)

// isWeakMarkupInner: single non-letter/non-number stays literal (matches PHP).
func isWeakMarkupInner(inner string) bool {
	r, size := utf8.DecodeRuneInString(inner)
	if r == utf8.RuneError && size == 0 {
		return false
	}
	if size != len(inner) {
		return false
	}
	return !(unicode.IsLetter(r) || unicode.IsNumber(r))
}

// FormatBody applies emojicon then inline markup for post/comment display.
// Tight ~~~~ fences are stripped (terminals cannot pack line-height); inner text stays.
func FormatBody(s string) string {
	return FormatMarkup(Emojicon(stripTightFences(s)))
}

// FormatBodyPlain strips markup markers (no ANSI). Safe to Truncate.
func FormatBodyPlain(s string) string {
	return stripMarkup(Emojicon(stripTightFences(s)))
}

var reTightFenceLine = regexp.MustCompile(`^~~~~\s*$`)

// stripTightFences drops closed ~~~~ fence lines and keeps inner text (matches PHP stripTightFences).
func stripTightFences(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	pending := make([]string, 0)
	inFence := false
	for _, line := range lines {
		if reTightFenceLine.MatchString(line) {
			if inFence {
				out = append(out, pending...)
				pending = pending[:0]
				inFence = false
			} else {
				inFence = true
				pending = pending[:0]
			}
			continue
		}
		if inFence {
			pending = append(pending, line)
		} else {
			out = append(out, line)
		}
	}
	if inFence {
		out = append(out, "~~~~")
		out = append(out, pending...)
	}
	return strings.Join(out, "\n")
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
	var candidates []markupCandidate
	candidates = append(candidates, delimitedPairCandidates(text, markupSpoiler, '|', 5)...)
	candidates = append(candidates, delimitedPairCandidates(text, markupBold, '*', 4)...)
	candidates = append(candidates, delimitedPairCandidates(text, markupUnderline, '_', 4)...)
	candidates = append(candidates, delimitedPairCandidates(text, markupStrike, '~', 4)...)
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

// RE2 has no lookbehind; exact two-char open/close not inside a longer run.
func delimitedPairCandidates(text string, kind markupKind, ch byte, prio int) []markupCandidate {
	var out []markupCandidate
	i := 0
	for i+1 < len(text) {
		if text[i] != ch || text[i+1] != ch {
			i++
			continue
		}
		if (i > 0 && text[i-1] == ch) || (i+2 < len(text) && text[i+2] == ch) {
			i++
			continue
		}
		open := i
		j := i + 2
		for j+1 < len(text) {
			if text[j] != ch || text[j+1] != ch {
				j++
				continue
			}
			if (j > 0 && text[j-1] == ch) || (j+2 < len(text) && text[j+2] == ch) {
				j++
				continue
			}
			inner := text[open+2 : j]
			if inner != "" && !isWeakMarkupInner(inner) {
				out = append(out, markupCandidate{
					kind:  kind,
					pos:   open,
					len:   j + 2 - open,
					inner: inner,
					prio:  prio,
				})
			}
			i = j + 2
			break
		}
		if j+1 >= len(text) {
			i = open + 1
		}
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
			if inner != "" && !isWeakMarkupInner(inner) {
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
