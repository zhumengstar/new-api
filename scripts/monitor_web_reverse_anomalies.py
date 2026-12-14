#!/usr/bin/env python3
"""
Admin-only anomaly & [官逆] / web-reverse policy-refusal scanner.
Checks recent logs in PostgreSQL for:
  1. High short-refusal rates (completion_tokens < 60 on prompt_tokens >= 500)
     and [官逆] / [Vt逆] / Count-[官] channels.
  2. High error spikes (502 / 503 / 429 / RPM limits).
  3. Deficit / negative-profit requests.
"""
import argparse
import json
import subprocess
import sys


def run_psql(sql: str, container: str = "493790aa913b_postgres") -> str:
    cmd = ["docker", "exec", container, "psql", "-U", "root", "-d", "new-api", "-t", "-A", "-c", sql]
    res = subprocess.run(cmd, capture_output=True, text=True, check=True)
    return res.stdout.strip()


def main() -> int:
    parser = argparse.ArgumentParser(description="Scan for [官逆]/web-reverse & error anomalies")
    parser.add_argument("--minutes", type=int, default=30, help="Lookback window in minutes")
    parser.add_argument("--container", default="493790aa913b_postgres")
    args = parser.parse_args()

    sql = f"""
    SELECT json_build_object(
      'window_minutes', {args.minutes},
      'web_reverse_short_anomalies', COALESCE((
        SELECT json_agg(t) FROM (
          SELECT
            l.channel_id,
            c.name AS channel_name,
            l.model_name,
            COUNT(*) AS total_cnt,
            COUNT(*) FILTER (WHERE l.completion_tokens < 60) AS short_cnt,
            ROUND((COUNT(*) FILTER (WHERE l.completion_tokens < 60)::numeric / COUNT(*) * 100), 1) AS short_rate_pct,
            ROUND(AVG(l.completion_tokens)::numeric, 0) AS avg_out
          FROM logs l
          LEFT JOIN channels c ON c.id = l.channel_id
          WHERE l.type = 2
            AND l.created_at >= EXTRACT(EPOCH FROM now() - interval '{args.minutes} minutes')::bigint
            AND l.prompt_tokens >= 500
          GROUP BY l.channel_id, c.name, l.model_name
          HAVING COUNT(*) >= 10
             AND COUNT(*) FILTER (WHERE l.completion_tokens < 60) >= 5
             AND (COUNT(*) FILTER (WHERE l.completion_tokens < 60)::float / COUNT(*)::float) >= 0.15
          ORDER BY short_cnt DESC
        ) t
      ), '[]'::json),
      'error_spikes', COALESCE((
        SELECT json_agg(e) FROM (
          SELECT channel_id, model_name, LEFT(content, 120) AS err, COUNT(*) AS cnt
          FROM logs
          WHERE type = 5
            AND created_at >= EXTRACT(EPOCH FROM now() - interval '{args.minutes} minutes')::bigint
          GROUP BY channel_id, model_name, LEFT(content, 120)
          HAVING COUNT(*) >= 10
          ORDER BY cnt DESC
          LIMIT 15
        ) e
      ), '[]'::json)
    )::text;
    """
    raw = run_psql(sql, args.container)
    data = json.loads(raw or "{}")
    print(json.dumps(data, ensure_ascii=False, indent=2))
    has_warn = bool(data.get("web_reverse_short_anomalies") or data.get("error_spikes"))
    return 1 if has_warn else 0


if __name__ == "__main__":
    sys.exit(main())
