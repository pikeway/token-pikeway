#!/usr/bin/env python3
"""Pikeway: one-way live copy of a Sub2API database into this system's database.

Runs on the host that holds both PostgreSQL containers and talks to them with
`docker exec psql`, so no port is opened and no password is stored. Sub2API is
only read, in read-only transactions. See docs/pikeway/sub2api_mirror.md.
"""
import argparse
import os
import subprocess
import sys
import time

SOURCE = os.environ.get("MIRROR_SOURCE_CONTAINER", "sub2api-postgres")
TARGET = os.environ.get("MIRROR_TARGET_CONTAINER", "token-pikeway-postgres")
TARGET_DB = os.environ.get("MIRROR_TARGET_DB", "")  # empty: the container's own database

# Rows created here instead of copied get ids from this value up, so that they
# never collide with an id Sub2API assigns later.
LOCAL_IDS = 1_000_000_000
# Ids are assigned before commit, so a smaller id can appear after a larger one.
ID_WINDOW = 2000
BLOB_OVERLAP = "2 minutes"

# Copied in full every round: (table, unique key, remove rows missing in the
# source, columns written only on insert, source query). Column names are those of
# the target; columns the target lacks are ignored. Referenced tables come first.
TABLES = [
    ("proxies", "id", False, (), "SELECT * FROM proxies"),
    ("groups", "id", False, ("allowed_protocols", "protocol_fallbacks"), """
        SELECT g.*,
          jsonb_build_object('model_mapping', '{}'::jsonb, 'allowed_models',
            CASE WHEN g.model_allowlist->>'enabled' = 'true'
              THEN COALESCE(g.model_allowlist->'models', '[]') ELSE '[]' END) AS routing_policy,
          '["anthropic_messages","openai_responses","openai_chat_completions"]'::jsonb ||
            CASE WHEN g.platform IN ('antigravity', 'gemini')
              THEN '["gemini_generate_content"]' ELSE '[]' END::jsonb AS allowed_protocols,
          CASE WHEN g.platform IN ('antigravity', 'gemini')
            THEN '{"anthropic_messages":["gemini_generate_content"],
                   "openai_responses":["gemini_generate_content"],
                   "openai_chat_completions":["gemini_generate_content"]}'
            ELSE '{"anthropic_messages":["gemini_generate_content"],
                   "openai_responses":["anthropic_messages"],
                   "openai_chat_completions":["anthropic_messages"]}' END::jsonb AS protocol_fallbacks
        FROM groups g"""),
    ("users", "id", False, (), "SELECT * FROM users"),
    ("api_keys", "id", False, (), "SELECT * FROM api_keys"),
    # Copies have the same state as in Sub2API and its current access token, so usage
    # queries work here. The refresh token must never be copied: it changes on every
    # use, so a second system refreshing it would end the login in Sub2API. Without it
    # the background refresh skips the copy, and Sub2API's new token arrives next round.
    ("providers", "id", False, (), """
        SELECT a.id, a.name, a.platform, a.type, a.extra, a.concurrency, a.priority, a.load_factor,
          a.rate_multiplier, a.proxy_id, a.error_message, a.last_used_at, a.expires_at,
          a.auto_pause_on_expired, a.rate_limited_at, a.rate_limit_reset_at, a.overload_until,
          a.session_window_start, a.session_window_end, a.session_window_status,
          a.created_at, a.updated_at, a.deleted_at,
          a.status, a.schedulable, a.temp_unschedulable_until, a.temp_unschedulable_reason, a.notes,
          COALESCE((SELECT jsonb_object_agg(key, value) FROM jsonb_each(a.credentials)
            WHERE key IN ('email', 'email_address', 'account_uuid', 'org_uuid', 'plan_type',
              'project_id', 'model_mapping', 'access_token', 'expires_at', 'expires_in', 'token_type',
              'scope', '_token_version')), '{}') AS credentials
        FROM accounts a"""),
    ("provider_groups", "provider_id,group_id", True, (),
     "SELECT account_id AS provider_id, group_id, created_at FROM account_groups"),
    ("user_allowed_groups", "user_id,group_id", True, (), "SELECT * FROM user_allowed_groups"),
    ("user_group_rate_multipliers", "user_id,group_id", True, (), "SELECT * FROM user_group_rate_multipliers"),
    ("auth_identities", "id", True, (), "SELECT * FROM auth_identities"),
    ("redeem_codes", "id", False, (), """
        SELECT id, code, type, value, status, used_by, used_at, notes, created_at, expires_at,
          CASE WHEN status = 'used' THEN 1 ELSE 0 END AS used_count
        FROM redeem_codes WHERE type <> 'subscription'"""),
    ("settings", "key", False, (), """
        SELECT key, value, updated_at FROM settings
        WHERE key IN ('pikeway_pool_status_visible_groups', 'pikeway_antigravity_client_gate')"""),
]

