package responsetest

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

// Ports: Http/ResponseTest::testWithCache, Http/ResponseTest::testWithDisabledCache, Http/ResponseTest::testWithSharable, Http/ResponseTest::testWithSharedMaxAge, Http/ResponseTest::testWithMaxAge, Http/ResponseTest::testWithMustRevalidate
func TestResponseCacheControl(t *testing.T) {
	since := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	exp := time.Now().UTC().Add(24 * time.Hour)

	rc := cakehttp.NewResponse().WithCache(since, exp)
	if !rc.HasHeader("Date") || !rc.HasHeader("Last-Modified") || !rc.HasHeader("Expires") || !strings.Contains(rc.GetHeaderLine("Cache-Control"), "public") {
		t.Fatalf("WithCache headers = %v", rc.Headers())
	}

	rd := cakehttp.NewResponse().WithDisabledCache()
	if rd.GetHeaderLine("Expires") != "Mon, 26 Jul 1997 05:00:00 GMT" ||
		rd.GetHeaderLine("Cache-Control") != "no-store, no-cache, must-revalidate, post-check=0, pre-check=0" ||
		!rd.HasHeader("Last-Modified") {
		t.Fatalf("WithDisabledCache = %v", rd.Headers())
	}

	rPub := cakehttp.NewResponse().WithSharable(true, 3600)
	if rPub.GetHeaderLine("Cache-Control") != "public, max-age=3600" {
		t.Fatalf("WithSharable public = %q", rPub.GetHeaderLine("Cache-Control"))
	}
	rPriv := rPub.WithSharable(false)
	if !strings.Contains(rPriv.GetHeaderLine("Cache-Control"), "private") || strings.Contains(rPriv.GetHeaderLine("Cache-Control"), "public") {
		t.Fatalf("WithSharable private = %q", rPriv.GetHeaderLine("Cache-Control"))
	}

	if got := cakehttp.NewResponse().WithSharedMaxAge(600).GetHeaderLine("Cache-Control"); got != "s-maxage=600" {
		t.Fatalf("WithSharedMaxAge = %q", got)
	}
	if got := cakehttp.NewResponse().WithMaxAge(120).GetHeaderLine("Cache-Control"); got != "max-age=120" {
		t.Fatalf("WithMaxAge = %q", got)
	}
	rMust := cakehttp.NewResponse().WithMaxAge(10).WithMustRevalidate(true)
	if rMust.GetHeaderLine("Cache-Control") != "max-age=10, must-revalidate" {
		t.Fatalf("WithMustRevalidate true = %q", rMust.GetHeaderLine("Cache-Control"))
	}
	if rMust.WithMustRevalidate(false).GetHeaderLine("Cache-Control") != "max-age=10" {
		t.Fatalf("WithMustRevalidate false = %q", rMust.WithMustRevalidate(false).GetHeaderLine("Cache-Control"))
	}
}

