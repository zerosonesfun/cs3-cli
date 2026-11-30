package api

import (
	"reflect"
	"testing"
)

func TestIsTttCommand(t *testing.T) {
	for _, s := range []string{"/tic-tac-toe", "/t 5", " /t b2", "/TIC-TAC-TOE join"} {
		if !IsTttCommand(s) {
			t.Fatalf("%q should be a tic-tac-toe command", s)
		}
	}
	for _, s := range []string{"/today", "/tic", "/t5", "hello"} {
		if IsTttCommand(s) {
			t.Fatalf("%q should not be a tic-tac-toe command", s)
		}
	}
}

func TestTttCommandsByState(t *testing.T) {
	cases := []struct {
		name string
		game *TttGame
		user string
		want []string
	}{
		{"none", nil, "ann", []string{"/tic-tac-toe", "/tic-tac-toe w/ @username"}},
		{"open", &TttGame{Status: "open", X: "bob"}, "ann", []string{"/tic-tac-toe join", "/tic-tac-toe board"}},
		{"active", &TttGame{Status: "active", X: "bob", O: "ann"}, "ann", []string{"/t 5", "/tic-tac-toe resign", "/tic-tac-toe board"}},
		{"ended", &TttGame{Status: "ended", X: "bob", O: "ann"}, "ann", []string{"/tic-tac-toe board"}},
	}
	for _, c := range cases {
		if got := TttCommands(c.game, c.user); !reflect.DeepEqual(got, c.want) {
			t.Fatalf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
