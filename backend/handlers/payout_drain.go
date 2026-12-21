package handlers

import (
	"context"
	"errors"
	"sync"
)

// Stopping without cutting a payout off.
//
// Every deploy stops the old process, and a payout can take minutes: its turn in
// the faucet queue, the operation, the transfer landing. A process that exits
// part way leaves the money possibly out and nothing to say so. The confirmation
// sweep works that out from the chain later, but until it does somebody's code
// reads as spent and their reward as missing.
//
// So payout work is counted while it runs, and shutdown waits for the count to
// reach zero. Once it starts waiting no new payout work begins here; whatever
// was still to do is picked up by the process taking over.

// ErrPayoutsStopping is payout work declined because this process is shutting
// down. Nothing was recorded or sent.
var ErrPayoutsStopping = errors.New("the server is restarting; this payout was not started")

type payoutWork struct {
	mu       sync.Mutex
	active   int
	stopping bool
	idle     chan struct{}
}

type payoutWorkKey struct{}

// begin counts a piece of payout work. ok is false once the process is stopping.
//
// Work started inside work already counted is always let through: refusing the
// payout in the middle of settling a workflow would record it as a failure.
func (p *PayoutService) begin(ctx context.Context) (workCtx context.Context, end func(), ok bool) {
	if ctx.Value(payoutWorkKey{}) != nil {
		return ctx, func() {}, true
	}
	w := &p.work
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopping {
		return ctx, func() {}, false
	}
	w.active++
	return context.WithValue(ctx, payoutWorkKey{}, true), func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.active--
		if w.active == 0 && w.idle != nil {
			close(w.idle)
			w.idle = nil
		}
	}, true
}

// stopping reports whether the process is shutting down, for loops that should
// finish the payout they are on and leave the rest.
func (p *PayoutService) stopping() bool {
	p.work.mu.Lock()
	defer p.work.mu.Unlock()
	return p.work.stopping
}

// Drain stops new payout work and waits for what is running. Call it once
// requests have stopped arriving. The error is ctx's, when work was still
// running at the end of it.
func (p *PayoutService) Drain(ctx context.Context) error {
	w := &p.work
	w.mu.Lock()
	w.stopping = true
	if w.active == 0 {
		w.mu.Unlock()
		return nil
	}
	if w.idle == nil {
		w.idle = make(chan struct{})
	}
	idle := w.idle
	w.mu.Unlock()

	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
