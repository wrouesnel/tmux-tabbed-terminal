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

func TestParseAdoption(t *testing.T) {
	for out, want := range map[string]Adoption{
		"ok 3 7 direct exact\n":                               {OK: true, Sessions: 3, Panes: 7},
		"ok 1 1 helper lossy":                                 {OK: true, Sessions: 1, Panes: 1, Helper: true, Lossy: true},
		"ok 2 4 direct exact 3.8-r3":                          {OK: true, Sessions: 2, Panes: 4, Version: "3.8-r3"},
		"error kernel-too-old Linux 5.6 or later is needed\n": {Code: "kernel-too-old", Message: "Linux 5.6 or later is needed"},
		"":                        {},
		"ok x 1 direct exact":     {},
		"usage: tmux [-2CDlNuVv]": {},
	} {
		if got := ParseAdoption(out); got != want {
			t.Errorf("%q: got %+v, want %+v", out, got, want)
		}
	}
}

func TestResumableRevision(t *testing.T) {
	for version, want := range map[string]int{"3.8-r3": 3, "3.8-r12": 12, "3.8": 0, "": 0, "3.8-rx": 0} {
		if got := ResumableRevision(version); got != want {
			t.Errorf("%q: got %d, want %d", version, got, want)
		}
	}
}
