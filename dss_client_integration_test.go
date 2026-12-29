package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// This test starts the standalone Python fixture and exercises the production
// HTTP client over HTTPS with an explicitly trusted temporary certificate.
func TestDSSClientAgainstLocalHTTPSFixture(t *testing.T) {
	t.Setenv("MOCK_DSS_USERNAME", "integration-lab-user")
	t.Setenv("MOCK_DSS_PASSWORD", "integration-lab-password")
	t.Setenv("MOCK_DSS_VIDEO_ORIGIN", "https://synthetic.example.invalid/hls")
	t.Setenv("DSS_ENABLE_LAB", "1")

	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	cert := tlsServer.Certificate()
	privateKey := tlsServer.TLS.Certificates[0].PrivateKey
	tlsServer.Close()
	keyDER, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	tempDir := t.TempDir()
	certPath := filepath.Join(tempDir, "fixture-cert.pem")
	keyPath := filepath.Join(tempDir, "fixture-key.pem")
	if err = os.WriteFile(certPath, pemCertificate(cert.Raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(keyPath, pemPrivateKey(keyDER), 0600); err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	workingDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", filepath.Join(workingDir, "lab", "mock_dss.py"), "--host", "127.0.0.1", "--port", fmt.Sprint(port), "--cert", certPath, "--key", keyPath)
	cmd.Env = os.Environ()
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })

	roots := x509.NewCertPool()
	roots.AddCert(cert)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	httpClient := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	t.Cleanup(transport.CloseIdleConnections)
	baseURL := fmt.Sprintf("https://127.0.0.1:%d", port)
	waitFixture(t, httpClient, baseURL)

	pool, err := newProviderPool()
	if err != nil {
		t.Fatal(err)
	}
	pool.http = httpClient
	cfg := Config{BaseURL: baseURL, Product: "DSS lab fixture", Version: "lab", AccessID: "integration-access", Profile: ossProfile,
		Username: "integration-lab-user", Password: "integration-lab-password", PreviewMode: "rtsp", EventMode: "lab-poll"}
	badCfg := cfg
	badCfg.Password = "wrong-password"
	badProvider, err := pool.factory(badCfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = badProvider.Inventory(context.Background()); !errors.Is(err, ErrProviderAuthorization) {
		t.Fatalf("bad password error = %v, want ErrProviderAuthorization", err)
	}

	provider, err := pool.factory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := provider.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory.Channels) != 2 {
		t.Fatalf("got %d channels, want 2", len(inventory.Channels))
	}
	wantIDs := map[string]bool{"LAB$CH$0007$A": false, "LAB$CH$0092$B": false}
	for _, ch := range inventory.Channels {
		if _, ok := wantIDs[ch.ID]; !ok {
			t.Fatalf("unexpected independent fixture channel ID %q", ch.ID)
		}
		wantIDs[ch.ID] = true
		if ch.Online == nil || !*ch.Online {
			t.Fatalf("initial channel status not online: %#v", ch)
		}
	}
	for id, found := range wantIDs {
		if !found {
			t.Fatalf("fixture channel %q missing", id)
		}
	}

	fixtureControl(t, httpClient, baseURL, map[string]any{"action": "offline"})
	inventory, err = provider.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range inventory.Channels {
		if ch.Online == nil || *ch.Online {
			t.Fatalf("channel did not go offline: %#v", ch)
		}
	}
	fixtureControl(t, httpClient, baseURL, map[string]any{"action": "online"})
	inventory, err = provider.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range inventory.Channels {
		if ch.Online == nil || !*ch.Online {
			t.Fatalf("channel did not return online: %#v", ch)
		}
	}

	channelID := inventory.Channels[0].ID
	preview, err := provider.Preview(context.Background(), channelID)
	if err != nil {
		t.Fatal(err)
	}
	if preview.URL == "" || preview.URL[:len("https://synthetic.example.invalid/hls/")] != "https://synthetic.example.invalid/hls/" {
		t.Fatalf("preview URL did not use synthetic media origin: %q", preview.URL)
	}
	if _, err = provider.Preview(context.Background(), "not-a-fixture-channel"); err == nil {
		t.Fatal("unknown channel preview unexpectedly succeeded")
	}

	// Exercise the real Core -> Provider.Subscribe -> Dedup -> sender path.
	core := newCore(pool.factory)
	binding := Binding{DeviceID: "thingspanel-lab-device", ChannelID: channelID, Config: cfg}
	if err = core.Replace([]Binding{binding}); err != nil {
		t.Fatal(err)
	}
	dedup, err := openDedup(filepath.Join(t.TempDir(), "dedup"), time.Hour, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer dedup.Close()
	eventCtx, stopEvents := context.WithCancel(context.Background())
	defer stopEvents()
	delivered := make(chan string, 5)
	eventDone := make(chan error, 1)
	go func() {
		eventDone <- core.ConsumeAlarms(eventCtx, cfg.AccessID, dedup, func(_ Binding, a Alarm, key string) error {
			if a.ID != "integration-alarm-1" || a.ChannelID != channelID || a.Kind != "alarm" || a.Phase != "start" {
				return fmt.Errorf("unexpected alarm delivered: %#v", a)
			}
			delivered <- key
			return nil
		})
	}()
	occurredAt := "2026-12-29T00:00:00Z"
	eventBody := map[string]any{"action": "event", "eventId": "integration-alarm-1", "channelId": channelID,
		"type": "alarm", "phase": "start", "occurredAt": occurredAt}
	fixtureControl(t, httpClient, baseURL, eventBody)
	select {
	case <-delivered:
	case <-time.After(3 * time.Second):
		t.Fatal("first synthetic event was not delivered")
	}
	fixtureControl(t, httpClient, baseURL, eventBody)
	waitLabEventPolls(t, httpClient, baseURL, 2)
	select {
	case duplicate := <-delivered:
		t.Fatalf("duplicate alarm was delivered with key %s", duplicate)
	case <-time.After(40 * time.Millisecond):
	}
	stopEvents()
	select {
	case <-eventDone:
	case <-time.After(time.Second):
		t.Fatal("event subscriber did not stop on context cancellation")
	}

	fixtureControl(t, httpClient, baseURL, map[string]any{"action": "expire_sessions"})
	if _, err = provider.Preview(context.Background(), channelID); err != nil {
		t.Fatalf("client did not reauthenticate after expired session: %v", err)
	}
	clientProvider := provider.(*dssClient)
	if err = clientProvider.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err = provider.Inventory(context.Background()); err != nil {
		t.Fatalf("client did not reauthenticate after local logout: %v", err)
	}

	health := fixtureHealth(t, httpClient, baseURL)
	audit := health["audit"].(map[string]any)
	if audit["authorize"].(float64) < 5 || audit["logout"].(float64) != 1 || audit["device_tree"].(float64) < 3 || audit["start_video"].(float64) < 3 || audit["lab_events_poll"].(float64) < 2 {
		t.Fatalf("fixture audit counters incomplete: %#v", audit)
	}
}

func pemCertificate(der []byte) []byte { return pemEncode("CERTIFICATE", der) }
func pemPrivateKey(der []byte) []byte  { return pemEncode("PRIVATE KEY", der) }
func pemEncode(kind string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
}
func waitFixture(t *testing.T, client *http.Client, baseURL string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(baseURL + "/__lab/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("Python HTTPS mock did not become ready")
}
func fixtureControl(t *testing.T, client *http.Client, baseURL string, body map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Post(baseURL+"/__lab/control", "application/json", bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("control %q returned HTTP %d", body["action"], resp.StatusCode)
	}
}
func fixtureHealth(t *testing.T, client *http.Client, baseURL string) map[string]any {
	t.Helper()
	resp, err := client.Get(baseURL + "/__lab/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

func waitLabEventPolls(t *testing.T, client *http.Client, baseURL string, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		health := fixtureHealth(t, client, baseURL)
		if audit, ok := health["audit"].(map[string]any); ok && audit["lab_events_poll"].(float64) >= float64(want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("lab event poll count did not reach %d", want)
}
