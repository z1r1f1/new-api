# Database Guidelines

> Database patterns and compatibility requirements observed in this project.

---

## Overview

The backend uses GORM v2 with three supported databases:

- SQLite, via `github.com/glebarez/sqlite`;
- MySQL, via `gorm.io/driver/mysql`;
- PostgreSQL, via `gorm.io/driver/postgres`.

The database entry point is `model/main.go`:

- `chooseDB` selects SQLite/MySQL/PostgreSQL from `SQL_DSN` and sets `common.UsingSQLite`, `common.UsingMySQL`, or `common.UsingPostgreSQL`.
- `InitDB` configures pool limits from environment variables and runs migrations on the master node.
- `InitLogDB` optionally uses a separate `LOG_SQL_DSN`, otherwise it points `LOG_DB` at `DB`.
- `migrateDB` and `migrateLOGDB` register models with GORM `AutoMigrate`.

New database code must remain compatible with SQLite, MySQL, and PostgreSQL unless a DB-specific branch is explicitly provided.

---

## Model Definitions

Models live in `model/` and usually combine:

- a GORM struct;
- constants or helper types;
- query/update helpers for that entity.

Examples:

- `model/channel.go` defines `Channel`, `ChannelInfo`, sort helpers, key helpers, group/model filters, and channel mutations.
- `model/token.go` defines token storage and token lookup helpers.
- `model/user.go` defines users, user settings, and user quota/group update helpers.
- `model/log.go` defines `Log` and log record helpers for `LOG_DB`.
- `model/subscription.go` defines subscription plans, orders, user subscriptions, and transactional updates.

Use GORM tags for indexes, defaults, and column types. Prefer portable tags such as `gorm:"type:text"` for JSON-like text blobs instead of database-specific JSONB-only definitions.

When a struct field is stored as JSON in a column, implement `driver.Valuer` and `sql.Scanner` and use the project JSON wrappers. Example: `model.ChannelInfo.Value` and `(*ChannelInfo).Scan` in `model/channel.go` call `common.Marshal` and `common.Unmarshal`.

---

## Query Patterns

Prefer GORM abstractions:

- `DB.Where(...).Find(...)`
- `DB.First(...)`
- `DB.Model(&T{}).Updates(...)`
- `DB.Clauses(clause.OnConflict{...}).Create(...)`
- `DB.Transaction(func(tx *gorm.DB) error { ... })`

Examples:

- `model/channel.go` uses `clause.OrderByColumn` in `ChannelSortOptions.Apply` so caller-controlled sort columns are allowlisted.
- `model/perf_metric.go` uses `clause.OnConflict` with DB-specific increment expressions.
- `model/ability.go` uses `Clauses(clause.OnConflict{DoNothing: true})` for bulk insert conflict handling.
- `model/subscription.go`, `model/topup.go`, `model/twofa.go`, and `model/passkey.go` use `DB.Transaction` for multi-step updates.

Manual `DB.Begin()`/`Commit()`/`Rollback()` also exists in older helpers such as `model/channel.go`, `model/user.go`, `model/redemption.go`, and `model/topup.go`. For new code, prefer `DB.Transaction` unless the existing surrounding code uses manual transactions.

Always return or log transaction errors. Do not ignore `Commit().Error`.

---

## Raw SQL and Cross-Database Compatibility

Raw SQL is allowed only when GORM cannot express the operation cleanly. When raw SQL is used, branch by database type where needed.

### Reserved words and booleans

`model/main.go` initializes helper variables:

- `commonGroupCol`
- `commonKeyCol`
- `commonTrueVal`
- `commonFalseVal`
- `logGroupCol`
- `logKeyCol`

Use these for reserved columns such as `group` and `key` and for boolean literal differences.

Examples:

- `model/channel.go` builds `WHERE` clauses using `commonGroupCol` and `commonKeyCol`.
- `model/user.go` selects `commonGroupCol`.
- `model/ability.go` filters by `commonGroupCol`.
- `model/token.go` uses `commonKeyCol` for token key queries.

### DB-specific string and time functions

Do not assume MySQL syntax works everywhere.

Examples:

- `model/channel.go` branches group matching: MySQL uses `CONCAT(',', group, ',')`, while SQLite/PostgreSQL use `(',' || group || ',')`.
- `model/db_time.go` branches current timestamp SQL: PostgreSQL uses `EXTRACT(EPOCH FROM NOW())::bigint`, SQLite uses `strftime('%s','now')`, and MySQL uses `UNIX_TIMESTAMP()`.
- `model/usedata_rankings.go` has a MySQL-specific path guarded by `common.UsingMySQL`.

