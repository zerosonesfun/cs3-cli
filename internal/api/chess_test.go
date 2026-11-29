package api

import (
	"reflect"
	"testing"
)

func TestIsChessCommand(t *testing.T) {
	yes := []string{"/chess", "/chess join", " /m e2/e4", "/CHESS board", "/m"}
	no := []string{"hello", "/chessboard", "/mate", "chess", ""}
	for _, s := range yes {
		if !IsChessCommand(s) {
			t.Fatalf("%q should be a chess command", s)
		}
	}
	for _, s := range no {
		if IsChessCommand(s) {
			t.Fatalf("%q should not be a chess command", s)
		}
	}
}

func TestChessCommandsByState(t *testing.T) {
	cases := []struct {
		name string
		game *ChessGame
		user string
		want []string
	}{
		{"no game", nil, "ann", []string{"/chess", "/chess w/ @username"}},
		{"open spectator", &ChessGame{Status: "open", White: "bob"}, "ann", []string{"/chess join", "/chess board"}},
		{"open white", &ChessGame{Status: "open", White: "bob"}, "bob", []string{"/chess resign", "/chess board"}},
		{"invitee", &ChessGame{Status: "invited", White: "bob", Invited: "ann"}, "Ann", []string{"/chess join", "/chess decline", "/chess board"}},
		{"invited spectator", &ChessGame{Status: "invited", White: "bob", Invited: "ann"}, "cat", []string{"/chess board"}},
		{"active player", &ChessGame{Status: "active", White: "bob", Black: "ann"}, "ann", []string{"/m e2/e4", "/chess draw", "/chess resign", "/chess board"}},
		{"draw offered to me", &ChessGame{Status: "active", White: "bob", Black: "ann", DrawOfferedBy: "bob"}, "ann", []string{"/m e2/e4", "/chess accept", "/chess decline", "/chess resign", "/chess board"}},
		{"active spectator", &ChessGame{Status: "active", White: "bob", Black: "ann"}, "cat", []string{"/chess board"}},
		{"ended", &ChessGame{Status: "ended", White: "bob", Black: "ann"}, "ann", []string{"/chess board"}},
	}
	for _, c := range cases {
		if got := ChessCommands(c.game, c.user); !reflect.DeepEqual(got, c.want) {
			t.Fatalf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
