#!/bin/sh
# Isolated, synthetic fixtures only. Never reads DATABASE_URL or LINE secrets.
set -eu
cd "$(dirname "$0")/.."
PATH="/usr/local/go/bin:$HOME/go/bin:$PATH"
export PATH
root="$(mktemp -d /tmp/rydo-mvp-XXXXXX)"
pg="$(pg_config --bindir)"
redis="rydo-mvp-$(basename "$root")"
api_pid=
worker_pid=
cleanup() {
 if [ -n "$api_pid" ]; then kill -TERM "$api_pid" 2>/dev/null || true; wait "$api_pid" || true; fi
 if [ -n "$worker_pid" ]; then kill -TERM "$worker_pid" 2>/dev/null || true; wait "$worker_pid" || true; fi
 docker rm -f "$redis" >/dev/null 2>&1 || true
 "$pg/pg_ctl" -D "$root/db" -m fast -w stop >/dev/null 2>&1 || true
 rm -rf "$root"
}
trap cleanup EXIT
trap 'exit 1' INT TERM
mkdir -p verification/mvp-local
out="$PWD/verification/mvp-local"
redis_port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
docker run -d --name "$redis" -p "127.0.0.1:$redis_port:6379" redis:7-alpine redis-server --save '' --appendonly no >/dev/null
redis_addr="$(docker port "$redis" 6379)"
export RYDO_TEST_REDIS_ADDR="$redis_addr"
go vet ./... > "$out/go-vet.log" 2>&1
go test -count=1 -v ./... > "$out/full-tests.log" 2>&1
go test -race -count=1 ./... > "$out/race-tests.log" 2>&1
go build -buildvcs=false ./... > "$out/go-build.log" 2>&1
go build -buildvcs=false -o "$root/api" ./cmd/rydo-api
go build -buildvcs=false -o "$root/worker" ./cmd/rydo-worker
"$pg/initdb" -D "$root/db" -A trust --no-locale --encoding=UTF8 >/dev/null
"$pg/pg_ctl" -D "$root/db" -l "$root/postgres.log" -o "-c listen_addresses= -k $root" -w start >/dev/null
export DATABASE_URL="postgres:///postgres?host=$root&sslmode=disable"
migrate -path db/migrations -database "$DATABASE_URL" up
psql -Xq -v ON_ERROR_STOP=1 "$DATABASE_URL" -c "INSERT INTO line_inbox(event_id,command,sender_id,reply_token,status,finished_at) VALUES ('backup-fixture','unknown','','','ignored',now())"
psql -Xq -v ON_ERROR_STOP=1 "$DATABASE_URL" <<'SQL'
WITH rider AS (INSERT INTO users(line_user_id) VALUES('backup-synthetic-user') RETURNING id),
vehicle AS (INSERT INTO vehicles(user_id,name,km_per_liter,fuel_price_per_liter) SELECT id,'synthetic',40,35 FROM rider RETURNING id,user_id)
INSERT INTO daily_sessions(user_id,vehicle_id,work_date,distance_km,working_hours,snapshot_km_per_liter,snapshot_fuel_price,snapshot_maintenance_per_km)
SELECT user_id,id,'2026-01-01',100,8,40,35,0 FROM vehicle;
SQL
"$pg/pg_dump" "$DATABASE_URL" -Fc -f "$root/backup.dump"
"$pg/createdb" -h "$root" restored
"$pg/pg_restore" -h "$root" -d restored "$root/backup.dump"
test "$(psql -XAt "postgres:///restored?host=$root&sslmode=disable" -c 'SELECT count(*) FROM line_inbox')" = 1
test "$(psql -XAt "postgres:///restored?host=$root&sslmode=disable" -c 'SELECT distance_km FROM daily_sessions')" = 100.00
migrate -path db/migrations -database "$DATABASE_URL" down 1
test "$(psql -XAt "$DATABASE_URL" -c "SELECT to_regclass('line_inbox') IS NULL")" = t
migrate -path db/migrations -database "$DATABASE_URL" up
export LINE_WEBHOOK_ENABLED=true
export LINE_CHANNEL_SECRET=synthetic-local-secret
export LINE_CHANNEL_ACCESS_TOKEN=synthetic-local-access
export LIFF_URL=https://liff.line.me/synthetic
export REDIS_URL="redis://$redis_addr/0"
export WEB_APP_URL=http://127.0.0.1:18422
export JWT_SIGNING_KEY=synthetic-local-access-key-01234567890123456789
export PREVIEW_SIGNING_KEY=synthetic-local-preview-key-01234567890123456789
export LINE_LOGIN_CHANNEL_ID=synthetic-local-channel
export SHUTDOWN_TIMEOUT=2s
export PORT=18422
export WORKER_HEALTH_ADDR=127.0.0.1:18423
"$root/api" > "$out/api-lifecycle.log" 2>&1 &
api_pid=$!
"$root/worker" > "$out/worker-lifecycle.log" 2>&1 &
worker_pid=$!
# Bounded polling at one-second intervals for local process startup only.
for url in http://127.0.0.1:18422/health/ready http://127.0.0.1:18423/health/ready; do
 curl -fsS --retry 8 --retry-connrefused --retry-delay 1 "$url" >/dev/null
done
"$pg/pg_ctl" -D "$root/db" -m fast -w stop >/dev/null
test "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18422/health/ready)" = 503
test "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18423/health/ready)" = 503
"$pg/pg_ctl" -D "$root/db" -l "$root/postgres.log" -o "-c listen_addresses= -k $root" -w start >/dev/null
curl -fsS --retry 5 --retry-connrefused --retry-delay 1 http://127.0.0.1:18422/health/ready >/dev/null
docker stop "$redis" >/dev/null
test "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18423/health/ready)" = 503
test "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18422/health/ready)" = 200
docker start "$redis" >/dev/null
curl -fsS --retry 5 --retry-connrefused --retry-delay 1 http://127.0.0.1:18423/health/ready >/dev/null
kill -TERM "$worker_pid"
wait "$worker_pid"
worker_pid=
"$root/worker" >> "$out/worker-lifecycle.log" 2>&1 &
worker_pid=$!
curl -fsS --retry 5 --retry-connrefused --retry-delay 1 http://127.0.0.1:18423/health/ready >/dev/null
kill -TERM "$worker_pid"
wait "$worker_pid"
worker_pid=
kill -TERM "$api_pid"
wait "$api_pid"
api_pid=
printf '%s\n' 'PASS: vet, tests, race, build; migration rollback/reapply; dump/restore; API/worker readiness on Redis failure; worker restart and SIGTERM.'
