\pset footer off
SELECT to_char(to_timestamp(EXTRACT(EPOCH from completed_at)::bigint/3600*3600), 'HH24:00') AS hour_utc,
       count(*) AS reqs, sum(prompt_tokens+completion_tokens) AS tokens,
       count(distinct organization_id) AS orgs
FROM usage_lines GROUP BY 1 ORDER BY 1;
SELECT '--- usage_records ---' AS n;
SELECT to_char(to_timestamp(period_start), 'HH24:00') AS hour_utc, count(*) AS recs
FROM usage_records GROUP BY 1 ORDER BY 1;
SELECT '--- charge_records ---' AS n;
SELECT to_char(to_timestamp(period_start), 'HH24:00') AS hour_utc, count(*) AS recs, sum(request_count) AS reqs
FROM charge_records GROUP BY 1 ORDER BY 1;