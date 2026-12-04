package ui

import (
	"strings"
	"testing"

	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/tmux"
)

func TestResumableWarning(t *testing.T) {
	stock := resumableWarning("build<1>", tmux.Resumable{}, 115)
	if !strings.Contains(stock, "build&lt;1&gt;") || !strings.Contains(stock, "its 115 sessions") ||
		!strings.Contains(stock, "Switching to the resumable build") {
		t.Errorf("stock: %s", stock)
	}
	if one := resumableWarning(LocalHost, tmux.Resumable{}, 1); !strings.Contains(one, "on this computer") ||
		!strings.Contains(one, "its session and") {
		t.Errorf("one session here: %s", one)
	}
	off := resumableWarning("db", tmux.Resumable{Build: true, Version: "3.8-r1"}, 2)
	if !strings.Contains(off, "turned off") || !strings.Contains(off, "3.8-r1") {
		t.Errorf("turned off: %s", off)
	}
	for _, r := range []*hostResumable{nil, {}, {checked: true, status: tmux.Resumable{Build: true, Version: "3.8-r1", Active: true}}} {
		if r.atRisk() {
			t.Errorf("%+v at risk", r)
		}
	}
	if !(&hostResumable{checked: true, status: tmux.Resumable{Build: true}}).atRisk() {
		t.Error("turned off not at risk")
	}
}
