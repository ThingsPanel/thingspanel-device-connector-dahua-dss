package main

import (
	"context"
	"errors"
	"slices"
	"time"
)

// ErrProviderAuthorization is a normalized classification, not a guessed DSS
// error number. An authorized wire adapter must map its documented auth errors.
var ErrProviderAuthorization = errors.New("DSS provider authorization required")

type subscriptionOptions struct {
	RetryMin, RetryMax, StopTimeout, SendTimeout time.Duration
	MaxWorkers                                   int
}

func (o subscriptionOptions) normalized() (subscriptionOptions, error) {
	if o.RetryMin == 0 {
		o.RetryMin = time.Second
	}
	if o.RetryMax == 0 {
		o.RetryMax = time.Minute
	}
	if o.StopTimeout == 0 {
		o.StopTimeout = 10 * time.Second
	}
	if o.SendTimeout == 0 {
		o.SendTimeout = 5 * time.Second
	}
	if o.MaxWorkers == 0 {
		o.MaxWorkers = 8
	}
	if o.RetryMin < 0 || o.RetryMax < o.RetryMin || o.StopTimeout < 0 || o.SendTimeout < 0 || o.MaxWorkers < 1 {
		return o, errors.New("invalid subscription limits")
	}
	return o, nil
}

type alarmSender func(context.Context, Binding, Alarm, string) error
type subscriptionWorker struct {
	bindings []Binding
	cancel   context.CancelFunc
	done     chan struct{}
}

// RunSubscriptions is shared lifecycle logic only. It is deliberately not wired
// to main until an authorized Provider and a proven platform event sink exist.
// No wire-format, API endpoint, resumption cursor or license behavior is assumed.
func (c *Core) RunSubscriptions(ctx context.Context, d *Dedup, send alarmSender, options subscriptionOptions) error {
	o, e := options.normalized()
	if e != nil {
		return e
	}
	if d == nil || send == nil {
		return errors.New("dedup store and event sender required")
	}
	jobs := map[string]*subscriptionWorker{}
	stop := func(j *subscriptionWorker) error {
		j.cancel()
		timer := time.NewTimer(o.StopTimeout)
		defer timer.Stop()
		select {
		case <-j.done:
			return nil
		case <-timer.C:
			return errors.New("provider failed to stop within cancellation deadline")
		}
	}
	defer func() {
		for _, j := range jobs {
			j.cancel()
		}
	}()
	for {
		all, changed := c.subscriptionSnapshot()
		groups := map[string][]Binding{}
		for _, b := range all {
			groups[b.Config.AccessID] = append(groups[b.Config.AccessID], b)
		}
		if len(groups) > o.MaxWorkers {
			return errors.New("subscription access-point limit reached")
		}
		for id, j := range jobs {
			if !slices.Equal(j.bindings, groups[id]) {
				if e = stop(j); e != nil {
					return e
				}
				delete(jobs, id)
			}
		}
		if ctx.Err() != nil {
			for id, j := range jobs {
				if e = stop(j); e != nil {
					return e
				}
				delete(jobs, id)
			}
			return ctx.Err()
		}
		for id, bindings := range groups {
			if _, ok := jobs[id]; ok {
				continue
			}
			child, cancel := context.WithCancel(ctx)
			j := &subscriptionWorker{bindings: bindings, cancel: cancel, done: make(chan struct{})}
			jobs[id] = j
			go func(id string, j *subscriptionWorker) {
				defer close(j.done)
				c.retrySubscription(child, id, d, send, o)
			}(id, j)
		}
		select {
		case <-ctx.Done():
		case <-changed:
		}
	}
}
func (c *Core) retrySubscription(ctx context.Context, id string, d *Dedup, send alarmSender, o subscriptionOptions) {
	delay := o.RetryMin
	for {
		if ctx.Err() != nil {
			return
		}
		e := c.ConsumeAlarms(ctx, id, d, func(b Binding, a Alarm, k string) error {
			out, cancel := context.WithTimeout(ctx, o.SendTimeout)
			defer cancel()
			return send(out, b, a, k)
		})
		if ctx.Err() != nil || errors.Is(e, ErrUnbound) || errors.Is(e, ErrEvidenceMissing) || errors.Is(e, ErrProviderAuthorization) {
			return
		}
		// Even a clean upstream EOF is not a live subscription. Reconnect with a
		// bounded delay; continuity/cursor semantics remain the adapter's responsibility.
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if delay < o.RetryMax {
			if delay > o.RetryMax/2 {
				delay = o.RetryMax
			} else {
				delay *= 2
			}
		}
	}
}
