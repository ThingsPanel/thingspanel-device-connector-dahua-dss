package main

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"
)

type lifecycleCall struct {
	accessID string
	channels []string
	started  time.Time
}

type lifecycleProvider struct {
	mu       sync.Mutex
	calls    []lifecycleCall
	stops    int
	behavior func(int) error
	entered  chan lifecycleCall
	stopped  chan struct{}
}

func newLifecycleProvider(behavior func(int) error) *lifecycleProvider {
	return &lifecycleProvider{behavior: behavior, entered: make(chan lifecycleCall, 100), stopped: make(chan struct{}, 100)}
}
func (p *lifecycleProvider) Inventory(context.Context) (Inventory, error)     { return Inventory{}, nil }
func (p *lifecycleProvider) Preview(context.Context, string) (Preview, error) { return Preview{}, nil }
func (p *lifecycleProvider) Subscribe(ctx context.Context, ids []string, _ func(Alarm) error) error {
	sort.Strings(ids)
	p.mu.Lock()
	n := len(p.calls)
	call := lifecycleCall{channels: append([]string(nil), ids...), started: time.Now()}
	p.calls = append(p.calls, call)
	p.mu.Unlock()
	p.entered <- call
	var err error
	if p.behavior != nil {
		err = p.behavior(n)
	}
	if err == nil {
		<-ctx.Done()
		err = ctx.Err()
	}
	select {
	case p.stopped <- struct{}{}:
	default:
	}
	p.mu.Lock()
	p.stops++
	p.mu.Unlock()
	return err
}
func (p *lifecycleProvider) snapshot() ([]lifecycleCall, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	calls := append([]lifecycleCall(nil), p.calls...)
	for i := range calls {
		calls[i].channels = append([]string(nil), calls[i].channels...)
	}
	return calls, p.stops
}

func lifecycleConfig(access string) Config {
	return Config{BaseURL: "https://dss.invalid", Product: "DSS", Version: "fixture", AccessID: access, Profile: ossProfile, Username: "lab", Password: "secret"}
}
func lifecycleBinding(device, channel, access string) Binding {
	return Binding{DeviceID: device, ChannelID: channel, Config: lifecycleConfig(access)}
}
func lifecycleCore(providers map[string]*lifecycleProvider) *Core {
	return newCore(func(c Config) (Provider, error) {
		p := providers[c.AccessID]
		if p == nil {
			return nil, errors.New("unexpected access point")
		}
		return p, nil
	})
}
func lifecycleDedup(t *testing.T) *Dedup {
	t.Helper()
	d, err := openDedup(t.TempDir(), time.Hour, 100)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}
func lifecycleWaitCall(t *testing.T, p *lifecycleProvider) lifecycleCall {
	t.Helper()
	select {
	case c := <-p.entered:
		return c
	case <-time.After(time.Second):
		t.Fatal("subscription did not start")
		return lifecycleCall{}
	}
}
func lifecycleWaitStop(t *testing.T, p *lifecycleProvider) {
	t.Helper()
	select {
	case <-p.stopped:
	case <-time.After(time.Second):
		t.Fatal("subscription did not stop after cancellation")
	}
}
func lifecycleWaitCount(t *testing.T, p *lifecycleProvider, n int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		calls, _ := p.snapshot()
		if len(calls) == n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	calls, _ := p.snapshot()
	t.Fatalf("subscription count = %d, want %d", len(calls), n)
}
func lifecycleRun(t *testing.T, c *Core, d *Dedup, opts subscriptionOptions) (context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- c.RunSubscriptions(ctx, d, func(context.Context, Binding, Alarm, string) error { return nil }, opts)
	}()
	return cancel, done
}

