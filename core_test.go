package main

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/thingspanel/device-connector-sdk-go"
)

var stamp = time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)

func flag(v bool) *bool { return &v }
func cfg(scope string) Config {
	return Config{BaseURL: "https://dss.invalid", Product: "DSS Professional", Version: "unverified-fixture", AccessID: scope}
}
func bind(id, scope, ch string) Binding {
	return Binding{DeviceID: id, ChannelID: ch, Token: "fixture-device-token", Config: cfg(scope)}
}

type fixtureProvider struct {
	in      Inventory
	preview Preview
	err     error
	calls   int
	sub     func(context.Context, []string, func(Alarm) error) error
}

func (p *fixtureProvider) Inventory(context.Context) (Inventory, error) {
	p.calls++
	return p.in, p.err
}
func (p *fixtureProvider) Preview(context.Context, string) (Preview, error) {
	p.calls++
	return p.preview, p.err
}
func (p *fixtureProvider) Subscribe(c context.Context, ids []string, f func(Alarm) error) error {
	if p.sub == nil {
		return errors.New("fixture subscription missing")
	}
	return p.sub(c, ids, f)
}
func TestProductionBlocked(t *testing.T) {
	h := newHandler(sdk.ConnectorInfo{})
	_, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: `{"base_url":"https://dss.invalid","dss_product":"DSS","dss_version":"8.9"}`})
	if !errors.Is(e, ErrEvidenceMissing) {
		t.Fatal(e)
	}
}
func TestConfigRejectsDangerousOrigins(t *testing.T) {
	for _, s := range []string{"http://dss.invalid", "https://user:secret@dss.invalid", "https://dss.invalid?secret=1", "https://dss.invalid/#token", "https://dss.invalid/api", "file:///etc/passwd", "https://"} {
		if _, e := configFrom(map[string]any{"base_url": s, "dss_product": "DSS", "dss_version": "8.9"}); e == nil {
			t.Fatal(s)
		}
	}
}
func TestNormalize(t *testing.T) {
	valid := Inventory{Organizations: []Organization{{ID: "child", ParentID: "root"}, {ID: "root"}}, Channels: []Channel{{ID: "z", OrganizationID: "child", Online: flag(false), ObservedAt: stamp}, {ID: "a", OrganizationID: "root"}}}
	out, e := normalize(valid)
	if e != nil || out.Channels[0].ID != "a" {
		t.Fatal(out, e)
	}
	tests := []Inventory{{Organizations: []Organization{{ID: "a", ParentID: "b"}, {ID: "b", ParentID: "a"}}}, {Organizations: []Organization{{ID: "a", ParentID: "missing"}}}, {Organizations: []Organization{{ID: "a"}, {ID: "a"}}}, {Channels: []Channel{{ID: "a"}, {ID: "a"}}}, {Channels: []Channel{{ID: "a", OrganizationID: "missing"}}}, {Channels: []Channel{{ID: "a", Online: flag(true)}}}}
	for _, v := range tests {
		if _, e := normalize(v); e == nil {
			t.Fatal(v)
		}
	}
}
func TestStatusUnknownAndOffline(t *testing.T) {
	if _, ok := statusTelemetry(Channel{ID: "a"}); ok {
		t.Fatal("unknown fabricated as online")
	}
	m, ok := statusTelemetry(Channel{ID: "a", Online: flag(false), ObservedAt: stamp})
	if !ok || m["online"] != false {
		t.Fatal(m)
	}
}
func TestDiscoveryPaginationAndIDs(t *testing.T) {
	p := &fixtureProvider{in: Inventory{Channels: []Channel{{ID: "A$1", Name: "A"}, {ID: "A_1", Name: "B"}}}}
	h := newHandler(sdk.ConnectorInfo{})
	h.core.factory = func(Config) (Provider, error) { return p, nil }
	h.resolveScope = func(context.Context, sdk.DeviceListRequest) (string, error) { return "fixture-trusted-access", nil }
	v := `{"base_url":"https://dss.invalid","dss_product":"DSS","dss_version":"fixture"}`
	for _, page := range []int{2, math.MaxInt} {
		out, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: v, Page: page, PageSize: 1})
		if e != nil || out.Total != 2 {
			t.Fatal(e, out)
		}
		if page == math.MaxInt && len(out.List) != 0 {
			t.Fatal(out)
		}
	}
	if deviceNumber("a", "x", "A$1") == deviceNumber("a", "x", "A_1") || deviceNumber("a", "x", "A") == deviceNumber("a", "x", "a") || deviceNumber("a", "x", "A") == deviceNumber("a", "y", "A") {
		t.Fatal("identity collision")
	}
}
func TestReplaceAtomicAndTenantScope(t *testing.T) {
	c := newCore(blockedProvider)
	if e := c.Replace([]Binding{bind("1", "tenant-a", "ch"), bind("2", "tenant-b", "ch")}); e != nil {
		t.Fatal(e)
	}
	if e := c.Replace([]Binding{bind("1", "tenant-a", "ch"), bind("2", "tenant-a", "ch")}); e == nil {
		t.Fatal("duplicate accepted")
	}
	if len(c.Snapshot()) != 2 {
		t.Fatal("partial replacement")
	}
	if e := c.Replace(nil); e != nil || len(c.Snapshot()) != 0 {
		t.Fatal(e)
	}
}
func TestPreviewOnDemandExpiredAndUnbind(t *testing.T) {
	p := &fixtureProvider{preview: Preview{URL: "rtsp://dss.invalid/live?token=fixture", ExpiresAt: stamp.Add(time.Minute)}}
	c := newCore(func(Config) (Provider, error) { return p, nil })
	_ = c.Replace([]Binding{bind("1", "a", "ch")})
	if p.calls != 0 {
		t.Fatal("preview fetched eagerly")
	}
	if _, e := c.Preview(context.Background(), "1", stamp); e != nil {
		t.Fatal(e)
	}
	if _, e := c.Preview(context.Background(), "1", stamp.Add(time.Minute)); e == nil {
		t.Fatal("expired accepted")
	}
	_ = c.Replace(nil)
	n := p.calls
	if _, e := c.Preview(context.Background(), "1", stamp); !errors.Is(e, ErrUnbound) || n != p.calls {
		t.Fatal(e)
	}
}
func TestUpstreamErrorsRedacted(t *testing.T) {
	p := &fixtureProvider{err: errors.New("secret=https://secret.invalid/token")}
	c := newCore(func(Config) (Provider, error) { return p, nil })
	_, e := c.Discover(context.Background(), cfg("a"))
	if e == nil || strings.Contains(e.Error(), "secret") {
		t.Fatal(e)
	}
}
func alarm(id string) Alarm {
	return Alarm{ID: id, ChannelID: "ch", Kind: "motion", Phase: "start", OccurredAt: stamp}
}
func TestDedupRestartFailureRetentionAndIsolation(t *testing.T) {
	dir := t.TempDir()
	d, e := openDedup(dir, time.Hour, 10)
	if e != nil {
		t.Fatal(e)
	}
	calls := 0
	send := func(string) error { calls++; return nil }
	if ok, e := d.Deliver("a", alarm("1"), stamp, send); !ok || e != nil {
		t.Fatal(e)
	}
	if ok, e := d.Deliver("a", alarm("1"), stamp, send); ok || e != nil || calls != 1 {
		t.Fatal(e, calls)
	}
	_ = d.Close()
	d, e = openDedup(dir, time.Hour, 10)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	if ok, e := d.Deliver("a", alarm("1"), stamp, send); ok || e != nil || calls != 1 {
		t.Fatal(e)
	}
	_, e = d.Deliver("a", alarm("2"), stamp, func(string) error { return errors.New("failure") })
	if e == nil {
		t.Fatal("lost failure")
	}
	if ok, e := d.Deliver("a", alarm("2"), stamp, send); !ok || e != nil {
		t.Fatal(e)
	}
	if ok, e := d.Deliver("b", alarm("1"), stamp, send); !ok || e != nil {
		t.Fatal(e)
	}
	phase := alarm("1")
	phase.Phase = "stop"
	if ok, e := d.Deliver("a", phase, stamp, send); !ok || e != nil {
		t.Fatal(e)
	}
	if ok, e := d.Deliver("a", alarm("1"), stamp.Add(2*time.Hour), send); !ok || e != nil {
		t.Fatal(e)
	}
}
func TestDedupConcurrentAndExclusive(t *testing.T) {
	dir := t.TempDir()
	d, e := openDedup(dir, time.Hour, 100)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	if x, e := openDedup(dir, time.Hour, 100); e == nil {
		x.Close()
		t.Fatal("two owners")
	}
	var calls atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := d.Deliver("a", alarm("1"), stamp, func(string) error { calls.Add(1); return nil })
			if e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}
