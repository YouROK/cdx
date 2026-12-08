package plugin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fetchRouteResult is what the test plugins return from their fetch routes.
type fetchRouteResult struct {
	Status int      `json:"status"`
	Body   string   `json:"body"`
	Lines  []string `json:"lines"`
}

func callFetchRoute(t *testing.T, env *asyncEnv, path string) fetchRouteResult {
	t.Helper()
	w := httptest.NewRecorder()
	env.router.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("route %s returned %d: %s", path, w.Code, w.Body.String())
	}
	var out fetchRouteResult
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode route %s: %v", path, err)
	}
	return out
}

func TestFetchReturnsBodyWithoutCallback(t *testing.T) {
	const payload = `{"data":[{"id":"one"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	env := newAsyncEnv(t, "fetch-body", fmt.Sprintf(`
		function setup(cdx) {
			cdx.http.get("/api/test/fetch", async function(ctx) {
				var res = await cdx.sys.fetch(%q, { method: "GET", timeout_ms: 5000 });
				ctx.json(200, { status: res.status, body: res.body });
			});
		}
	`, srv.URL))

	res := callFetchRoute(t, env, "/api/test/fetch")
	if res.Status != http.StatusOK {
		t.Fatalf("fetch status = %d, want 200", res.Status)
	}
	if res.Body != payload {
		t.Fatalf("fetch body = %q, want %q", res.Body, payload)
	}
}

func TestFetchStreamsLinesOnlyWithCallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("data: one\n\ndata: two\n\n"))
	}))
	defer srv.Close()

	env := newAsyncEnv(t, "fetch-stream", fmt.Sprintf(`
		function setup(cdx) {
			cdx.http.get("/api/test/stream", async function(ctx) {
				var lines = [];
				var res = await cdx.sys.fetch(%q, { method: "GET", timeout_ms: 5000 }, function(line) {
					if (line !== "") lines.push(line);
				});
				ctx.json(200, { status: res.status, body: res.body, lines: lines });
			});
		}
	`, srv.URL))

	res := callFetchRoute(t, env, "/api/test/stream")
	if res.Status != http.StatusOK {
		t.Fatalf("fetch status = %d, want 200", res.Status)
	}
	if got := strings.Join(res.Lines, "|"); got != "data: one|data: two" {
		t.Fatalf("streamed lines = %q, want the streamed body", got)
	}
	if res.Body != "" {
		t.Fatalf("streamed body = %q, want it empty", res.Body)
	}
}
