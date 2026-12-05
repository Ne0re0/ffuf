package engine

import (
	"testing"

	"github.com/ffuf/ffuf/v2/pkg/ffuf"
)

// urlJobContext builds a jobContext whose base request is a URL template ending in
// FUZZ, matching how a real URL-fuzzing job is queued.
func urlJobContext(url string, depth int) jobContext {
	return jobContext{basereq: ffuf.Request{Method: "GET", Url: url}, depth: depth}
}

// matchedResponse builds a response as the runner would produce it: a realized
// request whose Input records the word that matched at the FUZZ keyword.
func matchedResponse(url, matched string) ffuf.Response {
	return ffuf.Response{Request: &ffuf.Request{
		Url:   url,
		Input: map[string][]byte{"FUZZ": []byte(matched)},
	}}
}

func TestRecursionManager_GreedyQueuesWithinDepth(t *testing.T) {
	q := newJobQueue()
	rm := newRecursionManager(&ffuf.Config{Method: "GET", RecursionDepth: 2, RecursionSeparator: ffuf.RecursionSeparatorAuto}, q, NewNullOutput())
	ctx := urlJobContext("http://x/FUZZ", 0)
	resp := matchedResponse("http://x/admin", "admin")

	rm.handleGreedy(ctx, resp)

	if !q.hasNext() {
		t.Fatal("expected a recursion job to be queued")
	}
	job, _ := q.advance()
	if job.Url != "http://x/admin/FUZZ" {
		t.Errorf("queued url = %q, want http://x/admin/FUZZ", job.Url)
	}
	if job.depth != 1 {
		t.Errorf("queued depth = %d, want 1 (parent depth + 1)", job.depth)
	}
}

func TestRecursionManager_GreedyRespectsMaxDepth(t *testing.T) {
	q := newJobQueue()
	rm := newRecursionManager(&ffuf.Config{Method: "GET", RecursionDepth: 1, RecursionSeparator: ffuf.RecursionSeparatorAuto}, q, NewNullOutput())
	ctx := urlJobContext("http://x/FUZZ", 1)
	resp := matchedResponse("http://x/admin", "admin")

	// depth == RecursionDepth: at the limit, nothing more is queued.
	rm.handleGreedy(ctx, resp)

	if q.total() != 0 {
		t.Errorf("expected no queued job at max depth, got %d", q.total())
	}
}

// TestRecursionManager_GreedyData proves recursion descends on a FUZZ keyword that
// lives in the POST body (-d), not the URL. With the auto separator, a body FUZZ
// concatenates literally (no "/").
func TestRecursionManager_GreedyData(t *testing.T) {
	q := newJobQueue()
	rm := newRecursionManager(&ffuf.Config{Method: "POST", RecursionDepth: 0, RecursionSeparator: ffuf.RecursionSeparatorAuto}, q, NewNullOutput())
	ctx := jobContext{basereq: ffuf.Request{Method: "POST", Url: "http://x/api", Data: []byte("q=FUZZ")}, depth: 0}
	resp := ffuf.Response{Request: &ffuf.Request{
		Url:   "http://x/api",
		Data:  []byte("q=admin"),
		Input: map[string][]byte{"FUZZ": []byte("admin")},
	}}

	rm.handleGreedy(ctx, resp)

	if q.total() != 1 {
		t.Fatalf("body FUZZ should queue a recursion job, got %d", q.total())
	}
	job, _ := q.advance()
	if string(job.req.Data) != "q=adminFUZZ" {
		t.Errorf("queued body = %q, want q=adminFUZZ", string(job.req.Data))
	}
	if job.Url != "http://x/api" {
		t.Errorf("queued url = %q, want unchanged http://x/api", job.Url)
	}
}

// TestRecursionManager_ExplicitSeparator verifies -recursion-separator overrides the
// location-aware default, including for a body FUZZ.
func TestRecursionManager_ExplicitSeparator(t *testing.T) {
	q := newJobQueue()
	rm := newRecursionManager(&ffuf.Config{Method: "POST", RecursionDepth: 0, RecursionSeparator: "/"}, q, NewNullOutput())
	ctx := jobContext{basereq: ffuf.Request{Method: "POST", Url: "http://x/api", Data: []byte("q=FUZZ")}, depth: 0}
	resp := ffuf.Response{Request: &ffuf.Request{
		Url:   "http://x/api",
		Data:  []byte("q=admin"),
		Input: map[string][]byte{"FUZZ": []byte("admin")},
	}}

	rm.handleGreedy(ctx, resp)

	job, _ := q.advance()
	if string(job.req.Data) != "q=admin/FUZZ" {
		t.Errorf("queued body = %q, want q=admin/FUZZ", string(job.req.Data))
	}
}

func TestRecursionManager_DefaultSkipsNonDirectory(t *testing.T) {
	q := newJobQueue()
	rm := newRecursionManager(&ffuf.Config{Method: "GET", RecursionDepth: 0, RecursionSeparator: ffuf.RecursionSeparatorAuto}, q, NewNullOutput())

	// A 200 with no redirect is not a directory, so the default strategy queues
	// nothing.
	resp := ffuf.Response{
		Request:    &ffuf.Request{Url: "http://x/file", Input: map[string][]byte{"FUZZ": []byte("file")}},
		StatusCode: 200,
	}
	rm.handleDefault(urlJobContext("http://x/FUZZ", 0), resp)

	if q.total() != 0 {
		t.Errorf("non-directory response should not queue a job, got %d", q.total())
	}
}

func TestRecursionManager_DefaultQueuesDirectory(t *testing.T) {
	q := newJobQueue()
	rm := newRecursionManager(&ffuf.Config{Method: "GET", RecursionDepth: 0, RecursionSeparator: ffuf.RecursionSeparatorAuto}, q, NewNullOutput())

	// A 301 redirecting to url + "/" is a directory; the default strategy descends.
	resp := ffuf.Response{
		Request:    &ffuf.Request{Url: "http://x/dir", Input: map[string][]byte{"FUZZ": []byte("dir")}},
		StatusCode: 301,
		Headers:    map[string][]string{"Location": {"http://x/dir/"}},
	}
	rm.handleDefault(urlJobContext("http://x/FUZZ", 0), resp)

	if q.total() != 1 {
		t.Fatalf("directory response should queue a recursion job, got %d", q.total())
	}
	job, _ := q.advance()
	if job.Url != "http://x/dir/FUZZ" {
		t.Errorf("queued url = %q, want http://x/dir/FUZZ", job.Url)
	}
}
