package linebot

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

func DurationEnv(name string, fallback time.Duration) (time.Duration, error) {
	v := os.Getenv(name)
	if v == "" {
		return fallback, nil
	}
	d, e := time.ParseDuration(v)
	if e != nil || d <= 0 {
		return 0, fmt.Errorf("invalid %s", name)
	}
	return d, nil
}
func FromEnv() (Config, error) {
	c := Config{Secret: os.Getenv("LINE_CHANNEL_SECRET"), AccessToken: os.Getenv("LINE_CHANNEL_ACCESS_TOKEN"), LIFFURL: os.Getenv("LIFF_URL"), MaxAttempts: 3}
	for _, v := range []struct {
		name     string
		dst      *time.Duration
		fallback time.Duration
	}{{"LINE_LEASE", &c.Lease, 15 * time.Second}, {"LINE_REPLY_TTL", &c.ReplyTTL, 55 * time.Second}, {"LINE_RETRY_DELAY", &c.RetryDelay, 2 * time.Second}, {"LINE_DISPATCH_DELAY", &c.DispatchDelay, 5 * time.Second}, {"LINE_RETENTION", &c.Retention, 30 * 24 * time.Hour}} {
		d, e := DurationEnv(v.name, v.fallback)
		if e != nil {
			return c, e
		}
		*v.dst = d
	}
	if v := os.Getenv("LINE_MAX_ATTEMPTS"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil {
			return c, fmt.Errorf("invalid LINE_MAX_ATTEMPTS")
		}
		c.MaxAttempts = n
	}
	return c, c.Validate()
}
