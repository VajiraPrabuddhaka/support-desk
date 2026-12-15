package agentkit

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

// TestTelemetry is one test, as SetupTelemetry sets the global tracer provider
// and propagator, which cannot be unset.
func TestTelemetry(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")

	stop, err := SetupTelemetry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if _, span := otel.Tracer("test").Start(t.Context(), "off"); span.IsRecording() {
		t.Fatal("a span records without an OTLP endpoint")
	}

	// The collector notes each export it gets.
	var mu sync.Mutex
	var exports []string
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		exports = append(exports, r.Method+" "+r.URL.Path)
		mu.Unlock()
	}))
	defer collector.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", collector.URL+"/v1/traces")

	stop, err = SetupTelemetry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, caller := otel.Tracer("test").Start(t.Context(), "caller")
	if !caller.IsRecording() {
		t.Fatal("a span does not record with an OTLP endpoint")
	}

	// The agent notes the span that each request reaches it in.
	seen := map[string]trace.SpanContext{}
	mux := http.NewServeMux()
	for _, path := range []string{InvokePath, "/healthz"} {
		mux.HandleFunc(path, func(_ http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen[path] = trace.SpanContextFromContext(r.Context())
			mu.Unlock()
		})
	}
	agent := httptest.NewServer(traceA2ACalls(mux))
	defer agent.Close()

	client := TracedHTTPClient(10 * time.Second)
	for _, path := range []string{InvokePath, "/healthz"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, agent.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	caller.End()

	mu.Lock()
	call, health := seen[InvokePath], seen["/healthz"]
	mu.Unlock()
	if !call.IsValid() || call.TraceID() != caller.SpanContext().TraceID() || call.SpanID() == caller.SpanContext().SpanID() {
		t.Errorf("an A2A call does not continue the caller's trace %s in a span of its own: got %s/%s",
			caller.SpanContext().TraceID(), call.TraceID(), call.SpanID())
	}
	if health.IsValid() {
		t.Errorf("a health check got a span: %s/%s", health.TraceID(), health.SpanID())
	}

	// The MCP client traces the POSTs of a tool call, and nothing else.
	toolCtx, toolCall := otel.Tracer("test").Start(t.Context(), "execute_tool")
	post := httptest.NewRequestWithContext(toolCtx, http.MethodPost, "/mcp", nil)
	if !inToolCall(post) {
		t.Error("the POST of a tool call is not traced")
	}
	if inToolCall(httptest.NewRequestWithContext(toolCtx, http.MethodGet, "/mcp", nil)) {
		t.Error("the GET for the server's messages is traced")
	}
	toolCall.End()
	if inToolCall(post) {
		t.Error("a POST in a span that has ended is traced")
	}
	if inToolCall(httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", nil)) {
		t.Error("a POST outside a span is traced")
	}

	stop()
	mu.Lock()
	defer mu.Unlock()
	if len(exports) == 0 {
		t.Fatal("no spans reached the collector")
	}
	for _, e := range exports {
		if e != "POST /v1/traces" {
			t.Errorf("the collector got %q, want traces only", e)
		}
	}
}
