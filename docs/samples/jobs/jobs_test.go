package jobssamples

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

func TestJobsSamples(t *testing.T) {
	ctx := context.Background()
	conn, err := database.Open("test", "sqlite:///"+filepath.Join(t.TempDir(), "jobs.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	var delivered []WelcomeEmail
	n, err := SetupAndProcessJobs(ctx, conn, func(_ context.Context, payload WelcomeEmail) error {
		delivered = append(delivered, payload)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || len(delivered) != 1 || delivered[0].Email != "ada@example.com" {
		t.Fatalf("unexpected result: count=%d delivered=%+v", n, delivered)
	}
}