func TestDedupCapacityAndInvalid(t *testing.T) {
	d, e := openDedup(t.TempDir(), time.Hour, 1)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	_, _ = d.Deliver("a", alarm("1"), stamp, func(string) error { return nil })
	called := false
	if _, e := d.Deliver("a", alarm("2"), stamp, func(string) error { called = true; return nil }); e == nil || called {
		t.Fatal("capacity silently evicted")
	}
	if _, e := d.Deliver("a", Alarm{}, stamp, func(string) error { return nil }); e == nil {
		t.Fatal("missing identity")
	}
}
func TestSubscriptionFiltersTenantAndUnbind(t *testing.T) {
	d, e := openDedup(t.TempDir(), time.Hour, 10)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	p := &fixtureProvider{}
	c := newCore(func(Config) (Provider, error) { return p, nil })
	_ = c.Replace([]Binding{bind("a", "tenant-a", "ch"), bind("b", "tenant-b", "ch")})
	sent := []string{}
	p.sub = func(ctx context.Context, ids []string, f func(Alarm) error) error {
		if len(ids) != 1 || ids[0] != "ch" {
			t.Fatal(ids)
		}
		if e := f(alarm("1")); e != nil {
			t.Fatal(e)
		}
		if e := f(alarm("1")); e != nil {
			t.Fatal(e)
		}
		wrong := alarm("2")
		wrong.ChannelID = "unbound"
		if !errors.Is(f(wrong), ErrUnbound) {
			t.Fatal("unbound accepted")
		}
		_ = c.Replace([]Binding{bind("b", "tenant-b", "ch")})
		return f(alarm("3"))
	}
	e = c.ConsumeAlarms(context.Background(), "tenant-a", d, func(b Binding, a Alarm, k string) error { sent = append(sent, b.DeviceID); return nil })
	if !errors.Is(e, ErrUnbound) || len(sent) != 1 || sent[0] != "a" {
		t.Fatal(e, sent)
	}
}
func platformServer(t *testing.T, body *string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-runtime" {
			t.Error("runtime identity missing")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":` + *body + `}`))
	}))
}
func TestManagedReconcileRestoreChangeDeleteAndMalformed(t *testing.T) {
	body := `[{"id":"a","voucher":{"base_url":"https://dss.invalid","dss_product":"DSS","dss_version":"fixture"},"devices":[{"id":"d1","voucher":{"username":"device-token"},"protocol_config":{"channel_id":"ch","base_url":"https://evil.invalid","access_point_id":"b"}}]}]`
	s := platformServer(t, &body)
	defer s.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "dahua-dss", RuntimeToken: "fixture-runtime", BackendURL: s.URL}
	h := newHandler(info)
	p := sdk.NewPlatformClient(info, nil)
	if e := reconcileOnce(context.Background(), p, h); e != nil {
		t.Fatal(e)
	}
	b := h.core.Snapshot()[0]
	if b.Config.BaseURL != "https://dss.invalid" || b.Config.AccessID != "a" || b.Token != "device-token" {
		t.Fatal("scope overridden")
	}
	h2 := newHandler(info)
	if e := reconcileOnce(context.Background(), p, h2); e != nil || len(h2.core.Snapshot()) != 1 {
		t.Fatal("restart restore", e)
	}
	body = `[{"id":"a","voucher":{},"devices":[]},{}]`
	if e := reconcileOnce(context.Background(), p, h); e == nil || len(h.core.Snapshot()) != 1 {
		t.Fatal("malformed partially applied")
	}
	body = `[]`
	if e := reconcileOnce(context.Background(), p, h); e != nil || len(h.core.Snapshot()) != 0 {
		t.Fatal(e)
	}
}
func TestSDKHealthAndDiscoveryError(t *testing.T) {
	h := newHandler(sdk.ConnectorInfo{})
	s := sdk.NewServer(sdk.ConnectorInfo{ServiceIdentifier: "dahua-dss", InstanceID: "fixture"}, h)
	r := httptest.NewRecorder()
	s.ServeHTTP(r, httptest.NewRequest("GET", "/health", nil))
	if r.Code != 200 {
		t.Fatal(r.Code)
	}
	r = httptest.NewRecorder()
	s.ServeHTTP(r, httptest.NewRequest("GET", "/api/v1/plugin/device/list?voucher=%7B%7D", nil))
	if !strings.Contains(r.Body.String(), `"code":500`) {
		t.Fatal(r.Body.String())
	}
}