# Append-only tables, copied by id: (table, page size, source query). Pages are held in
# memory several times over; conversation rows are large, so their pages are small.
USAGE = """
    SELECT u.*, u.account_id AS provider_id, u.account_rate_multiplier AS provider_rate_multiplier,
      u.account_stats_cost AS provider_stats_cost, u.user_id AS billing_user_id, 'user' AS request_source,
      CASE WHEN u.billing_type = 0 THEN u.actual_cost ELSE 0 END AS balance_amount_usd,
      CASE WHEN u.billing_type = 1 THEN u.actual_cost ELSE 0 END AS subscription_amount_usd,
      COALESCE(NULLIF(g.platform, ''), NULLIF(a.platform, ''), 'unknown') AS platform
    FROM usage_logs u LEFT JOIN groups g ON g.id = u.group_id LEFT JOIN accounts a ON a.id = u.account_id"""
CONVERSATIONS = """
    SELECT u.*, u.account_id AS provider_id, u.client_request_id AS request_id
    FROM pikeway_conversation_requests u"""
LOGS = [("usage_logs", 2000, USAGE), ("pikeway_conversation_requests", 100, CONVERSATIONS)]
BLOB_PAGE = 200

SEQUENCES = ["proxies", "groups", "users", "api_keys", "providers", "auth_identities", "redeem_codes",
             "usage_logs", "pikeway_conversation_requests"]

# The rollups only re-read the last two minutes. Rows that arrive for an earlier
# hour (first copy, or after a pause) ask for the same backfill as the settings page.
BACKFILL = """
UPDATE usage_analytics_aggregation_state s SET
  manual_backfill_start = LEAST(s.manual_backfill_start, m.hour),
  manual_backfill_cursor = date_trunc('hour', now())
FROM (SELECT date_trunc('hour', min((doc->>'created_at')::timestamptz)) AS hour FROM stage) m
WHERE s.id = 1 AND m.hour < date_trunc('hour', s.live_watermark - interval '2 minutes');
"""


def psql(container, sql, database=""):
    """Run sql in the container and return its raw output; any error raises."""
    read_only = "-c default_transaction_read_only=on " if container == SOURCE else ""
    done = subprocess.run(
        ["docker", "exec", "-i", "-e", f"PGOPTIONS={read_only}-c statement_timeout=300000", "-e", f"DB={database}",
         container, "sh", "-c",
         'exec psql -X -q -At -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "${DB:-$POSTGRES_DB}"'],
        input=sql.encode(), stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=600, check=False)
    if done.returncode != 0:
        # Only the message: DETAIL and CONTEXT lines can quote customer data.
        errors = [line for line in done.stderr.decode(errors="replace").splitlines() if "ERROR" in line or "FATAL" in line]
        raise RuntimeError(f"{container}: {'; '.join(errors)[:500] or 'psql failed'}")
    return done.stdout.decode()


def rows_as_json(query):
    """COPY statement printing one JSON document per row of query, in its order."""
    return f"COPY (SELECT to_jsonb(r) FROM ({query}) r) TO STDOUT;\n"


def split_rows(output):
    """Split COPY output. str.splitlines also splits at U+2028 and others, which occur in message texts."""
    return output.split("\n")[:-1]


def load_stage(lines):
    return ("CREATE TEMP TABLE IF NOT EXISTS stage (doc jsonb NOT NULL); TRUNCATE stage;\n"
            "COPY stage FROM STDIN;\n" + "".join(line + "\n" for line in lines) + "\\.\n")


def upsert(table, key, insert_only=(), update=True):
    """Copy stage into table; unchanged rows are not written, so no trigger fires."""
    skip = ",".join(f"'{c}'" for c in (*key.split(","), *insert_only))
    action = "format('DO UPDATE SET (%s) = ROW(%s) WHERE (%s) IS DISTINCT FROM (%s)', sets, news, olds, news)"
    conflict = f"'({key}) ' || {action}" if update else "'DO NOTHING'"
    return f"""
DO $$
DECLARE cols text; vals text; sets text; news text; olds text;
BEGIN
  IF NOT EXISTS (SELECT 1 FROM stage) THEN RETURN; END IF;
  SELECT string_agg(quote_ident(c), ','), string_agg(v, ','),
         string_agg(quote_ident(c), ',') FILTER (WHERE c NOT IN ({skip})),
         string_agg('excluded.' || quote_ident(c), ',') FILTER (WHERE c NOT IN ({skip})),
         string_agg('t.' || quote_ident(c), ',') FILTER (WHERE c NOT IN ({skip}))
    INTO cols, vals, sets, news, olds
    FROM (SELECT a.attname::text AS c,
        -- A column that may be null only in the source takes the target's default.
        CASE WHEN a.attnotnull AND d.adbin IS NOT NULL
          THEN format('COALESCE(%I, %s)', a.attname, pg_get_expr(d.adbin, d.adrelid))
          ELSE quote_ident(a.attname) END AS v
      FROM pg_attribute a LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
      WHERE a.attrelid = '{table}'::regclass AND a.attnum > 0 AND NOT a.attisdropped
        AND a.attname IN (SELECT jsonb_object_keys(doc) FROM (SELECT doc FROM stage LIMIT 1) d)
      ORDER BY a.attnum) x;
  EXECUTE format('INSERT INTO {table} AS t (%s) SELECT %s FROM stage, jsonb_populate_record(NULL::{table}, doc) ON CONFLICT ',
    cols, vals) || {conflict};
END $$;
"""


