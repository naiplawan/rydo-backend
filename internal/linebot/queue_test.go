package linebot

import (
	"context"
	"github.com/hibiken/asynq"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestRedisRecoveryAndLostQueueJob(t *testing.T) {
	addr := os.Getenv("RYDO_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("isolated Redis address not supplied")
	}
	s := fixture(t)
	ctx := context.Background()
	post(s, event("recover", "บันทึก"), true)
	bad := asynq.NewClient(asynq.RedisClientOpt{Addr: "127.0.0.1:1"})
	defer bad.Close()
	if e := s.Relay(ctx, bad); e == nil {
		t.Fatal("Redis failure hidden")
	}
	if status(t, "recover") != "pending" {
		t.Fatal("Redis outage lost durable event")
	}
	time.Sleep(5 * time.Millisecond)
	opt := asynq.RedisClientOpt{Addr: addr}
	client := asynq.NewClient(opt)
	defer client.Close()
	if e := s.Relay(ctx, client); e != nil {
		t.Fatal(e)
	}
	inspector := asynq.NewInspector(opt)
	defer inspector.Close()
	tasks, e := inspector.ListPendingTasks("default")
	if e != nil || len(tasks) != 1 {
		t.Fatal("not dispatched", e, len(tasks))
	}
	if string(tasks[0].Payload) != "recover" {
		t.Fatal("queue stores more than inbox ID")
	}
	if e = inspector.DeleteTask("default", tasks[0].ID); e != nil {
		t.Fatal(e)
	}
	time.Sleep(5 * time.Millisecond)
	if e = s.Relay(ctx, client); e != nil {
		t.Fatal(e)
	}
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(200) }))
	defer server.Close()
	s.endpoint = server.URL
	worker := asynq.NewServer(opt, asynq.Config{Concurrency: 2, ShutdownTimeout: time.Second, TaskCheckInterval: 10 * time.Millisecond})
	if e = worker.Start(s.Handler()); e != nil {
		t.Fatal(e)
	}
	defer worker.Shutdown()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) && status(t, "recover") != "done" {
		time.Sleep(10 * time.Millisecond)
	}
	if status(t, "recover") != "done" || calls.Load() != 1 {
		t.Fatal("worker did not recover")
	}
	client.EnqueueContext(ctx, asynq.NewTask("line:reply", []byte("recover")))
	time.Sleep(100 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatal("duplicate delivered")
	}
}
