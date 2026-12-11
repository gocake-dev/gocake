package requesttest

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

// Ports: Http/StreamFactoryTest::testCreateStream, Http/StreamFactoryTest::testCreateStreamFile, Http/StreamFactoryTest::testCreateStreamResource
func TestStreamFactory(t *testing.T) {
	f := cakehttp.NewStreamFactory()
	if got := f.CreateStream("test").Contents(); got != "test" {
		t.Fatalf("CreateStream = %q", got)
	}

	tmp := filepath.Join(t.TempDir(), "stream-factory-file-test.txt")
	if err := os.WriteFile(tmp, []byte("it works"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	sFile, err := f.CreateStreamFromFile(tmp)
	if err != nil || sFile.Contents() != "it works" {
		t.Fatalf("CreateStreamFromFile = %q err=%v", sFile.Contents(), err)
	}

	fp, err := os.Open(tmp)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = fp.Close() }()
	sRes, err := f.CreateStreamFromResource(fp)
	if err != nil || sRes.Contents() != "it works" {
		t.Fatalf("CreateStreamFromResource = %q err=%v", sRes.Contents(), err)
	}
}

// Ports: Http/UploadedFileFactoryTest::testCreateStreamResource, Http/RequestFactoryTest::testCreateRequest, Http/ResponseFactoryTest::testCreateResponse, Http/UriFactoryTest::testCreateUri, Http/UriFactoryTest::testMarshalUriAndBaseFromSapi
func TestPSR17Factories(t *testing.T) {
	// UploadedFileFactory
	tmp := filepath.Join(t.TempDir(), "uploadedfile-factory-file-test.txt")
	if err := os.WriteFile(tmp, []byte("it works"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	stream, err := cakehttp.NewStreamFromFile(tmp)
	if err != nil {
		t.Fatalf("NewStreamFromFile: %v", err)
	}
	uf := cakehttp.NewUploadedFileFactory().CreateUploadedFile(stream, -1, cakehttp.UploadErrOK, "my-name", "")
	gotStream, err := uf.Stream()
	if err != nil || uf.ClientFilename() != "my-name" || gotStream != stream {
		t.Fatalf("CreateUploadedFile failed: name=%q err=%v", uf.ClientFilename(), err)
	}

	// RequestFactory
	rf := cakehttp.NewRequestFactory()
	r1, err := rf.CreateRequest(http.MethodPost, "http://example.com")
	if err != nil || r1.URL.String() != "http://example.com" || r1.Method != http.MethodPost {
		t.Fatalf("CreateRequest string: %v %v", r1, err)
	}
	u, _ := url.Parse("http://example.com")
	r2, err := rf.CreateRequest(http.MethodGet, u)
	if err != nil || r2.URL != u || r2.Method != http.MethodGet {
		t.Fatalf("CreateRequest URL: %v %v", r2, err)
	}

	// ResponseFactory
	resp := cakehttp.NewResponseFactory().CreateResponse(0)
	if resp.StatusCode() != http.StatusOK || resp.ReasonPhrase() != "OK" {
		t.Fatalf("CreateResponse = %d %q", resp.StatusCode(), resp.ReasonPhrase())
	}

	// UriFactory
	uParsed, err := cakehttp.NewUriFactory().CreateURI("https://cakephp.org")
	if err != nil || uParsed.Scheme != "https" || uParsed.Host != "cakephp.org" {
		t.Fatalf("CreateURI = %v err=%v", uParsed, err)
	}

	prevApp := core.AppConfig().Read("App")
	t.Cleanup(func() { _ = core.AppConfig().Write("App", prevApp) })
	_ = core.AppConfig().Delete("App")
	_ = core.AppConfig().Write("App.baseUrl", "/index.php")
	uri, base, webroot := cakehttp.MarshalURIAndBaseFromSAPI(nil)
	if uri == nil || base != "/index.php" || webroot != "/webroot/" {
		t.Fatalf("MarshalURIAndBaseFromSAPI = %v %q %q", uri, base, webroot)
	}
}
