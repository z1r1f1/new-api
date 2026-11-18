# Merge upstream 3546e9382 and deploy

## Goal and authorization

The user explicitly authorizes fetching upstream updates, merging them and deploying the update. Integrate frozen upstream 3546e93827a3ea3e97e9f5c1a90a8567830edd78 into local main dec56dadb4bb14c703a975e1f74400c9f0dfa59d. Generate a real two-parent merge, verify the resulting code and immutable image, back up production, and recreate only the application. No remote push is authorized.

## Requirements

- Include all seven reviewed upstream commits: channel-tag transactional read, cache billing categories/editor/estimator/log labels, collapsed special group rules, Gemini verbatim text/grounding, Gemini4 effort mapping, GPT6.2 Chat parameter compatibility, and maintainer template wording.
- Preserve local native DeepSeek Claude/Responses and independent tools, exact raw JSON/schema precision/order/zero/false, replay ownership, final HTTP/WS normalization-before-Egress, public plugin scalar redaction, scope binding restrictions, plugin-login actor transactions, saved overrides, tiny prices, failed-save draft retention, and elapsed-time rounding.
- Keep existing toolchain/dependency versions and protected project identities. Make no unrelated changes. Existing three task directories and all older runtime evidence/backups are out of scope.
- Treat cache mode switching as a draft mutation: cancel preserves every value, including explicit zero; confirm removes only out-of-category prices, and only an explicit save may persist changes.
- Use actual standalone relaykit/toolkit builds, backend/frontend checks, real SQLite/MySQL/PostgreSQL tag-transaction cases, controlled upstream protocol checks, and actual browser evidence. Never use real production login/OAuth or paid provider inference as acceptance.
- Root free space must stay at least20GiB. Reuse existing images/dependencies; cap Go parallelism at2; clean only resources created and ownership-labelled by this task. No prune, old backup deletion, compose down or dependency recreation.
- Bind every image-bound acceptance result to the same exact final ImageID and source/assets digest; verify committed source contents and merge parents before deployment.
- Capture a fresh private PostgreSQL custom dump, validate TOC/size/SHA0600, preserve exact Compose environment/mounts/command/networks/restart strategy and stored options/plugins/channel configurations. This update has no new sensitive-option migration; rollback uses the exact current old image and must not restore the November2 legacy six-key boundary.

## Acceptance criteria

- Conflict-resolved complete merge and explicit version identity; no missing tracked deletions or unrelated files.
- Root build/tests and affected relaykit independent GOWORK=off build/tests using Go1.25.1; tokenkit independence build using Go1.26.10.
- Real three-engine batch tag set/clear and routing-field/unselected-channel preservation; production DSNs never enter tests.
- Frontend relevant contract tests, typecheck/lint/format/build, seven-locale key/value preservation, and desktop/mobile cache editor/estimator confirmation behavior with real browser proof.
- Exact candidate actual gateway checks for new GPT6.2 compatibility and Gemini output/effort behavior, and preserved local raw/native protocol contracts, with synthetic credentials and controlled upstreams only.
- Local selective merge commit retains frozen parents and matches accepted source; runtime/private evidence and three old task directories excluded. Do not push.
- Application-only production cutover healthy; direct3001 and NGINX8999 status/home/sign-in/discovered JS+CSS and public browser proof; all original dependencies/configuration/options/stored overrides retained.
- Retain executable app-only rollback and private backup/report; clean owned temporary resources; archive only this task and record source/image/verification limitations.

## Decisions and evidence

Use the existing primary checkout because tracked files/staging are clean and all WIP is in explicitly protected untracked directories. Use separate owned runtime directories and database/browser/gateway fixtures; do not copy production DBs into tests. Baseline and pre-merge impact evidence live in .runtime/integration/20261118-3546e9382-20261118T064649Z/. GitNexus full refresh already timed out in the preceding investigation; do not repeat it. The base graph maps38 changed symbols, with HIGH on GetOpenAIChatCapabilities and getDynamicPriceEntries; supplement missing/moved edges with exact source and actual tests.
