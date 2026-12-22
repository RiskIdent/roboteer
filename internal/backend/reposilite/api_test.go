package reposilite

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
)

type recordedRequest struct {
	method, path, body string
}

// newTestHTTPAPI responds with the given statuses in order, then 200 with respBody.
func newTestHTTPAPI(t *testing.T, respBody string, statuses ...int) (*HTTPAPI, func() []recordedRequest) {
	t.Helper()
	os.Clearenv() // Prevent proxy settings from redirecting local test traffic.
	var (
		mu       sync.Mutex
		requests []recordedRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, recordedRequest{r.Method, r.URL.EscapedPath(), string(body)})
		if user, pass, _ := r.BasicAuth(); user != "admin" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"status":401,"message":"Invalid authorization credentials"}`)
			return
		}
		if len(statuses) > 0 {
			w.WriteHeader(statuses[0])
			statuses = statuses[1:]
			return
		}
		_, _ = io.WriteString(w, respBody)
	}))
	srv.Config.SetKeepAlivesEnabled(false) // idle connections would block synctest from advancing time
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return newHTTPAPI(u, "admin", "secret"), func() []recordedRequest {
		mu.Lock()
		defer mu.Unlock()
		return requests
	}
}

func TestAPIGetToken(t *testing.T) {
	c, requests := newTestHTTPAPI(t, `{"name":"foo/bar","description":"hello","routes":[]}`)
	got, err := c.GetToken(t.Context(), "foo/bar")
	if err != nil {
		t.Fatal(err)
	}
	if want := (TokenDetails{Name: "foo/bar", Description: "hello"}); got != want {
		t.Errorf("got %#v, want %#v", got, want)
	}
	if reqs := requests(); len(reqs) != 1 || reqs[0].method != http.MethodGet || reqs[0].path != "/api/tokens/foo%2Fbar" {
		t.Errorf("got requests %+v, want one GET /api/tokens/foo%%2Fbar", reqs)
	}
}

func TestAPIRetriesTransientErrors(t *testing.T) {
	c, requests := newTestHTTPAPI(t, "", http.StatusServiceUnavailable, http.StatusBadGateway)
	request := TokenCreateRequest{Type: "PERSISTENT", Secret: "s3cret", Routes: []route{{"/", []string{"r"}}}}
	synctest.Test(t, func(t *testing.T) {
		if err := c.PutToken(t.Context(), "foo", request); err != nil {
			t.Fatal(err)
		}
	})
	want, _ := json.Marshal(request)
	reqs := requests()
	if len(reqs) != 3 {
		t.Fatalf("got %d requests, want 3", len(reqs))
	}
	for _, req := range reqs {
		if req.method != http.MethodPut || req.path != "/api/tokens/foo" || req.body != string(want) {
			t.Errorf("got request %+v, want PUT /api/tokens/foo with %s", req, want)
		}
	}
}

func TestAPIDoesNotRetryClientErrors(t *testing.T) {
	c, requests := newTestHTTPAPI(t, "")
	c.password = "wrong"
	_, err := c.GetAuthMe(t.Context())
	if !APIErrorHasStatus(err, http.StatusUnauthorized) || !strings.Contains(err.Error(), "Invalid authorization credentials") {
		t.Errorf("got %v, want 401 with Reposilite's message", err)
	}
	if n := len(requests()); n != 1 {
		t.Errorf("got %d requests, want 1", n)
	}
}
