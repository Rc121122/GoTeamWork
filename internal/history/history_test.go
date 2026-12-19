package history

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/Rc121122/GoTeamWork/internal/model"
)

func chat(text string) model.Body { return &model.Chat{Text: text} }

func TestAddChainsHashes(t *testing.T) {
	p := New()
	a, _ := p.Add("r", "u", "U", chat("a"))
	b, _ := p.Add("r", "u", "U", chat("b"))
	if a.ParentHash != "" || b.ParentHash != a.Hash {
		t.Fatalf("bad chain: a=%+v b=%+v", a, b)
	}
	if a.Hash == b.Hash || len(a.Hash) != 64 {
		t.Fatalf("hashes not distinct sha256: %s %s", a.Hash, b.Hash)
	}
	other, _ := p.Add("other", "u", "U", chat("c"))
	if other.ParentHash != "" {
		t.Fatal("rooms must have independent chains")
	}
}

func TestAfter(t *testing.T) {
	p := New()
	var es []model.Entry
	for i := 0; i < 4; i++ {
		e, _ := p.Add("r", "u", "U", chat(fmt.Sprint(i)))
		es = append(es, e)
	}
	if got := p.After("r", ""); len(got) != 4 {
		t.Fatalf("all: got %d", len(got))
	}
	if got := p.After("r", es[1].Hash); len(got) != 2 || got[0].ID != es[2].ID {
		t.Fatalf("after hash: %+v", got)
	}
	if got := p.After("r", es[3].Hash); len(got) != 0 {
		t.Fatalf("after last: %+v", got)
	}
	if got := p.After("r", "unknown"); len(got) != 4 {
		t.Fatalf("unknown hash should resync all, got %d", len(got))
	}
	if got := p.After("missing", ""); got == nil || len(got) != 0 {
		t.Fatalf("missing room should be empty non-nil, got %#v", got)
	}
}

func TestTrimReturnsDroppedEntries(t *testing.T) {
	p := New()
	p.MaxEntries = 3
	var first model.Entry
	var dropped []model.Entry
	for i := 0; i < 5; i++ {
		e, tr := p.Add("r", "u", "U", chat(fmt.Sprint(i)))
		dropped = append(dropped, tr...)
		if i == 0 {
			first = e
		}
	}
	got := p.After("r", "")
	if len(got) != 3 || got[0].Body.(*model.Chat).Text != "2" {
		t.Fatalf("trim kept %+v", got)
	}
	if len(dropped) != 2 || dropped[0].ID != first.ID {
		t.Fatalf("dropped %+v", dropped)
	}
	if _, ok := p.Find(first.ID); ok {
		t.Fatal("trimmed entry still findable")
	}
}

func TestReturnedValuesAreCopies(t *testing.T) {
	p := New()
	body := &model.Text{Text: "orig"}
	e, _ := p.Add("r", "u", "U", body)
	body.Text = "caller kept a pointer"
	e.Body.(*model.Text).Text = "mutated"
	found, _ := p.Find(e.ID)
	if found.Body.(*model.Text).Text != "orig" {
		t.Fatal("caller mutation leaked into the pool")
	}
}

func TestUpdate(t *testing.T) {
	p := New()
	e, _ := p.Add("r", "u", "U", &model.Files{Entries: []model.FileEntry{{Name: "a"}}})
	got, err := p.Update(e.ID, func(b model.Body) error {
		b.(*model.Files).Status = model.FileReady
		return nil
	})
	if err != nil || got.Body.(*model.Files).Status != model.FileReady {
		t.Fatalf("Update = %+v, %v", got, err)
	}
	if got.Hash != e.Hash {
		t.Fatal("update must not change the hash")
	}
	boom := errors.New("boom")
	if _, err := p.Update(e.ID, func(model.Body) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("edit error not returned: %v", err)
	}
	if _, err := p.Update("nope", func(model.Body) error { return nil }); err == nil {
		t.Fatal("Update on unknown entry should fail")
	}
}

func TestDropRoom(t *testing.T) {
	p := New()
	e, _ := p.Add("r", "u", "U", chat("x"))
	if dropped := p.DropRoom("r"); len(dropped) != 1 {
		t.Fatalf("dropped %d", len(dropped))
	}
	if _, ok := p.Find(e.ID); ok || len(p.After("r", "")) != 0 {
		t.Fatal("room not dropped")
	}
}

func TestConcurrentUse(t *testing.T) {
	p := New()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				e, _ := p.Add("r", "u", "U", &model.Files{})
				p.Update(e.ID, func(b model.Body) error { b.(*model.Files).Status = model.FileReady; return nil })
				p.After("r", "")
			}
		}()
	}
	wg.Wait()
	if got := len(p.After("r", "")); got != 400 {
		t.Fatalf("got %d entries", got)
	}
}
