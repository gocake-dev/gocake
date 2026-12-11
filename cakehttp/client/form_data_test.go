package client_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/cakehttp/client"
)

// Ports: Http/Client/FormDataTest::testBoundary
// Ports: Http/Client/FormDataTest::testAddReturnThis
// Ports: Http/Client/FormDataTest::testAddSimple
// Ports: Http/Client/FormDataTest::testAddMany
// Ports: Http/Client/FormDataTest::testAddArray
// Ports: Http/Client/FormDataTest::testContentType
func TestFormDataBoundaryAndSimple(t *testing.T) {
	t.Run("boundary", func(t *testing.T) {
		data := client.NewFormData()
		b1 := data.Boundary()
		if !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(b1) {
			t.Fatalf("unexpected boundary %q", b1)
		}
		if b2 := data.Boundary(); b1 != b2 {
			t.Fatalf("boundary changed: %q vs %q", b1, b2)
		}
	})

	t.Run("add returns self", func(t *testing.T) {
		data := client.NewFormData()
		if ret := data.Add("test", "value"); ret != data {
			t.Fatal("Add must return receiver")
		}
	})

	t.Run("add simple", func(t *testing.T) {
		data := client.NewFormData()
		data.Add("test", "value").
			Add("empty", "").
			Add("int", 1).
			Add("float", 2.3).
			Add("password", "@secret")

		if data.Count() != 5 {
			t.Fatalf("got count %d, want 5", data.Count())
		}
		want := "test=value&empty=&int=1&float=2.3&password=%40secret"
		if got := data.String(); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("addMany", func(t *testing.T) {
		data := client.NewFormData()
		data.AddMany([]client.Field{
			{Name: "key", Value: "value"},
			{Name: "empty", Value: ""},
			{Name: "int", Value: "1"},
			{Name: "float", Value: "2.3"},
		})
		if data.Count() != 4 {
			t.Fatalf("got count %d, want 4", data.Count())
		}
		want := "key=value&empty=&int=1&float=2.3"
		if got := data.String(); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("add array", func(t *testing.T) {
		data := client.NewFormData()
		data.Add("Article", []client.Field{
			{Name: "title", Value: "first post"},
			{Name: "published", Value: "Y"},
			{Name: "tags", Value: []string{"blog", "cakephp"}},
		})
		want := "Article%5Btitle%5D=first+post&Article%5Bpublished%5D=Y&Article%5Btags%5D%5B0%5D=blog&Article%5Btags%5D%5B1%5D=cakephp"
		if got := data.String(); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("contentType", func(t *testing.T) {
		data := client.NewFormData()
		data.Add("key", "value")
		if got := data.ContentType(); got != "application/x-www-form-urlencoded" {
			t.Fatalf("got %q", got)
		}

		tmp := filepath.Join(t.TempDir(), "VERSION.txt")
		if err := os.WriteFile(tmp, []byte("5.0.0\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		fh, err := os.Open(tmp)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = fh.Close() }()

		mp := client.NewFormData()
		if _, err := mp.AddFile("upload", fh); err != nil {
			t.Fatal(err)
		}
		want := "multipart/form-data; boundary=" + mp.Boundary()
		if got := mp.ContentType(); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

// Ports: Http/Client/FormDataTest::testAddPartObject
// Ports: Http/Client/FormDataTest::testAddPartObjectRemoveNewlines
// Ports: Http/Client/FormDataTest::testAddFile
// Ports: Http/Client/FormDataTest::testAddFileHandle
// Ports: Http/Client/FormDataTest::testAddFileUploadedFile
// Ports: Http/Client/FormDataTest::testAddFileUploadedFileContentType
func TestFormDataPartsAndFiles(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "VERSION.txt")
	contents := "5.1.0-dev\n"
	if err := os.WriteFile(tmp, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("add part object", func(t *testing.T) {
		data := client.NewFormData()
		boundary := data.Boundary()
		part := data.NewPart("test", "value")
		part.SetContentID("abc123")
		data.AddPart(part)

		if !data.IsMultipart() {
			t.Fatal("expected IsMultipart true")
		}
		if data.HasFile() {
			t.Fatal("expected HasFile false")
		}
		if data.Count() != 1 {
			t.Fatalf("got count %d, want 1", data.Count())
		}
		want := strings.Join([]string{
			"--" + boundary,
			`Content-Disposition: form-data; name="test"`,
			"Content-ID: <abc123>",
			"",
			"value",
			"--" + boundary + "--",
			"",
		}, "\r\n")
		if got := data.String(); got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
	})

	t.Run("part object removes newlines", func(t *testing.T) {
		data := client.NewFormData()
		boundary := data.Boundary()
		part := data.NewPart("test", "body")
		part.SetContentID("test\nvalue")
		part.SetDisposition("test\rvalue")
		part.SetType("text/plain\rvalue")
		data.AddPart(part)

		want := strings.Join([]string{
			"--" + boundary,
			`Content-Disposition: testvalue; name="test"`,
			"Content-Type: text/plainvalue",
			"Content-ID: <testvalue>",
			"",
			"body",
			"--" + boundary + "--",
			"",
		}, "\r\n")
		if got := data.String(); got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
	})

	t.Run("addFile", func(t *testing.T) {
		fh, err := os.Open(tmp)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = fh.Close() }()

		data := client.NewFormData()
		if _, err := data.AddFile("upload", fh); err != nil {
			t.Fatal(err)
		}
		boundary := data.Boundary()
		want := strings.Join([]string{
			"--" + boundary,
			`Content-Disposition: form-data; name="upload"; filename="VERSION.txt"`,
			"Content-Type: text/plain; charset=us-ascii",
			"",
			contents,
			"--" + boundary + "--",
			"",
		}, "\r\n")
		if got := data.String(); got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
	})

	t.Run("add file handle via Add", func(t *testing.T) {
		fh, err := os.Open(tmp)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = fh.Close() }()

		data := client.NewFormData()
		data.Add("upload", fh)
		boundary := data.Boundary()
		want := strings.Join([]string{
			"--" + boundary,
			`Content-Disposition: form-data; name="upload"; filename="VERSION.txt"`,
			"Content-Type: text/plain; charset=us-ascii",
			"",
			contents,
			"--" + boundary + "--",
			"",
		}, "\r\n")
		if got := data.String(); got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
	})

	t.Run("add UploadedFile and sanitize names", func(t *testing.T) {
		uf := cakehttp.NewUploadedFileFromPath(tmp, int64(len(contents)), cakehttp.UploadErrOK, "VERSION.txt", "text/plain")
		data := client.NewFormData()
		data.Add("upload", uf)
		boundary := data.Boundary()
		want := strings.Join([]string{
			"--" + boundary,
			`Content-Disposition: form-data; name="upload"; filename="VERSION.txt"`,
			"Content-Type: text/plain",
			"",
			contents,
			"--" + boundary + "--",
			"",
		}, "\r\n")
		if got := data.String(); got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}

		ufInjected := cakehttp.NewUploadedFileFromPath(
			tmp,
			int64(len(contents)),
			cakehttp.UploadErrOK,
			"VERSION.txt\r\nRCPT TO:test@example.com",
			"text/plain",
		)
		data2 := client.NewFormData()
		data2.Add("upload\r\nSEND TO:foo@example.com", ufInjected)
		b2 := data2.Boundary()
		want2 := strings.Join([]string{
			"--" + b2,
			`Content-Disposition: form-data; name="uploadSEND TO:foo@example.com"; filename="VERSION.txtRCPT TO:test@example.com"`,
			"Content-Type: text/plain",
			"",
			contents,
			"--" + b2 + "--",
			"",
		}, "\r\n")
		if got := data2.String(); got != want2 {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want2)
		}
	})

	t.Run("add UploadedFile strips content-type newlines", func(t *testing.T) {
		uf := cakehttp.NewUploadedFileFromPath(
			tmp,
			int64(len(contents)),
			cakehttp.UploadErrOK,
			"VERSION.txt",
			"text/plain\r\nInject: badstuff",
		)
		data := client.NewFormData()
		data.Add("version.txt", uf)
		boundary := data.Boundary()
		want := strings.Join([]string{
			"--" + boundary,
			`Content-Disposition: form-data; name="version.txt"; filename="VERSION.txt"`,
			"Content-Type: text/plainInject: badstuff",
			"",
			contents,
			"--" + boundary + "--",
			"",
		}, "\r\n")
		if got := data.String(); got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
	})
}
