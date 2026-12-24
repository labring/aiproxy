#!/usr/bin/env bash
# Exercise the model layer against disposable SQL and Redis containers.
set -euo pipefail
cd "$(dirname "$0")/.."

binary=$(mktemp -d)
sql=
redis=
cleanup() {
    if [[ -n "$redis" ]]; then docker rm -fv "$redis" >/dev/null; fi
    if [[ -n "$sql" ]]; then docker rm -fv "$sql" >/dev/null; fi
    rm -f "$binary/model.test"
    rmdir "$binary"
}
trap cleanup EXIT

go test -tags mysql_integration -c -o "$binary/model.test" ./core/model
PROBE_PASSWORD=$(openssl rand -hex 16)
PROBE_USER=root
PROBE_DB=probe
port=2881
client=mysql
case "${1:-seekdb}" in
    seekdb)
        sql=$(docker run -d -p 127.0.0.1::2881 -e MODE=MINI -e ROOT_PASSWORD="$PROBE_PASSWORD" \
            oceanbase/seekdb@sha256:4db4961869d554313520d6081fca29265ba6da6db7313311bd8acbed771a956b)
        ;;
    mysql)
        port=3306
        sql=$(docker run -d -p 127.0.0.1::3306 -e MYSQL_ROOT_PASSWORD="$PROBE_PASSWORD" mysql:8.4)
        ;;
    oceanbase)
        client=obclient
        PROBE_USER=root@aptest
        sql=$(docker run -d -p 127.0.0.1::2881 -e MODE=MINI -e OB_SERVER_IP=127.0.0.1 \
            -e OB_SYS_PASSWORD="$(openssl rand -hex 16)" -e OB_TENANT_NAME=aptest \
            -e OB_TENANT_PASSWORD="$PROBE_PASSWORD" \
            oceanbase/oceanbase-ce@sha256:eaa2c3b3513fa21e4a658f197c1deb93c9d6b6eb742cfa5ef0f085f82b9cec54)
        ;;
    *) echo "Usage: $0 [seekdb|mysql|oceanbase]" >&2; exit 2 ;;
esac
redis=$(docker run -d -p 127.0.0.1::6379 redis:7-alpine)
probe_sql() {
    docker exec -e MYSQL_PWD="$PROBE_PASSWORD" "$sql" "$client" -h127.0.0.1 -P"$port" -u"$PROBE_USER" -e "$1"
}
for ((i=0; i<240; i++)); do
    if probe_sql "SELECT 1" >/dev/null 2>&1; then break; fi
    sleep 1
done
probe_sql "SELECT VERSION(), @@sql_mode; CREATE DATABASE probe CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;"
PROBE_SQL_PORT=$(docker port "$sql" "$port/tcp" | cut -d: -f2)
PROBE_REDIS_PORT=$(docker port "$redis" 6379/tcp | cut -d: -f2)
export PROBE_USER PROBE_DB PROBE_PASSWORD PROBE_SQL_PORT PROBE_REDIS_PORT
cd core/model
"$binary/model.test" -test.run '^TestMySQLIntegration$' -test.v -test.timeout 3m