// Ports: Http/ResponseTest::testWithExpires, Http/ResponseTest::testWithModified, Http/ResponseTest::testWithNotModified, Http/ResponseTest::testWithEtag, Http/ResponseTest::testWithVary, Http/ResponseTest::testCheckNotModifiedNoHints
func TestResponseCacheHeadersAndNotModified(t *testing.T) {
	ts := time.Date(2025, 6, 15, 10, 20, 30, 0, time.UTC)
	if got := cakehttp.NewResponse().WithExpires(ts).GetHeaderLine("Expires"); got != "Sun, 15 Jun 2025 10:20:30 GMT" {
		t.Fatalf("WithExpires = %q", got)
	}
	if got := cakehttp.NewResponse().WithModified(ts).GetHeaderLine("Last-Modified"); got != "Sun, 15 Jun 2025 10:20:30 GMT" {
		t.Fatalf("WithModified = %q", got)
	}

	rNM := cakehttp.NewResponse().WithStringBody("body").WithLength(4).WithModified(ts).WithNotModified()
	if rNM.StatusCode() != http.StatusNotModified || rNM.BodyStream().String() != "" || rNM.HasHeader("Content-Type") || rNM.HasHeader("Content-Length") || rNM.HasHeader("Last-Modified") {
		t.Fatalf("WithNotModified failed: status=%d headers=%v", rNM.StatusCode(), rNM.Headers())
	}

	if got := cakehttp.NewResponse().WithEtag("abc").GetHeaderLine("Etag"); got != `"abc"` {
		t.Fatalf("WithEtag strong = %q", got)
	}
	if got := cakehttp.NewResponse().WithEtag("abc", true).GetHeaderLine("Etag"); got != `W/"abc"` {
		t.Fatalf("WithEtag weak = %q", got)
	}
	if got := cakehttp.NewResponse().WithVary("Accept-Encoding", "User-Agent").GetHeaderLine("Vary"); got != "Accept-Encoding, User-Agent" {
		t.Fatalf("WithVary = %q", got)
	}

	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
	if cakehttp.NewResponse().IsNotModified(req) {
		t.Fatal("IsNotModified without hints should be false")
	}
}

// Ports: Http/ResponseTest::testCheckNotModifiedByEtagExact, Http/ResponseTest::testCheckNotModifiedByEtagStar, Http/ResponseTest::testCheckNotModifiedByEtagWeakComparison, Http/ResponseTest::testCheckNotModifiedByEtagMismatch, Http/ResponseTest::testCheckNotModifiedByTime, Http/ResponseTest::testCheckNotModifiedByLaterTime
func TestResponseCheckNotModifiedConditions(t *testing.T) {
	ts := time.Date(2025, 6, 15, 10, 0, 0, 0, time.UTC)
	reqWith := func(hdrs map[string]string) *cakehttp.ServerRequest {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for k, v := range hdrs {
			r.Header.Set(k, v)
		}
		return cakehttp.NewServerRequest(r)
	}

	respTag := cakehttp.NewResponse().WithEtag("1234")
	if !respTag.IsNotModified(reqWith(map[string]string{"If-None-Match": `"1234"`})) {
		t.Fatal("exact ETag should match")
	}
	if !respTag.IsNotModified(reqWith(map[string]string{"If-None-Match": "*"})) {
		t.Fatal("star ETag should match")
	}
	if !respTag.IsNotModified(reqWith(map[string]string{"If-None-Match": `W/"1234"`})) {
		t.Fatal("weak ETag should match strong")
	}
	if !cakehttp.NewResponse().WithEtag("1234", true).IsNotModified(reqWith(map[string]string{"If-None-Match": `"1234"`})) {
		t.Fatal("strong ETag should match weak")
	}
	if respTag.IsNotModified(reqWith(map[string]string{"If-None-Match": `"9999"`})) {
		t.Fatal("mismatched ETag should not match")
	}

	respMod := cakehttp.NewResponse().WithModified(ts)
	if !respMod.IsNotModified(reqWith(map[string]string{"If-Modified-Since": ts.Format(http.TimeFormat)})) {
		t.Fatal("exact Last-Modified should match")
	}
	if !respMod.IsNotModified(reqWith(map[string]string{"If-Modified-Since": ts.Add(time.Hour).Format(http.TimeFormat)})) {
		t.Fatal("later If-Modified-Since should match")
	}
	if respMod.IsNotModified(reqWith(map[string]string{"If-Modified-Since": ts.Add(-time.Hour).Format(http.TimeFormat)})) {
		t.Fatal("earlier If-Modified-Since should not match")
	}
}

