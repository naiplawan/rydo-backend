package linebot

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var testDB *pgxpool.Pool

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	dir, err := os.MkdirTemp("", "rydo-pilot-pg-")
	if err != nil {
		panic(err)
	}
	bin, err := exec.Command("pg_config", "--bindir").Output()
	if err != nil {
		panic(err)
	}
	pg := strings.TrimSpace(string(bin))
	run := func(name string, args ...string) {
		out, e := exec.Command(filepath.Join(pg, name), args...).CombinedOutput()
		if e != nil {
			panic(fmt.Sprintf("%s: %s: %v", name, out, e))
		}
	}
	run("initdb", "-D", dir+"/db", "-A", "trust", "--no-locale", "--encoding=UTF8")
	run("pg_ctl", "-D", dir+"/db", "-l", dir+"/postgres.log", "-o", "-c listen_addresses= -k "+dir, "-w", "start")
	cleanup := func() {
		exec.Command(filepath.Join(pg, "pg_ctl"), "-D", dir+"/db", "-m", "fast", "-w", "stop").Run()
		os.RemoveAll(dir)
	}
	testDB, err = pgxpool.New(context.Background(), "postgres:///postgres?host="+dir+"&sslmode=disable")
	if err != nil {
		cleanup()
		panic(err)
	}
	files, _ := filepath.Glob("../../db/migrations/*.up.sql")
	for _, file := range files {
		body, e := os.ReadFile(file)
		if e != nil {
			panic(e)
		}
		if _, e = testDB.Exec(context.Background(), string(body)); e != nil {
			testDB.Close()
			cleanup()
			panic(e)
		}
	}
	code := m.Run()
	testDB.Close()
	cleanup()
	os.Exit(code)
}

func fixture(t *testing.T) *Service {
	t.Helper()
	if _, e := testDB.Exec(context.Background(), "TRUNCATE line_inbox"); e != nil {
		t.Fatal(e)
	}
	return &Service{DB: testDB, Config: Config{Secret: "synthetic-secret", AccessToken: "synthetic-access", LIFFURL: "https://liff.line.me/test", Lease: time.Second, ReplyTTL: 55 * time.Second, RetryDelay: time.Millisecond, DispatchDelay: time.Millisecond, MaxAttempts: 2, Retention: 24 * time.Hour}, Client: &http.Client{Timeout: time.Second}, now: time.Now}
}
func event(id, text string) string {
	return fmt.Sprintf(`{"events":[{"webhookEventId":%q,"type":"message","replyToken":"synthetic-reply","source":{"type":"user","userId":"synthetic-user"},"message":{"type":"text","text":%q}}]}`, id, text)
}
func post(s *Service, body string, valid bool) int {
	r := httptest.NewRequest("POST", "/webhooks/line", strings.NewReader(body))
	if valid {
		m := hmac.New(sha256.New, []byte(s.Config.Secret))
		m.Write([]byte(body))
		r.Header.Set("X-Line-Signature", base64.StdEncoding.EncodeToString(m.Sum(nil)))
	}
	w := httptest.NewRecorder()
	s.Webhook(w, r)
	return w.Code
}
func status(t *testing.T, id string) string {
	t.Helper()
	var v string
	if e := testDB.QueryRow(context.Background(), "SELECT status FROM line_inbox WHERE event_id=$1", id).Scan(&v); e != nil {
		t.Fatal(e)
	}
	return v
}
func TestSignatureDurabilityAndNormalization(t *testing.T) {
	s := fixture(t)
	if n := post(s, "{", false); n != 401 {
		t.Fatalf("signature before parse: %d", n)
	}
	if n := post(s, "{", true); n != 400 {
		t.Fatal(n)
	}
	for i := 0; i < 2; i++ {
		if n := post(s, event("one", "รายได้ 999999"), true); n != 200 {
			t.Fatal(n)
		}
	}
	var count int
	var command string
	testDB.QueryRow(context.Background(), "SELECT count(*),min(command) FROM line_inbox").Scan(&count, &command)
	if count != 1 || command != "unknown" {
		t.Fatalf("dedup/minimization: %d %s", count, command)
	}
	closed, _ := pgxpool.New(context.Background(), testDB.Config().ConnString())
	closed.Close()
	s.DB = closed
	if n := post(s, event("two", "วันนี้"), true); n != 503 {
		t.Fatal(n)
	}
}
func TestClaimsRecoveryAndStaleFinalize(t *testing.T) {
	s := fixture(t)
	post(s, event("lease", "วันนี้"), true)
	ctx := context.Background()
	a, ok, e := s.claim(ctx, "lease")
	if e != nil || !ok {
		t.Fatal(e)
	}
	if _, ok, e = s.claim(ctx, "lease"); e != nil || ok {
		t.Fatal("concurrent claim", e)
	}
	testDB.Exec(ctx, "UPDATE line_inbox SET lease_until=now()-interval '1 second' WHERE event_id='lease'")
	b, ok, e := s.claim(ctx, "lease")
	if e != nil || !ok {
		t.Fatal(e)
	}
	if e = s.finish(ctx, a, "done"); e != nil {
		t.Fatal(e)
	}
	if status(t, "lease") != "processing" {
		t.Fatal("stale owner finalized")
	}
	if e = s.finish(ctx, b, "done"); e != nil {
		t.Fatal(e)
	}
	if status(t, "lease") != "done" {
		t.Fatal("new claim failed")
	}
	var token string
	testDB.QueryRow(ctx, "SELECT reply_token FROM line_inbox WHERE event_id='lease'").Scan(&token)
	if token != "" {
		t.Fatal("token retained")
	}
}
func TestReplyOutcomesAndNoPush(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		want string
	}{{"success", 200, "done"}, {"expired", 400, "expired"}, {"ambiguous", 502, "ambiguous"}, {"retry", 429, "pending"}} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			post(s, event(tc.name, "วันนี้"), true)
			var calls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != "/v2/bot/message/reply" {
					t.Error("unexpected push")
				}
				var b bytes.Buffer
				b.ReadFrom(r.Body)
				if !strings.Contains(b.String(), "synthetic-reply") || strings.Contains(b.String(), "999999") {
					t.Error("bad reply")
				}
				w.WriteHeader(tc.code)
			}))
			defer server.Close()
			s.endpoint = server.URL + "/v2/bot/message/reply"
			if e := s.Process(context.Background(), tc.name); e != nil {
				t.Fatal(e)
			}
			if status(t, tc.name) != tc.want {
				t.Fatal(status(t, tc.name))
			}
			if tc.code == 429 {
				time.Sleep(3 * time.Millisecond)
				s.Process(context.Background(), tc.name)
				if status(t, tc.name) != "failed" {
					t.Fatal("retry not bounded")
				}
			} else {
				s.Process(context.Background(), tc.name)
				if calls.Load() != 1 {
					t.Fatal("duplicate visible action")
				}
			}
		})
	}
	s := fixture(t)
	post(s, event("old", "บันทึก"), true)
	testDB.Exec(context.Background(), "UPDATE line_inbox SET received_at=now()-interval '2 minutes'")
	s.endpoint = "http://127.0.0.1:1"
	if e := s.Process(context.Background(), "old"); e != nil || status(t, "old") != "expired" {
		t.Fatal("old token not terminal", e)
	}
}
func TestCommandsAndRetention(t *testing.T) {
	s := fixture(t)
	for _, command := range []string{"วันนี้", "บันทึก", "รายงาน", "ช่วยเหลือ", "unknown"} {
		v := s.message(command)
		if !strings.Contains(v, "https://liff.line.me/test") || strings.ContainsAny(v, "0123456789") {
			t.Fatalf("unsafe reply %s", v)
		}
	}
	post(s, event("terminal", "ช่วยเหลือ"), true)
	post(s, event("pending", "วันนี้"), true)
	testDB.Exec(context.Background(), "UPDATE line_inbox SET status='done',finished_at=now()-interval '2 days' WHERE event_id='terminal'")
	if e := s.Cleanup(context.Background()); e != nil {
		t.Fatal(e)
	}
	var n int
	testDB.QueryRow(context.Background(), "SELECT count(*) FROM line_inbox").Scan(&n)
	if n != 1 {
		t.Fatal("retention removed pending or kept old terminal", n)
	}
}

