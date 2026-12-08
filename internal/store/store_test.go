package store_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/diartnovosella2/skillpath-go/internal/planner"
	"github.com/diartnovosella2/skillpath-go/internal/profile"
	"github.com/diartnovosella2/skillpath-go/internal/store"
)

func open(t *testing.T) (*store.File, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nested", "data.json")
	f, err := store.OpenFile(path)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	return f, path
}

func TestCreateGetPersist(t *testing.T) {
	ctx := context.Background()
	f, path := open(t)
	p := profile.Profile{ID: "a1", Name: "Ada", CreatedAt: time.Unix(100, 0).UTC()}
	p.SetSkill(1, planner.Advanced, 8)
	if err := f.Create(ctx, p); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := f.Create(ctx, p); err == nil {
		t.Fatal("Create with a duplicate id succeeded")
	}

	reopened, err := store.OpenFile(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, err := reopened.Get(ctx, "a1")
	if err != nil {
		t.Fatalf("Get after reopen: %v", err)
	}
	if got.Name != "Ada" || got.Level(1) != planner.Advanced || got.Skills[0].Years != 8 {
		t.Fatalf("Get after reopen = %+v", got)
	}

	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("data dir has %d entries, want only the store file (no temp files)", len(entries))
	}
}

func TestGetReturnsCopies(t *testing.T) {
	ctx := context.Background()
	f, _ := open(t)
	p := profile.Profile{ID: "a1"}
	p.SetSkill(1, planner.Beginner, 0)
	if err := f.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, _ := f.Get(ctx, "a1")
	got.Skills[0].Level = planner.Expert
	again, _ := f.Get(ctx, "a1")
	if again.Level(1) != planner.Beginner {
		t.Fatal("mutating a returned profile changed the store")
	}
}

func TestUpdate(t *testing.T) {
	ctx := context.Background()
	f, _ := open(t)
	if err := f.Create(ctx, profile.Profile{ID: "a1", Name: "Ada"}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		id      string
		fn      func(*profile.Profile) error
		wantErr error
		want    string
	}{
		{"rename", "a1", func(p *profile.Profile) error { p.Name = "Grace"; return nil }, nil, "Grace"},
		{"fn error discards changes", "a1", func(p *profile.Profile) error { p.Name = "X"; return errBoom }, errBoom, "Grace"},
		{"id cannot change", "a1", func(p *profile.Profile) error { p.ID = "zz"; return nil }, nil, "Grace"},
		{"missing", "nope", func(p *profile.Profile) error { return nil }, store.ErrNotFound, "Grace"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.Update(ctx, tt.id, tt.fn)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Update err = %v, want %v", err, tt.wantErr)
			}
			got, err := f.Get(ctx, "a1")
			if err != nil || got.Name != tt.want {
				t.Fatalf("after Update: %+v, %v; want name %q", got, err, tt.want)
			}
		})
	}
}

var errBoom = errors.New("boom")

func TestConcurrentUpdatesAreNotLost(t *testing.T) {
	ctx := context.Background()
	f, _ := open(t)
	if err := f.Create(ctx, profile.Profile{ID: "a1"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			_, err := f.Update(ctx, "a1", func(p *profile.Profile) error {
				p.YearsExperience++
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, _ := f.Get(ctx, "a1")
	if got.YearsExperience != 20 {
		t.Fatalf("YearsExperience = %d, want 20", got.YearsExperience)
	}
}

func TestListNewestFirst(t *testing.T) {
	ctx := context.Background()
	f, _ := open(t)
	for i, id := range []string{"old", "new"} {
		if err := f.Create(ctx, profile.Profile{ID: id, CreatedAt: time.Unix(int64(i), 0)}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := f.List(ctx)
	if err != nil || len(list) != 2 || list[0].ID != "new" {
		t.Fatalf("List = %v, %v", list, err)
	}
}

func TestOpenFileRejectsCorruptData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenFile(path); err == nil {
		t.Fatal("OpenFile accepted a corrupt file")
	}
}
