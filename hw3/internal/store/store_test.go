package store

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
)

func TestStorePublishesImmutableArtifacts(t *testing.T) {
	t.Parallel()
	handler, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "/artifacts/" + protocol.NewSubmissionID().String()
	request := func(method, payload string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(method, endpoint, strings.NewReader(payload)))
		return response
	}
	if got := request(http.MethodGet, "").Code; got != http.StatusNotFound {
		t.Fatalf("missing artifact returned %d", got)
	}

	codes := make(chan int, 2)
	var writes sync.WaitGroup
	for _, payload := range []string{"first", "second"} {
		writes.Go(func() { codes <- request(http.MethodPut, payload).Code })
	}
	writes.Wait()
	close(codes)
	counters := map[int]int{}
	for code := range codes {
		counters[code]++
	}
	if counters[http.StatusCreated] != 1 || counters[http.StatusConflict] != 1 {
		t.Fatalf("concurrent creates returned %v", counters)
	}
	stored := request(http.MethodGet, "")
	if stored.Code != http.StatusOK || stored.Body.String() != "first" && stored.Body.String() != "second" {
		t.Fatalf("unexpected stored artifact: %d %q", stored.Code, stored.Body.String())
	}
	if got := request(http.MethodPut, stored.Body.String()).Code; got != http.StatusNoContent {
		t.Fatalf("identical replay returned %d", got)
	}
}

func TestStoreRejectsInvalidIDAndTooLargeArtifact(t *testing.T) {
	t.Parallel()
	handler, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	invalid := httptest.NewRecorder()
	handler.ServeHTTP(invalid, httptest.NewRequest(http.MethodPut, "/artifacts/%2e%2e%2ffile", strings.NewReader("value")))
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid ID returned %d", invalid.Code)
	}
	large := httptest.NewRecorder()
	handler.ServeHTTP(large, httptest.NewRequest(http.MethodPut, "/artifacts/"+protocol.NewSubmissionID().String(),
		strings.NewReader(strings.Repeat("x", protocol.MaxArtifactBytes+1))))
	if large.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload returned %d", large.Code)
	}
}