### Schema migrations with raw SQL

Migrations in `model/main.go` are intentionally DB-specific:

- `ensureSubscriptionPlanTableSQLite` uses SQLite-compatible `CREATE TABLE` and `ALTER TABLE ... ADD COLUMN`.
- `migrateTokenModelLimitsToText` skips SQLite, uses PostgreSQL `ALTER COLUMN ... TYPE text`, and MySQL `MODIFY COLUMN ... text`.
- `migrateSubscriptionPlanPriceAmount` skips SQLite and branches for PostgreSQL vs MySQL.

Do not use SQLite-unsupported `ALTER COLUMN`. For SQLite, use additive migrations or a custom table creation/column-add path.

---

## Migrations

Register new persistent models in `model/main.go` under `migrateDB` and, if relevant, `migrateDBFast`.

Rules:

1. Prefer GORM `AutoMigrate` for normal schema additions.
2. Add explicit compatibility migrations only when existing deployed schemas need type changes or special handling.
3. SQLite requires special care for schema changes; avoid `ALTER COLUMN`.
4. Keep log database migrations in `migrateLOGDB` when the table belongs to `LOG_DB`.
5. Ensure startup migrations are safe to run repeatedly.

When adding a table that has SQLite-specific creation constraints, follow the pattern in `ensureSubscriptionPlanTableSQLite`.

---

## Naming Conventions

- GORM structs use Go-style names (`Channel`, `Token`, `User`, `SubscriptionPlan`).
- JSON fields and column names usually use snake_case.
- GORM indexes are declared on struct tags when possible.
- Some legacy fields use explicit column names, for example `Channel.BaseURL` has `gorm:"column:base_url"`.
- Reserved columns such as `group` and `key` must be referenced via helper variables in raw SQL fragments.

---

## Tests

Database-sensitive tests often set DB flags explicitly and use in-memory SQLite:

- `controller/token_test.go` verifies token migration behavior across dialect assumptions.
- `controller/model_list_test.go`, `model/task_cas_test.go`, `service/task_billing_test.go`, and `service/waffo_pancake_test.go` initialize SQLite-backed test DBs.
- `model/perf_metric_test.go` toggles `common.UsingPostgreSQL` to verify SQL expression selection.

For new DB behavior, add tests that cover:

- SQLite in-memory behavior where practical;
- any DB-specific SQL branch;
- transaction rollback behavior for quota/accounting changes.

### Scenario: Atomic channel-tag ability rebuild

#### 1. Scope / Trigger
Batch tag changes that rebuild routing abilities in `BatchSetChannelTag`.

#### 2. Signatures
`BatchSetChannelTag(ids []int, tag *string) error`; `nil` clears the tag.

#### 3. Contracts
Update selected channel tags, read those channels, and call `UpdateAbilities(tx)`
on the same transaction. The read must see the uncommitted tag. Preserve status,
ability enabled state, priority, weight, model/group pairs and unselected channels.
Publish the channel sync revision only after a successful commit.

#### 4. Validation & Error Matrix
Update/read/rebuild failure -> rollback; commit failure -> return the error, no
sync notification. A global-DB read can observe stale tags or block behind the
transaction's write lock and is forbidden here.

#### 5. Good/Base/Bad Cases
Good: set then clear selected enabled/disabled channels; all four model/group
abilities match the channel tag. Base: unselected channels retain their old tag.
Bad: rebuild from `GetChannelsByIds`, which reads the global `DB`.

#### 6. Tests Required
Run existing `TestBatchSetChannelTagDatabaseMatrix` on real SQLite/MySQL/PostgreSQL
with disposable synthetic databases; retain exact engine versions and set/clear,
enabled-state, priority/weight and unselected-channel assertions.

#### 7. Wrong vs Correct
Wrong: `channels, err := GetChannelsByIds(ids)` inside the transaction.
Correct: `tx.Where("id in (?)", ids).Find(&channels)` followed by
`channel.UpdateAbilities(tx)` before committing.

### Scenario: Audit ordering indexes and driver metadata

#### 1. Scope / Trigger
Changes to `AuditLog` migrations or index-preservation verification.

#### 2. Signatures
`MigrateAuditLogs()` creates `idx_audit_time_event(created_at, event_id)` on
`LOG_DB`; `TestAuditLogSortIndexDatabaseMatrix` exercises fresh and upgrade paths.

#### 3. Contracts
Preserve audit rows, unique event IDs and existing indexes across repeated startup.
Verify physical composite-key order, not an unordered driver metadata result.
PostgreSQL driver v1.5.9 joins `indkey` with `ANY`, so `GetIndexes().Columns()`
can return table-column order even when the physical index is correct.

