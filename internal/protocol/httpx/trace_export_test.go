package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/telemetry"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// The trace exporter needs the original error to strip query values and fragments.
func TestTraceExportCleansAnErrorThatQuotesAURL(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	next := strings.Replace(closed.URL, "://", "://t0k3n:pa55word@", 1) + "/next?k=query-s3cret#fragment-s3cret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, next, http.StatusFound)
	}))
	defer srv.Close()

	recorder := tracetest.NewSpanRecorder()
	inst, err := telemetry.New(telemetry.Config{ServiceName: "test"}, telemetry.WithSpanProcessor(recorder))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Shutdown(t.Context()) })
	client := NewClientWithOptions(WithTelemetry(inst))
	req := &restfile.Request{Method: http.MethodGet, URL: srv.URL}
	if _, err := client.Execute(
		t.Context(),
		req,
		vars.NewResolver(),
		Options{Trace: true, FollowRedirects: true},
	); err == nil {
		t.Fatal("want a refused connection")
	}

	var out strings.Builder
	for _, span := range recorder.Ended() {
		out.WriteString(span.Status().Description + "\n")
		for _, event := range span.Events() {
			for _, attr := range event.Attributes {
				out.WriteString(attr.Value.AsString() + "\n")
			}
		}
	}
	if !strings.Contains(out.String(), "/next?k=REDACTED") {
		t.Errorf("the export does not show where it failed:\n%s", out.String())
	}
	for _, secret := range []string{"t0k3n", "pa55word", "query-s3cret", "fragment-s3cret"} {
		if strings.Contains(out.String(), secret) {
			t.Errorf("the export has %q:\n%s", secret, out.String())
		}
	}
}
