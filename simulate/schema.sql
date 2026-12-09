\pset footer off
SELECT '--- price_entries schema ---' AS n;
SELECT column_name, data_type FROM information_schema.columns
WHERE table_schema='public' AND table_name='price_entries' ORDER BY ordinal_position;
SELECT '--- price_entries rows ---' AS n;
SELECT * FROM price_entries LIMIT 20;
SELECT '--- charge_records schema ---' AS n;
SELECT column_name, data_type FROM information_schema.columns
WHERE table_schema='public' AND table_name='charge_records' ORDER BY ordinal_position;