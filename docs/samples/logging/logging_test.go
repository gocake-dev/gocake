package logging

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakelog"
)

func TestConfigureLogging(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	var consoleBuf, slogBuf bytes.Buffer

	l, err := ConfigureLogging(dir, &consoleBuf, &slogBuf)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := LogOrder(ctx, l, "ord-42"); err != nil || !ok {
		t.Fatalf("LogOrder = (%v, %v)", ok, err)
	}
	if !strings.Contains(consoleBuf.String(), `"message":"order ord-42 placed"`) {
		t.Errorf("console JSON = %q", consoleBuf.String())
	}
	if !strings.Contains(slogBuf.String(), "order ord-42 placed") {
		t.Errorf("native slog = %q", slogBuf.String())
	}
	if ok, err := l.Error(ctx, "payment failed"); err != nil || !ok {
		t.Fatalf("Error = (%v, %v)", ok, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "error.log"))
	if err != nil || !strings.Contains(string(data), "payment failed") {
		t.Fatalf("error.log = %q, err = %v", string(data), err)
	}
	if _, ok := l.GetConfig("orders"); !ok {
		t.Error("expected orders config")
	}
	if err := l.Disable("orders"); err != nil {
		t.Fatal(err)
	}
	if ok, err := l.Write(ctx, cakelog.LevelDebug, "ignored", cakelog.Scope("orders")); err != nil || ok {
		t.Errorf("disabled/filtered write = (%v, %v)", ok, err)
	}
}
