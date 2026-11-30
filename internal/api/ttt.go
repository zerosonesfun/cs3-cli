package api

import "strings"

// Ttt is the board snapshot carried by a tic-tac-toe comment.
type Ttt struct {
	Kind   string   `json:"kind"`
	Board  []string `json:"board"`
	Square int      `json:"square"`
	Mark   string   `json:"mark"`
	Ply    int      `json:"ply"`
}

// TttGame is the tic-tac-toe state for a thread.
type TttGame struct {
	Status  string `json:"status"`
	Result  string `json:"result"`
	X       string `json:"x"`
	O       string `json:"o"`
	Invited string `json:"invited"`
	Turn    string `json:"turn"`
	Version int    `json:"version"`
	Winner  string `json:"winner"`
}

// IsTttCommand reports whether a comment body is a tic-tac-toe command.
func IsTttCommand(body string) bool {
	t := strings.ToLower(strings.TrimSpace(body))
	for _, w := range []string{"/tic-tac-toe", "/t"} {
		if t == w || strings.HasPrefix(t, w+" ") || strings.HasPrefix(t, w+"\n") {
			return true
		}
	}
	return false
}

// TttCommands lists the main commands that make sense for this viewer. Hints only; the server validates.
func TttCommands(g *TttGame, username string) []string {
	if g == nil {
		return []string{"/tic-tac-toe", "/tic-tac-toe w/ @username"}
	}
	me := strings.ToLower(username)
	isMe := func(name string) bool { return me != "" && name != "" && strings.ToLower(name) == me }
	x, o := isMe(g.X), isMe(g.O)
	player := x || o
	var out []string
	switch g.Status {
	case "open":
		if player {
			out = append(out, "/tic-tac-toe resign")
		} else {
			out = append(out, "/tic-tac-toe join")
		}
	case "invited":
		if isMe(g.Invited) {
			out = append(out, "/tic-tac-toe join", "/tic-tac-toe decline")
		} else if x {
			out = append(out, "/tic-tac-toe resign")
		}
	case "active":
		if player {
			out = append(out, "/t 5", "/tic-tac-toe resign")
		}
	}
	return append(out, "/tic-tac-toe board")
}
