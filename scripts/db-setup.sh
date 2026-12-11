#!/usr/bin/env bash
# scripts/db-setup.sh: prepare the local database servers gocake is tested on.
#
# Operator-owned; run once, outside the sandbox, by someone who administers the
# local servers. It creates one role named gocake on PostgreSQL and on
# MySQL/MariaDB. The role may create and drop databases whose names start with
# "gocake_" and nothing else, so test runs cannot touch other data.
#
#   scripts/db-setup.sh          create or update the role on both servers
#   scripts/db-setup.sh check    only test that both servers accept the role
#
# Settings (environment, with defaults; scripts/env.sh exports the same ones):
#   GOCAKE_DB_PASSWORD   gocake
#   GOCAKE_PG_HOST       127.0.0.1      GOCAKE_PG_PORT     5432
#   GOCAKE_MYSQL_HOST    127.0.0.1      GOCAKE_MYSQL_PORT  3306
#
# The servers must listen on localhost only: the default password is public.

set -u
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=scripts/env.sh
. "$ROOT/scripts/env.sh"

PW="$GOCAKE_DB_PASSWORD"
rc=0

check_pg() {
  PGPASSWORD="$PW" psql -h "$GOCAKE_PG_HOST" -p "$GOCAKE_PG_PORT" -U gocake -d postgres -Atc \
    "select 'postgres ok: ' || current_setting('server_version')"
}

check_mysql() {
  mysql -h "$GOCAKE_MYSQL_HOST" -P "$GOCAKE_MYSQL_PORT" --protocol=tcp -u gocake -p"$PW" -N -e \
    "create database if not exists gocake_setup_probe; drop database gocake_setup_probe; select concat('mysql ok: ', version())"
}

if [ "${1:-setup}" != check ]; then
  # PostgreSQL: connect as the invoking operating-system user.
  psql -h "$GOCAKE_PG_HOST" -p "$GOCAKE_PG_PORT" -d postgres -v ON_ERROR_STOP=1 -q << SQL || rc=1
do \$\$
begin
  if not exists (select from pg_roles where rolname = 'gocake') then
    create role gocake login createdb password '$PW';
  else
    alter role gocake login createdb password '$PW';
  end if;
end
\$\$;
SQL

  # MySQL/MariaDB: connect over the socket as the invoking user.
  mysql << SQL || rc=1
create user if not exists 'gocake'@'localhost' identified by '$PW';
create user if not exists 'gocake'@'127.0.0.1' identified by '$PW';
alter user 'gocake'@'localhost' identified by '$PW';
alter user 'gocake'@'127.0.0.1' identified by '$PW';
grant all privileges on \`gocake\\_%\`.* to 'gocake'@'localhost';
grant all privileges on \`gocake\\_%\`.* to 'gocake'@'127.0.0.1';
flush privileges;
SQL
fi

check_pg || rc=1
check_mysql || rc=1
exit "$rc"
