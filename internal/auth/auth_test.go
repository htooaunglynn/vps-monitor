package auth

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"vps-monitor/internal/httpserver"
)

type browser struct {
	t                           *testing.T
	s                           *Service
	now                         time.Time
	path                        string
	key                         *ecdsa.PrivateKey
	id                          []byte
	flow, session, csrf, origin string
	count                       uint32
}

func newBrowser(t *testing.T) *browser {
	b := &browser{t: t, path: filepath.Join(t.TempDir(), "auth.db"), now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), origin: Origin}
	b.open()
	t.Cleanup(func() { b.s.Close() })
	b.newKey()
	return b
}

func (b *browser) open() {
	var err error
	b.s, err = Open(b.t.Context(), b.path, func() time.Time { return b.now })
	if err != nil {
		b.t.Fatal(err)
	}
}

func (b *browser) newKey() {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		b.t.Fatal(err)
	}
	b.key = key
	b.id = random()
	b.count = 0
}

func (b *browser) admin(action, id string) Result {
	b.t.Helper()
	result, err := b.s.admin(b.t.Context(), Command{action, id})
	if err != nil {
		b.t.Fatal(action, err)
	}
	return result
}

func encode(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

func (b *browser) call(path string, input any, status int) map[string]any {
	b.t.Helper()
	method := "POST"
	if path == "session" {
		method = "GET"
	}
	req := httptest.NewRequest(method, Origin+"/api/v1/auth/"+path, bytes.NewReader(encode(input)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", b.origin)
	req.Header.Set("X-CSRF-Token", b.csrf)
	if b.flow != "" {
		req.AddCookie(&http.Cookie{Name: flowCookie, Value: b.flow})
	}
	if b.session != "" {
		req.AddCookie(&http.Cookie{Name: httpserver.SessionCookie, Value: b.session})
	}
	w := httptest.NewRecorder()
	b.s.Web(http.NotFoundHandler()).ServeHTTP(w, req)
	if w.Code != status || w.Header().Get("Cache-Control") != "private, no-store" {
		b.t.Fatalf("%s got %d want %d", path, w.Code, status)
	}
	if status != 200 {
		return nil
	}
	for _, c := range w.Result().Cookies() {
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
			b.t.Fatal("unsafe cookie")
		}
		switch c.Name {
		case flowCookie:
			b.flow = c.Value
		case httpserver.SessionCookie:
			b.session = c.Value
		}
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		b.t.Fatal(err)
	}
	return out
}

func (b *browser) begin(invite string) string {
	path := "login/begin"
	if invite != "" {
		path = "register/begin"
	}
	options := b.call(path, map[string]string{"invitation": invite}, 200)["publicKey"].(map[string]any)
	return options["challenge"].(string)
}

func binaryText(v []byte) string { return base64.RawURLEncoding.EncodeToString(v) }

func pack(v any) []byte {
	data, err := cbor.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

// Synthetic ES256 authenticator. Both ceremonies go through the library parser
// and verifier, including the RP hash, challenge, UV flag and assertion signature.
func (b *browser) response(challenge, origin string, register, verified bool) map[string]any {
	kind := "webauthn.get"
	flags := byte(1)
	if verified {
		flags |= 4
	}
	if register {
		kind = "webauthn.create"
		flags |= 64
	}
	client := encode(map[string]string{"type": kind, "origin": origin, "challenge": challenge})
	resp := map[string]any{"clientDataJSON": binaryText(client)}
	auth := append(digest(rpID), flags)
	b.count++
	auth = binary.BigEndian.AppendUint32(auth, b.count)
	if register {
		auth = append(auth, make([]byte, 16)...)
		auth = binary.BigEndian.AppendUint16(auth, uint16(len(b.id)))
		auth = append(auth, b.id...)
		pub := b.key.PublicKey
		auth = append(auth, pack(map[int]any{1: 2, 3: -7, -1: 1, -2: pub.X.FillBytes(make([]byte, 32)), -3: pub.Y.FillBytes(make([]byte, 32))})...)
		resp["attestationObject"] = binaryText(pack(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": auth}))
	} else {
		sum := sha256.Sum256(append(auth, digest(string(client))...))
		sig, err := ecdsa.SignASN1(rand.Reader, b.key, sum[:])
		if err != nil {
			b.t.Fatal(err)
		}
		resp["authenticatorData"] = binaryText(auth)
		resp["signature"] = binaryText(sig)
		resp["userHandle"] = binaryText(b.s.owner.id)
	}
	return map[string]any{"type": "public-key", "id": binaryText(b.id), "rawId": binaryText(b.id), "response": resp}
}

func (b *browser) register(invite string) string {
	out := b.call("register/finish", b.response(b.begin(invite), Origin, true, true), 200)
	if out["state"] != "pending" || out["id"] != keyID(b.id) {
		b.t.Fatal("missing pending fingerprint")
	}
	return out["id"].(string)
}

func (b *browser) login(status int) {
	b.t.Helper()
	b.call("login/finish", b.response(b.begin(""), Origin, false, true), status)
}

func TestPasskeyLifecycle(t *testing.T) {
	b := newBrowser(t)
	invite := b.admin("invite", "").Invitation
	id := b.register(invite)
	b.call("register/begin", map[string]string{"invitation": invite}, 401)
	b.login(401)
	if b.admin("pending", "").Keys[0].ID != id {
		t.Fatal("pending")
	}
	b.admin("approve", id)
	b.login(200)
	original := b.session
	b.s.Close()
	b.open()
	b.call("session", nil, 200)
	b.login(200)
	if original == b.session {
		t.Fatal("session not rotated")
	}
	active := b.session
	b.session = original
	b.call("session", nil, 401)
	b.session = active
	b.now = b.now.Add(24*time.Hour - time.Second)
	b.call("session", nil, 200)
	b.now = b.now.Add(time.Second)
	b.call("session", nil, 401)
	b.login(200)
	b.admin("revoke", id)
	b.call("session", nil, 401)
	b.login(401)
}

func TestExpiredAndReplayed(t *testing.T) {
	b := newBrowser(t)
	invite := b.admin("invite", "").Invitation
	b.now = b.now.Add(5 * time.Minute)
	b.call("register/begin", map[string]string{"invitation": invite}, 401)
	invite = b.admin("invite", "").Invitation
	response := b.response(b.begin(invite), Origin, true, true)
	flow := b.flow
	b.call("register/finish", response, 200)
	b.flow = flow
	b.call("register/finish", response, 401)
	b.admin("approve", keyID(b.id))
	response = b.response(b.begin(""), Origin, false, true)
	b.now = b.now.Add(ceremonyLife)
	b.call("login/finish", response, 401)
	response = b.response(b.begin(""), Origin, false, true)
	flow = b.flow
	b.call("login/finish", response, 200)
	b.flow = flow
	b.call("login/finish", response, 401)
}

func TestOriginVerificationAndCSRF(t *testing.T) {
	b := newBrowser(t)
	b.origin = "https://wrong.test"
	b.call("login/begin", nil, 403)
	b.origin = Origin
	b.call("register/finish", b.response(b.begin(b.admin("invite", "").Invitation), "https://wrong.test", true, true), 401)
	b.admin("approve", b.register(b.admin("invite", "").Invitation))
	b.call("login/finish", b.response(b.begin(""), "https://wrong.test", false, true), 401)
	b.call("login/finish", b.response(b.begin(""), Origin, false, false), 401)
	b.call("login/finish", b.response("wrong", Origin, false, true), 401)
	b.login(200)
	b.call("logout", nil, 401)
	b.csrf = b.call("session", nil, 200)["csrf"].(string)
	b.origin = "https://wrong.test"
	b.call("logout", nil, 403)
	b.origin = Origin
	old := b.session
	b.call("logout", nil, 200)
	b.session = old
	b.call("session", nil, 401)
}

func TestRecovery(t *testing.T) {
	b := newBrowser(t)
	b.admin("approve", b.register(b.admin("invite", "").Invitation))
	b.login(200)
	invite := b.admin("invite", "").Invitation
	challenge := b.begin("")
	replacement := b.admin("recover", "").Invitation
	b.call("session", nil, 401)
	b.call("login/finish", b.response(challenge, Origin, false, true), 401)
	b.call("register/begin", map[string]string{"invitation": invite}, 401)
	b.login(401)
	b.newKey()
	b.admin("approve", b.register(replacement))
	b.login(200)
	b.admin("logout-all", "")
	b.call("session", nil, 401)
}

func TestRateAndControl(t *testing.T) {
	b := newBrowser(t)
	for _, path := range []string{"invite", "approve", "recover", "revoke", "logout-all"} {
		b.call(path, nil, 404)
	}
	for range 30 {
		b.call("login/begin", struct{}{}, 200)
	}
	b.call("login/begin", struct{}{}, 429)
	b.now = b.now.Add(time.Minute)
	b.call("login/begin", struct{}{}, 200)
}

type auditOnly struct {
	httpserver.Dashboard
	service *Service
}

func (a auditOnly) AuditLogs(ctx context.Context, p httpserver.Page) ([]httpserver.AuditEvent, error) {
	return a.service.AuditLogs(ctx, p)
}

func TestDashboardSessionAndRejection(t *testing.T) {
	b := newBrowser(t)
	web := httpserver.NewWebServer("test-host", b.s.Lookup, auditOnly{service: b.s}, b.s.now)
	handler := b.s.Web(web.Handler)
	check := func(path string, status int) {
		t.Helper()
		r := httptest.NewRequest("GET", Origin+"/api/v1/"+path, nil)
		r.AddCookie(&http.Cookie{Name: httpserver.SessionCookie, Value: b.session})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s got %d", path, w.Code)
		}
		if status == 200 && !bytes.Contains(w.Body.Bytes(), []byte(`"event":"login"`)) {
			t.Fatal("missing login audit event")
		}
	}
	check("audit-logs", 401)
	id := b.register(b.admin("invite", "").Invitation)
	b.admin("reject", id)
	if _, err := b.s.admin(t.Context(), Command{"approve", id}); err == nil {
		t.Fatal("approved rejected key")
	}
	b.login(401)
	b.newKey()
	id = b.register(b.admin("invite", "").Invitation)
	b.admin("approve", id)
	b.login(200)
	check("audit-logs", 200)
	check("control", 404)
	check("ingest/system", 404)
	b.admin("revoke", id)
	check("audit-logs", 401)
}

func TestBadSignatureConsumesChallenge(t *testing.T) {
	b := newBrowser(t)
	b.admin("approve", b.register(b.admin("invite", "").Invitation))
	challenge := b.begin("")
	flow := b.flow
	response := b.response(challenge, Origin, false, true)
	response["response"].(map[string]any)["signature"] = "AQID"
	b.call("login/finish", response, 401)
	b.flow = flow
	b.call("login/finish", b.response(challenge, Origin, false, true), 401)
}

func TestConcurrentInvitation(t *testing.T) {
	b := newBrowser(t)
	invitation := b.admin("invite", "").Invitation
	results := make(chan error, 2)
	for range 2 {
		go func() { _, _, err := b.s.begin(t.Context(), true, invitation); results <- err }()
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatal("expected one invitation redemption")
	}
}

func TestRecoveryRollback(t *testing.T) {
	b := newBrowser(t)
	b.admin("approve", b.register(b.admin("invite", "").Invitation))
	b.login(200)
	if _, err := b.s.db.ExecContext(t.Context(), `CREATE TRIGGER fail_invite BEFORE INSERT ON auth_invitations BEGIN SELECT RAISE(ABORT,'test'); END`); err != nil {
		t.Fatal(err)
	}
	if result, err := b.s.admin(t.Context(), Command{Action: "recover"}); err == nil || result.Invitation != "" {
		t.Fatal("reported failed recovery as success")
	}
	b.call("session", nil, 200)
	b.login(200)
}

func TestRegistrationChecks(t *testing.T) {
	b := newBrowser(t)
	b.origin = ""
	b.call("login/begin", struct{}{}, 403)
	b.origin = Origin
	b.call("register/finish", b.response(b.begin(b.admin("invite", "").Invitation), Origin, true, false), 401)
	b.call("register/begin", map[string]string{"invitation": string(bytes.Repeat([]byte{'x'}, 43))}, 401)
	if len(b.admin("pending", "").Keys) != 0 {
		t.Fatal("unexpected pending key")
	}
}

func TestProductionOriginBinding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.sqlite")
	host := "dash.example.org"
	origin := "https://" + host
	open := func(host, origin string) (*Service, error) {
		return OpenProduction(t.Context(), path, host, origin, time.Now)
	}
	for _, pair := range [][2]string{{rpID, Origin}, {host, "http://" + host}, {host, origin + "/"}, {host, Origin}, {"a..b", "https://a..b"}} {
		if s, err := open(pair[0], pair[1]); err == nil {
			s.Close()
			t.Fatal("accepted invalid origin")
		}
	}
	s, err := open(host, origin)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []string{origin, Origin} {
		req := httptest.NewRequest("POST", origin+"/api/v1/auth/login/begin", bytes.NewReader([]byte("{}")))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", o)
		w := httptest.NewRecorder()
		s.Web(nil).ServeHTTP(w, req)
		if (o == origin && (w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(host)))) || (o != origin && w.Code != 403) {
			t.Fatal(w.Code)
		}
	}
	s.Close()
	if s, err := open("other.example.org", "https://other.example.org"); err == nil {
		s.Close()
		t.Fatal("changed origin")
	}
	if s, err := Open(t.Context(), path, time.Now); err == nil {
		s.Close()
		t.Fatal("test mode reused production credentials")
	}
}
