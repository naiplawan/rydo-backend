package main

import (
	"net/http"
	"rydo-backend/internal/linebot"
)

func withWebhook(base http.Handler, s *linebot.Service) http.Handler {
	if s == nil {
		return base
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /webhooks/line", s.Webhook)
	mux.Handle("/", base)
	return mux
}
