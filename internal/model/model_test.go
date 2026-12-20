package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestEntryJSONRoundTripKeepsConcreteTypes(t *testing.T) {
	entries := []Entry{
		{ID: "e1", Body: &Chat{Text: "hi"}},
		{ID: "e2", Body: &Text{Text: "  code"}},
		{ID: "e3", Body: &Image{PNG: []byte{1, 2}, Width: 1, Height: 2}},
		{ID: "e4", Body: &Files{Entries: []FileEntry{{Name: "a.txt", Size: 3}}, Status: FileReady}},
	}
	b, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"kind":"files"`) || !strings.Contains(string(b), `"id":"e4"`) {
		t.Fatalf("wire format missing kind or id: %s", b)
	}
	var got []Entry
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if c, ok := got[0].Body.(*Chat); !ok || c.Text != "hi" {
		t.Fatalf("chat decoded as %#v", got[0].Body)
	}
	if tx, ok := got[1].Body.(*Text); !ok || tx.Text != "  code" {
		t.Fatalf("text decoded as %#v", got[1].Body)
	}
	if im, ok := got[2].Body.(*Image); !ok || im.Height != 2 || len(im.PNG) != 2 {
		t.Fatalf("image decoded as %#v", got[2].Body)
	}
	if f, ok := got[3].Body.(*Files); !ok || f.Status != FileReady || !f.Single() {
		t.Fatalf("files decoded as %#v", got[3].Body)
	}
	if got[3].ID != "e4" || got[3].Kind() != KindFiles {
		t.Fatalf("entry fields lost: %+v", got[3])
	}
}

func TestEntryUnmarshalRejectsUnknownKind(t *testing.T) {
	var e Entry
	if err := json.Unmarshal([]byte(`{"id":"x","kind":"virus","body":{}}`), &e); err == nil {
		t.Fatal("expected error")
	}
}

func TestNormalize(t *testing.T) {
	cases := []struct {
		name string
		body Body
		ok   bool
	}{
		{"chat ok", &Chat{Text: " hi "}, true},
		{"chat empty", &Chat{Text: " \n "}, false},
		{"text keeps", &Text{Text: "\tx"}, true},
		{"image ok", &Image{PNG: pngBytes(t, 3, 4)}, true},
		{"image not png", &Image{PNG: []byte("GIF89a....")}, false},
		{"image empty", &Image{}, false},
		{"files ok", &Files{Entries: []FileEntry{{Name: "../x.txt", Size: 5}}}, true},
		{"files empty", &Files{}, false},
		{"files negative", &Files{Entries: []FileEntry{{Name: "x", Size: -1}}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.body.Normalize()
			if (err == nil) != c.ok {
				t.Fatalf("Normalize = %v", err)
			}
			if err != nil && !errors.Is(err, ErrInvalidBody) {
				t.Fatalf("error not ErrInvalidBody: %v", err)
			}
		})
	}
}

func TestNormalizeTrustsContentNotSender(t *testing.T) {
	im := &Image{PNG: pngBytes(t, 3, 4), Width: 9999, Height: 9999}
	if err := im.Normalize(); err != nil || im.Width != 3 || im.Height != 4 {
		t.Fatalf("image size from sender kept: %+v %v", im, err)
	}
	f := &Files{
		Entries:   []FileEntry{{Name: "a", Size: 2}, {Name: "b", Size: 3, Dir: true}},
		TotalSize: 1, Status: FileReady, Encoding: "frames", StoredSize: 99,
	}
	if err := f.Normalize(); err != nil {
		t.Fatal(err)
	}
	if f.TotalSize != 5 || f.Status != FilePending || f.Encoding != "" || f.StoredSize != 0 {
		t.Fatalf("host-owned fields kept from sender: %+v", f)
	}
}

func TestCloneDoesNotShareMemory(t *testing.T) {
	room := "r1"
	u := User{ID: "u", RoomID: &room}
	uc := u.Clone()
	*uc.RoomID = "changed"
	if *u.RoomID != "r1" {
		t.Fatal("user clone shares RoomID")
	}

	r := Room{UserIDs: []string{"a"}}
	rc := r.Clone()
	rc.UserIDs[0] = "b"
	if r.UserIDs[0] != "a" || rc.ApprovedUserIDs == nil {
		t.Fatal("room clone shares UserIDs or left nil slices")
	}

	e := Entry{Body: &Files{Entries: []FileEntry{{Name: "x"}}}}
	ec := e.Clone()
	ec.Body.(*Files).Entries[0].Name = "y"
	if e.Body.(*Files).Entries[0].Name != "x" {
		t.Fatal("entry clone shares body")
	}
}

func TestPreview(t *testing.T) {
	cases := map[string]Body{
		"hello …":          &Chat{Text: "hello\nworld"},
		"a.txt":            &Files{Entries: []FileEntry{{Name: "a.txt"}}},
		"pics/":            &Files{Entries: []FileEntry{{Name: "pics", Dir: true}}},
		"a.txt and 2 more": &Files{Entries: []FileEntry{{Name: "a.txt"}, {Name: "b"}, {Name: "c"}}},
	}
	for want, b := range cases {
		if got := b.Preview(); got != want {
			t.Errorf("Preview = %q, want %q", got, want)
		}
	}
}
