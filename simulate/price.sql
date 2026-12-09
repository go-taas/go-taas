\pset footer off
SELECT '--- price_entries ---' AS n;
SELECT id, model_id, price_per_million_tokens, output_price_per_million_tokens, currency, active, enabled
FROM price_entries LIMIT 20;
SELECT '--- price entries count ---' AS n;
SELECT count(*) FROM price_entries;

SELECT '--- charge_records recent ---' AS n;
SELECT id, organization_id, period_start, to_timestamp(period_start), request_count,
       prompt_tokens, completion_tokens, amount, currency, priced
FROM charge_records ORDER BY period_start DESC LIMIT 8;

SELECT '--- providers/model pricing lookup ---' AS n;
SELECT model_id, display_name FROM models WHERE model_id IN
  (SELECT DISTINCT model_id FROM charge_records LIMIT 5);