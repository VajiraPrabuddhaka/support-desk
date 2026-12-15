package agentkit

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func TestNewLoggerAddsTheTrace(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{0x0a, 0xf7, 0x65, 0x19, 0x16, 0xcd, 0x43, 0xdd, 0x84, 0x48, 0xeb, 0x21, 0x1c, 0x80, 0x31, 0x9c},
		SpanID:     trace.SpanID{0xb7, 0xad, 0x6b, 0x71, 0x69, 0x20, 0x33, 0x31},
		TraceFlags: trace.FlagsSampled,
	})
	ctx := trace.ContextWithSpanContext(context.Background(), sc)

	logger.InfoContext(ctx, "in a span", "tool", "issue_read")
	logger.With("agent", "support-triage").InfoContext(ctx, "in a span, with attributes")
	logger.Info("outside a span")

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3:\n%s", len(lines), buf.String())
	}
	var records []map[string]any
	for _, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("not a JSON line: %q: %v", line, err)
		}
		records = append(records, rec)
	}

	for _, rec := range records[:2] {
		if rec["trace_id"] != "0af7651916cd43dd8448eb211c80319c" || rec["span_id"] != "b7ad6b7169203331" {
			t.Errorf("a line in a span lacks its IDs: %v", rec)
		}
	}
	if records[0]["tool"] != "issue_read" || records[1]["agent"] != "support-triage" {
		t.Errorf("attributes are lost: %v", records[:2])
	}
	if _, ok := records[2]["trace_id"]; ok {
		t.Errorf("a line outside a span has a trace_id: %v", records[2])
	}
}
