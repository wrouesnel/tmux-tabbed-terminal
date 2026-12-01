package ui

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
)

// TestSavedWindowsRoundTrip checks windows with pages survive the state file, as at the
// next start, and the environment, as across a restart into a new version.
func TestSavedWindowsRoundTrip(t *testing.T) {
	want := []restoredWindow{{
		Sidebar: true, Width: 1200, Height: 800, Page: 1,
		Pages: []savedPage{
			{Name: "builds", Layout: &savedNode{Host: LocalHost, Session: "ci"}},
			{Name: "agents", Layout: &savedNode{
				Split: savedSplitRight, Ratio: 0.4,
				First: &savedNode{Host: "gpu-box", Session: "claude-train"},
				Second: &savedNode{Split: savedSplitDown, Ratio: 0.5,
					First:  &savedNode{Host: LocalHost, Session: "claude-docs"},
					Second: &savedNode{}},
			}},
		},
	}}
	path := filepath.Join(t.TempDir(), "state.yml")
	if err := saveState(path, uiState{Windows: want}); err != nil {
		t.Fatalf("saveState: %v", err)
	}
	st, err := loadState(path)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	if !reflect.DeepEqual(st.Windows, want) {
		t.Errorf("state file: got %+v, want %+v", st.Windows, want)
	}

	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var restored []restoredWindow
	if err := json.Unmarshal(data, &restored); err != nil || !reflect.DeepEqual(restored, want) {
		t.Errorf("environment: got %+v, %v", restored, err)
	}

	// A window of a version before pages names one session, and has no pages.
	var old []restoredWindow
	if err := json.Unmarshal([]byte(`[{"session":"local\u001f$1","sidebar":true}]`), &old); err != nil ||
		len(old) != 1 || old[0].Session == "" || len(old[0].Pages) != 0 {
		t.Errorf("old restart: got %+v, %v", old, err)
	}
}

func TestHasSession(t *testing.T) {
	empty := &savedNode{Split: savedSplitRight, First: &savedNode{}, Second: &savedNode{}}
	if hasSession(empty) || hasSession(nil) {
		t.Error("empty panes counted as a session")
	}
	empty.Second = &savedNode{Host: LocalHost, Session: "s"}
	if !hasSession(empty) {
		t.Error("a split with a session's pane not counted")
	}
}
