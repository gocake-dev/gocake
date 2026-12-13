package responsetest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

func newTestStreamResp(t *testing.T, rows []int, opts cakehttp.StreamOptions) *cakehttp.StreamResponse {
	t.Helper()
	sr, err := cakehttp.NewStreamResponse(
		"TestStreamFixture",
		func(cakehttp.StreamOptions) string { return "text/plain" },
		func(s *cakehttp.StreamResponse, w io.Writer) error {
			for _, id := range rows {
				if err := s.OutputAndFlush(w, fmt.Sprintf("%d|", id), false); err != nil {
					return err
				}
			}
			return nil
		},
		opts,
	)
	if err != nil {
		t.Fatalf("NewStreamResponse: %v", err)
	}
	return sr
}

// Ports: Http/Response/AbstractStreamResponseTest::testEmitsContentTypeWithCharsetAndAccelBufferingHeader, Http/Response/AbstractStreamResponseTest::testContentTypeUsesAppEncodingWhenSet, Http/Response/AbstractStreamResponseTest::testStreamDataIsInvokedViaResponseBody, Http/Response/AbstractStreamResponseTest::testInvalidFlushEveryThrows, Http/Response/AbstractStreamResponseTest::testOutputAndFlushBatchesAccordingToFlushEvery
func TestAbstractStreamResponseCore(t *testing.T) {
	prevEnc := core.AppConfig().Read("App.encoding")
	t.Cleanup(func() { _ = core.AppConfig().Write("App.encoding", prevEnc) })
	_ = core.AppConfig().Delete("App.encoding")

	sr := newTestStreamResp(t, []int{1, 2}, cakehttp.StreamOptions{})
	if sr.GetHeaderLine("Content-Type") != "text/plain; charset=UTF-8" || sr.GetHeaderLine("X-Accel-Buffering") != "no" {
		t.Fatalf("headers: ct=%q accel=%q", sr.GetHeaderLine("Content-Type"), sr.GetHeaderLine("X-Accel-Buffering"))
	}
	if got := sr.BodyStream().String(); got != "1|2|" {
		t.Fatalf("body = %q", got)
	}

	_ = core.AppConfig().Write("App.encoding", "ISO-8859-1")
	srISO := newTestStreamResp(t, []int{1}, cakehttp.StreamOptions{})
	if srISO.GetHeaderLine("Content-Type") != "text/plain; charset=ISO-8859-1" {
		t.Fatalf("ISO Content-Type = %q", srISO.GetHeaderLine("Content-Type"))
	}
	_ = core.AppConfig().Delete("App.encoding")

	if _, err := cakehttp.NewStreamResponse("X", func(cakehttp.StreamOptions) string { return "text/plain" }, func(*cakehttp.StreamResponse, io.Writer) error { return nil }, cakehttp.StreamOptions{FlushEvery: 0, HasFlushEvery: true}); !errors.Is(err, cakehttp.ErrInvalidStreamOption) {
		t.Fatalf("expected ErrInvalidStreamOption for flushEvery=0, got %v", err)
	}

	flushes := 0
	srBatch := newTestStreamResp(t, []int{1, 2, 3, 4}, cakehttp.StreamOptions{
		FlushEvery:    2,
		HasFlushEvery: true,
		OnFlush:       func() { flushes++ },
	})
	_ = srBatch.BodyStream().String()
	if flushes != 2 {
		t.Fatalf("flushes = %d, want 2", flushes)
	}
}

