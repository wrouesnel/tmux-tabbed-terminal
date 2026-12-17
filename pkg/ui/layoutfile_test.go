package ui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestLayoutFile checks a layout file keeps its windows, and that the state file, without
// a kind, is read as one, and other files aren't.
func TestLayoutFile(t *testing.T) {
	dir := t.TempDir()
	want := []restoredWindow{{
		Width: 1000, Height: 700, Page: 1,
		Pages: []savedPage{
			{Name: "one", Layout: &savedNode{Host: LocalHost, Session: "build"}},
			{Name: "two", Layout: &savedNode{Split: savedSplitDown, Ratio: 0.3,
				First: &savedNode{Host: "gpu-box", Session: "train"}, Second: &savedNode{}}},
		},
	}}
	path := filepath.Join(dir, "layout.yml")
	if err := writeLayout(path, want); err != nil {
		t.Fatalf("writeLayout: %v", err)
	}
	got, err := readLayout(path)
	if err != nil {
		t.Fatalf("readLayout: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	state := filepath.Join(dir, "state.yml")
	if err := saveState(state, uiState{Windows: want, HideTabBar: true}); err != nil {
		t.Fatal(err)
	}
	if got, err := readLayout(state); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("the state file: got %+v, %v", got, err)
	}

	for name, data := range map[string]string{
		"other kind": "kind: something else\nwindows: [{width: 1}]\n",
		"newer":      "kind: " + layoutKind + "\nversion: 99\nwindows: [{width: 1}]\n",
		"empty":      "kind: " + layoutKind + "\nversion: 1\n",
		"not yaml":   "\t: [",
	} {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".yml")
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readLayout(p); err == nil {
			t.Errorf("%s: read without an error", name)
		}
	}
}
