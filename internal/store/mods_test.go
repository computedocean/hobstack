package store

import (
	"errors"
	"testing"
	"time"
)

func TestModRowsRoundTrip(t *testing.T) {
	s := newStore(t)
	agent, project := int64(7), int64(9)
	r := ModRow{Slug: "clock", Source: "agent", Version: "1.0.0", Enabled: true, MadeByAgent: &agent, MadeInProject: &project}
	if err := s.UpsertMod(r); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetMod("clock")
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != "agent" || !got.Enabled || got.MadeByAgent == nil || *got.MadeByAgent != 7 ||
		*got.MadeInProject != 9 || got.InstalledAt.IsZero() || got.CheckedAt != nil {
		t.Fatalf("round trip: %+v", got)
	}
	// An upsert replaces the content but keeps the install time.
	first := got.InstalledAt
	r.Version = "1.1.0"
	r.Source = "github"
	r.Repo = "a/b"
	if err := s.UpsertMod(r); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetMod("clock")
	if got.Version != "1.1.0" || got.Repo != "a/b" || !got.InstalledAt.Equal(first) {
		t.Fatalf("upsert: %+v", got)
	}
	if err := s.SetModEnabled("clock", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetModLatest("clock", "abc", "2.0.0", time.Now()); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetMod("clock")
	if got.Enabled || got.Latest != "abc" || got.LatestVersion != "2.0.0" || got.CheckedAt == nil {
		t.Fatalf("after set: %+v", got)
	}
	// Deleting the agent or project must not delete the mod (no FK).
	if err := s.UpsertMod(ModRow{Slug: "other", Source: "zip", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListMods()
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %+v %v", list, err)
	}
	if err := s.DeleteMod("clock"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetMod("clock"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if err := s.SetModEnabled("clock", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("enable missing: %v", err)
	}
}

func TestModRequestsOpenCount(t *testing.T) {
	s := newStore(t)
	p, _ := newProject(t, s)
	w := newWorker(t, s, p.ID, "Rook")
	task := int64(3)
	var ids []int64
	for i := 0; i < 2; i++ {
		id, err := s.AddModRequest(ModRequest{ProjectID: p.ID, AgentID: w.ID, TaskID: &task, Slug: "m", Name: "M",
			Version: "1.0.0", Token: "tok", Update: i == 1})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	n, err := s.CountOpenModRequests(p.ID)
	if err != nil || n != 2 {
		t.Fatalf("count: %d %v", n, err)
	}
	got, err := s.GetModRequest(ids[1])
	if err != nil || got.Status != "open" || !got.Update || got.TaskID == nil || *got.TaskID != 3 ||
		got.CreatedAt.IsZero() || time.Since(got.CreatedAt) > time.Minute {
		t.Fatalf("get: %+v %v", got, err)
	}
	if err := s.CloseModRequest(ids[0], "installed"); err != nil {
		t.Fatal(err)
	}
	open, err := s.OpenModRequests(p.ID)
	if err != nil || len(open) != 1 || open[0].ID != ids[1] {
		t.Fatalf("open: %+v %v", open, err)
	}
	if n, _ := s.CountOpenModRequests(p.ID); n != 1 {
		t.Fatalf("count after close: %d", n)
	}
	if _, err := s.GetModRequest(999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	// Empty list is non-nil.
	if o, _ := s.OpenModRequests(p.ID + 100); o == nil {
		t.Fatal("open list must be non-nil")
	}
}

func TestModErrorClearedByNewRev(t *testing.T) {
	s := newStore(t)
	if err := s.UpsertMod(ModRow{Slug: "m", Source: "zip", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetModError("m", "rev1", "boom"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetMod("m")
	if got.LastError != "boom" || got.LastErrorRev != "rev1" || got.LastErrorAt == nil {
		t.Fatalf("set error: %+v", got)
	}
	// The same rev activating "fine" keeps the error.
	if err := s.ClearModError("m", "rev1"); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.GetMod("m"); got.LastError != "boom" {
		t.Fatalf("same rev must keep the error: %+v", got)
	}
	// A different rev clears it.
	if err := s.ClearModError("m", "rev2"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetMod("m")
	if got.LastError != "" || got.LastErrorRev != "" || got.LastErrorAt != nil {
		t.Fatalf("other rev must clear: %+v", got)
	}
}

// A reinstall restarts the update check: an old "latest" must not outlive the new ref.
func TestUpsertModResetsLatest(t *testing.T) {
	s := newStore(t)
	r := ModRow{Slug: "clock", Source: "github", Repo: "a/b", Ref: "old", Version: "1.0.0", Enabled: true}
	if err := s.UpsertMod(r); err != nil {
		t.Fatal(err)
	}
	if err := s.SetModLatest("clock", "new", "2.0.0", time.Now()); err != nil {
		t.Fatal(err)
	}
	r.Ref, r.Version = "new", "2.0.0"
	if err := s.UpsertMod(r); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetMod("clock")
	if err != nil {
		t.Fatal(err)
	}
	if got.Latest != "new" || got.LatestVersion != "" || got.CheckedAt != nil {
		t.Fatalf("latest not reset: %+v", got)
	}
}
