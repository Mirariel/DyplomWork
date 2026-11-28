# Ручні міграції схеми v4 — НЕ застосовуються автоматично

Ці файли свідомо лежать поза `migrations/`, щоб `migrate up` (і сервіс
`migrate` у docker compose) їх не підхопив. Застосовуються людиною,
по одному, після перевірки продакшн-даних:

```bash
mysql -u root -p tradetracker_go < migrations/manual/001_credential_not_null.up.sql
```

| Файл | Коли можна застосувати |
|-|-|
| `001_credential_not_null` | `go run ./cmd/migrate-data -report` показує `pending total: 0` (усі рядки `_migration_manual_review` розібрані і застосовані через `-apply-resolved`) |
| `002_drop_legacy_tables` | після 001 **і** після бекапу (`mysqldump`) **і** після того, як v4-код відпрацював у проді без rollback'у. **Застосувати вручну після перевірки продакшн-даних.** Незворотно: `down` відновлює лише структуру, не дані |
| `003_bigint_ids` | після 002. `users.id` / `assets.id` → `BIGINT UNSIGNED` (і посилання на них), FK `portfolio_snapshots.user_id → users` (знімки без власника видаляються). Перевірено up → down → up на порожній БД |

Перед кожним кроком: `mysqldump --single-transaction tradetracker_go > backup_$(date +%F).sql`.