#### 4. Validation & Error Matrix
Missing/reversed physical index -> fail. Correct physical order with reversed
PostgreSQL metadata -> query `pg_index.indkey` using `WITH ORDINALITY`, scoped to
the fixture's current schema. A duplicate event ID must still be rejected.

#### 5. Good/Base/Bad Cases
Good: `created_at,event_id` physically indexed and newest-event pagination stable.
Base: repeat migration preserves data and uniqueness. Bad: re-pin the expected
column order to the driver's incidental output or reorder the production index.

#### 6. Tests Required
Run the audit matrix on real SQLite/MySQL/PostgreSQL, checking two migrations,
ordered pagination and duplicate rejection. Never point fixtures at production.

#### 7. Wrong vs Correct
Wrong: infer physical key order solely from PostgreSQL `GetIndexes().Columns()`.
Correct: use ordered catalog positions; keep the expected business index order.


---

## Common Mistakes to Avoid

- Do not write MySQL-only raw SQL without PostgreSQL and SQLite handling.
- Do not use PostgreSQL-only JSONB operators or column types unless guarded with a fallback.
- Do not use `AUTO_INCREMENT` or `SERIAL` manually; let GORM handle primary keys.
- Do not interpolate untrusted user input into raw SQL. Use `?` placeholders and allowlisted column names.
- Do not forget `LOG_DB` when changing log persistence.
- Do not change table/column types without considering existing SQLite deployments.

## Scenario: Upstream token-quota upgrades and deployment verification

### 1. Scope / Trigger
Use this contract when merging token schema changes or deploying an upstream
update over an existing database. Never use production DSNs in regression tests.

### 2. Signatures
- `Token.AllowUserQuotaQuery bool` maps to `allow_user_quota_query`.
- `GET /api/usage/token/` optionally returns `data.user_quota`.
- Disposable external tests use `TEST_MYSQL_DSN` and `TEST_POSTGRES_DSN`.

### 3. Contracts
- Existing tokens keep owner-quota queries off after migration; verify the API
  response, not a particular SQL NULL-versus-false representation.
- New API-created tokens default on; updates without the field retain its value.
- Preserve users, token quotas/keys, channels, log content, indexes and uniqueness.
- Verify fresh databases and representative databases created by the latest
  release on real SQLite, MySQL and PostgreSQL. Start the merged application
  twice and compare schemas. Include separately configured MySQL/PostgreSQL logs.
- Keep production Compose environment, bind mounts and dependent service IDs
  unchanged; back up the database and retain an old-image rollback tag first.

### 4. Validation & Error Matrix
- Legacy token -> no `user_quota` in its usage response.
- Enabled token -> exact account remaining/used quota in `user_quota`.
- Duplicate token key -> database uniqueness rejection after migration.
- Second startup -> same schema, indexes, constraints and fixture business data.
- External regression DSN outside loopback -> reject it; do not relax the guard.

### 5. Good/Base/Bad Cases
Good: isolated databases, synthetic credentials, release-created fixtures and
actual HTTP quota queries. Base: old logs and token balances remain readable.
Bad: testing only SQLite, using live credentials, or treating a nullable legacy
column as a failed migration when the API correctly returns the disabled state.

### 6. Tests Required
Keep token create/update, IP-allowlist and migration tests passing. Run existing
database-matrix tests against loopback-only disposable instances. A Docker
internal network may not publish its configured ports; use a loopback-only
forwarder instead of permitting bridge addresses in the test safety check.

### 7. Wrong vs Correct
Wrong: accept any host in a destructive database fixture to make a test pass.
Correct: preserve the loopback guard and forward a loopback port to the owned,
isolated database. Deploy only the application service, never recreate its data
services as part of an application update.

## Scenario: Retry funding and atomic subscription refunds

### 1. Scope / Trigger
Changes to task retry pricing, `BillingSession` reservation, or subscription
pre-consumption refund and request-ID replay handling.

### 2. Signatures
- `BillingSession.ReserveBeforeSubmit(targetQuota int) error` requires available
  funding before another upstream submission.
- `RefundSubscriptionPreConsume(requestId string) error` refunds the original
  reservation exactly once.
- `PostConsumeUserSubscriptionDelta(id int, delta int64) error` opens its own
  transaction. `postConsumeUserSubscriptionDeltaTx(tx, id, delta)` instead joins
  a caller-owned transaction with a validated ID and non-zero delta.

### 3. Contracts
- A retry recomputes its pricing snapshot and holds any additional estimate
  before sending upstream. Equal/lower targets do not reserve or refund early.