func TestLifecycleStartsAndKeepsIdenticalSnapshot(t *testing.T) {
	p := newLifecycleProvider(nil)
	c := lifecycleCore(map[string]*lifecycleProvider{"ap-a": p})
	b := lifecycleBinding("device-a", "channel-a", "ap-a")
	if err := c.Replace([]Binding{b}); err != nil {
		t.Fatal(err)
	}
	cancel, done := lifecycleRun(t, c, lifecycleDedup(t), subscriptionOptions{RetryMin: time.Hour, RetryMax: time.Hour})
	first := lifecycleWaitCall(t, p)
	if !reflect.DeepEqual(first.channels, []string{"channel-a"}) {
		t.Fatalf("channels = %#v", first.channels)
	}
	if err := c.Replace([]Binding{b}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	calls, _ := p.snapshot()
	if len(calls) != 1 {
		t.Fatalf("identical snapshot started %d subscriptions", len(calls))
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunSubscriptions error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("supervisor did not exit")
	}
	lifecycleWaitStop(t, p)
}

func TestLifecycleBindingUpdateAndUnbindPreserveOtherScope(t *testing.T) {
	pa := newLifecycleProvider(nil)
	pb := newLifecycleProvider(nil)
	pc := newLifecycleProvider(nil)
	c := lifecycleCore(map[string]*lifecycleProvider{"ap-a": pa, "ap-b": pb, "ap-c": pc})
	a := lifecycleBinding("device-a", "channel-a1", "ap-a")
	b := lifecycleBinding("device-b", "channel-b1", "ap-b")
	if err := c.Replace([]Binding{a, b}); err != nil {
		t.Fatal(err)
	}
	cancel, done := lifecycleRun(t, c, lifecycleDedup(t), subscriptionOptions{RetryMin: time.Hour, RetryMax: time.Hour, MaxWorkers: 2})
	lifecycleWaitCall(t, pa)
	lifecycleWaitCall(t, pb)
	// Change channel and scope for A. B must remain subscribed without a restart.
	a2 := lifecycleBinding("device-a", "channel-a2", "ap-c")
	if err := c.Replace([]Binding{a2, b}); err != nil {
		t.Fatal(err)
	}
	lifecycleWaitStop(t, pa)
	newCall := lifecycleWaitCall(t, pc)
	if !reflect.DeepEqual(newCall.channels, []string{"channel-a2"}) {
		t.Fatalf("updated scope channels = %#v", newCall.channels)
	}
	time.Sleep(25 * time.Millisecond)
	callsB, _ := pb.snapshot()
	if len(callsB) != 1 {
		t.Fatalf("unchanged access point restarted %d times", len(callsB))
	}
	// Unbind A. Only its provider should stop.
	if err := c.Replace([]Binding{b}); err != nil {
		t.Fatal(err)
	}
	lifecycleWaitStop(t, pc)
	time.Sleep(25 * time.Millisecond)
	callsB, _ = pb.snapshot()
	if len(callsB) != 1 {
		t.Fatalf("unbinding another scope disturbed B: %d starts", len(callsB))
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("supervisor did not exit")
	}
	lifecycleWaitStop(t, pb)
}

func TestLifecycleTransientFailureReconnectsWithBoundedDelay(t *testing.T) {
	p := newLifecycleProvider(func(n int) error {
		if n == 0 {
			return errors.New("transient")
		}
		return nil
	})
	c := lifecycleCore(map[string]*lifecycleProvider{"ap-a": p})
	if err := c.Replace([]Binding{lifecycleBinding("device-a", "channel-a", "ap-a")}); err != nil {
		t.Fatal(err)
	}
	cancel, done := lifecycleRun(t, c, lifecycleDedup(t), subscriptionOptions{RetryMin: 10 * time.Millisecond, RetryMax: 20 * time.Millisecond})
	one := lifecycleWaitCall(t, p)
	two := lifecycleWaitCall(t, p)
	gap := two.started.Sub(one.started)
	if gap < 8*time.Millisecond || gap > 500*time.Millisecond {
		t.Fatalf("reconnect gap outside configured bound: %s", gap)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("supervisor did not exit")
	}
}

func TestLifecycleAuthorizationFailureWaitsForConfigurationChange(t *testing.T) {
	p := newLifecycleProvider(func(int) error { return ErrProviderAuthorization })
	c := lifecycleCore(map[string]*lifecycleProvider{"ap-a": p})
	b := lifecycleBinding("device-a", "channel-a", "ap-a")
	if err := c.Replace([]Binding{b}); err != nil {
		t.Fatal(err)
	}
	cancel, done := lifecycleRun(t, c, lifecycleDedup(t), subscriptionOptions{RetryMin: 5 * time.Millisecond, RetryMax: 10 * time.Millisecond})
	lifecycleWaitCall(t, p)
	// Provider returns immediately for an auth failure. Repeated identical data
	// is deliberately a no-op and must not start another attempt.
	time.Sleep(25 * time.Millisecond)
	if err := c.Replace([]Binding{b}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	calls, _ := p.snapshot()
	if len(calls) != 1 {
		t.Fatalf("authorization failure retried without config change: %d", len(calls))
	}
	b.Config.Password = "rotated-secret"
	if err := c.Replace([]Binding{b}); err != nil {
		t.Fatal(err)
	}
	lifecycleWaitCount(t, p, 2)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("supervisor did not exit")
	}
}

func TestLifecycleContextExitAndWorkerLimit(t *testing.T) {
	p := newLifecycleProvider(nil)
	c := lifecycleCore(map[string]*lifecycleProvider{"ap-a": p})
	if err := c.Replace([]Binding{lifecycleBinding("device-a", "channel-a", "ap-a")}); err != nil {
		t.Fatal(err)
	}
	cancel, done := lifecycleRun(t, c, lifecycleDedup(t), subscriptionOptions{RetryMin: time.Hour, RetryMax: time.Hour})
	lifecycleWaitCall(t, p)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunSubscriptions error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("context cancellation did not stop supervisor")
	}
	lifecycleWaitStop(t, p)

	p1, p2 := newLifecycleProvider(nil), newLifecycleProvider(nil)
	limited := lifecycleCore(map[string]*lifecycleProvider{"ap-1": p1, "ap-2": p2})
	if err := limited.Replace([]Binding{lifecycleBinding("device-1", "channel-1", "ap-1"), lifecycleBinding("device-2", "channel-2", "ap-2")}); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	err := limited.RunSubscriptions(ctx, lifecycleDedup(t), func(context.Context, Binding, Alarm, string) error { return nil }, subscriptionOptions{MaxWorkers: 1})
	if err == nil {
		t.Fatal("expected access-point worker limit error")
	}
	calls1, _ := p1.snapshot()
	calls2, _ := p2.snapshot()
	if len(calls1)+len(calls2) != 0 {
		t.Fatalf("workers started before limit rejection: %d", len(calls1)+len(calls2))
	}
}