// Ports: Http/Response/AbstractStreamResponseTest::testLogStreamErrorIncludesSubclassNameAndIndex, Http/Response/AbstractStreamResponseTest::testGetStreamOptionsReturnsCurrentConfig, Http/Response/AbstractStreamResponseTest::testWithStreamOptionsReturnsNewInstanceAndPreservesOriginal, Http/Response/AbstractStreamResponseTest::testWithStreamOptionsRebuildsStreamCallback
func TestAbstractStreamResponseLoggingAndOptions(t *testing.T) {
	var logs []string
	sr := newTestStreamResp(t, []int{1, 2}, cakehttp.StreamOptions{
		FlushEvery:    5,
		HasFlushEvery: true,
		Logger:        func(msg string) { logs = append(logs, msg) },
	})
	sr.LogStreamError("boom", 7)
	if len(logs) != 1 || !strings.Contains(logs[0], "TestStreamFixture encoding failed at index 7: boom") {
		t.Fatalf("logs = %#v", logs)
	}
	if sr.StreamOptions().FlushEvery != 5 {
		t.Fatalf("FlushEvery = %d", sr.StreamOptions().FlushEvery)
	}

	sr2, err := sr.WithStreamOptions(cakehttp.StreamOptions{FlushEvery: 3, HasFlushEvery: true})
	if err != nil || sr2 == sr || sr.StreamOptions().FlushEvery != 5 || sr2.StreamOptions().FlushEvery != 3 {
		t.Fatalf("WithStreamOptions immutability failed: %v", err)
	}
	if got := sr2.BodyStream().String(); got != "1|2|" {
		t.Fatalf("rebuilt stream body = %q", got)
	}
}

func resetDebugOff(t *testing.T) {
	t.Helper()
	prev := core.AppConfig().Read("debug")
	_ = core.AppConfig().Write("debug", false)
	t.Cleanup(func() { _ = core.AppConfig().Write("debug", prev) })
}

// Ports: Http/Response/JsonStreamResponseTest::testFormatConstants, Http/Response/JsonStreamResponseTest::testContentTypeHeaders, Http/Response/JsonStreamResponseTest::testSimpleArrayStreaming, Http/Response/JsonStreamResponseTest::testEmptyIterable, Http/Response/JsonStreamResponseTest::testEmptyIterableWithRoot, Http/Response/JsonStreamResponseTest::testEmptyIterableNdjson
func TestJsonStreamResponseFormatsAndEmpty(t *testing.T) {
	resetDebugOff(t)

	if cakehttp.JsonStreamFormatJSON != "json" || cakehttp.JsonStreamFormatNDJSON != "ndjson" {
		t.Fatal("format constants mismatch")
	}

	rJSON, err := cakehttp.NewJsonStreamResponse([]any{map[string]any{"id": 1}, map[string]any{"id": 2}}, cakehttp.JsonStreamOptions{})
	if err != nil {
		t.Fatalf("NewJsonStreamResponse: %v", err)
	}
	if rJSON.GetHeaderLine("Content-Type") != "application/json; charset=UTF-8" {
		t.Fatalf("json Content-Type = %q", rJSON.GetHeaderLine("Content-Type"))
	}
	if got := rJSON.BodyStream().String(); got != `[{"id":1},{"id":2}]` {
		t.Fatalf("simple array = %q", got)
	}

	rEmpty, _ := cakehttp.NewJsonStreamResponse(nil, cakehttp.JsonStreamOptions{})
	if got := rEmpty.BodyStream().String(); got != "[]" {
		t.Fatalf("empty json = %q", got)
	}

	rEmptyRoot, _ := cakehttp.NewJsonStreamResponse(nil, cakehttp.JsonStreamOptions{Root: "items"})
	if got := rEmptyRoot.BodyStream().String(); got != `{"items":[]}` {
		t.Fatalf("empty root = %q", got)
	}

	rND, _ := cakehttp.NewJsonStreamResponse(nil, cakehttp.JsonStreamOptions{Format: cakehttp.JsonStreamFormatNDJSON})
	if rND.GetHeaderLine("Content-Type") != "application/x-ndjson; charset=UTF-8" || rND.BodyStream().String() != "" {
		t.Fatalf("empty ndjson failed: ct=%q body=%q", rND.GetHeaderLine("Content-Type"), rND.BodyStream().String())
	}
}