func TestCleanupExpiresAbandonedTokens(t *testing.T) {
	s := fixture(t)
	post(s, event("abandoned", "วันนี้"), true)
	testDB.Exec(context.Background(), "UPDATE line_inbox SET received_at=now()-interval '2 minutes'")
	if e := s.Cleanup(context.Background()); e != nil {
		t.Fatal(e)
	}
	var token, state string
	testDB.QueryRow(context.Background(), "SELECT reply_token,status FROM line_inbox WHERE event_id='abandoned'").Scan(&token, &state)
	if token != "" || state != "expired" {
		t.Fatal("expired token retained", state)
	}
}

// Catches command destinations diverging from the assigned Rich Menu contract.
func TestCommandLinksMatchRichMenu(t *testing.T) {
	s := &Service{Config: Config{LIFFURL: "https://liff.line.me/test"}}
	for _, tc := range []struct{ command, want string }{
		{"วันนี้", "https://liff.line.me/test/today"},
		{"บันทึก", "https://liff.line.me/test/record"},
		{"รายงาน", "https://liff.line.me/test/report"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			got := s.message(tc.command)
			if link := got[strings.LastIndex(got, " ")+1:]; link != tc.want {
				t.Fatalf("reply link = %q, want %q", link, tc.want)
			}
		})
	}
}

func TestCommitFailureNeverAcknowledgesOrPersistsPartialBatch(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	_, e := testDB.Exec(ctx, `CREATE FUNCTION reject_test_event() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.event_id='commit-fail' THEN RAISE EXCEPTION 'synthetic commit failure'; END IF; RETURN NEW; END $$; CREATE CONSTRAINT TRIGGER reject_test_event AFTER INSERT ON line_inbox DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_test_event()`)
	if e != nil {
		t.Fatal(e)
	}
	defer testDB.Exec(ctx, `DROP TRIGGER reject_test_event ON line_inbox; DROP FUNCTION reject_test_event()`)
	batch := strings.TrimSuffix(event("first", "วันนี้"), "]}") + "," + strings.TrimPrefix(event("commit-fail", "บันทึก"), `{"events":[`)
	if n := post(s, batch, true); n != 503 {
		t.Fatal("commit failure acknowledged", n)
	}
	var n int
	testDB.QueryRow(ctx, "SELECT count(*) FROM line_inbox").Scan(&n)
	if n != 0 {
		t.Fatal("partial batch persisted", n)
	}
}

func TestDisconnectedReplyIsAmbiguousAndNotRetried(t *testing.T) {
	s := fixture(t)
	post(s, event("disconnect", "รายงาน"), true)
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		conn, _, e := w.(http.Hijacker).Hijack()
		if e != nil {
			t.Error(e)
			return
		}
		conn.Close()
	}))
	defer server.Close()
	s.endpoint = server.URL
	if e := s.Process(context.Background(), "disconnect"); e != nil {
		t.Fatal(e)
	}
	if status(t, "disconnect") != "ambiguous" {
		t.Fatal("unknown delivery asserted as success")
	}
	s.Process(context.Background(), "disconnect")
	if calls.Load() != 1 {
		t.Fatal("ambiguous delivery retried")
	}
}
