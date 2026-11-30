package linebot

import (
	"testing"
	"time"
)

func TestRuntimeConfiguration(t *testing.T) {
	for k, v := range map[string]string{"LINE_CHANNEL_SECRET": "synthetic-secret", "LINE_CHANNEL_ACCESS_TOKEN": "synthetic-access", "LIFF_URL": "https://liff.line.me/test", "LINE_LEASE": "12s", "LINE_RETENTION": "48h", "LINE_MAX_ATTEMPTS": "3"} {
		t.Setenv(k, v)
	}
	c, e := FromEnv()
	if e != nil || c.Lease != 12*time.Second || c.Retention != 48*time.Hour || c.MaxAttempts != 3 {
		t.Fatal(c, e)
	}
	for k, v := range map[string]string{"LINE_LEASE": "1s", "LINE_RETENTION": "1h", "LINE_MAX_ATTEMPTS": "0", "LINE_REPLY_TTL": "2m", "LINE_RETRY_DELAY": "bad", "LIFF_URL": "http://bad.test"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, e := FromEnv(); e == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}
