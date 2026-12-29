# CTRD

CTRD is a core to raise market opportunities for medium-large term.

## Stack

- Go 1.25.4
- MongoDB (driver: go.mongodb.org/mongo-driver v1.17.9)
- External APIs: finhubb (Market data), alphaVantage (Market data), polymarket (Probabilities data)

## Commands

```bash
go build ./...              # build
go build ./... && go vet ./... && gofmt -l .                         # run the server developer
go test ./...               # unit tests (no network needed; MongoDB tests start their own mongod and skip without it)
go test -coverpkg=./... -coverprofile=cover.out ./tests/... && go tool cover -func=cover.out   # coverage
```

## Project layout

- `main.go`: entry point and wiring
- `common/`: general interfaces to manage errors, http responses, parsers and server configs
- `models/`: data models (APIs, Conditions, Opportunities), pointers of the model and constructors
- `cronjobs/`: `check_conditions.go` (Check the status of the conditions, if is active update the opportunities with STATUS ON GOING), `check_opportunities.go` (check the expired time of the opportunities)
- `services/`: can only be called inside cronjobs, data_validates, controllers or inside another service. They are CRUD with the databases and business logic.
- `format_validates/`: format data validation for each route or generic format validations
- `data_validates/`: data validation against the database to check integrity of the data.
- `controllers/`: Handlers of the routes they capture all the business logic using inside services
- `providers/`: functions to check where a condition is met using external API data
- `routers/`: route for each API and join all the middlewares and handlers
- `agents/`: prompts, JSON schemas, gates and runner of the AI agents (Condition Designer, Trigger Composer, Pine Author and the Financial Judge in `judge.go`, which runs after the theses). Prompts and schemas are embedded in the binary
- `cmd/agent_runner/`: CLI that the host cron runs on Thursday night (before the Claude usage resets on Friday 1am) and, with `-poll`, every 5 minutes for the super user's on-demand requests; calls `claude -p` and the c-trd API as the `claude` user (privilege AGENT). Deploy steps in `deploy/README.md`
- `backtest/` (runs of agent triggers are queued automatically: at trigger creation if the dataset exists, and on dataset upload for the pending ones): CSV "Export chart data" parsing (candles only), signals from the trigger's `pine_code` alerts (`pine.go`, calls `tools/pine_runner`), simulation, metrics and condition rebuild of the backtester. `runner.go` is the only place outside cronjobs/controllers/data_validates that calls services, and only `cmd/backtester` calls it
- `tools/pine_runner/`: Rust CLI (Pine interpreter, pinecone pinned to a commit) that runs a Pine script over a candles CSV and prints the `alert()` messages per bar as JSON. Built in the Dockerfile; locally `cargo build --release` there and set `JM_CTRD_PINE_RUNNER_BIN` (without it the real-runner test skips)
- `notifications/`: builds the messages and sends them per channel, one file per channel (`telegram.go`, ...). Other packages only call the functions of `notifications.go`. No DB access: creating, listing and updating notifications lives in `services/notifications_service.go` (tracking codes `SNOTE<nnn>`). Opportunity notifications are created by the trigger hook (created, or ACTIVE if born without conditions) and by the conditions cron (activated), and the CEO memo by the controller that records the company run; `cronjobs/send_notifications.go` sends the PENDING/FAILED ones every minute
- `cmd/backtester/`: binary that runs the queued `backtest_runs` (host cron, `docker exec` into the API container every minute). Never runs inside the HTTP server or the cron. Deploy steps in `deploy/README.md`
- `tests/`: all unit tests, one folder per package (`tests/providers/`, `tests/common/`, ...) plus `tests/testutil/` with shared helpers. Tests only use the exported API. Testing conventions are in `TESTING.md`

## Domain notes

