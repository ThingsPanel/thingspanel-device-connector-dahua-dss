package main

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const ossProfile = "oss-v8.7-experimental"
const authorizePath = "/brms/api/v1.0/accounts/authorize"

// Facts are traced to MIT borlafu/dahua-dss-client e0102945...; this is an
// independent Go implementation. No TLS verification bypass or response dumps.
type dssClient struct {
	cfg     Config
	http    *http.Client
	mu      sync.Mutex
	token   string
	expires time.Time
}
type providerPool struct {
	mu      sync.Mutex
	clients map[Config]*dssClient
	http    *http.Client
}

func newProviderPool() (*providerPool, error) {
	roots, e := x509.SystemCertPool()
	if e != nil {
		roots = x509.NewCertPool()
	}
	if f := os.Getenv("DSS_CA_FILE"); f != "" {
		b, e := os.ReadFile(f)
		if e != nil || !roots.AppendCertsFromPEM(b) {
			return nil, errors.New("DSS CA file invalid")
		}
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	return &providerPool{clients: map[Config]*dssClient{}, http: &http.Client{Transport: t, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (p *providerPool) factory(cfg Config) (Provider, error) {
	if cfg.Profile != ossProfile {
		return nil, ErrEvidenceMissing
	}
	if cfg.Username == "" || cfg.Password == "" {
		return nil, errors.New("DSS username and password required")
	}
	if cfg.EventMode == "lab-poll" && os.Getenv("DSS_ENABLE_LAB") != "1" {
		return nil, errors.New("lab event profile requires operator DSS_ENABLE_LAB=1")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if c := p.clients[cfg]; c != nil {
		return c, nil
	}
	if len(p.clients) >= 64 {
		return nil, errors.New("DSS client pool limit reached")
	}
	client := *p.http
	client.Jar, _ = cookiejar.New(nil)
	c := &dssClient{cfg: cfg, http: &client}
	p.clients[cfg] = c
	return c, nil
}
func md5hex(v string) string { s := md5.Sum([]byte(v)); return hex.EncodeToString(s[:]) }
func dssSignature(user, password, realm, nonce string) string {
	a := md5hex(password)
	b := md5hex(user + a)
	v := md5hex(b)
	w := md5hex(user + ":" + realm + ":" + v)
	return md5hex(w + ":" + nonce)
}

func (c *dssClient) request(ctx context.Context, method, path string, body any, token string) (int, map[string]json.RawMessage, error) {
	var in io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return 0, nil, errors.New("DSS request encode failed")
		}
		in = bytes.NewReader(b)
	}
	r, e := http.NewRequestWithContext(ctx, method, c.cfg.BaseURL+path, in)
	if e != nil {
		return 0, nil, errors.New("DSS request invalid")
	}
	r.Header.Set("Content-Type", "application/json;charset=UTF-8")
	if token != "" {
		r.Header.Set("X-Subject-Token", token)
	}
	resp, e := c.http.Do(r)
	if e != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, errors.New("DSS transport failed")
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	if e != nil || len(b) > 8<<20 {
		return resp.StatusCode, nil, errors.New("DSS response unreadable or too large")
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil || m == nil {
		return resp.StatusCode, nil, errors.New("DSS response is not a JSON object")
	}
	return resp.StatusCode, m, nil
}
func rawString(m map[string]json.RawMessage, key string) string {
	var s string
	_ = json.Unmarshal(m[key], &s)
	return s
}
func codeOK(m map[string]json.RawMessage) bool {
	var n int
	return json.Unmarshal(m["code"], &n) == nil && n == 1000
}
func (c *dssClient) login(ctx context.Context) error {
	status, m, e := c.request(ctx, "POST", authorizePath, map[string]string{"userName": c.cfg.Username}, "")
	if e != nil {
		return e
	}
	realm, nonce := rawString(m, "realm"), rawString(m, "randomKey")
	if status != 401 || realm == "" || nonce == "" {
		return errors.New("DSS challenge not recognized")
	}
	status, m, e = c.request(ctx, "POST", authorizePath, map[string]string{"userName": c.cfg.Username, "randomKey": nonce, "signature": dssSignature(c.cfg.Username, c.cfg.Password, realm, nonce)}, "")
	if e != nil {
		return e
	}
	if status == 401 || status == 403 {
		return ErrProviderAuthorization
	}
	token := rawString(m, "token")
	if status != 200 || token == "" {
		return ErrProviderAuthorization
	}
	if _, exists := m["code"]; exists && !codeOK(m) {
		return ErrProviderAuthorization
	}
	c.token = token
	c.expires = time.Time{}
	// Community duration semantics are not a proven token TTL; reauthenticate on HTTP401.
	return nil
}

// A mutex makes challenge/refresh single-flight. Only one bounded re-login is
// attempted after HTTP401. Permission refusals never trigger an auth retry loop.
func (c *dssClient) call(ctx context.Context, method, path string, body any) (map[string]json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token == "" || (!c.expires.IsZero() && !time.Now().Before(c.expires)) {
		if e := c.login(ctx); e != nil {
			return nil, e
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		status, m, e := c.request(ctx, method, path, body, c.token)
		if e != nil {
			return nil, e
		}
		if status == 401 {
			c.token = ""
			if attempt == 0 {
				if e = c.login(ctx); e != nil {
					return nil, e
				}
				continue
			}
			return nil, ErrProviderAuthorization
		}
		if status == 403 {
			return nil, ErrProviderAuthorization
		}
		if status == 200 && c.cfg.EventMode == "lab-poll" && strings.HasPrefix(path, "/__lab/events") {
			var only bool
			if json.Unmarshal(m["labOnly"], &only) != nil || !only {
				return nil, errors.New("lab event marker missing")
			}
			return m, nil
		}
		if status != 200 || !codeOK(m) {
			return nil, errors.New("DSS operation rejected")
		}
		return m, nil
	}
	return nil, ErrProviderAuthorization
}
func (c *dssClient) Inventory(ctx context.Context) (Inventory, error) {
	m, e := c.call(ctx, "POST", "/brms/api/v1.0/tree/devices", map[string]any{"categories": []string{"1"}, "containVirtualDevice": "1", "resourceTypes": []string{}})
	if e != nil {
		return Inventory{}, e
	}
	var data struct {
		Devices []struct {
			Code, Name, OrgCode string
			Units               []struct {
				Channels []struct{ ChannelCode, ChannelName, Status string }
			}
		}
		Organizations []struct{ Code, ParentCode, Name string } `json:"organizations"`
	}
	if json.Unmarshal(m["data"], &data) != nil || data.Devices == nil {
		return Inventory{}, errors.New("DSS device tree missing")
	}
	out := Inventory{}
	orgs := map[string]Organization{}
	// OSS shows orgCode references; a full org hierarchy schema is not verified.
	// The lab-only organizations extension is isolated from the OSS wire profile.
	if c.cfg.EventMode == "lab-poll" {
		for _, o := range data.Organizations {
			orgs[o.Code] = Organization{ID: o.Code, ParentID: o.ParentCode, Name: o.Name}
		}
	}
	for _, d := range data.Devices {
		if d.OrgCode != "" {
			if _, ok := orgs[d.OrgCode]; !ok {
				orgs[d.OrgCode] = Organization{ID: d.OrgCode, Name: d.OrgCode}
			}
		}
		for _, u := range d.Units {
			for _, v := range u.Channels {
				ch := Channel{ID: v.ChannelCode, Name: v.ChannelName, OrganizationID: d.OrgCode, ObservedAt: time.Now().UTC()}
				switch v.Status {
				case "1":
					ch.Online = flagValue(true)
				case "0":
					ch.Online = flagValue(false)
				}
				out.Channels = append(out.Channels, ch)
			}
		}
	}
	for _, o := range orgs {
		out.Organizations = append(out.Organizations, o)
	}
	return normalize(out)
}
func flagValue(b bool) *bool { return &b }
func (c *dssClient) Preview(ctx context.Context, id string) (Preview, error) {
	var path, method string
	var body any
	if c.cfg.PreviewMode == "hls" {
		path = "/brms/api/v1.1/video/live/channel/" + url.PathEscape(id) + "/hls?protocol=http&streamType=1"
		method = "GET"
	} else {
		path = "/brms/api/v1.0/MTS/Video/StartVideo"
		method = "POST"
		body = map[string]any{"data": map[string]string{"streamType": "1", "channelId": id, "dataType": "1"}}
	}
	m, e := c.call(ctx, method, path, body)
	if e != nil {
		return Preview{}, e
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(m["data"], &data) != nil {
		return Preview{}, errors.New("DSS preview missing")
	}
	v := Preview{URL: rawString(data, "streamUrl")}
	if c.cfg.PreviewMode != "hls" {
		u, e := url.Parse(rawString(data, "url"))
		token := rawString(data, "token")
		if e != nil || u.Host == "" || token == "" {
			return Preview{}, errors.New("DSS preview URL or credential missing")
		}
		q := u.Query()
		q.Set("token", token)
		u.RawQuery = q.Encode()
		v.URL = u.String()
	}
	if c.cfg.EventMode == "lab-poll" {
		_ = json.Unmarshal(data["expiresAt"], &v.ExpiresAt)
	}
	return v, nil
}
func (c *dssClient) Subscribe(ctx context.Context, ids []string, f func(Alarm) error) error {
	if c.cfg.EventMode != "lab-poll" {
		return ErrEvidenceMissing
	}
	status, mark, e := c.request(ctx, "GET", "/__lab/health", nil, "")
	if e != nil || status != 200 || rawString(mark, "fixture") != "mock-dss-lab" {
		return errors.New("lab events require the independent mock fixture")
	}
	sort.Strings(ids)
	cursor := 0
	for {
		m, e := c.call(ctx, "GET", "/__lab/events?after="+strconv.Itoa(cursor), nil)
		if e != nil {
			return e
		}
		var events []struct {
			Seq                             int
			Type, ChannelID, EventID, Phase string
			OccurredAt                      time.Time
		}
		if json.Unmarshal(m["events"], &events) != nil {
			return errors.New("lab event response invalid")
		}
		for _, v := range events {
			if v.ChannelID != "" && v.EventID != "" {
				if e = f(Alarm{v.EventID, v.ChannelID, v.Type, v.Phase, v.OccurredAt}); e != nil {
					return e
				}
			}
			if v.Seq > cursor {
				cursor = v.Seq
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
	}
}

func (c *dssClient) Logout(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token == "" {
		return nil
	}
	status, _, e := c.request(ctx, "POST", "/brms/api/v1.0/accounts/unauthorize", map[string]any{}, c.token)
	c.token = ""
	c.expires = time.Time{}
	if e != nil {
		return e
	}
	if status != 200 {
		return errors.New("DSS logout rejected")
	}
	return nil
}

// Prune runs after an authoritative binding refresh. Removed/config-rotated
// sessions are logged out without holding the pool lock across network I/O.
func (p *providerPool) prune(ctx context.Context, all []Binding) {
	keep := map[Config]bool{}
	for _, b := range all {
		keep[b.Config] = true
	}
	p.mu.Lock()
	var removed []*dssClient
	for k, c := range p.clients {
		if !keep[k] {
			removed = append(removed, c)
			delete(p.clients, k)
		}
	}
	p.mu.Unlock()
	for _, c := range removed {
		_ = c.Logout(ctx)
	}
}