// Ports: Http/Response/JsonStreamResponseTest::testWithRootWrapper, Http/Response/JsonStreamResponseTest::testWithEnvelope, Http/Response/JsonStreamResponseTest::testNdjsonFormat, Http/Response/JsonStreamResponseTest::testTransformCallback, Http/Response/JsonStreamResponseTest::testGeneratorInput, Http/Response/JsonStreamResponseTest::testCustomJsonFlags
func TestJsonStreamResponseWrappersTransformAndGenerator(t *testing.T) {
	resetDebugOff(t)

	rRoot, _ := cakehttp.NewJsonStreamResponse([]any{map[string]any{"id": 1}}, cakehttp.JsonStreamOptions{Root: "articles"})
	if got := rRoot.BodyStream().String(); got != `{"articles":[{"id":1}]}` {
		t.Fatalf("root wrapper = %q", got)
	}

	rEnv, _ := cakehttp.NewJsonStreamResponse([]any{map[string]any{"id": 1}}, cakehttp.JsonStreamOptions{
		Envelope: map[string]any{"count": 1, "success": true},
		DataKey:  "items",
	})
	var parsed map[string]any
	if err := json.Unmarshal([]byte(rEnv.BodyStream().String()), &parsed); err != nil || parsed["success"] != true {
		t.Fatalf("envelope = %q err=%v", rEnv.BodyStream().String(), err)
	}
	if _, ok := parsed["items"]; !ok {
		t.Fatalf("envelope missing dataKey items: %#v", parsed)
	}

	rND, _ := cakehttp.NewJsonStreamResponse([]any{map[string]any{"id": 1}, map[string]any{"id": 2}}, cakehttp.JsonStreamOptions{
		Format: cakehttp.JsonStreamFormatNDJSON,
	})
	if got := rND.BodyStream().String(); got != "{\"id\":1}\n{\"id\":2}\n" {
		t.Fatalf("ndjson = %q", got)
	}

	rTrans, _ := cakehttp.NewJsonStreamResponse([]any{1, 2}, cakehttp.JsonStreamOptions{
		Transform: func(v any) any { return map[string]any{"doubled": v.(int) * 2} },
	})
	if got := rTrans.BodyStream().String(); got != `[{"doubled":2},{"doubled":4}]` {
		t.Fatalf("transform = %q", got)
	}

	gen := iter.Seq[any](func(yield func(any) bool) {
		for i := 1; i <= 3; i++ {
			if !yield(map[string]any{"n": i}) {
				return
			}
		}
	})
	rGen, _ := cakehttp.NewJsonStreamResponseSeq(gen, cakehttp.JsonStreamOptions{})
	if got := rGen.BodyStream().String(); got != `[{"n":1},{"n":2},{"n":3}]` {
		t.Fatalf("generator = %q", got)
	}

	rFlags, _ := cakehttp.NewJsonStreamResponse([]any{map[string]any{"html": "<b>hi</b>"}}, cakehttp.JsonStreamOptions{
		EscapeHTML: boolPtr(false),
	})
	if got := rFlags.BodyStream().String(); got != `[{"html":"<b>hi</b>"}]` {
		t.Fatalf("custom flags = %q", got)
	}
}

