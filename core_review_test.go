package main

import (
	"errors"
	"testing"
	"time"
)

// Review regression: distinct access points represent tenant-managed scopes.
// Reusing a platform device number across those scopes can merge two tenants'
// channels even when their upstream channel IDs happen to match.
func TestReviewDeviceNumberIncludesAccessPointScope(t *testing.T) {
	const origin = "https://dss.example.invalid"
	first := deviceNumber("access-a", origin, "channel-7")
	second := deviceNumber("access-b", origin, "channel-7")
	if first == second {
		t.Fatalf("device number has no access-point scope: both access points map channel-7 to %q", first)
	}
}

func TestReviewReplaceRejectsInvalidSnapshotWithoutLosingBindings(t *testing.T) {
	c := newCore(blockedProvider)
	good := Binding{DeviceID: "device-a", ChannelID: "channel-a", Config: Config{AccessID: "access-a"}}
	if err := c.Replace([]Binding{good}); err != nil {
		t.Fatal(err)
	}
	bad := Binding{DeviceID: "device-b", ChannelID: "channel-b"}
	if err := c.Replace([]Binding{bad}); err == nil {
		t.Fatal("invalid snapshot unexpectedly accepted")
	}
	got := c.Snapshot()
	if len(got) != 1 || got[0].DeviceID != good.DeviceID {
		t.Fatalf("failed snapshot replaced live bindings: %#v", got)
	}
}

func TestReviewDedupPersistsAcrossRestartAndScopesTenant(t *testing.T) {
	dir := t.TempDir()
	d, err := openDedup(dir, time.Hour, 8)
	if err != nil {
		t.Fatal(err)
	}
	alarm := Alarm{ID: "event-1", ChannelID: "channel-1", Kind: "motion", Phase: "start", OccurredAt: time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)}
	sent := 0
	if ok, err := d.Deliver("tenant-a/access-a", alarm, time.Now(), func(string) error { sent++; return nil }); err != nil || !ok {
		t.Fatalf("first delivery: ok=%v err=%v", ok, err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = openDedup(dir, time.Hour, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if ok, err := d.Deliver("tenant-a/access-a", alarm, time.Now(), func(string) error { sent++; return nil }); err != nil || ok {
		t.Fatalf("replayed delivery: ok=%v err=%v", ok, err)
	}
	if ok, err := d.Deliver("tenant-b/access-b", alarm, time.Now(), func(string) error { sent++; return nil }); err != nil || !ok {
		t.Fatalf("other tenant delivery: ok=%v err=%v", ok, err)
	}
	if sent != 2 {
		t.Fatalf("expected one send per tenant and durable replay suppression, got %d sends", sent)
	}
}

func TestReviewDedupSendFailureDoesNotMarkEvent(t *testing.T) {
	d, err := openDedup(t.TempDir(), time.Hour, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	alarm := Alarm{ID: "event-1", ChannelID: "channel-1", Kind: "motion", Phase: "start", OccurredAt: time.Now().UTC()}
	if ok, err := d.Deliver("tenant-a/access-a", alarm, time.Now(), func(string) error { return errors.New("offline") }); err == nil || ok {
		t.Fatalf("failed send acknowledged: ok=%v err=%v", ok, err)
	}
	if ok, err := d.Deliver("tenant-a/access-a", alarm, time.Now(), func(string) error { return nil }); err != nil || !ok {
		t.Fatalf("retry after send failure: ok=%v err=%v", ok, err)
	}
}
