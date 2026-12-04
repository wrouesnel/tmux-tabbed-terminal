package tmux

import "testing"

func TestParseResumable(t *testing.T) {
	cases := map[string]Resumable{
		"|\n":          {},
		"":             {},
		"1|3.8-r1\n":   {Build: true, Version: "3.8-r1", Active: true},
		"0|3.8-r1\n":   {Build: true, Version: "3.8-r1"},
		" 1 | 3.8-r2 ": {Build: true, Version: "3.8-r2", Active: true},
	}
	for out, want := range cases {
		if got := ParseResumable(out); got != want {
			t.Errorf("%q: %+v, want %+v", out, got, want)
		}
	}
}