// Ports: Http/Response/JsonStreamResponseTest::testPrettyPrintInDebugMode, Http/Response/JsonStreamResponseTest::testNoPrettyPrintInProductionMode, Http/Response/JsonStreamResponseTest::testInvalidFormatThrowsException, Http/Response/JsonStreamResponseTest::testInvalidFlushEveryThrowsException, Http/Response/JsonStreamResponseTest::testFlushEveryOptionFlushesInBatches
func TestJsonStreamResponseDebugValidationAndBatching(t *testing.T) {
	resetDebugOff(t)

	rProd, _ := cakehttp.NewJsonStreamResponse([]any{map[string]any{"a": 1}}, cakehttp.JsonStreamOptions{})
	if strings.Contains(rProd.BodyStream().String(), "\n") {
		t.Fatalf("prod should not pretty print: %q", rProd.BodyStream().String())
	}

	_ = core.AppConfig().Write("debug", true)
	rDebug, _ := cakehttp.NewJsonStreamResponse([]any{map[string]any{"a": 1}}, cakehttp.JsonStreamOptions{})
	if !strings.Contains(rDebug.BodyStream().String(), "\n") {
		t.Fatalf("debug should pretty print: %q", rDebug.BodyStream().String())
	}
	_ = core.AppConfig().Write("debug", false)

	if _, err := cakehttp.NewJsonStreamResponse(nil, cakehttp.JsonStreamOptions{Format: "xml"}); !errors.Is(err, cakehttp.ErrInvalidStreamOption) {
		t.Fatalf("expected invalid format error, got %v", err)
	}
	if _, err := cakehttp.NewJsonStreamResponse(nil, cakehttp.JsonStreamOptions{FlushEvery: 0, HasFlushEvery: true}); !errors.Is(err, cakehttp.ErrInvalidStreamOption) {
		t.Fatalf("expected invalid flushEvery error, got %v", err)
	}

	flushes := 0
	rFlush, _ := cakehttp.NewJsonStreamResponse([]any{1, 2, 3, 4}, cakehttp.JsonStreamOptions{
		FlushEvery:    2,
		HasFlushEvery: true,
		OnFlush:       func() { flushes++ },
	})
	_ = rFlush.BodyStream().String()
	// 2 batch flushes (after items 2 and 4) + 1 final flush
	if flushes < 2 {
		t.Fatalf("expected >= 2 flushes, got %d", flushes)
	}
}

// Ports: Http/Response/JsonStreamResponseTest::testFirstItemValidationThrows, Http/Response/JsonStreamResponseTest::testFirstItemValidationDoesNotEmitPartialJson, Http/Response/JsonStreamResponseTest::testMidStreamErrorMarker, Http/Response/JsonStreamResponseTest::testNdjsonMidStreamError
func TestJsonStreamResponseErrors(t *testing.T) {
	resetDebugOff(t)

	badVal := make(chan int) // cannot be JSON marshaled
	rFirst, _ := cakehttp.NewJsonStreamResponse([]any{badVal, map[string]any{"ok": true}}, cakehttp.JsonStreamOptions{Root: "data"})
	var buf bytes.Buffer
	err := rFirst.StreamTo(&buf)
	if err == nil {
		t.Fatal("expected error for unmarshalable first item")
	}
	if buf.Len() != 0 {
		t.Fatalf("expected no partial JSON on first item error, got %q", buf.String())
	}

	// Mid-stream JSON error marker
	rMid, _ := cakehttp.NewJsonStreamResponse([]any{map[string]any{"id": 1}, badVal, map[string]any{"id": 3}}, cakehttp.JsonStreamOptions{})
	var midBuf bytes.Buffer
	if err := rMid.StreamTo(&midBuf); err != nil {
		t.Fatalf("mid-stream error should emit marker, got err=%v", err)
	}
	if !strings.Contains(midBuf.String(), `"__streamError"`) || !strings.Contains(midBuf.String(), `"index":1`) {
		t.Fatalf("mid-stream marker missing: %q", midBuf.String())
	}

	// Mid-stream NDJSON error marker
	rNDMid, _ := cakehttp.NewJsonStreamResponse([]any{map[string]any{"id": 1}, badVal}, cakehttp.JsonStreamOptions{
		Format: cakehttp.JsonStreamFormatNDJSON,
	})
	var ndBuf bytes.Buffer
	if err := rNDMid.StreamTo(&ndBuf); err != nil {
		t.Fatalf("ndjson mid-stream err=%v", err)
	}
	lines := strings.Split(strings.TrimSpace(ndBuf.String()), "\n")
	if len(lines) != 2 || lines[0] != `{"id":1}` || !strings.Contains(lines[1], `"__streamError"`) {
		t.Fatalf("ndjson mid-stream = %q", ndBuf.String())
	}
}

