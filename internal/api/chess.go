package api

import "strings"

// Chess is the board snapshot carried by a chess comment.
type Chess struct {
	Kind   string   `json:"kind"`
	Fen    string   `json:"fen"`
	Board  []string `json:"board"`
	San    string   `json:"san"`
	MoveNo int      `json:"move_no"`
	Ply    int      `json:"ply"`
	Color  string   `json:"color"`
}

// ChessGame is the game state for a thread.
type ChessGame struct {
	Status        string `json:"status"`
	Result        string `json:"result"`
	White         string `json:"white"`
	Black         string `json:"black"`
	Invited       string `json:"invited"`
	Turn          string `json:"turn"`
	Version       int    `json:"version"`
	DrawOfferedBy string `json:"draw_offered_by"`
	Winner        string `json:"winner"`
}

// IsChessCommand reports whether a comment body is a chess command.
func IsChessCommand(body string) bool {
	t := strings.ToLower(strings.TrimSpace(body))
	for _, w := range []string{"/chess", "/m"} {
		if t == w || strings.HasPrefix(t, w+" ") || strings.HasPrefix(t, w+"\n") {
			return true
		}
	}
	return false
}

// ChessCommands lists the main commands that make sense for this viewer. Hints only; the server validates.
func ChessCommands(g *ChessGame, username string) []string {
	if g == nil {
		return []string{"/chess", "/chess w/ @username"}
	}
	me := strings.ToLower(username)
	isMe := func(name string) bool { return me != "" && name != "" && strings.ToLower(name) == me }
	white, black := isMe(g.White), isMe(g.Black)
	player := white || black
	var out []string
	switch g.Status {
	case "open":
		if player {
			out = append(out, "/chess resign")
		} else {
			out = append(out, "/chess join")
		}
	case "invited":
		if isMe(g.Invited) {
			out = append(out, "/chess join", "/chess decline")
		} else if white {
			out = append(out, "/chess resign")
		}
	case "active":
		if player {
			out = append(out, "/m e2/e4")
			if g.DrawOfferedBy != "" && !isMe(g.DrawOfferedBy) {
				out = append(out, "/chess accept", "/chess decline")
			} else if g.DrawOfferedBy == "" {
				out = append(out, "/chess draw")
			}
			out = append(out, "/chess resign")
		}
	}
	return append(out, "/chess board")
}
