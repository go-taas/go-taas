\pset footer off
SELECT o.display_name AS org
     , count(*)            AS requests
     , sum((u.prompt_tokens + u.completion_tokens)::bigint) AS tokens
     , count(distinct u.owner_user_id) AS users
     , count(distinct u.api_key_id)   AS keys
FROM usage_lines u
LEFT JOIN organizations o ON o.id = u.organization_id
GROUP BY o.display_name
ORDER BY tokens DESC;

SELECT '--- request_logs metadata ---' AS note;
SELECT count(*) AS requests, sum(prompt_tokens) AS pt, sum(completion_tokens) AS ct,
       count(distinct owner_user_id) AS users
FROM request_logs;

SELECT '--- projects count ---' AS note;
SELECT count(*) AS projects FROM projects;

SELECT '--- api_keys count ---' AS note;
SELECT count(*) AS api_keys FROM api_keys;