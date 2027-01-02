package engine

import (
	"context"
	"fmt"
	"runtime/debug"

	"github.com/gowove/wove/contract"
)

// job is one loader of a request, with where it ranks: level 0 is the layout,
// level 1 the page, and index is its place in the declared order.
type job struct {
	loader contract.Loader
	level  int
	index  int
}

// outcome is a finished loader.
type outcome struct {
	job      int // index into the jobs
	data     any
	err      error
	panicked bool
	panicMsg string
}

// stopKind orders stops within a level (decision 0021).
type stopKind int

const (
	explicitStop stopKind = iota // an error page or a redirect
	requiredFailure
)

// rank is where a stop ranks: lower wins. A panic always wins.
type rank struct {
	panicked bool
	level    int
	kind     stopKind
	index    int
}

func (a rank) beats(b rank) bool {
	if a.panicked != b.panicked {
		return a.panicked
	}
	if a.level != b.level {
		return a.level < b.level
	}
	if a.kind != b.kind {
		return a.kind < b.kind
	}
	return a.index < b.index
}

// stopRank returns where an outcome ranks as a stop, or false if it isn't one.
func stopRank(j job, o outcome) (rank, bool) {
	switch {
	case o.panicked:
		return rank{panicked: true}, true
	case o.err == nil:
		return rank{}, false
	}
	// A deferred loader can't stop the page: its stop counts as an ordinary
	// error (decision 0014).
	if _, ok := contract.AsStop(o.err); ok && !j.loader.IsDeferred() {
		return rank{level: j.level, kind: explicitStop, index: j.index}, true
	}
	if j.loader.IsRequired() {
		return rank{level: j.level, kind: requiredFailure, index: j.index}, true
	}
	return rank{}, false
}

// bestPossible is the best a loader that hasn't finished could still do,
// leaving panics out: panics are bugs, and missing one in a cancelled loader is
// accepted (decision 0021).
func bestPossible(j job) rank {
	return rank{level: j.level, kind: explicitStop, index: j.index}
}

// runLoaders runs every loader of a request in parallel and applies the
// contract's stop ranking. It waits only as long as an unfinished loader could
// still change which stop wins, and cancels every loader whose result no longer
// matters. It returns the winning stop, if any, and otherwise every outcome.
func runLoaders(ctx context.Context, jobs []job, in contract.Input) (stop *outcome, outcomes []outcome) {
	if len(jobs) == 0 {
		return nil, nil
	}
	results := make(chan outcome, len(jobs)) // buffered: cancelled loaders never block
	cancels := make([]context.CancelFunc, len(jobs))
	for i, j := range jobs {
		jobCtx, cancel := context.WithCancel(ctx)
		cancels[i] = cancel
		go func() {
			o := outcome{job: i}
			defer func() {
				if v := recover(); v != nil {
					o.panicked = true
					o.panicMsg = fmt.Sprintf("panic in loader %q: %v\n%s", j.loader.LoaderName(), v, debug.Stack())
				}
				results <- o
			}()
			o.data, o.err = j.loader.Run(jobCtx, in)
		}()
	}
	cancelAll := func() {
		for _, c := range cancels {
			c()
		}
	}

	done := make([]bool, len(jobs))
	outcomes = make([]outcome, len(jobs))
	var best *outcome
	var bestRank rank
	remaining := len(jobs)
	for remaining > 0 {
		o := <-results
		if done[o.job] {
			continue
		}
		done[o.job] = true
		outcomes[o.job] = o
		remaining--
		if r, ok := stopRank(jobs[o.job], o); ok && (best == nil || r.beats(bestRank)) {
			best, bestRank = &o, r
		}
		if best == nil {
			continue
		}
		if bestRank.panicked {
			cancelAll()
			return best, nil
		}
		// Cancel every loader that can no longer beat the best stop; stop
		// waiting once none can.
		waiting := false
		for i, j := range jobs {
			if done[i] {
				continue
			}
			if bestPossible(j).beats(bestRank) {
				waiting = true
			} else {
				cancels[i]()
			}
		}
		if !waiting {
			cancelAll()
			return best, nil
		}
	}
	cancelAll()
	return best, outcomes
}
