package connector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
)

func TestNormalizeSessionID(t *testing.T) {
	got, err := NormalizeSessionID(" 6F1C2A3B-1111-4222-8333-444455556666 ")
	if err != nil || got != "6f1c2a3b-1111-4222-8333-444455556666" {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{"", "-x", "a b", "ä", "a/b", strings.Repeat("a", 101)} {
		if _, err := NormalizeSessionID(bad); err == nil {
			t.Errorf("%q: kein Fehler", bad)
		}
	}
}

func TestPortalIDRoundTrip(t *testing.T) {
	s, ok := sessionFromPortal(sessionPortalID("abc-1"))
	if !ok || s != "abc-1" {
		t.Fatalf("got %q %v", s, ok)
	}
	if _, ok := sessionFromPortal("s:"); ok {
		t.Fatal("leere Sitzung akzeptiert")
	}
	if _, ok := sessionFromPortal("other"); ok {
		t.Fatal("fremdes Portal akzeptiert")
	}
}

func TestNames(t *testing.T) {
	if GhostName("messenger") != "Claude · messenger" || GhostName(" ") != "Claude" {
		t.Fatal(GhostName("messenger"))
	}
	if RoomName("", "messenger") != "Claude · messenger" || RoomName("Netz bauen", "messenger") != "Netz bauen" {
		t.Fatal("RoomName")
	}
}

func TestRowValidate(t *testing.T) {
	r := Row{SessionID: "ABC", Project: "messenger", Role: RoleTool, Text: "  🔧 Bash: flutter test "}
	if err := r.Validate(); err != nil || r.SessionID != "abc" || r.Text != "🔧 Bash: flutter test" {
		t.Fatalf("%+v %v", r, err)
	}
	if err := (&Row{SessionID: "abc", Role: RoleUser, Text: " "}).Validate(); err == nil {
		t.Fatal("leerer Prompt akzeptiert")
	}
	if err := (&Row{SessionID: "abc", Role: RoleIdle}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (&Row{SessionID: "abc", Role: "system", Text: "x"}).Validate(); err == nil {
		t.Fatal("unbekannte Rolle akzeptiert")
	}
}

func TestTruncateText(t *testing.T) {
	if TruncateText("äöü", 3) != "äöü" {
		t.Fatal("ohne Kürzung verändert")
	}
	got := TruncateText("äöüß", 3)
	if !strings.HasPrefix(got, "äöü\n\n…") {
		t.Fatalf("got %q", got)
	}
}

func TestConvertText(t *testing.T) {
	cm := convertText("**fett**", event.MsgText, true)
	c := cm.Parts[0].Content
	if c.MsgType != event.MsgText || !strings.Contains(c.FormattedBody, "<strong>fett</strong>") {
		t.Fatalf("%+v", c)
	}
	cm = convertText("🔧 Bash: ls", event.MsgNotice, false)
	if c := cm.Parts[0].Content; c.MsgType != event.MsgNotice || c.FormattedBody != "" || c.Body != "🔧 Bash: ls" {
		t.Fatalf("%+v", c)
	}
}

func TestInboxPollFiltersAndCursor(t *testing.T) {
	in := NewInbox(time.Hour)
	in.Push("a", "eins", "$1", time.Now())
	in.Push("b", "zwei", "$2", time.Now())
	msgs, cur := in.Poll(context.Background(), map[string]bool{"a": true}, in.Boot(), 0, 0)
	if len(msgs) != 1 || msgs[0].Text != "eins" || cur != 2 {
		t.Fatalf("%+v %d", msgs, cur)
	}
	msgs, _ = in.Poll(context.Background(), map[string]bool{"a": true}, in.Boot(), cur, 0)
	if len(msgs) != 0 {
		t.Fatalf("schon gesehen: %+v", msgs)
	}
	// Anderer Boot (Bridge neu gestartet): von vorn.
	msgs, _ = in.Poll(context.Background(), nil, "alt", 99, 0)
	if len(msgs) != 2 {
		t.Fatalf("nach Neustart: %+v", msgs)
	}
}

func TestInboxPollWaitsForPush(t *testing.T) {
	in := NewInbox(time.Hour)
	done := make(chan []InboxMessage)
	go func() {
		msgs, _ := in.Poll(context.Background(), map[string]bool{"a": true}, in.Boot(), 0, 5*time.Second)
		done <- msgs
	}()
	time.Sleep(50 * time.Millisecond)
	in.Push("b", "fremd", "$0", time.Now())
	in.Push("a", "hallo", "$1", time.Now())
	select {
	case msgs := <-done:
		if len(msgs) != 1 || msgs[0].Text != "hallo" {
			t.Fatalf("%+v", msgs)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Poll wurde nicht geweckt")
	}
}

func TestInboxTTLAndMax(t *testing.T) {
	now := time.Now()
	in := NewInbox(time.Hour)
	in.Now = func() time.Time { return now }
	in.Push("a", "alt", "$1", now.Add(-2*time.Hour))
	in.Push("a", "neu", "$2", now)
	msgs, _ := in.Poll(context.Background(), nil, in.Boot(), 0, 0)
	if len(msgs) != 1 || msgs[0].Text != "neu" {
		t.Fatalf("TTL: %+v", msgs)
	}
	in.Max = 2
	for i := 0; i < 5; i++ {
		in.Push("a", "x", "$x", now)
	}
	msgs, _ = in.Poll(context.Background(), nil, in.Boot(), 0, 0)
	if len(msgs) != 2 {
		t.Fatalf("Max: %d", len(msgs))
	}
}

type fakeSink struct {
	mu        sync.Mutex
	rows      []Row
	delivered []InboxMessage
}

func (f *fakeSink) HandleRows(ctx context.Context, rows []Row) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = append(f.rows, rows...)
	return nil
}

func (f *fakeSink) Delivered(msgs []InboxMessage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivered = append(f.delivered, msgs...)
}

// Kein echtes Token: zur Laufzeit gebaut, damit Secret-Scanner nicht anschlagen.
var testToken = strings.Repeat("test-", 8)

func newTestAPI(sink RowSink) (*API, *httptest.Server) {
	in := NewInbox(time.Hour)
	api := NewAPI(testToken, in, func(context.Context) (RowSink, error) {
		if sink == nil {
			return nil, ErrNoLogin
		}
		return sink, nil
	})
	return api, httptest.NewServer(api.Handler())
}

func do(t *testing.T, method, url, token, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, sb.String()
}

func TestAPIAuth(t *testing.T) {
	_, srv := newTestAPI(&fakeSink{})
	defer srv.Close()
	if code, _ := do(t, "GET", srv.URL+"/api/v1/health", "", ""); code != 401 {
		t.Fatalf("ohne Token: %d", code)
	}
	if code, _ := do(t, "GET", srv.URL+"/api/v1/health", "falsch", ""); code != 401 {
		t.Fatalf("falsches Token: %d", code)
	}
	if code, body := do(t, "GET", srv.URL+"/api/v1/health", testToken, ""); code != 200 || !strings.Contains(body, `"logged_in":true`) {
		t.Fatalf("%d %s", code, body)
	}
}

func TestAPIRows(t *testing.T) {
	sink := &fakeSink{}
	_, srv := newTestAPI(sink)
	defer srv.Close()
	body := `{"rows":[{"session_id":"S1","project":"messenger","role":"user","text":"Hallo"},{"session_id":"s1","role":"assistant","text":"Hi"}]}`
	code, resp := do(t, "POST", srv.URL+"/api/v1/rows", testToken, body)
	if code != 200 || !strings.Contains(resp, `"accepted":2`) {
		t.Fatalf("%d %s", code, resp)
	}
	if len(sink.rows) != 2 || sink.rows[0].SessionID != "s1" {
		t.Fatalf("%+v", sink.rows)
	}
	if code, _ := do(t, "POST", srv.URL+"/api/v1/rows", testToken, `{"rows":[{"session_id":"s1","role":"x","text":"a"}]}`); code != 400 {
		t.Fatalf("ungültige Rolle: %d", code)
	}
	if code, _ := do(t, "POST", srv.URL+"/api/v1/rows", testToken, `{"rows":[]}`); code != 400 {
		t.Fatalf("leer: %d", code)
	}
}

func TestAPIRowsWithoutLogin(t *testing.T) {
	_, srv := newTestAPI(nil)
	defer srv.Close()
	code, _ := do(t, "POST", srv.URL+"/api/v1/rows", testToken, `{"rows":[{"session_id":"s1","role":"user","text":"a"}]}`)
	if code != 503 {
		t.Fatalf("%d", code)
	}
}

func TestAPIInbox(t *testing.T) {
	sink := &fakeSink{}
	api, srv := newTestAPI(sink)
	defer srv.Close()
	api.Inbox.Push("s1", "Antwort aus Matrix", "$ev", time.Now())
	code, body := do(t, "GET", srv.URL+"/api/v1/inbox?session=S1&after=0&wait=1", testToken, "")
	if code != 200 || !strings.Contains(body, "Antwort aus Matrix") || !strings.Contains(body, `"cursor":1`) {
		t.Fatalf("%d %s", code, body)
	}
	if len(sink.delivered) != 1 || sink.delivered[0].EventID != "$ev" {
		t.Fatalf("Lesebestätigung: %+v", sink.delivered)
	}
	start := time.Now()
	code, body = do(t, "GET", srv.URL+"/api/v1/inbox?session=s2&wait=1&boot="+api.Inbox.Boot(), testToken, "")
	if code != 200 || !strings.Contains(body, `"messages":[]`) || time.Since(start) < 900*time.Millisecond {
		t.Fatalf("Long-Poll: %d %s nach %s", code, body, time.Since(start))
	}
	if code, _ := do(t, "GET", srv.URL+"/api/v1/inbox?session=a%20b", testToken, ""); code != 400 {
		t.Fatalf("ungültige Sitzung: %d", code)
	}
}