// Ports: Http/Response/JsonStreamResponseTest::testImmutability, Http/Response/JsonStreamResponseTest::testWithStreamOptionsRebuildsContentTypeForFormatChange, Http/Response/JsonStreamResponseTest::testWithStreamOptionsValidatesFormat, Http/Response/JsonStreamResponseTest::testCompleteIntegration
func TestJsonStreamResponseImmutabilityAndIntegration(t *testing.T) {
	resetDebugOff(t)

	orig, _ := cakehttp.NewJsonStreamResponse([]any{map[string]any{"id": 1}}, cakehttp.JsonStreamOptions{})
	nd, err := orig.WithStreamOptions(cakehttp.JsonStreamOptions{Format: cakehttp.JsonStreamFormatNDJSON})
	if err != nil || nd == orig {
		t.Fatalf("WithStreamOptions failed: %v", err)
	}
	if orig.GetHeaderLine("Content-Type") != "application/json; charset=UTF-8" ||
		nd.GetHeaderLine("Content-Type") != "application/x-ndjson; charset=UTF-8" {
		t.Fatalf("Content-Type rebuild failed: orig=%q nd=%q", orig.GetHeaderLine("Content-Type"), nd.GetHeaderLine("Content-Type"))
	}
	if _, err := orig.WithStreamOptions(cakehttp.JsonStreamOptions{Format: "invalid"}); !errors.Is(err, cakehttp.ErrInvalidStreamOption) {
		t.Fatalf("expected format validation error, got %v", err)
	}

	// Complete integration: envelope + transform + emitter
	integ, err := cakehttp.NewJsonStreamResponse([]any{1, 2}, cakehttp.JsonStreamOptions{
		Envelope:  map[string]any{"status": "ok"},
		DataKey:   "records",
		Transform: func(v any) any { return map[string]any{"id": v} },
	})
	if err != nil {
		t.Fatalf("integration setup: %v", err)
	}
	emitted := cakehttp.NewResponseEmitter().EmitCaptured(integ.Response)
	var decoded map[string]any
	if err := json.Unmarshal([]byte(emitted.Body), &decoded); err != nil || decoded["status"] != "ok" {
		t.Fatalf("integration emit = %q err=%v", emitted.Body, err)
	}
}

func TestStreamResponsesDisableWriteTimeout(t *testing.T) {
	sr := newTestStreamResp(t, []int{1}, cakehttp.StreamOptions{})
	if !sr.DisableWriteTimeout() {
		t.Fatal("StreamResponse should default DisableWriteTimeout to true")
	}
	srDisabled, err := sr.WithStreamOptions(cakehttp.StreamOptions{DisableWriteTimeout: boolPtr(false)})
	if err != nil {
		t.Fatalf("WithStreamOptions: %v", err)
	}
	if !sr.DisableWriteTimeout() || srDisabled.DisableWriteTimeout() {
		t.Fatal("StreamResponse WithStreamOptions did not update DisableWriteTimeout immutably")
	}

	js, err := cakehttp.NewJsonStreamResponse([]any{1}, cakehttp.JsonStreamOptions{})
	if err != nil {
		t.Fatalf("NewJsonStreamResponse: %v", err)
	}
	if !js.DisableWriteTimeout() {
		t.Fatal("JsonStreamResponse should default DisableWriteTimeout to true")
	}
	jsDisabled, err := js.WithStreamOptions(cakehttp.JsonStreamOptions{DisableWriteTimeout: boolPtr(false)})
	if err != nil {
		t.Fatalf("JsonStreamResponse.WithStreamOptions: %v", err)
	}
	if !js.DisableWriteTimeout() || jsDisabled.DisableWriteTimeout() {
		t.Fatal("JsonStreamResponse WithStreamOptions did not update DisableWriteTimeout immutably")
	}
}