- Request pipeline: router → format validate → data validate → controller. Data passes between them with SetInRequestContext and GetFromRequestContext, using the keys payload for the format validate and for controller could be any descriptive name.
- Format validates: `common.FormatValidateMiddleware[T]` reads each field of `T` from where its `in` tag says: no tag or `in:"body"` is the JSON body, `in:"query"` is the query params (named by the `json` tag; slices are repeated params, `time.Time` accepts YYYY-MM-DD or RFC3339). In the body, numeric strings (`"900"`) are accepted in numeric fields and `"true"`/`"false"` in bool fields, also nested; other fields keep the text. Use it for every route instead of custom middlewares. Errors respond with `data.<field>.details`, `data.details` and `data.error`.
- Reuse the general format validates in `common/format_validations.go` before creating a new one. Every paginated list route uses `cmm.PaginationFormatValidate` (limit, page, search, startDate, endDate) and its controller reads `*cmm.PaginationFormat`; never copy those fields into a route-specific struct. If a route needs other parameters (e.g. `typeCatalog`, `responseFormat`), they go in their own format validate in `format_validates/`.
- Tracking codes: they follow <layer><file>E<nnn>, for example SLISE001, PRHTTPE003 and DVHOOK002. Each should be unique.
- Adding a condition callback: write the function in providers/, then register it in FunctionRegistry in callbacks.go. The DB stores its name in callback_function
- Condition scheduling fields: is_processing is a lock, next_execution_at and interval_seconds drive the cron, and is_webhook_only conditions are skipped
- Rate limit: `cmm.RateLimitMiddleware(requests, per)` is an in-memory token bucket per client IP (`cmm.ParseClientIP` reads Caddy's `X-Forwarded-For` only when the peer is private/loopback). The shared limiters live in `routers/index.go` (`generalRateLimit`, `loginRateLimit`, `hookRateLimit`) and go FIRST in every route's chain; LocalOnly routes have none.
- Logging: Use log for diagnostic errors, info or warnings.
- Timeouts: every DB call uses a context.WithTimeout (5s).
- An opportunity can have zero or multiple conditions, when all the conditions are met the opportunity changes to status ACTIVE. The life flow of the opportunities are OPPORTUNITY-ONGOING -> OPPORTUNITY-ACTIVE -> OPPORTUNITY-FINISHED OR OPPORTUNITY-ONGOING -> OPPORTUNITY-EXPIRED OR OPPORTUNITY-ONGOING -> OPPORTUNITY-CANCELED
- An opportunity can only be created with a trigger
- Conditions and triggers created by the AGENT privilege are born pending: conditions with GENERIC_STATUS `STATUS-PENDING-FOR-APPROVE` and triggers with `STATUS-PENDING-FINANCIAL-AGENT` (waiting for the Financial Judge on their backtest; the judge's approval moves them to `STATUS-PENDING-FOR-APPROVE`). Use `models.IsTriggerPendingReview` for "pending" triggers. The Financial Judge phase (`Runner.Judge`) reads `GET /list/agent_judge_queue` and stores its verdict with `PUT /operation/agent/judge_trigger`: APPROVED → `STATUS-PENDING-FOR-APPROVE`; REJECTED → `STATUS-NOT-APPROVED` with the summary as a review comment; CHANGES_REQUESTED → agents 1-3 create a corrected trigger (the old one goes to `STATUS-NOT-APPROVED` and the run points to the new one), at most `agents.MaxJudgeReworks` per thesis. Gates (`agents/gates.go`) are computed in Go on the TRIGGER_ONLY variant; the LLM never calculates numbers. The cron skips them and the hook rejects them until the super user approves them (`/operation/review/*`, which accepts both trigger statuses). Approved conditions go to INACTIVE and triggers to ACTIVE; rejected ones go to `STATUS-NOT-APPROVED` (kept, not logically deleted) and can't be used by new or approved triggers. The approver is always the super user (only one exists), so there are no reviewer fields
- Agents queue: the super user and the AGENT user (agents company, with `rationale` and `proposed_by`, max 5 per week) add theses (`agent_theses`); the origin is the owner privilege. Each Thursday-night run takes the 10 oldest pending (FIFO, no priority by origin) and records the result in `agent_runs`
- Agents company (`agents/company_runner.go`): before the theses, the runner calls three analysts and a CEO over a snapshot; the CEO's theses join the FIFO queue and the result (memo, ideas, discarded, errors) is stored in `agent_company_runs`. Creating that record notifies the memo to the super user (type `AGENT_RUN`). The thesis quota window is 6 days so each weekly run starts with the full quota
- On-demand runs: the super user leaves instructions for the company (`agent_instructions`, max `cmm.AgentInstructionsMaxPending` pending; the next company run reads them in `snapshot.history.instructions` as context and they become `INSTRUCTION-CONSUMED` only if that run ends in `RUN-SUCCESS`) and asks for runs (`agent_run_requests`, flow `REQUEST-FLOW-COMPANY` or `REQUEST-FLOW-AGENTS`, one open per flow, max `cmm.AgentRunRequestsPerDay` in 24h). The API only queues them; `agent_runner -poll` (`agents/run_requests.go`) claims and closes them. A request stuck RUNNING past `cmm.AgentRunRequestTimeout` is failed, never re-run
- Reviews of agent conditions/triggers require a `comment` on REJECT; it is stored in `agent_runs.reviews` of the run that created them, so the agents don't propose the same again
- Agent proposals that are not theses (asset, condition adjust/retire, callback, feature) live in `agent_proposals`: created by AGENT, reviewed by the super user (comment required on REJECT). Approving only changes the status: nothing is implemented without approval
- Callbacks functions have to be explicit, do not return function evaluations or compare directly values returned from a function. Also all the functions call have to be in the same level of the function master. Like the controllers logic

## Conventions

- Errors: use the custom error type in `common/error_handler.go`; NEVER the error can be nil, must be used NewEmptyErrorHandler constructor
- IDs: Mongo IDs are `ObjectID`; use the string-to-ObjectID parser in `common/parsers.go`.
- Naming: Services must finish with service word, Controllers must finish with Controller word, data_validates must finish with DataValidate word and format_validates must finish with FormatValidate word.
- Language: code and identifiers in English; comments and commit messages in Spanish.

## Rules for Claude

- Run `go build ./... && go vet ./... && gofmt -l.` and `go test ./...` before saying a task is done.
- When adding or changing logic (callbacks, parsers, validators, middlewares, cron decisions, and services that query MongoDB: see "Tests with MongoDB" in `TESTING.md`), add or update its unit tests under `tests/<package>/` following `TESTING.md`; never put `_test.go` files next to the code. Assert errors by tracking code with `testutil.RequireTrackingCode`.
- Don't add dependencies without asking.
- Don't edit generated files or `.env`/secrets.
- Make small, focused changes; don't refactor unrelated code.
- Ask before changing model schemas or DB indexes.
- Every new index (or a change to an existing one) must be added to `INDEXES` in `scripts/ensure_indexes.js`, the only place where indexes are defined; the deploy runs it in every environment. Never add `createIndex` to other scripts or to Go code. A test that needs an index creates it with `testutil.CreateIndex`.
- Never compare `*ErrorHandler` with `nil` (neither `err != nil` nor `return x, nil`); always check `!err.IsEmtpy()` and return `cmm.NewEmptyErrorHandler()`. The method name is spelled `IsEmtpy` on purpose: don't rename it.
- Tracking codes can not be a parameter of any function, any function with error must have his own tracking code
- Don't create new files in `services/`. Put new services in `list_service.go` (reads/GETs from the database, tracking codes `SLISE<nnn>`) or `operation_service.go` (inserts, updates and the logic that prepares them, tracking codes `SOPRE<nnn>`). Only use another existing service file when it clearly fits better (e.g. a client of an external API like `alpha_vantage_service.go`)
- All responses to the frontend or other servers must be in camelCase
- A middleware can not pass response or request to another function inside, the only exception is NewResponseHandler first call do not pass NewResponseHandler

## Gotchas

- `cmm.AppConfig` is assigned in `main.go` after the cronjobs and the HTTP server start, so it can be nil very early at startup.
- `godotenv.Load` runs only on Windows in `main.go`; on other systems the `JM_CTRD_MDB_*` env vars must be exported.
- The cron ticker fires every 1 minute and the HTTP server has 10s read/write timeouts (a route can extend its own with `cmm.RequestDeadlineMiddleware`, only the backtest CSV upload does: 3 min).
- All stored times are UTC.
