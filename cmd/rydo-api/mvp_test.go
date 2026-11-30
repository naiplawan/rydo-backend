package main

import (
	"context"
	"net/http/httptest"
	"rydo-backend/internal/linebot"
	"strings"
	"testing"
)

func TestWebhookMountedAndDisabled(t *testing.T) {
	base := newRouter(func(context.Context) error { return nil })
	for _, tc := range []struct {
		s    *linebot.Service
		want int
	}{{nil, 404}, {&linebot.Service{Config: linebot.Config{Secret: "synthetic-secret"}}, 401}} {
		w := httptest.NewRecorder()
		withWebhook(base, tc.s).ServeHTTP(w, httptest.NewRequest("POST", "/webhooks/line", strings.NewReader("{")))
		if w.Code != tc.want {
			t.Fatal(w.Code, tc.want)
		}
	}
}
