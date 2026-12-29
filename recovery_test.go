package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func TestDiscoveryNeverTrustsVoucherScope(t *testing.T) {
	h := newHandler(sdk.ConnectorInfo{})
	p := &fixtureProvider{}
	h.core.factory = func(Config) (Provider, error) { return p, nil }
	_, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: `{"base_url":"https://dss.invalid","dss_product":"DSS","dss_version":"fixture","access_point_id":"tenant-b"}`})
	if !errors.Is(e, ErrEvidenceMissing) || p.calls != 0 {
		t.Fatal("untrusted scope allowed upstream call", e, p.calls)
	}
}
func TestReconcileTokenAndChannelChange(t *testing.T) {
	body := `[{"id":"a","voucher":{"base_url":"https://dss.invalid","dss_product":"DSS","dss_version":"fixture"},"devices":[{"id":"d1","voucher":{"username":"old"},"protocol_config":{"channel_id":"old-channel"}}]}]`
	s := platformServer(t, &body)
	defer s.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "dahua-dss", RuntimeToken: "fixture-runtime", BackendURL: s.URL}
	h := newHandler(info)
	p := sdk.NewPlatformClient(info, nil)
	if e := reconcileOnce(context.Background(), p, h); e != nil {
		t.Fatal(e)
	}
	body = strings.ReplaceAll(strings.ReplaceAll(body, `"old"`, `"rotated"`), `"old-channel"`, `"new-channel"`)
	if e := reconcileOnce(context.Background(), p, h); e != nil {
		t.Fatal(e)
	}
	b := h.core.Snapshot()[0]
	if b.Token != "rotated" || b.ChannelID != "new-channel" {
		t.Fatal("old binding survived update")
	}
	body = `null`
	if e := reconcileOnce(context.Background(), p, h); e == nil || len(h.core.Snapshot()) != 1 {
		t.Fatal("null response erased binding")
	}
}
func TestIdentityRejectionClearsAndStopsOldToken(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"errorCode":"PLUGIN_RUNTIME_SCOPE_DENIED"}`))
	}))
	defer s.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "dahua-dss", RuntimeToken: "revoked-fixture", BackendURL: s.URL}
	h := newHandler(info)
	_ = h.core.Replace([]Binding{bind("d", "a", "ch")})
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { startReconciliation(ctx, sdk.NewPlatformClient(info, nil), h); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("did not stop permanent identity error")
	}
	if calls.Load() != 1 || len(h.core.Snapshot()) != 0 {
		t.Fatal("identity failure not cleared")
	}
	_ = h.OnEvent(context.Background(), sdk.EventNotification{})
	if calls.Load() != 1 {
		t.Fatal("retried revoked identity")
	}
}
func TestDedupRefusesCorruptionClosedStoreAndCommitFailure(t *testing.T) {
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "dedup.json"), []byte(`not-json`), 0600); e != nil {
		t.Fatal(e)
	}
	if d, e := openDedup(dir, time.Hour, 10); e == nil {
		d.Close()
		t.Fatal("corrupt state reset silently")
	}
	dir = t.TempDir()
	d, e := openDedup(dir, time.Hour, 10)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	d.path = dir
	called := false
	if ok, e := d.Deliver("a", alarm("id"), stamp, func(string) error { called = true; return nil }); e == nil || ok || !called {
		t.Fatal("failed commit acknowledged")
	}
	_ = d.Close()
	if _, e := d.Deliver("a", alarm("id"), stamp, func(string) error { return nil }); e == nil {
		t.Fatal("closed store accepted event")
	}
}
func TestDedupStateContainsNoRawEventOrAddress(t *testing.T) {
	dir := t.TempDir()
	d, e := openDedup(dir, time.Hour, 10)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	a := alarm("sensitive-event-id")
	a.ChannelID = "sensitive-channel"
	_, e = d.Deliver("https://private-fixture.invalid", a, stamp, func(k string) error {
		if len(k) != 64 {
			t.Fatal(k)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(dir, "dedup.json"))
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"sensitive", "private-fixture", "motion"} {
		if strings.Contains(string(b), s) {
			t.Fatal("raw input persisted")
		}
	}
}
func TestNotificationCoalesces(t *testing.T) {
	h := newHandler(sdk.ConnectorInfo{})
	for i := 0; i < 100; i++ {
		if e := h.OnEvent(context.Background(), sdk.EventNotification{}); e != nil {
			t.Fatal(e)
		}
	}
	if len(h.reconcile) != 1 {
		t.Fatal("notification queue unbounded")
	}
}
