package mailersamples

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/mailer"
)

func TestMailerAsyncSamples(t *testing.T) {
	ctx := context.Background()
	conn, err := database.Open("test", "sqlite:///"+filepath.Join(t.TempDir(), "mailer-async.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if err := jobs.EnsureSchema(ctx, conn); err != nil {
		t.Fatal(err)
	}

	memDefault := mailer.NewMemoryTransport()
	memBulk := mailer.NewMemoryTransport()
	reg := jobs.NewRegistry()
	RegisterAsyncMailJobs(reg, memDefault, memBulk)

	connector, err := conn.Driver().Connector()
	if err != nil {
		t.Fatal(err)
	}
	rawDB := sql.OpenDB(connector)
	t.Cleanup(func() { _ = rawDB.Close() })

	queue := jobs.NewQueue(conn)

	// Rolled-back transaction produces zero delivered emails.
	txRollback, err := rawDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EnqueueOrderReceiptTx(ctx, queue, txRollback, "rolledback@example.com", "ORD-0"); err != nil {
		_ = txRollback.Rollback()
		t.Fatal(err)
	}
	if err := txRollback.Rollback(); err != nil {
		t.Fatal(err)
	}

	// Committed transaction enqueues job processed by Worker.
	txCommit, err := rawDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EnqueueOrderReceiptTx(ctx, queue, txCommit, "ada@example.com", "ORD-42"); err != nil {
		_ = txCommit.Rollback()
		t.Fatal(err)
	}
	if err := txCommit.Commit(); err != nil {
		t.Fatal(err)
	}

	mailWorker := jobs.NewWorker(conn, reg, jobs.WithWorkerQueue("mail"))
	if n, err := mailWorker.ProcessAll(ctx); err != nil || n != 1 {
		t.Fatalf("mailWorker.ProcessAll = (%d, %v), want (1, nil)", n, err)
	}
	memDefault.AssertCount(t, 1)
	memDefault.AssertSentTo(t, "ada@example.com")
	memDefault.AssertSubjectContains(t, "ORD-42")

	// Mailer.DeliverLater sample on default queue.
	if _, err := DeliverMailerLater(ctx, conn, "grace@example.com", "Grace"); err != nil {
		t.Fatal(err)
	}
	defaultWorker := jobs.NewWorker(conn, reg)
	if n, err := defaultWorker.ProcessAll(ctx); err != nil || n != 1 {
		t.Fatalf("defaultWorker.ProcessAll = (%d, %v), want (1, nil)", n, err)
	}
	memDefault.AssertCount(t, 2)
	memDefault.AssertSentTo(t, "grace@example.com")
}
