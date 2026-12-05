package engine

import (
	"fmt"
	"strings"

	"github.com/ffuf/ffuf/v2/pkg/ffuf"
)

// recursionManager owns the recursion policy: deciding whether a matched response
// should spawn a deeper queue job and enqueuing it. It was lifted out of Job so the
// greedy/default recursion logic lives in one place and is testable without a full
// engine. It holds only what it needs: the config (for the depth limit and to build
// recursion requests), the queue to push onto, and the output for its messages.
type recursionManager struct {
	config *ffuf.Config
	queue  *jobQueue
	output ffuf.OutputProvider
}

func newRecursionManager(conf *ffuf.Config, queue *jobQueue, output ffuf.OutputProvider) *recursionManager {
	return &recursionManager{config: conf, queue: queue, output: output}
}

// greedyOn reports whether a match should trigger greedy (match-based) recursion.
// A body or header FUZZ has no directory concept, so it always recurses on matches;
// a URL FUZZ does so only when the greedy strategy is explicitly selected.
func (r *recursionManager) greedyOn(ctx jobContext) bool {
	if !strings.Contains(ctx.basereq.Url, "FUZZ") {
		return true
	}
	return r.config.RecursionStrategy == "greedy"
}

// defaultOn reports whether directory-based (redirect) recursion applies. This is a
// URL-only concept, so it fires only for a URL FUZZ under the default strategy.
func (r *recursionManager) defaultOn(ctx jobContext) bool {
	return strings.Contains(ctx.basereq.Url, "FUZZ") && r.config.RecursionStrategy == "default"
}

// handleGreedy queues a recursion job for a matched response (greedy strategy: a
// match is enough), if the recursion depth allows. The match has been determined
// by the caller. The FUZZ keyword may live anywhere in the request (URL, body,
// header); the descent repositions it after the value that just matched.
func (r *recursionManager) handleGreedy(ctx jobContext, resp ffuf.Response) {
	if r.config.RecursionDepth != 0 && ctx.depth >= r.config.RecursionDepth {
		r.output.Warning(fmt.Sprintf("Maximum recursion depth reached. Ignoring: %s", recursionLabel(resp.Request)))
		return
	}
	r.queueDescended(ctx, resp)
}

// handleDefault queues a recursion job when a matched response is a directory
// (default strategy: the response redirects to its own path with a trailing
// slash), if the recursion depth allows. Directory detection is inherently
// URL-based, so this strategy only descends on URL FUZZ locations.
func (r *recursionManager) handleDefault(ctx jobContext, resp ffuf.Response) {
	if (resp.Request.Url + "/") != resp.GetRedirectLocation(true) {
		// Not a directory, return early
		return
	}
	if r.config.RecursionDepth != 0 && ctx.depth >= r.config.RecursionDepth {
		r.output.Warning(fmt.Sprintf("Directory found, but recursion depth exceeded. Ignoring: %s", resp.GetRedirectLocation(true)))
		return
	}
	r.queueDescended(ctx, resp)
}

// queueDescended builds and enqueues the base request for the next recursion depth
// from the current job's template (ctx.basereq) and the value that just matched.
func (r *recursionManager) queueDescended(ctx jobContext, resp ffuf.Response) {
	matched, ok := resp.Request.Input["FUZZ"]
	if !ok {
		// No FUZZ input recorded for this response, nothing to descend on.
		return
	}
	sep := r.separatorFor(ctx.basereq)
	newReq := ffuf.DeriveRecursionRequest(ctx.basereq, string(matched), sep)
	newJob := QueueJob{Url: newReq.Url, depth: ctx.depth + 1, req: newReq}
	r.queue.push(newJob)
	r.output.Info(fmt.Sprintf("Adding a new job to the queue: %s", recursionLabel(&newReq)))
}

// separatorFor resolves the string inserted between the matched value and the new
// FUZZ keyword. The RecursionSeparatorAuto sentinel means "pick by location": "/"
// when FUZZ is in the URL (classic directory recursion) and "" otherwise. An
// explicit -recursion-separator (including an empty string) is used verbatim.
func (r *recursionManager) separatorFor(basereq ffuf.Request) string {
	if r.config.RecursionSeparator != ffuf.RecursionSeparatorAuto {
		return r.config.RecursionSeparator
	}
	if strings.Contains(basereq.Url, "FUZZ") {
		return "/"
	}
	return ""
}

// recursionLabel returns a short human-readable descriptor of where the next round
// will fuzz, so the queue message is meaningful whether FUZZ is in the URL, the
// body or a header.
func recursionLabel(req *ffuf.Request) string {
	if strings.Contains(req.Url, "FUZZ") {
		return req.Url
	}
	if strings.Contains(string(req.Data), "FUZZ") {
		return fmt.Sprintf("%s [data: %s]", req.Url, string(req.Data))
	}
	for k, v := range req.Headers {
		if strings.Contains(k, "FUZZ") || strings.Contains(v, "FUZZ") {
			return fmt.Sprintf("%s [header: %s: %s]", req.Url, k, v)
		}
	}
	return req.Url
}