def remove_missing(table, key):
    columns = key.split(",")
    same = " AND ".join(f"(doc->>'{c}')::bigint = t.{c}" for c in columns)
    copied = " AND ".join(f"t.{c} < {LOCAL_IDS}" for c in columns)
    return f"DELETE FROM {table} t WHERE {copied} AND NOT EXISTS (SELECT 1 FROM stage WHERE {same});\n"


def target(sql):
    return psql(TARGET, sql, TARGET_DB)


def prepare():
    target("".join(
        f"SELECT setval(pg_get_serial_sequence('{t}', 'id'), {LOCAL_IDS}) "
        f"WHERE (SELECT COALESCE(max(id), 0) FROM {t}) < {LOCAL_IDS};\n" for t in SEQUENCES))


def copy_tables():
    # One snapshot for all tables, so that references between them are complete.
    marker = "--next--"
    sql = "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;\n"
    sql += "".join(rows_as_json(query) + f"\\echo {marker}\n" for *_, query in TABLES) + "COMMIT;\n"
    parts = psql(SOURCE, sql).split(marker + "\n")
    if len(parts) != len(TABLES) + 1:
        raise RuntimeError("incomplete read of the source tables")
    out = "BEGIN;\n"
    for (table, key, prune, insert_only, _), part in zip(TABLES, parts):
        out += load_stage(split_rows(part)) + upsert(table, key, insert_only)
        if prune:
            out += remove_missing(table, key)
    target(out + "COMMIT;\n")


def copy_log(table, page, query):
    """Copy new rows by id, oldest first; returns how many were sent."""
    total = 0
    while True:
        known = target(f"""WITH top AS (SELECT COALESCE(max(id), 0) AS id FROM {table} WHERE id < {LOCAL_IDS})
            SELECT GREATEST(top.id - {ID_WINDOW}, 0) || '|' || ARRAY(SELECT t.id FROM {table} t
              WHERE t.id > top.id - {ID_WINDOW} AND t.id < {LOCAL_IDS})::text FROM top;""").strip()
        floor, ids = known.split("|")
        lines = split_rows(psql(SOURCE, rows_as_json(
            f"{query} WHERE u.id > {floor} AND u.id <> ALL ('{ids}'::bigint[]) ORDER BY u.id LIMIT {page}")))
        if lines:
            target("BEGIN;\n" + load_stage(lines) + upsert(table, "id", update=False)
                   + (BACKFILL if table == "usage_logs" else "") + "COMMIT;\n")
        total += len(lines)
        if len(lines) < page:
            return total


def copy_blobs():
    """Copy message texts by last_used, which Sub2API refreshes at most daily."""
    cursor = target(f"""SELECT COALESCE(max(last_used) - interval '{BLOB_OVERLAP}', '-infinity') || '|'
        FROM pikeway_conversation_blobs WHERE first_request_id < {LOCAL_IDS};""").strip()
    while True:
        last_used, last_hash = cursor.split("|")
        page = (f"SELECT * FROM pikeway_conversation_blobs WHERE (last_used, hash) > "
                f"('{last_used}'::timestamptz, '{last_hash}') ORDER BY last_used, hash LIMIT {BLOB_PAGE}")
        lines = split_rows(psql(SOURCE, rows_as_json(page)))
        if not lines:
            return
        cursor = target("BEGIN;\n" + load_stage(lines) + upsert("pikeway_conversation_blobs", "hash") + """COMMIT;
            SELECT (doc->>'last_used') || '|' || (doc->>'hash') FROM stage
            ORDER BY (doc->>'last_used')::timestamptz DESC, doc->>'hash' COLLATE "default" DESC LIMIT 1;""").strip()
        if len(lines) < BLOB_PAGE:
            return


def copy_once():
    copy_tables()
    copied = {table: copy_log(table, page, query) for table, page, query in LOGS}
    copy_blobs()
    return copied


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--once", action="store_true", help="copy one round and exit")
    parser.add_argument("--interval", type=float, default=10, help="seconds between rounds")
    args = parser.parse_args()
    ready, failing, first = False, False, True
    while True:
        started = time.monotonic()
        try:
            if not ready:
                prepare()
                ready = True
            copied = copy_once()
            if first or failing:
                print(f"in sync after {time.monotonic() - started:.1f}s, copied {copied}", flush=True)
            first = failing = False
        except (RuntimeError, subprocess.TimeoutExpired, OSError, ValueError) as error:
            # TimeoutExpired prints the command only, never the data on stdin.
            print(f"round failed, will retry: {error}", file=sys.stderr, flush=True)
            failing = True
            if args.once:
                return 1
        if args.once:
            return 0
        time.sleep(args.interval * (3 if failing else 1))


if __name__ == "__main__":
    sys.exit(main())
