// Package linebot accepts minimal durable LINE events and processes replies.
package linebot

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	Secret, AccessToken, LIFFURL                          string
	Lease, ReplyTTL, RetryDelay, DispatchDelay, Retention time.Duration
	MaxAttempts                                           int
}

func (c Config) Validate() error {
	u, e := url.Parse(c.LIFFURL)
	if e != nil || u.Scheme != "https" || u.Host != "liff.line.me" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path == "" || c.Secret == "" || c.AccessToken == "" || c.Lease < 10*time.Second || c.ReplyTTL <= 0 || c.ReplyTTL > time.Minute || c.RetryDelay <= 0 || c.DispatchDelay <= 0 || c.Retention < 24*time.Hour || c.MaxAttempts < 1 || c.MaxAttempts > 10 {
		return errors.New("invalid LINE configuration")
	}
	return nil
}

type Service struct {
	DB       *pgxpool.Pool
	Config   Config
	Client   *http.Client
	now      func() time.Time
	endpoint string
}

func New(db *pgxpool.Pool, c Config) (*Service, error) {
	if e := c.Validate(); e != nil {
		return nil, e
	}
	return &Service{DB: db, Config: c, Client: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, now: time.Now}, nil
}

func (s *Service) Webhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if e != nil {
		w.WriteHeader(413)
		return
	}
	signature, e := base64.StdEncoding.DecodeString(r.Header.Get("X-Line-Signature"))
	m := hmac.New(sha256.New, []byte(s.Config.Secret))
	m.Write(body)
	if e != nil || !hmac.Equal(signature, m.Sum(nil)) {
		w.WriteHeader(401)
		return
	}
	var payload struct {
		Events []struct {
			ID     string `json:"webhookEventId"`
			Type   string `json:"type"`
			Token  string `json:"replyToken"`
			Source struct {
				Type   string `json:"type"`
				UserID string `json:"userId"`
			} `json:"source"`
			Message struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"message"`
		} `json:"events"`
	}
	if e = json.Unmarshal(body, &payload); e != nil {
		w.WriteHeader(400)
		return
	}
	for _, v := range payload.Events {
		if v.ID == "" || len(v.ID) > 128 || len(v.Token) > 1024 || len(v.Source.UserID) > 256 {
			w.WriteHeader(400)
			return
		}
	}
	tx, e := s.DB.Begin(ctx)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback(context.Background())
	for _, v := range payload.Events {
		command := "unknown"
		switch strings.TrimSpace(v.Message.Text) {
		case "วันนี้", "บันทึก", "รายงาน", "ช่วยเหลือ":
			command = strings.TrimSpace(v.Message.Text)
		}
		state := "pending"
		token := v.Token
		sender := v.Source.UserID
		if v.Type != "message" || v.Message.Type != "text" || v.Source.Type != "user" || sender == "" || token == "" {
			state = "ignored"
			token = ""
			sender = ""
		}
		_, e = tx.Exec(ctx, `INSERT INTO line_inbox(event_id,command,sender_id,reply_token,status,finished_at) VALUES($1,$2,$3,$4,$5,CASE WHEN $5='ignored' THEN now() END) ON CONFLICT(event_id) DO NOTHING`, v.ID, command, sender, token, state)
		if e != nil {
			w.WriteHeader(503)
			return
		}
	}
	if e = tx.Commit(ctx); e != nil {
		w.WriteHeader(503)
		return
	}
	w.WriteHeader(200)
}

type claim struct {
	ID, ClaimID, Command, Token string
	Received                    time.Time
	Attempts                    int
}

func (s *Service) claim(ctx context.Context, id string) (claim, bool, error) {
	var c claim
	e := s.DB.QueryRow(ctx, `UPDATE line_inbox SET status='processing',claim_id=$2,lease_until=now()+$3::bigint*interval '1 millisecond',attempts=attempts+1 WHERE event_id=$1 AND ((status='pending' AND next_attempt_at<=now()) OR (status='processing' AND lease_until<now())) RETURNING event_id,claim_id::text,command,reply_token,received_at,attempts`, id, uuid.NewString(), s.Config.Lease.Milliseconds()).Scan(&c.ID, &c.ClaimID, &c.Command, &c.Token, &c.Received, &c.Attempts)
	if errors.Is(e, pgx.ErrNoRows) {
		return c, false, nil
	}
	return c, e == nil, e
}
func (s *Service) finish(ctx context.Context, c claim, state string) error {
	_, e := s.DB.Exec(ctx, `UPDATE line_inbox SET status=$3,lease_until=NULL,claim_id=NULL,next_attempt_at=now()+$4::bigint*interval '1 millisecond',reply_token=CASE WHEN $3='pending' THEN reply_token ELSE '' END,sender_id=CASE WHEN $3='pending' THEN sender_id ELSE '' END,finished_at=CASE WHEN $3='pending' THEN NULL ELSE now() END WHERE event_id=$1 AND claim_id=$2::uuid AND lease_until>now()`, c.ID, c.ClaimID, state, (s.Config.RetryDelay * time.Duration(c.Attempts)).Milliseconds())
	return e
}
func (s *Service) message(command string) string {
	switch command {
	case "วันนี้":
		return "ดูผลวันนี้ใน LIFF หลังเข้าสู่ระบบ: " + s.Config.LIFFURL + "/today"
	case "บันทึก":
		return "กรอกและยืนยันบันทึกใน LIFF: " + s.Config.LIFFURL + "/record"
	case "รายงาน":
		return "ดูประวัติและรายงานส่วนตัวใน LIFF: " + s.Config.LIFFURL + "/report"
	default:
		return "เลือก วันนี้ / บันทึก / รายงาน หรือเปิด LIFF เพื่อกรอกและยืนยันข้อมูล: " + s.Config.LIFFURL
	}
}
func (s *Service) Process(ctx context.Context, id string) error {
	c, ok, e := s.claim(ctx, id)
	if e != nil || !ok {
		return e
	}
	state := "failed"
	if c.Attempts > s.Config.MaxAttempts {
		return s.finish(ctx, c, state)
	}
	if s.now().Sub(c.Received) >= s.Config.ReplyTTL {
		return s.finish(ctx, c, "expired")
	}
	body, _ := json.Marshal(map[string]any{"replyToken": c.Token, "messages": []any{map[string]string{"type": "text", "text": s.message(c.Command)}}})
	endpoint := s.endpoint
	if endpoint == "" {
		endpoint = "https://api.line.me/v2/bot/message/reply"
	}
	sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r, e := http.NewRequestWithContext(sendCtx, "POST", endpoint, bytes.NewReader(body))
	if e != nil {
		return e
	}
	r.Header.Set("Authorization", "Bearer "+s.Config.AccessToken)
	r.Header.Set("Content-Type", "application/json")
	response, e := s.Client.Do(r)
	if e != nil {
		state = "ambiguous"
	} else {
		io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		response.Body.Close()
		switch {
		case response.StatusCode == 200:
			state = "done"
		case response.StatusCode == 400:
			state = "expired"
		case response.StatusCode == 429 && c.Attempts < s.Config.MaxAttempts:
			state = "pending"
		case response.StatusCode >= 500:
			state = "ambiguous"
		}
	}
	return s.finish(ctx, c, state)
}
func (s *Service) Cleanup(ctx context.Context) error {
	tx, e := s.DB.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(context.Background())
	if _, e = tx.Exec(ctx, `UPDATE line_inbox SET status='expired',reply_token='',sender_id='',claim_id=NULL,lease_until=NULL,finished_at=now() WHERE status IN ('pending','processing') AND received_at<now()-$1::bigint*interval '1 millisecond' AND (lease_until IS NULL OR lease_until<now())`, s.Config.ReplyTTL.Milliseconds()); e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, `DELETE FROM line_inbox WHERE finished_at < now()-$1::bigint*interval '1 millisecond'`, s.Config.Retention.Milliseconds()); e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, `DELETE FROM session_requests WHERE expires_at<now()`); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
