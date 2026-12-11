package commandtest

import (
	"bytes"
	"context"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

func newTestIO() (*console.ConsoleIo, *bytes.Buffer, *bytes.Buffer) {
	var out, errBuf bytes.Buffer
	io := console.NewConsoleIo(console.NewConsoleOutput(&out), console.NewConsoleOutput(&errBuf), nil)
	return io, &out, &errBuf
}

func registerConn(t *testing.T, name string) {
	t.Helper()
	cfg, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
}

func runCmd(t *testing.T, cmd console.Command, argv ...string) (int, string, string) {
	t.Helper()
	io, out, errBuf := newTestIO()
	code, err := console.RunCommand(context.Background(), cmd, argv, io)
	if err != nil {
		t.Fatalf("RunCommand(%v) returned err: %v", argv, err)
	}
	return code, out.String(), errBuf.String()
}

type CmdMig1 struct{ migrations.BaseMigration }

func (m *CmdMig1) Change(ctx context.Context) error {
	return m.Table("articles", nil).
		AddColumn("title", migrations.TypeString, migrations.Options{"limit": 255}).
		AddColumn("created_at", migrations.TypeDatetime, nil).
		AddColumn("updated_at", migrations.TypeTimestamp, nil).
		Create(ctx)
}

type CmdMig2 struct{ migrations.BaseMigration }

func (m *CmdMig2) Change(ctx context.Context) error {
	return m.Table("articles", nil).AddColumn("body", migrations.TypeText, nil).Update(ctx)
}

type CmdMig3 struct{ migrations.BaseMigration }

func (m *CmdMig3) Change(ctx context.Context) error {
	return m.Table("stores", nil).AddColumn("name", migrations.TypeString, nil).Create(ctx)
}

type PluginMig1 struct{ migrations.BaseMigration }

func (m *PluginMig1) Change(ctx context.Context) error {
	return m.Table("blog_posts", nil).AddColumn("title", migrations.TypeString, nil).Create(ctx)
}

func makeTestSource() *migrations.Source {
	blog := migrations.NewSource().Add(20240501000001, &PluginMig1{})
	return migrations.NewSource().
		Add(20240101000001, &CmdMig1{}).
		Add(20240102000001, &CmdMig2{}).
		Add(20240103000001, &CmdMig3{}).
		AddPlugin("Blog", blog)
}
