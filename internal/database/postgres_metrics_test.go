package database

import (
	"strings"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func assertPostgresSpanAttribution(t *testing.T, span tracetest.SpanStub, want bool) {
	t.Helper()
	attrs := make(map[string]string)
	for _, attr := range span.Attributes {
		attrs[string(attr.Key)] = attr.Value.AsString()
	}
	for _, key := range []string{"prairie.db.site", "prairie.db.shape"} {
		value, present := attrs[key]
		if present != want || (want && value == "") {
			t.Errorf("span %s %s = %q (present=%t), want attributed=%t", span.Name, key, value, present, want)
		}
	}
	if want && attrs["prairie.db.site"] != "unknown" {
		t.Errorf("span %s site = %q, want unknown for database frames", span.Name, attrs["prairie.db.site"])
	}
	if want && (span.Name == "postgres.batch" || span.Name == "postgres.copy") {
		if shape := strings.TrimPrefix(span.Name, "postgres."); attrs["prairie.db.shape"] != shape {
			t.Errorf("span %s shape = %q, want %q", span.Name, attrs["prairie.db.shape"], shape)
		}
	}
}