// Ports: Http/ResponseTest::testCheckNotModifiedByEtagAndTime, Http/ResponseTest::testCheckNotModifiedByEtagAndTimeMismatch, Http/ResponseTest::testCheckNotModifiedByTimeWithEtag
func TestResponseCheckNotModifiedCombined(t *testing.T) {
	ts := time.Date(2025, 6, 15, 10, 0, 0, 0, time.UTC)
	resp := cakehttp.NewResponse().WithEtag("tag1").WithModified(ts)

	makeReq := func(inm, ims string) *cakehttp.ServerRequest {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if inm != "" {
			r.Header.Set("If-None-Match", inm)
		}
		if ims != "" {
			r.Header.Set("If-Modified-Since", ims)
		}
		return cakehttp.NewServerRequest(r)
	}

	if !resp.IsNotModified(makeReq(`"tag1"`, ts.Format(http.TimeFormat))) {
		t.Fatal("matching ETag and time should be not modified")
	}
	if resp.IsNotModified(makeReq(`"wrong"`, ts.Format(http.TimeFormat))) {
		t.Fatal("mismatched ETag with matching time should be modified")
	}
	if resp.IsNotModified(makeReq(`"tag1"`, ts.Add(-time.Hour).Format(http.TimeFormat))) {
		t.Fatal("matching ETag with earlier time should be modified")
	}
	if !resp.IsNotModified(makeReq("", ts.Format(http.TimeFormat))) {
		t.Fatal("If-Modified-Since only on response with ETag+Last-Modified should be not modified")
	}
}

// Ports: Http/ResponseTest::testWithFileDownloadAndName, Http/ResponseTest::testWithFileNoDownload, Http/ResponseTest::testWithFileNotFound, Http/ResponseTest::testWithFileNotFoundNoDebug, Http/ResponseTest::testWithFileInvalidPath, Http/ResponseTest::testWithFileUnknownFileTypeGeneric
func TestResponseWithFileBasics(t *testing.T) {
	dir := t.TempDir()
	txtFile := filepath.Join(dir, "sample.txt")
	_ = os.WriteFile(txtFile, []byte("hello world"), 0o600)
	binFile := filepath.Join(dir, "noext")
	_ = os.WriteFile(binFile, []byte{0x00, 0x01, 0x02, 0x03}, 0o600)

	// testWithFileDownloadAndName
	rDL, err := cakehttp.NewResponse().WithFile(txtFile, cakehttp.FileOptions{Download: boolPtr(true), Name: "custom.txt"})
	if err != nil {
		t.Fatalf("WithFile download: %v", err)
	}
	if rDL.GetHeaderLine("Content-Disposition") != `attachment; filename="custom.txt"` ||
		rDL.GetHeaderLine("Content-Transfer-Encoding") != "binary" ||
		rDL.GetHeaderLine("Content-Length") != "11" {
		t.Fatalf("WithFile download headers = %v", rDL.Headers())
	}

	// testWithFileNoDownload
	rInline, err := cakehttp.NewResponse().WithFile(txtFile, cakehttp.FileOptions{Download: boolPtr(false)})
	if err != nil || rInline.HasHeader("Content-Disposition") || rInline.FilePath() != txtFile {
		t.Fatalf("WithFile inline failed: %v", err)
	}

	// testWithFileNotFound & testWithFileNotFoundNoDebug
	prevDbg := core.AppConfig().Read("debug")
	t.Cleanup(func() { _ = core.AppConfig().Write("debug", prevDbg) })

	_ = core.AppConfig().Write("debug", true)
	missingPath := filepath.Join(dir, "missing.txt")
	_, err = cakehttp.NewResponse().WithFile(missingPath, cakehttp.FileOptions{})
	if cakehttp.ErrorStatus(err) != http.StatusNotFound || !strings.Contains(err.Error(), missingPath) {
		t.Fatalf("debug not found err = %v", err)
	}

	_ = core.AppConfig().Write("debug", false)
	_, err = cakehttp.NewResponse().WithFile(missingPath, cakehttp.FileOptions{})
	if cakehttp.ErrorStatus(err) != http.StatusNotFound || strings.Contains(err.Error(), missingPath) {
		t.Fatalf("prod not found err = %v", err)
	}

	// testWithFileInvalidPath
	_, err = cakehttp.NewResponse().WithFile("../etc/passwd", cakehttp.FileOptions{})
	if cakehttp.ErrorStatus(err) != http.StatusNotFound || !strings.Contains(err.Error(), "..") {
		t.Fatalf("invalid path err = %v", err)
	}

	// testWithFileUnknownFileTypeGeneric
	rBin, err := cakehttp.NewResponse().WithFile(binFile, cakehttp.FileOptions{})
	if err != nil || rBin.Type() != "application/octet-stream" || !rBin.HasHeader("Content-Disposition") {
		t.Fatalf("unknown file type failed: type=%q hdr=%v err=%v", rBin.Type(), rBin.Headers(), err)
	}
}

