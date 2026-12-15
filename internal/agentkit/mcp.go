package agentkit

import (
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/mcptoolset"
)

// MCPToolset connects to a streamable HTTP MCP server, and the model sees only
// the tools named in allowed. The agent sends no credentials: the MCP server
// holds its own and acts with them.
//
// Each MCP request of a tool call carries the trace of that call. See
// inToolCall for the requests that are left out.
func MCPToolset(endpoint string, allowed []string) (tool.Toolset, error) {
	return mcptoolset.New(mcptoolset.Config{
		Transport: &mcp.StreamableClientTransport{
			Endpoint:   endpoint,
			HTTPClient: TracedHTTPClient(0, otelhttp.WithFilter(inToolCall)),
		},
		ToolFilter: tool.StringPredicate(allowed),
	})
}

// inToolCall says whether the MCP client sends r for a tool call, so that r
// gets a span and a traceparent header. The client sends its requests as POSTs,
// in the span of the tool call. It also sends the following, which belong to
// no tool call:
//   - A GET that it keeps open for the server's own messages, for as long as
//     the session lasts.
//   - A DELETE that closes the session.
//   - A POST for each answer to a request of the server (e.g., a ping). It
//     sends these in the context that the session was opened in, whose span
//     ended long before.
//
// So only a POST in a span that is still open counts.
func inToolCall(r *http.Request) bool {
	return r.Method == http.MethodPost && trace.SpanFromContext(r.Context()).IsRecording()
}
