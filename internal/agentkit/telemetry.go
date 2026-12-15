package agentkit

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/adk/v2/telemetry"
)

// telemetryFlushTimeout bounds how long the shutdown of the telemetry waits to
// send the spans that are left.
const telemetryFlushTimeout = 5 * time.Second

// SetupTelemetry sends traces over OTLP when the environment names an
// endpoint: OTEL_EXPORTER_OTLP_TRACES_ENDPOINT or OTEL_EXPORTER_OTLP_ENDPOINT.
// On OpenChoreo the type sets the first one in an environment with an
// observability plane, along with OTEL_SERVICE_NAME, OTEL_RESOURCE_ATTRIBUTES
// and whether spans record prompts and replies
// (OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT).
//
// It makes ADK's tracer provider the global one, so the spans of ADK
// (invoke_agent, generate_content, execute_tool) and of otelhttp are sent. It
// also sets the W3C trace context and baggage propagator, so a call carries its
// trace to the service it calls, and a call that comes in continues the
// caller's trace.
//
// Without an endpoint, as in Docker Compose, it does nothing. The function it
// returns sends the spans that are left, waiting at most 5 seconds. Defer it.
func SetupTelemetry(ctx context.Context) (func(), error) {
	endpoint := Env("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", Env("OTEL_EXPORTER_OTLP_ENDPOINT", ""))
	if endpoint == "" {
		return func() {}, nil
	}
	providers, err := telemetry.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("set up telemetry: %w", err)
	}
	providers.SetGlobalOtelProviders()
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{}))
	slog.Info("sending traces", "endpoint", endpoint)

	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), telemetryFlushTimeout)
		defer cancel()
		if err := providers.Shutdown(ctx); err != nil {
			slog.Warn("could not send the last spans", "error", err)
		}
	}, nil
}

// TracedHTTPClient returns an HTTP client that records each request as a span
// and sends the trace of the request's context in a traceparent header, so the
// service called continues the trace. A request whose context has no span
// starts a trace of its own, so use it for calls made inside a trace. A
// timeout of 0 means none.
func TracedHTTPClient(timeout time.Duration, opts ...otelhttp.Option) *http.Client {
	return &http.Client{
		Transport: otelhttp.NewTransport(http.DefaultTransport, opts...),
		Timeout:   timeout,
	}
}
