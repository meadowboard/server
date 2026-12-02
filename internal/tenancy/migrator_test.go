package tenancy

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/store/storetest"
)

func TestMain(m *testing.M) { storetest.Main(m) }

var (
	controlPlaneSchema = fstest.MapFS{"0001_routing.sql": {Data: []byte("CREATE TABLE routing (id int)")}}
	workspaceSchema    = fstest.MapFS{
		"0001_items.sql":       {Data: []byte("CREATE TABLE items (id int)")},
		"0002_items_title.sql": {Data: []byte("ALTER TABLE items ADD COLUMN title text")},
	}
)

type staticWorkspaces []Workspace

func (s staticWorkspaces) ListWorkspaces(context.Context) ([]Workspace, error) { return s, nil }

func TestMigrator_MigratesControlPlaneAndEveryWorkspace(t *testing.T) {
	ctx := context.Background()
	m := newTestMigrator(t, staticWorkspaces{
		{ID: "ws-a", DSN: storetest.NewDatabase(t)},
		{ID: "ws-b", DSN: storetest.NewDatabase(t)},
	})

	report, err := m.Run(ctx)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := report.ControlPlane; len(got) != 1 {
		t.Fatalf("control plane applied %v, want 1 migration", got)
	}
	if len(report.Workspaces) != 2 {
		t.Fatalf("workspace results = %d, want 2", len(report.Workspaces))
	}
	for _, w := range report.Workspaces {
		if w.Err != nil || len(w.Applied) != 2 {
			t.Errorf("workspace %s: applied %v, err %v; want 2 migrations and no error", w.ID, w.Applied, w.Err)
		}
	}

	// A second run finds nothing to do.
	report, err = m.Run(ctx)
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	for _, w := range report.Workspaces {
		if len(w.Applied) != 0 {
			t.Errorf("second run: workspace %s applied %v, want nothing", w.ID, w.Applied)
		}
	}
}

func TestMigrator_KeepsGoingWhenOneWorkspaceFails(t *testing.T) {
	ctx := context.Background()
	brokenDSN := storetest.NewDatabase(t)
	// The broken workspace has drifted: its first migration was applied from
	// different SQL, so the migrator must refuse it and move on.
	broken, err := store.Open(ctx, brokenDSN)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := broken.Migrate(ctx, fstest.MapFS{"0001_items.sql": {Data: []byte("CREATE TABLE items_conflict (id int)")}}); err != nil {
		t.Fatalf("seed broken workspace: %v", err)
	}
	broken.Close()

	m := newTestMigrator(t, staticWorkspaces{
		{ID: "ws-before", DSN: storetest.NewDatabase(t)},
		{ID: "ws-broken", DSN: brokenDSN},
		{ID: "ws-unreachable", DSN: "postgres://nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=2"},
		{ID: "ws-unresolved", Err: errors.New("no such secret")},
		{ID: "ws-after", DSN: storetest.NewDatabase(t)},
	})

	report, err := m.Run(ctx)

	var failed *WorkspacesFailedError
	if !errors.As(err, &failed) {
		t.Fatalf("Run error = %v, want *WorkspacesFailedError", err)
	}
	if got := strings.Join(failed.IDs, ","); got != "ws-broken,ws-unreachable,ws-unresolved" {
		t.Fatalf("failed workspaces = %s, want ws-broken,ws-unreachable,ws-unresolved", got)
	}
	for _, w := range report.Workspaces {
		switch w.ID {
		case "ws-before", "ws-after":
			if w.Err != nil || len(w.Applied) != 2 {
				t.Errorf("workspace %s: applied %v, err %v; want 2 migrations and no error", w.ID, w.Applied, w.Err)
			}
		default:
			if w.Err == nil {
				t.Errorf("workspace %s: want an error", w.ID)
			}
		}
	}
}

func TestMigrator_StopsWhenControlPlaneFails(t *testing.T) {
	ctx := context.Background()
	cp := openDB(t, storetest.NewDatabase(t))
	called := false
	m := &Migrator{
		ControlPlane:           cp,
		ControlPlaneMigrations: fstest.MapFS{"0001_bad.sql": {Data: []byte("SELECT * FROM missing_table")}},
		WorkspaceMigrations:    workspaceSchema,
		Workspaces: workspaceFunc(func(context.Context) ([]Workspace, error) {
			called = true
			return nil, nil
		}),
	}

	if _, err := m.Run(ctx); err == nil || !strings.Contains(err.Error(), "control plane") {
		t.Fatalf("Run error = %v, want a control-plane error", err)
	}
	if called {
		t.Fatal("workspaces were listed after the control plane failed")
	}
}

type workspaceFunc func(context.Context) ([]Workspace, error)

func (f workspaceFunc) ListWorkspaces(ctx context.Context) ([]Workspace, error) { return f(ctx) }

func newTestMigrator(t *testing.T, ws WorkspaceLister) *Migrator {
	t.Helper()
	return &Migrator{
		ControlPlane:           openDB(t, storetest.NewDatabase(t)),
		ControlPlaneMigrations: controlPlaneSchema,
		Workspaces:             ws,
		WorkspaceMigrations:    workspaceSchema,
	}
}

func openDB(t *testing.T, dsn string) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(db.Close)
	return db
}
