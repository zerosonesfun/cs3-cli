package offline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zerosonesfun/cs3-cli/internal/api"
)

type HideState struct {
	Usernames      []string `json:"usernames"`
	Viewer         string   `json:"viewer"`
	CommentBlocked string   `json:"comment_blocked"`
	CommentContent string   `json:"comment_content"`
	PhraseOn       bool     `json:"phrase_on"`
	Phrase         string   `json:"phrase"`
	PhraseMain     bool     `json:"phrase_main"`
	RegexOn        bool     `json:"regex_on"`
	Regex          string   `json:"regex"`
	RegexMain      bool     `json:"regex_main"`
}

func SaveHide(username string, state HideState) {
	if username == "" {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	_ = writeHide(username, state)
}

func AddHidden(username, hidden string) {
	if username == "" {
		return
	}
	hidden = strings.TrimSpace(strings.TrimPrefix(hidden, "@"))
	if hidden == "" {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	state := readHide(username)
	for _, name := range state.Usernames {
		if strings.EqualFold(name, hidden) {
			return
		}
	}
	state.Usernames = append(state.Usernames, hidden)
	_ = writeHide(username, state)
}

func hidePath(username string) string {
	dir, _ := accountDir(username)
	return filepath.Join(dir, "hide.json")
}

func readHide(username string) HideState {
	data, err := os.ReadFile(hidePath(username))
	if err != nil {
		return HideState{Viewer: username}
	}
	var state HideState
	if json.Unmarshal(data, &state) != nil {
		return HideState{Viewer: username}
	}
	if state.Viewer == "" {
		state.Viewer = username
	}
	return state
}

func writeHide(username string, state HideState) error {
	dir, err := accountDir(username)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return os.WriteFile(hidePath(username), data, 0o600)
}

func hiddenSet(state HideState) map[string]bool {
	out := map[string]bool{}
	for _, name := range state.Usernames {
		key := strings.ToLower(strings.TrimSpace(name))
		if key != "" {
			out[key] = true
		}
	}
	return out
}

func hidesPost(state HideState, post api.Post, mainFeed bool) bool {
	if hiddenSet(state)[strings.ToLower(post.Username)] {
		return true
	}
	viewer := strings.ToLower(state.Viewer)
	if viewer != "" && strings.ToLower(post.Username) == viewer {
		return false
	}
	if contentMatches(state, post.Body, mainFeed) {
		return true
	}
	return contentMatches(state, post.WritingPromptText, mainFeed)
}

func applyPostHide(state HideState, post api.Post) api.Post {
	if post.IsArt {
		return post
	}
	names := hiddenSet(state)
	post.Body = rewriteMentions(post.Body, names)
	post.WritingPromptText = rewriteMentions(post.WritingPromptText, names)
	post.EditBody = ""
	return post
}

func applyCommentHide(state HideState, comment api.Comment) api.Comment {
	hidden := hiddenSet(state)
	unhide := hiddenSet(state)
	viewer := strings.ToLower(state.Viewer)
	if viewer != "" {
		unhide[viewer] = true
	}
	authorHidden := hidden[strings.ToLower(comment.Username)] || (comment.BlockedPlaceholder && !comment.ContentBlocked && strings.EqualFold(comment.Username, "user"))
	if authorHidden {
		if comment.UnhideBody == "" || comment.ContentBlocked || !comment.BlockedPlaceholder {
			comment.UnhideBody = rewriteMentions(comment.Body, unhide)
		} else {
			comment.UnhideBody = rewriteMentions(comment.UnhideBody, unhide)
		}
		comment.BlockedPlaceholder = true
		comment.ContentBlocked = false
		comment.Username = "user"
		if state.CommentBlocked != "" {
			comment.Body = state.CommentBlocked
		}
		comment.WallQuoteCount = 0
		comment.Chess = nil
		comment.Ttt = nil
		return comment
	}
	if comment.ContentBlocked {
		return comment
	}
	if !strings.EqualFold(comment.Username, state.Viewer) && (comment.Status == "" || comment.Status == "visible") && contentMatches(state, comment.Body, false) {
		comment.BlockedPlaceholder = true
		comment.ContentBlocked = true
		if state.CommentContent != "" {
			comment.Body = state.CommentContent
		}
		comment.UnhideBody = ""
		comment.Chess = nil
		comment.Ttt = nil
		return comment
	}
	comment.Body = rewriteMentions(comment.Body, hidden)
	return comment
}

func contentMatches(state HideState, body string, mainFeed bool) bool {
	if body == "" {
		return false
	}
	if state.PhraseOn && strings.TrimSpace(state.Phrase) != "" && (!state.PhraseMain || mainFeed) {
		if strings.Contains(strings.ToLower(body), strings.ToLower(strings.TrimSpace(state.Phrase))) {
			return true
		}
	}
	if state.RegexOn && strings.TrimSpace(state.Regex) != "" && (!state.RegexMain || mainFeed) {
		if re := compilePhpRegex(state.Regex); re != nil && re.MatchString(body) {
			return true
		}
	}
	return false
}

func compilePhpRegex(pattern string) *regexp.Regexp {
	pattern = strings.TrimSpace(pattern)
	if len(pattern) < 2 {
		return nil
	}
	delim := pattern[0]
	last := strings.LastIndexByte(pattern, delim)
	if last <= 0 {
		return nil
	}
	body := pattern[1:last]
	flags := pattern[last+1:]
	prefix := ""
	if strings.Contains(flags, "i") {
		prefix += "i"
	}
	if strings.Contains(flags, "m") {
		prefix += "m"
	}
	if strings.Contains(flags, "s") {
		prefix += "s"
	}
	if prefix != "" {
		body = "(?" + prefix + ")" + body
	}
	re, err := regexp.Compile(body)
	if err != nil {
		return nil
	}
	return re
}

func rewriteMentions(body string, names map[string]bool) string {
	if body == "" || len(names) == 0 {
		return body
	}
	var b strings.Builder
	i := 0
	for i < len(body) {
		if body[i] != '@' {
			b.WriteByte(body[i])
			i++
			continue
		}
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(body[:i])
			if isMentionChar(prev) {
				b.WriteByte('@')
				i++
				continue
			}
		}
		j := i + 1
		if j >= len(body) || !isLetter(rune(body[j])) {
			b.WriteByte('@')
			i++
			continue
		}
		j++
		for j < len(body) && isMentionChar(rune(body[j])) {
			j++
		}
		name := body[i+1 : j]
		if len(name) >= 3 && len(name) <= 32 && names[strings.ToLower(name)] {
			b.WriteString("@user")
		} else {
			b.WriteString(body[i:j])
		}
		i = j
	}
	return b.String()
}

func isLetter(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isMentionChar(r rune) bool {
	return isLetter(r) || unicode.IsDigit(r) || r == '_'
}
