package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Stores ONLY hashed event identity and retention timestamps. Never media or tokens.
// Delivery is at least once: a crash after publish but before durable commit can
// repeat a message; consumers must also honor event_key. No exactly-once claim.
type Dedup struct {
	mu    sync.Mutex
	path  string
	lock  *os.File
	seen  map[string]time.Time
	ttl   time.Duration
	limit int
}

func openDedup(dir string, ttl time.Duration, limit int) (*Dedup, error) {
	if ttl <= 0 || limit < 1 {
		return nil, errors.New("invalid dedup limits")
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(filepath.Join(dir, "dedup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, errors.New("dedup state already owned by another process")
	}
	d := &Dedup{path: filepath.Join(dir, "dedup.json"), lock: f, seen: map[string]time.Time{}, ttl: ttl, limit: limit}
	b, e := os.ReadFile(d.path)
	if e == nil {
		if len(b) > 16<<20 {
			e = errors.New("dedup state too large")
		} else {
			e = json.Unmarshal(b, &d.seen)
			if d.seen == nil && e == nil {
				e = errors.New("invalid dedup state")
			}
		}
	} else if os.IsNotExist(e) {
		e = nil
	}
	if e != nil {
		d.Close()
		return nil, errors.New("dedup state invalid or unreadable; refusing to reset")
	}
	if len(d.seen) > limit {
		d.Close()
		return nil, errors.New("dedup state exceeds capacity")
	}
	return d, nil
}
func (d *Dedup) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lock == nil {
		return nil
	}
	e := d.lock.Close()
	d.lock = nil
	return e
}
func eventKey(scope string, a Alarm) (string, error) {
	if scope == "" || a.ID == "" || a.ChannelID == "" || a.Kind == "" || a.Phase == "" || a.OccurredAt.IsZero() {
		return "", errors.New("event identity, channel, kind, phase and occurrence time required")
	}
	h := sha256.Sum256([]byte(marshal([]string{scope, a.ID, a.ChannelID, a.Kind, a.Phase, a.OccurredAt.UTC().Format(time.RFC3339Nano)})))
	return hex.EncodeToString(h[:]), nil
}
func (d *Dedup) Deliver(scope string, a Alarm, now time.Time, send func(string) error) (bool, error) {
	key, e := eventKey(scope, a)
	if e != nil {
		return false, e
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lock == nil {
		return false, errors.New("dedup store is closed")
	}
	next := map[string]time.Time{}
	for k, t := range d.seen {
		if t.After(now) {
			next[k] = t
		}
	}
	if _, ok := next[key]; ok {
		return false, nil
	}
	if len(next) >= d.limit {
		return false, errors.New("dedup capacity reached; event not acknowledged")
	}
	if e = send(key); e != nil {
		return false, errors.New("event delivery failed")
	}
	next[key] = now.Add(d.ttl)
	if e = d.persist(next); e != nil {
		return false, e
	}
	d.seen = next
	return true, nil
}
func (d *Dedup) persist(seen map[string]time.Time) error {
	b, e := json.Marshal(seen)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(d.path), ".dedup-")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = os.Rename(name, d.path)
	}
	if e != nil {
		return errors.New("dedup durable commit failed")
	}
	dir, e := os.Open(filepath.Dir(d.path))
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}
