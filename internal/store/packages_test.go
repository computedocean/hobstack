package store

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func newTestPackage(version string) *Package {
	return &Package{Source: "github", Repo: "acme/team", Path: "", Ref: "abc", Version: version, Name: "Acme team",
		Description: "d", Author: "acme", Manifest: json.RawMessage(`{"name":"Acme team"}`), Dir: "packages/1"}
}

func TestPackagesRoundTrip(t *testing.T) {
	s := newStore(t)
	p := newTestPackage("1.0.0")
	if err := s.AddPackage(p); err != nil || p.ID == 0 {
		t.Fatalf("AddPackage: %v %+v", err, p)
	}
	got, err := s.GetPackage(p.ID)
	if err != nil || got.Repo != "acme/team" || got.Version != "1.0.0" || string(got.Manifest) != `{"name":"Acme team"}` ||
		got.FetchedAt == nil || got.CheckedAt != nil || got.Latest != "" {
		t.Fatalf("GetPackage: %+v %v", got, err)
	}
	if _, err := s.GetPackage(999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	// the same (source, repo, path, version) again: the existing id, no error
	dup := newTestPackage("1.0.0")
	if err := s.AddPackage(dup); err != nil || dup.ID != p.ID {
		t.Fatalf("duplicate: id %d want %d, err %v", dup.ID, p.ID, err)
	}
	// another version is another row
	v2 := newTestPackage("1.1.0")
	if err := s.AddPackage(v2); err != nil || v2.ID == p.ID {
		t.Fatalf("v2: %v %d", err, v2.ID)
	}
	list, err := s.ListPackages()
	if err != nil || len(list) != 2 {
		t.Fatalf("ListPackages: %v %v", list, err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	if err := s.SetPackageLatest(p.ID, "def", "1.2.0", at); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetPackage(p.ID)
	if got.Latest != "def" || got.LatestVersion != "1.2.0" || got.CheckedAt == nil || !got.CheckedAt.Equal(at) {
		t.Fatalf("SetPackageLatest: %+v", got)
	}
	if err := s.SetPackageLatest(999, "x", "1", at); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetPackageLatest missing: %v", err)
	}
}

func TestUpdatePackageContent(t *testing.T) {
	s := newStore(t)
	p := newTestPackage("1.0.0")
	if err := s.AddPackage(p); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	s.SetPackageLatest(p.ID, "def", "1.2.0", at)
	up := &Package{Ref: "xyz", Name: "Renamed", Description: "new", Author: "me", Manifest: json.RawMessage(`{"name":"Renamed"}`)}
	if err := s.UpdatePackageContent(p.ID, up); err != nil || up.FetchedAt == nil {
		t.Fatalf("UpdatePackageContent: %v %+v", err, up)
	}
	got, _ := s.GetPackage(p.ID)
	if got.Ref != "xyz" || got.Name != "Renamed" || got.Description != "new" || got.Author != "me" ||
		string(got.Manifest) != `{"name":"Renamed"}` || got.Version != "1.0.0" || got.Dir != "packages/1" || got.Latest != "def" {
		t.Fatalf("after update: %+v", got)
	}
	if err := s.UpdatePackageContent(999, up); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestDeletePackageKeepsApplications(t *testing.T) {
	s := newStore(t)
	proj := Project{Name: "P", Workdir: t.TempDir()}
	if _, err := s.CreateProject(&proj); err != nil {
		t.Fatal(err)
	}
	p := newTestPackage("1.0.0")
	s.AddPackage(p)
	tx, _ := s.db.Begin()
	err := insertProjectPackage(tx, ProjectPackage{ProjectID: proj.ID, PackageID: p.ID, Name: p.Name, Version: p.Version,
		Parts: json.RawMessage(`{"team":true}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.PackageUses(p.ID); n != 1 {
		t.Fatalf("PackageUses = %d", n)
	}
	if err := s.DeletePackage(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePackage(p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	pps, err := s.ProjectPackages(proj.ID)
	if err != nil || len(pps) != 1 || pps[0].Name != "Acme team" || pps[0].Version != "1.0.0" || pps[0].PackageID != p.ID ||
		pps[0].AppliedAt.IsZero() || string(pps[0].Parts) != `{"team":true}` {
		t.Fatalf("ProjectPackages: %+v %v", pps, err)
	}
}

func TestLastPublished(t *testing.T) {
	s := newStore(t)
	proj := Project{Name: "P", Workdir: t.TempDir()}
	s.CreateProject(&proj)
	if got, err := s.LastPublished(proj.ID); err != nil || got != nil {
		t.Fatalf("none: %v %v", got, err)
	}
	t0 := time.Now().UTC().Add(-time.Hour)
	s.RecordPublished(PublishedPackage{ProjectID: proj.ID, Repo: "me/a", Path: "", Version: "1.0.0", PublishedAt: t0})
	s.RecordPublished(PublishedPackage{ProjectID: proj.ID, Repo: "me/a", Path: "", Version: "1.1.0", PublishedAt: t0.Add(time.Minute)})
	got, err := s.LastPublished(proj.ID)
	if err != nil || got == nil || got.Version != "1.1.0" || got.Repo != "me/a" {
		t.Fatalf("latest: %+v %v", got, err)
	}

	other := Project{Name: "Q", Workdir: t.TempDir()}
	s.CreateProject(&other)
	s.RecordPublished(PublishedPackage{ProjectID: other.ID, Repo: "me/b", Path: "/x/b", Version: "1.0.0"})
	mine, _ := s.PublishedByOthers(other.ID)
	theirs, err := s.PublishedByOthers(proj.ID)
	if len(mine) != 2 || mine[0].Repo != "me/a" || err != nil || len(theirs) != 1 || theirs[0].Path != "/x/b" {
		t.Fatalf("PublishedByOthers: %+v / %+v %v", mine, theirs, err)
	}
}

func TestDeleteProjectRemovesPackageRows(t *testing.T) {
	s := newStore(t)
	proj := Project{Name: "P", Workdir: t.TempDir()}
	s.CreateProject(&proj)
	keep := Project{Name: "Q", Workdir: t.TempDir()}
	s.CreateProject(&keep)
	p := newTestPackage("1.0.0")
	s.AddPackage(p)
	for _, id := range []int64{proj.ID, keep.ID} {
		tx, _ := s.db.Begin()
		if err := insertProjectPackage(tx, ProjectPackage{ProjectID: id, PackageID: p.ID, Name: p.Name, Version: p.Version}); err != nil {
			t.Fatal(err)
		}
		tx.Commit()
		s.RecordPublished(PublishedPackage{ProjectID: id, Repo: "me/a", Version: "1.0.0", PublishedAt: time.Now()})
	}
	if err := s.DeleteProject(proj.ID); err != nil {
		t.Fatal(err)
	}
	if pps, _ := s.ProjectPackages(proj.ID); len(pps) != 0 {
		t.Fatalf("project_packages left: %v", pps)
	}
	if got, _ := s.LastPublished(proj.ID); got != nil {
		t.Fatalf("published left: %v", got)
	}
	if pps, _ := s.ProjectPackages(keep.ID); len(pps) != 1 {
		t.Fatalf("other project touched: %v", pps)
	}
	if got, _ := s.LastPublished(keep.ID); got == nil {
		t.Fatal("other project's published row gone")
	}
}