// Ports: Http/ResponseTest::testWithFileUpperExtension, Http/ResponseTest::testWithFileRange, Http/ResponseTest::testWithFileRangeOffsets, Http/ResponseTest::testWithFileInvalidRange, Http/ResponseTest::testWithFileReversedRange
func TestResponseWithFileExtensionsAndRanges(t *testing.T) {
	dir := t.TempDir()
	upperFile := filepath.Join(dir, "SAMPLE.CSS")
	_ = os.WriteFile(upperFile, []byte("body { color: red; }"), 0o600)

	rUp, err := cakehttp.NewResponse().WithFile(upperFile, cakehttp.FileOptions{})
	if err != nil || rUp.Type() != "text/css" {
		t.Fatalf("upper ext type = %q err=%v", rUp.Type(), err)
	}

	// testWithFileRange (0-9 of 20 bytes)
	r1, err := cakehttp.NewResponse().WithFile(upperFile, cakehttp.FileOptions{Range: "bytes=0-9"})
	if err != nil || r1.StatusCode() != http.StatusPartialContent ||
		r1.GetHeaderLine("Content-Range") != "bytes 0-9/20" ||
		r1.GetHeaderLine("Content-Length") != "10" {
		t.Fatalf("range 0-9 failed: status=%d hdr=%v err=%v", r1.StatusCode(), r1.Headers(), err)
	}

	// testWithFileRangeOffsets (suffix -5 and open-ended 15-)
	rSuffix, _ := cakehttp.NewResponse().WithFile(upperFile, cakehttp.FileOptions{Range: "bytes=-5"})
	if rSuffix.StatusCode() != http.StatusPartialContent || rSuffix.GetHeaderLine("Content-Range") != "bytes 15-19/20" {
		t.Fatalf("suffix range = %d %q", rSuffix.StatusCode(), rSuffix.GetHeaderLine("Content-Range"))
	}
	rOpen, _ := cakehttp.NewResponse().WithFile(upperFile, cakehttp.FileOptions{Range: "bytes=15-"})
	if rOpen.StatusCode() != http.StatusPartialContent || rOpen.GetHeaderLine("Content-Range") != "bytes 15-19/20" {
		t.Fatalf("open range = %d %q", rOpen.StatusCode(), rOpen.GetHeaderLine("Content-Range"))
	}

	// testWithFileInvalidRange (past EOF)
	rInv, _ := cakehttp.NewResponse().WithFile(upperFile, cakehttp.FileOptions{Range: "bytes=100-200"})
	if rInv.StatusCode() != http.StatusRequestedRangeNotSatisfiable || rInv.GetHeaderLine("Content-Range") != "bytes 0-19/20" {
		t.Fatalf("invalid range = %d %q", rInv.StatusCode(), rInv.GetHeaderLine("Content-Range"))
	}

	// testWithFileReversedRange
	rRev, _ := cakehttp.NewResponse().WithFile(upperFile, cakehttp.FileOptions{Range: "bytes=10-5"})
	if rRev.StatusCode() != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("reversed range = %d", rRev.StatusCode())
	}
}
