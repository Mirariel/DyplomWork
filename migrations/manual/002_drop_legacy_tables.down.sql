-- Відновлює лише СТРУКТУРУ (порожні таблиці/колонки) — дані повертаються
-- тільки з бекапу. Визначення таблиць — з 000001/000006/000008/000009.
SELECT 'Restore legacy tables from the mysqldump backup taken before 002_drop_legacy_tables' AS notice;
