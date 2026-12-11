package console_test

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
)

// Ports: Console/ConsoleInputTest::testDataAvailable
// A command that polls for piped input (to read it only if there is some)
// must be told "nothing yet" without blocking, then see input once it
// arrives, without the readiness check eating any of it. The end of input
// is "available" as stream_select reports it: the next read does not block.
func TestConsoleInputDataAvailable(t *testing.T) {
	pr, pw := io.Pipe()
	in := console.NewConsoleInput(pr)

	if in.DataAvailable(0) {
		t.Fatal("DataAvailable(0) on an empty pipe = true")
	}
	if in.DataAvailable(20 * time.Millisecond) {
		t.Fatal("DataAvailable(20ms) on an empty pipe = true")
	}

	go func() { _, _ = pw.Write([]byte("yes\nno\n")) }()
	if !in.DataAvailable(5 * time.Second) {
		t.Fatal("DataAvailable after a write = false")
	}
	if line, err := in.ReadLine(); line != "yes\n" || err != nil {
		t.Fatalf("ReadLine = %q, %v", line, err)
	}
	// The rest of the write is buffered: available without waiting.
	if !in.DataAvailable(0) {
		t.Fatal("DataAvailable(0) with a buffered line = false")
	}
	if line, err := in.ReadLine(); line != "no\n" || err != nil {
		t.Fatalf("ReadLine = %q, %v", line, err)
	}

	// The background read started by an earlier check is not lost: a
	// ReadLine without a check takes what it reads.
	if in.DataAvailable(0) {
		t.Fatal("DataAvailable(0) with nothing written = true")
	}
	go func() { _, _ = pw.Write([]byte("later\n")) }()
	if line, err := in.ReadLine(); line != "later\n" || err != nil {
		t.Fatalf("ReadLine = %q, %v", line, err)
	}

	_ = pw.Close()
	if !in.DataAvailable(5 * time.Second) {
		t.Fatal("DataAvailable at the end of input = false")
	}
	if _, err := in.ReadLine(); !errors.Is(err, io.EOF) {
		t.Fatalf("ReadLine at the end = %v, want io.EOF", err)
	}
}
