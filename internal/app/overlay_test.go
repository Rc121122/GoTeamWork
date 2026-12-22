package app

import (
	"slices"
	"testing"

	"github.com/Rc121122/GoTeamWork/internal/model"
)

func TestRecentPicksNewestPasteableItems(t *testing.T) {
	var entries []model.Entry
	add := func(id, user string, b model.Body) {
		entries = append(entries, model.Entry{ID: id, UserID: user, UserName: user, Body: b})
	}
	add("t1", "ann", &model.Text{Text: "old"})
	add("c1", "ann", &model.Chat{Text: "chat is not pasteable"})
	add("f1", "bob", &model.Files{Entries: []model.FileEntry{{Name: "a.txt"}}, TotalSize: 10})
	add("bad", "bob", &model.Files{Status: model.FileFailed})
	add("gone", "me", &model.Removed{Was: model.KindText})
	for _, id := range []string{"t2", "t3", "t4", "t5"} {
		add(id, "me", &model.Text{Text: id})
	}

	got := recent(entries, "me")
	var ids []string
	for _, it := range got {
		ids = append(ids, it.EntryID)
	}
	if want := []string{"t5", "t4", "t3", "t2", "f1"}; !slices.Equal(ids, want) {
		t.Fatalf("recent = %v, want %v", ids, want)
	}
	if !got[0].Mine || got[4].Mine || got[4].Size != 10 {
		t.Fatalf("items = %+v", got)
	}
}

func TestPickerOverlayLifecycle(t *testing.T) {
	a, rt := newTestApp(t)

	// Not connected: the picker still opens, and says why it is empty.
	a.ShowPicker()
	st := rt.waitFor(t, "picker", func(r recorded) bool {
		s, ok := r.data.(OverlayState)
		return r.name == EventOverlay && ok && s.Mode == OverlayPicker
	}).data.(OverlayState)
	if st.Reason != "no-session" || st.Shortcut == "" {
		t.Fatalf("state = %+v", st)
	}
	if !a.ov.picking() {
		t.Fatal("picker not active")
	}
	// A copy while picking must not replace the picker.
	a.showOverlay(OverlayState{Mode: OverlayShared}, false)
	if !a.ov.picking() {
		t.Fatal("a copy interrupted the picker")
	}

	a.CloseOverlay()
	rt.waitFor(t, "closed", func(r recorded) bool {
		s, ok := r.data.(OverlayState)
		return r.name == EventOverlay && ok && s.Mode == OverlayNone
	})
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !slices.Equal(rt.placed, []bool{true, false}) {
		t.Fatalf("window placed %v, want shown then restored", rt.placed)
	}
	if rt.minSize != [2]int{820, 560} {
		t.Fatalf("min size after close = %v", rt.minSize)
	}
}

func TestPickerListsRoomItems(t *testing.T) {
	hostApp, rt := newTestApp(t)
	if _, err := hostApp.StartHost("Mac"); err != nil {
		t.Fatal(err)
	}
	if _, err := hostApp.JoinOwnHost("Rick"); err != nil {
		t.Fatal(err)
	}
	if _, err := hostApp.CreateRoom("Team"); err != nil {
		t.Fatal(err)
	}
	e, err := hostApp.ShareText("hello team")
	if err != nil {
		t.Fatal(err)
	}
	items, err := hostApp.RecentItems()
	if err != nil || len(items) != 1 || items[0].EntryID != e.ID || !items[0].Mine {
		t.Fatalf("RecentItems = %+v, %v", items, err)
	}

	if err := hostApp.RetractEntry(e.ID); err != nil {
		t.Fatal(err)
	}
	if items, _ := hostApp.RecentItems(); len(items) != 0 {
		t.Fatalf("removed item still offered: %+v", items)
	}
	hostApp.ShowPicker()
	st := rt.waitFor(t, "picker", func(r recorded) bool {
		s, ok := r.data.(OverlayState)
		return ok && s.Mode == OverlayPicker
	}).data.(OverlayState)
	if st.Reason != "empty" {
		t.Fatalf("reason = %q, want empty", st.Reason)
	}
}