- Wallet funding records cumulative pre-consumption, so failed requests return
  every successful reservation; token failure compensates only the new delta.
- Subscription usage and the pre-consumption record's `refunded` marker must
  commit or roll back together. Borrow the existing transaction for both rows.
- Keep SQLite WAL and `_txlock=immediate`; do not disable production locking to
  make refund tests pass. MySQL/PostgreSQL retain `lockForUpdate(tx)`.

### 4. Validation & Error Matrix
- Insufficient additional funding -> typed HTTP 403; unchanged held quota and
  no additional upstream submission.
- Additional token reservation fails -> funding delta compensated, original
  reservation remains fully refundable.
- Refund-record write fails -> subscription usage and record both unchanged.
- Refunded request ID replay -> no second quota credit.
- Actual post-submission price adjustments retain their separate settlement
  semantics; pre-submission reservation is not a guarantee against all debt.

### 5. Good/Base/Bad Cases
Good: wallet 1000 -> 900 -> 750 -> 600 -> 1000; subscription usage
70 -> 170 -> 320 -> 470 -> 70 after failed-request refund.
Base: an ordinary initial reservation and one refund remain unchanged.
Bad: a global-DB inner transaction blocks behind SQLite's outer write lock or
commits quota separately before the refund marker fails on another dialect.

### 6. Tests Required
Keep `TestRefundSubscriptionPreConsumeIsAtomicAndIdempotent`: a failed refund
record write must roll back usage, then retries refund exactly once. Exercise
real SQLite/MySQL/PostgreSQL reservation/refund lifecycles, including token
compensation. HTTP retry tests must observe zero requests at the unaffordable
second upstream; a billing API return value alone does not prove suppression.

### 7. Wrong vs Correct
Wrong: call `PostConsumeUserSubscriptionDelta` from an already-open refund
transaction. Correct: call `postConsumeUserSubscriptionDeltaTx(tx, ...)` and
save the refund marker using the same `tx`.

## Scenario: Actor-bound atomic plugin-login completion

### 1. Scope / Trigger
Completing OAuth/device login that writes provider credentials to channels.

### 2. Signatures / Boundaries
Carry full `model.AuthSessionIdentity` and the server-owned initiating version;
reuse `ConsumeAuthFlowWithAction` and `ValidateAuthSessionWithTx`.

### 3. Contracts
Validate claim payload/current actor, consume the flow and persist credentials
in one transaction. Lock flow → user → session/PAT → channels, then recheck
expiry after lock waits. No network calls inside this transaction. HTTP paths
always supply complete authorization; nil is only a trusted internal-store API.

### 4. Validation & Error Matrix
Revoked/expired session/PAT, changed version, disabled actor, stale claim or
expired flow → no credentials. Write failure → roll back flow consumption too.

### 5. Good/Base/Bad Cases
Good: one concurrent claimant commits once. Bad: authorize before a provider
network call and save unconditionally after authority has been revoked.

### 6. Tests Required
Run expiry/revocation/version/claim/replay/concurrency/write-failure cases on
real SQLite/MySQL/PostgreSQL. Fixtures must own their namespaces; reuse
`newAuditTestDatabase` for controller main/log isolation, never drop shared tables.
OWASP Authentication, Session Management and OAuth2 Cheat Sheets; ASVS 5.0.0
references are control guidance, not a whole-application compliance claim.

### 7. Wrong vs Correct
Wrong: duplicate a weaker actor guard. Correct: execute the established guard
and credential action under the existing authoritative flow transaction.

## Scenario: Reversible sensitive-word configuration migration

### 1. Scope / Trigger
Replacing the five legacy sensitive-word options with a request-plugin instance.

### 2. Signatures / Boundaries
Startup migration, request-plugin instance options and operational rollback.

### 3. Contracts
Preserve the old enabled/disabled policy; populated words do not imply enabled
filtering. Migrate once and retire all five old options. Rollback restores both
those values and the prior request-plugin instance option before old startup.

### 4. Validation & Error Matrix
Repeated startup → no duplicate instance. Disabled legacy filtering → disabled
global filter. Failed upgrade/rollback → business rows remain unchanged.

### 5. Good/Base/Bad Cases
Good: disabled words migrate to one disabled filter. Bad: old-image-only rollback
after deleting the options, or discarding pre-existing plugin instances.

### 6. Tests Required
Real three-engine fresh/release-upgrade startup twice, data/index/constraint
preservation and explicit option restoration followed by old-release startup.

### 7. Wrong vs Correct
Wrong: infer rollback safety from an image switch. Correct: verify the complete
reversible configuration transition against the preserved release baseline.

