# Deployment (Hostinger VPS)

One VPS runs the four environments with Docker Compose. Caddy terminates HTTPS, routes each API
subdomain to its container and serves the F-CTRD frontend as static files; MongoDB is only
reachable from inside the VPS.

| Branch       | API service    | API URL                        | Frontend (F-CTRD) URL          |
| ------------ | -------------- | ------------------------------ | ------------------------------ |
| `develop`    | `ctrd-dev`     | `https://dev.api.<domain>`     | `https://dev.app.<domain>`     |
| `qa`         | `ctrd-qa`      | `https://qa.api.<domain>`      | `https://qa.app.<domain>`      |
| `sandbox`    | `ctrd-sandbox` | `https://sandbox.api.<domain>` | `https://sandbox.app.<domain>` |
| `production` | `ctrd-prod`    | `https://api.<domain>`         | `https://app.<domain>`         |

F-CTRD has the same branches. Its own workflow builds the frontend with the API URL of the branch
and copies `dist/` to `/opt/ctrd/web/<env>`, which Caddy serves read-only.

Changes are promoted only through PRs, in this order (`sandbox` is pre-production):

```
feat-* / fix-*  →  develop  →  qa  →  sandbox  →  production
```

Hotfixes branch off `production` and are merged back into `develop` afterwards.

A push to one of those branches runs `.github/workflows/deploy.yml` on the self-hosted runner in
the VPS: it builds the image (which runs `go vet` and `go test`) and restarts only that environment.

## One-time VPS setup

1. **DNS** (hPanel → Domains → DNS records): one A record to the VPS IP for each of `api`,
   `sandbox.api`, `qa.api`, `dev.api`, `app`, `sandbox.app`, `qa.app` and `dev.app`.
2. **Docker**: `curl -fsSL https://get.docker.com | sh`
3. **Firewall**: `sudo ufw allow OpenSSH && sudo ufw allow 80,443/tcp && sudo ufw enable`
   (also allow 80/443 in hPanel → VPS → Security → Firewall if a rule set is active).
4. **Runner user** with Docker access:
   ```bash
   sudo adduser --disabled-password github-runner
   sudo usermod -aG docker github-runner
   ```
5. **Env files** in `/opt/ctrd/env/` (never in the repo), based on `deploy/env/*.example`:
   `caddy.env`, `mongo.env`, `dev.env`, `qa.env`, `sandbox.env`, `prod.env`.
   `scripts/generate_env_files.ps1` builds all of them from the local `.env` (see
   [Generate the env files](#generate-the-env-files)).
   ```bash
   sudo mkdir -p /opt/ctrd/env && sudo chmod 750 /opt/ctrd/env
   # after creating the files:
   sudo chgrp -R github-runner /opt/ctrd/env
   ```
   Set `JM_CTRD_CRON_ENABLED=false` in `dev.env` and `qa.env` so they don't spend the external API quotas.
   Set `JM_CTRD_CORS_ORIGINS` to the frontend of the same environment (e.g. `https://qa.app.<domain>` in `qa.env`).
   Every `JM_CTRD_MDB_HOST` must end in `&replicaSet=rs0` (see [MongoDB replica set](#mongodb-replica-set)).
   The generator also creates the replica set key file `/opt/ctrd/mongo/keyfile`. To create it by hand:
   ```bash
   sudo mkdir -p /opt/ctrd/mongo
   openssl rand -base64 756 | sudo tee /opt/ctrd/mongo/keyfile > /dev/null
   sudo chown 999:999 /opt/ctrd/mongo/keyfile && sudo chmod 400 /opt/ctrd/mongo/keyfile
   ```
   It must exist before the first `up`. If it is missing, Docker creates an empty folder in its place
   and mongod does not start.
6. **Frontend folder**, written by the F-CTRD runner and served by Caddy:
   ```bash
   sudo mkdir -p /opt/ctrd/web && sudo chown github-runner:github-runner /opt/ctrd/web
   ```
7. **Runners**: on a personal account a self-hosted runner belongs to one repo, so install two
   copies with the same user: one for C-TRD (label `ctrd-vps`) and one for F-CTRD (label `fctrd-vps`).
   C-TRD runner (GitHub → repo → Settings → Actions → Runners → New self-hosted runner → Linux x64):
   ```bash
   sudo su - github-runner
   mkdir actions-runner && cd actions-runner
   # curl + tar commands shown by GitHub
   ./config.sh --url https://github.com/joaodemata/c-trd --token <TOKEN> --labels ctrd-vps --unattended
   exit
   cd /home/github-runner/actions-runner && sudo ./svc.sh install github-runner && sudo ./svc.sh start
   ```
   F-CTRD runner: same steps in `/home/github-runner/actions-runner-fctrd`, with the token from the
   `f-ctrd` repo and `--url https://github.com/joaodemata/f-ctrd --labels fctrd-vps`.
8. **Repo setting** (in both repos): Settings → Actions → General → Fork pull request workflows →
   "Require approval for all external contributors". The repos are public: the deploy workflows
   must only trigger on `push`, never on `pull_request`.

## Generate the env files

On Windows, from the repo root:

```powershell
.\scripts\generate_env_files.ps1 -Domain <domain> -AcmeEmail <email> | Set-Clipboard
```

Paste the output in the VPS SSH terminal: it creates the six files in `/opt/ctrd/env/`, the replica set
key file `/opt/ctrd/mongo/keyfile` (only if it does not exist yet) and, at the end, prints the root password and the `db.createUser(...)` lines for the Mongo users. Each run generates
new Mongo passwords, so paste the output of a single run and keep the `db.createUser` lines for the
next step (outside the repo, e.g. a password manager). The output contains secrets: never commit it.

The script copies `JM_CTRD_STOCK_API_URL`, `JM_CTRD_API_KEY` and every `JM_CTRD_SECRET_*` to all
environments, turns the cronjobs off in dev and qa, and sets `JM_CTRD_CORS_ORIGINS` to the frontend
of each environment. Sandbox and prod share the API keys and both run the cronjobs.

## MongoDB replica set

The services use transactions (`session.WithTransaction`), and those only work on a replica set.
On a standalone instance they fail with
`Transaction numbers are only allowed on a replica set member or mongos`. The `mongo` service in
`docker-compose.yml` therefore runs as a one-node replica set:

- `--replSet rs0`, plus `--keyFile /etc/mongo/keyfile` because a replica set with authentication
  requires one (the file is mounted from `/opt/ctrd/mongo/keyfile`).
- The healthcheck runs `rs.initiate` the first time with the member `mongo:27017` (the name the API
  containers resolve in the `internal` network). It does nothing on later runs and only reports
  healthy once the node is PRIMARY. The API containers wait for that (`condition: service_healthy`).
- The API URIs (`JM_CTRD_MDB_HOST`) include `replicaSet=rs0`.

Check it from the `deploy/` folder:

```bash
sudo docker compose ps mongo     # STATUS must say (healthy)
sudo docker compose exec mongo mongosh -u root -p '<root password>' --authenticationDatabase admin \
  --quiet --eval "rs.status().members.map(m => m.name + ' ' + m.stateStr)"
# [ 'mongo:27017 PRIMARY' ]
```

Connections from outside the Docker network (SSH tunnel, Compass) must use `directConnection=true`.
Without it the client discovers the member `mongo:27017`, which only resolves inside the VPS.

If Mongo was already started standalone, the `mongo-data` volume can be kept: create the key file,
then deploy again or run `sudo docker compose up -d mongo`. The healthcheck initiates the replica set
on the existing data.

## Indexes

All the indexes are defined in one place, `scripts/ensure_indexes.js`, and the deploy runs it on every
push (step _Verificar indices_, before the new version starts). For each index it:

- does nothing if it exists with the same definition (by name, or by its fields if it was created by
  hand with another name);
- creates it if it is missing;
- reports a **conflict** if it exists with another definition, and never drops it.

If there is a conflict, or a unique index can't be built because of duplicated data, the step fails
and the deploy stops before starting the new version. Fix it by hand (remove the duplicates, or
`db.<collection>.dropIndex("<name>")` if the old definition is wrong) and re-run the job.

To add an index, add it to `INDEXES` in the script and deploy. Indexes that are not in the script are
never touched. To see what the script would do without changing anything (through the tunnel):

```powershell
mongosh "mongodb://ctrd_dev:<dev password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --eval "var DRY_RUN = true" --file scripts/ensure_indexes.js
```

## First deploy

The runners deploy by themselves: nothing is copied or cloned by hand. On each push to an environment
branch the runner checks out the repo in `/home/github-runner/actions-runner/_work/c-trd/c-trd` and
runs Docker Compose from its `deploy/` folder. Never clone the repo again somewhere else and run
`docker compose` there: the project name is fixed (`ctrd`), so both copies would manage the same
containers and Caddy would load the Caddyfile of whichever started it last.

1. **Runners online**: GitHub → repo → Settings → Actions → Runners must show the runner as _Idle_
   (in both repos). If it shows _Offline_, the service is not running; see
   [Troubleshooting](#troubleshooting).
2. **Trigger the deploy**: any push or merged PR into `develop` deploys dev. Jobs that waited for a
   runner expire after 24 h; re-run them from the Actions tab (_Re-run jobs_) or with
   `gh run rerun <run-id> -R joaodemata/c-trd`. No new PR is needed.
3. **Mongo users**: the first `up` starts Mongo empty with the root user from `mongo.env` and the
   healthcheck initiates the replica set `rs0` (the API container waits until Mongo is _healthy_).
   If the deploy fails with `dependency failed to start: container ctrd-mongo-1 is unhealthy`, check
   `sudo docker compose logs mongo` (usually a missing key file or one with wrong permissions).
   Until the environment users exist, `ctrd-<env>` fails to connect and keeps restarting; that is expected.
   Create them with the lines printed by the generator:
   ```bash
   cd /home/github-runner/actions-runner/_work/c-trd/c-trd/deploy
   sudo docker compose exec mongo mongosh -u root -p '<root password>' --authenticationDatabase admin
   ```
   ```js
   use admin
   db.createUser({ user: "ctrd_dev", pwd: "<dev password>", roles: [{ role: "readWrite", db: "ctrd_dev" }] })
   // ... same for ctrd_qa, ctrd_sandbox and ctrd_prod
   ```
   A few seconds later the container reconnects by itself (`restart: unless-stopped`).
4. **Catalogs and super user** of each environment: see the next section.
5. **Check**: `sudo docker compose ps`, `sudo docker compose logs -f ctrd-dev` and open
   `https://dev.api.<domain>` and `https://dev.app.<domain>`.

## Catalogs and super user (once per environment)

New databases are empty. The app needs the `catalogs` collection (visibility, condition types,
statuses, privileges...), and `scripts/create_super_user.js` fails with
`No existe el catalogo USER_PRIVILEGES` if it is missing. The catalogs are copied from the local
MongoDB through an SSH tunnel, then the super user is created through the same tunnel.

**Tools on Windows** (once; reopen PowerShell afterwards):

```powershell
winget install MongoDB.Shell
winget install MongoDB.DatabaseTools
```

**Export the reference data from the local Mongo** (once). `<localdb>` is `JM_CTRD_MDB_NAME` of the
local `.env`. `catalogs` is required; `apis`, `providers` and `assets` are the configuration data,
include them to start each environment with the same setup. Never include `triggers`,
`opportunities`, `conditions`, `users` or `sessions`.

```powershell
mongodump --uri "mongodb://localhost:27017" `
  --nsInclude "<localdb>.catalogs" --nsInclude "<localdb>.apis" `
  --nsInclude "<localdb>.providers" --nsInclude "<localdb>.assets" `
  --archive=ref.archive
```

**Open the tunnel** in a separate window and leave it open. The local port is 27018 because 27017
is used by the local MongoDB; the VPS side is the Mongo published on `127.0.0.1:27017`:

```powershell
ssh -N -L 27018:127.0.0.1:27017 <user>@<vps-ip>
```

**For each environment** (example for dev; repeat with `ctrd_qa`, `ctrd_sandbox` and `ctrd_prod` and
their passwords from `db.createUser`). Use a different super user password in prod:

```powershell
# a) Cargar catalogos y datos de configuracion (renombra <localdb>.* a ctrd_dev.*)
mongorestore --uri "mongodb://ctrd_dev:<dev password>@localhost:27018/?authSource=admin&directConnection=true" `
  --archive=ref.archive --nsFrom "<localdb>.*" --nsTo "ctrd_dev.*"

# b) Super usuario (la contrasena no queda en el historial)
$env:CTRD_SUPER_USER_USERNAME = "<username>"
$secure = Read-Host "Password super user" -AsSecureString
$env:CTRD_SUPER_USER_PASSWORD = [Runtime.InteropServices.Marshal]::PtrToStringBSTR([Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure))
$env:JM_CTRD_MDB_USER = "ctrd_dev"

mongosh "mongodb://ctrd_dev:<dev password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --file scripts/create_super_user.js

Remove-Item Env:CTRD_SUPER_USER_PASSWORD
```

It prints `Indices de users y sessions listos.` and `Super usuario <username> creado con id ...`.
`Authentication failed` means the environment user does not exist yet or its password does not
match the one in `/opt/ctrd/env/<env>.env`.

## Agents (Thursday night runner)

The agents (`agents/`) turn the weekly theses queue into conditions and a trigger with its Pine code.
The conditions they create have the status `STATUS-PENDING-FOR-APPROVE` and the triggers
`STATUS-PENDING-FINANCIAL-AGENT` (waiting for the Financial Judge's verdict on their backtest): the cron
does not evaluate those conditions and the hook ignores those triggers until the super user approves
them. When the trigger is created, its backtest is queued if a dataset exists for its asset and
timeframe (see Backtesting).

**Catalog of the Financial Judge status** (once per environment, before deploying the version that creates
agent triggers with it):

```powershell
mongosh "mongodb://ctrd_dev:<dev password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --file scripts/create_financial_agent_status_catalogs.js
```

The runner is `cmd/agent_runner`. It is built into the API image and each deploy copies it to
`/opt/ctrd/agents/bin/agent_runner-<env>` together with `deploy/agents/run_agents.sh`. A cron on the
**host** runs it on Thursday night with Claude Code headless (`claude -p`), so it uses the remaining
usage of the Claude plan. The agents have no tools, except `WebSearch` for the macroeconomist and the
trend analyst: the runner sends them all the context and makes every call to the API as the `claude`
user (privilege `AGENT`).

Each run has two steps:

1. **Company** (at most 90 minutes): the macroeconomist, the trend analyst and the financial analyst
   read the snapshot and propose ideas; the CEO picks at most 5 theses and 5 proposals and writes the
   weekly memo. The result is stored in `agent_company_runs` and the memo is sent to the super user on
   Telegram (or left as a `FRONTEND` notification if the user has no `chat_id`). An analyst that fails
   is left out; if the CEO fails nothing is created and no memo is sent. Either way step 2 runs.
2. **Theses**: the 10 oldest theses of the queue. The company's new ones are at the end, so they are
   processed the same night only if there is room.

**One-time host setup** (as your sudo user):

```bash
sudo adduser --disabled-password ctrd-agent
sudo mkdir -p /opt/ctrd/agents/env /opt/ctrd/agents/logs
sudo chown github-runner:github-runner /opt/ctrd/agents            # the deploy publishes bin/ and run_agents.sh
sudo chown ctrd-agent:ctrd-agent /opt/ctrd/agents/env /opt/ctrd/agents/logs
sudo chmod 700 /opt/ctrd/agents/env
```

**Claude Code for `ctrd-agent`** (log in with the account of the plan):

```bash
sudo -iu ctrd-agent
curl -fsSL https://claude.ai/install.sh | bash
claude            # run /login, follow the link, then /exit
# Without a browser session on the VPS: run "claude setup-token" on any machine and put the token in
# CLAUDE_CODE_OAUTH_TOKEN of the env file below
```

**Catalogs and `claude` user** (once per environment, through the same tunnel as the super user). The
script creates the `AGENT` privilege, the `STATUS-PENDING-FOR-APPROVE` and `STATUS-NOT-APPROVED`
generic statuses, the
`AGENT_THESIS_STATUS` and `AGENT_RUN_STATUS` catalogs and the user `claude`
with a fixed id (the same in every environment):

```powershell
$secure = Read-Host "Password claude" -AsSecureString
$env:CTRD_AGENT_PASSWORD = [Runtime.InteropServices.Marshal]::PtrToStringBSTR([Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure))
$env:JM_CTRD_MDB_USER = "ctrd_dev"
mongosh "mongodb://ctrd_dev:<dev password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --file scripts/create_agent_user.js
Remove-Item Env:CTRD_AGENT_PASSWORD
```

**Env file** per environment that runs the agents, based on `deploy/env/agents.env.example`:

```bash
sudo -iu ctrd-agent
nano /opt/ctrd/agents/env/prod.env && chmod 600 /opt/ctrd/agents/env/prod.env
```

**Cron** (as `ctrd-agent`, `crontab -e`). The weekly Claude usage resets on Friday at 1am (Spain
time), so the run starts on Thursday at 21:00 Spain time to spend what is left before the reset. The
VPS clock is UTC (`timedatectl`) and cron does not follow DST, so the line uses Thursday 20:00 UTC:
21:00 in winter (CET) and 22:00 in summer (CEST), both with at least 3 hours before the reset. Add one
line per environment you want to run; each run takes at most 10 theses (`AgentThesesPerRun`, FIFO, no
priority between the super user's and the agents' theses) and the rest wait for the next week. The run
stops after 6 hours; the theses it did not finish go back to the queue:

```
0 20 * * 4 /opt/ctrd/agents/run_agents.sh prod
```

**On-demand runs** (super user, from the frontend or the API). Besides the Thursday run, the super user can:

- Leave an **instruction or idea for the company** without starting anything:
  `POST /operation/create/agent_instruction` (`instruction`, 10–1000 characters). The next company run
  (Thursday or on demand) reads every pending instruction in `snapshot.history.instructions` as
  context and the CEO says in the memo what it did with each one. They are marked
  `INSTRUCTION-CONSUMED` (with `idCompanyRun`) only when that company run ends in `RUN-SUCCESS`. At
  most 10 pending at a time; list them with `GET /list/agent_instructions` and remove a pending one with
  `PUT /operation/delete/agent_instruction`.
- **Run a flow now**: `POST /operation/create/agent_run_request` with `tagFlow`
  `REQUEST-FLOW-COMPANY` (analysts, CEO and memo; it accepts an optional `instruction`, saved as above)
  or `REQUEST-FLOW-AGENTS` (the theses queue, at most 10, and then the Financial Judge). At most one
  pending or running request per flow and 5 requests in the last 24 hours. Follow them with
  `GET /list/agent_run_requests` (`REQUEST-PENDING` → `REQUEST-RUNNING` → `REQUEST-DONE` or
  `REQUEST-FAILED` with `error`) and cancel a pending one with `PUT /operation/delete/agent_run_request`.

The API cannot call `claude -p` (it runs in Docker and Claude Code is on the host), so a second cron line
runs the binary with `-poll` every 5 minutes: it takes the oldest pending request, runs it and closes
it. With nothing pending it exits without calling Claude and writes nothing to the log. It shares the
lock of the environment with the Thursday run: a poll that finds a run in progress exits and the
request waits for the next poll, and the Thursday run waits (up to 7 hours) for an on-demand run to
finish instead of being skipped. A request left in `REQUEST-RUNNING` for more than 7 hours (the runner
died) is closed as `REQUEST-FAILED` on the next poll, never re-run. On-demand runs spend the same
Claude plan usage as the Thursday one.

Catalogs (once per environment, before deploying this version):

```powershell
mongosh "mongodb://ctrd_dev:<dev password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --file scripts/create_agent_request_catalogs.js
```

Cron line (as `ctrd-agent`, next to the Thursday one, one per environment):

```
*/5 * * * * /opt/ctrd/agents/run_agents.sh prod -poll
```

**Manual run and logs**: `sudo -iu ctrd-agent /opt/ctrd/agents/run_agents.sh dev`, then
`tail -f /opt/ctrd/agents/logs/dev-$(date -u +%Y%m%d).log`. If Claude fails (e.g. the plan usage ran
out) the run stops and the theses go back to the queue for the next Thursday.

**Snapshot only** (what the agents company will read; it does not take theses nor call Claude). The
binary prints the JSON to stdout and its logs to stderr. The environment's API must already have the
`/list/agent_signals`, `/list/agent_performance` and `/list/agent_history` routes:

```bash
sudo -iu ctrd-agent
set -a; . /opt/ctrd/agents/env/dev.env; set +a
/opt/ctrd/agents/bin/agent_runner-dev -snapshot-only > ~/snapshot-dev.json
wc -c ~/snapshot-dev.json        # at most 100000 bytes; "truncated" lists the parts that were cut
```

**Company flags** (run the binary directly with the env file loaded, as above):

| Flag | What it does |
|---|---|
| `-dry-run` | Only the company, creating nothing: prints the outputs of every agent as JSON. It does use the Claude plan |
| `-company-only` | Only the company: creates its theses and proposals and sends the memo, without taking theses |
| `-skip-company` | Only the theses queue, as before the company existed |
| `-judge-only` | Only the Financial Judge phase (no company, no theses) |
| `-judge-wait` | How long the judge phase waits for queued backtests (default `15m`) |
| `-poll` | Runs the oldest on-demand request of the super user and exits (nothing pending: no Claude, no log) |

```bash
/opt/ctrd/agents/bin/agent_runner-dev -dry-run > ~/company-dev.json
```

Deploy the API before running the company: it needs the `/operation/create/agent_company_run` route.

**Financial Judge** (after the theses, in the same run). For each trigger in `STATUS-PENDING-FINANCIAL-AGENT`
(`GET /list/agent_judge_queue`) whose backtest finished, Go computes the gates on the `triggerOnly`
variant (at least 10 closed trades, average R > 0, out-of-sample average R > 0 on the last 30% of
trades, max drawdown <= 15R, best 10% of trades <= 70% of the gross profit) and the judge decides
(`PUT /operation/agent/judge_trigger`):

- `APPROVED` (only with every gate passed and score >= 65): the trigger goes to `STATUS-PENDING-FOR-APPROVE`
  for the super user's review.
- `REJECTED`: the trigger goes to `STATUS-NOT-APPROVED`; the judge's summary is stored in the run's `reviews`.
- `CHANGES_REQUESTED`: the agents named by the judge create a corrected trigger (it gets its own backtest
  and verdict) and the old one goes to `STATUS-NOT-APPROVED`. After 2 corrections per thesis it is rejected.
  A failed backtest (the Pine does not run) goes back to the Pine Author without calling the judge.

The verdict and the numbers are a `FINANCIAL_JUDGE` step in `GET /list/agent_runs`. Triggers without a
backtest (no dataset for their asset and timeframe) or still queued after `-judge-wait` wait for the
next run; the super user can review them at any time. To judge without waiting for Thursday:

```bash
/opt/ctrd/agents/bin/agent_runner-dev -judge-only
```
There is no script to run: the collection is created on the first insert and the `AGENT_RUN`
notification type is already in `create_notification_catalogs.js`. Telegram messages are only sent by
the environments with the cronjobs on.

**Weekly flow** (super user):

1. Queue the theses: `POST /operation/create/agent_thesis` (`idAsset`, `idAction`, `thesis`). List them
   with `GET /list/agent_theses` and remove a pending one with `PUT /operation/delete/agent_thesis`.
2. Optionally leave instructions for the company or ask for an on-demand run (see "On-demand runs").
   Thursday night the company adds its own and the runner processes the 10 oldest.
3. Read the memo (`GET /list/agent_company_runs` also has the ideas, the discarded ones with the reason
   and the errors) and review the proposals: `GET /list/agent_proposals?tagStatus=PROPOSAL-PENDING` and
   `PUT /operation/review/agent_proposal`. A company thesis that ends in `RUN-NEEDS-INPUT` needs no
   answer: the CEO reads the questions in the history the next week.
4. Review the runs: `GET /list/agent_runs` (each agent attempt, created condition ids and trigger id), then
   `GET /list/triggers?tagStatus=STATUS-PENDING-FOR-APPROVE` (or `STATUS-PENDING-FINANCIAL-AGENT`: the
   review also accepts triggers the Financial Judge has not seen yet), then `PUT /operation/review/trigger`
   and `PUT /operation/review/condition` with `decision` `APPROVE` or `REJECT` (`REJECT` requires a
   `comment`: it is stored in the run's `reviews` so the agents do not propose the same again). Approving a trigger
   also approves its pending conditions. Rejected records stay with `STATUS-NOT-APPROVED` (not
   deleted); a condition used by a trigger can only be rejected after rejecting the trigger, and a
   trigger with a rejected condition can't be approved.
5. Create the TradingView alert with the trigger `code` and the webhook `https://<api>/hook/trigger`.

## Webhook conditions

Create them with `POST /operation/create/condition` and `isWebhookOnly: true`: only `tag`, `name`,
`description`, `idTypeCondition`, `intervalSeconds` and the visibility are used (API, parameters and
callback are ignored). The response returns `idCondition` and `idWebhook`.

Conditions with `is_webhook_only = true` change status only through `POST /hook/condition` with
`{ "idWebhook", "tagStatus": "STATUS-ACTIVE" | "STATUS-INACTIVE", "metadata" }`. `idWebhook` is the
condition's `id_webhook` (the conditions list returns it only to the owner and the super user).

**Heartbeat**: every call renews the expiry of the status (`next_execution_at = now + interval_seconds`).
If an active condition is not confirmed before it expires, the conditions cron sets it to INACTIVE and
saves a failed evaluation with `CJCHCE005`. The client must keep sending `STATUS-ACTIVE` while the
condition holds (a TradingView alert "once per bar close" does it); set `interval_seconds` to 2-3 bars
of its timeframe. A webhook condition without `interval_seconds` never expires.

**Migration** (once per environment, through the same tunnel as the super user): gives an `id_webhook`
to the existing conditions:

```powershell
mongosh "mongodb://ctrd_dev:<dev password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --file scripts/add_condition_webhook_ids.js
```

## Telegram notifications

Opportunity notifications (created and active) go to the owner's Telegram chat; users without a
`chat_id` get a FRONTEND notification instead. Only environments with the cronjobs on (sandbox and
prod) send them, every minute, up to 5 attempts each.

1. **Catalogs** (once per environment, through the same tunnel as the super user):

   ```powershell
   mongosh "mongodb://ctrd_dev:<dev password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --file scripts/create_notification_catalogs.js
   ```

2. **Bot**: in Telegram, talk to `@BotFather`, `/newbot`, and keep the token. Put it in
   `JM_CTRD_SECRET_TELEGRAM_BOT_TOKEN` of the local `.env` (so `generate_env_files.ps1` copies it) and,
   on an already-deployed VPS, add the same line to `/opt/ctrd/env/sandbox.env` and `prod.env` by hand
   (re-running the script would generate new Mongo passwords), then recreate the containers (`up -d`,
   not `restart`, so they read the new env) from the runner checkout:

   ```bash
   cd /home/github-runner/actions-runner/_work/c-trd/c-trd/deploy
   sudo docker compose up -d ctrd-sandbox ctrd-prod
   ```

   Without a token the cron logs
   `No esta configurado JM_CTRD_SECRET_TELEGRAM_BOT_TOKEN` and sends nothing (no attempts are spent).

3. **chat_id of each user**: the user opens the bot and sends `/start`; then read the id (never paste
   this URL anywhere, it carries the token):

   ```powershell
   (Invoke-RestMethod "https://api.telegram.org/bot<token>/getUpdates").result.message.chat | Select-Object id, username
   ```

   Save it with `PUT /auth/update/me` or, as super user, `PUT /auth/update/user`. Both **replace** the
   profile: send `email`, `name` and `lastName` too, or they are erased
   (`{ "email": "...", "name": "...", "lastName": "...", "telegramChatId": 123456789 }`). Group chat ids
   are negative; add the bot to the group first.

Sandbox and prod share the bot, so a user with the same `chat_id` in both receives the messages of both.

## Backtesting

The backtester (`cmd/backtester`) simulates triggers over the candles of a TradingView "Export chart
data" CSV. The signals come from running each trigger's `pine_code` over those candles with
`/app/pine_runner` (`tools/pine_runner`, a Rust Pine interpreter built in the image, path in
`JM_CTRD_PINE_RUNNER_BIN`): every `alert()` message is read exactly as the webhook would receive it.
It is built into the API image as `/app/backtester` and runs **inside the API container of each environment**
(same env vars, same network to Mongo and the same `backtests-<env>` volume), but as a separate process:
never inside the HTTP server or the conditions cron. Each run marks stale runs as failed, processes up
to 10 queued runs (oldest first) and exits.

**Catalogs** (once per environment, through the same tunnel as the super user): creates the
`BACKTEST_RUN_STATUS` catalog:

```powershell
$env:JM_CTRD_MDB_USER = "ctrd_dev"
mongosh "mongodb://ctrd_dev:<dev password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --file scripts/create_backtest_catalogs.js
```

**Remove `signal_tags`** (once per environment, after deploying the version where the signals come
from the Pine code). Dry run first, then with `CTRD_APPLY=1`:

```powershell
mongosh "mongodb://ctrd_dev:<dev password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --file scripts/unset_backtest_signal_tags.js
$env:CTRD_APPLY = "1"; mongosh "..." --file scripts/unset_backtest_signal_tags.js; Remove-Item Env:CTRD_APPLY
```

**Cron** (as root, one line per environment in `/etc/cron.d/ctrd-backtester`). `flock` skips a minute
if the previous run is still working; the container name is `<project>-<service>-1`:

```
* * * * * root flock -n /run/ctrd-backtester-prod.lock docker exec ctrd-ctrd-prod-1 /app/backtester >> /var/log/ctrd-backtester-prod.log 2>&1
```

**Manual run**: `docker exec ctrd-ctrd-dev-1 /app/backtester -max-runs 1`.

**Flow** (super user):

1. Open the asset's chart in TradingView in the trigger's timeframe, load the history and use **Export
   chart data** with the time format **UNIX timestamp**. Only `time`, `open`, `high`, `low`, `close` and
   the optional `Volume` are read; no indicator is needed on the chart, so one export serves every
   trigger of that asset and timeframe.
2. Upload it: `POST /operation/backtest/upload_dataset` (multipart: `file`, `idAsset`,
   `idCandlestickTimeframe`, optional `allowSessionGaps=true` for markets with sessions). There is one
   dataset per asset and timeframe; a new upload replaces its file but the old one stays in the volume
   by its SHA-256, so old runs can be repeated. The upload also queues the runs of the agent triggers in
   `STATUS-PENDING-FINANCIAL-AGENT` with that asset and timeframe that have no queued or running run and
   no successful run on the new file (`queuedAgentRuns` in the response).
   Agent triggers created when the dataset already exists get their run queued at creation
   (`idBacktestRun` in the response of `POST /operation/create/trigger`). Both use fee 10 bps, slippage
   5 bps and `conditionSource` `AUTO`.
3. Queue runs: `POST /operation/backtest/create_runs` with `idDataset`, `idTriggers` (up to 25, each with
   `pine_code`; every entry `alert()` must send `stopLoss` and `takeProfit`, and `idCancel` alerts cancel
   the simulated opportunity like the live hook),
   `feeBps`, `slippageBps` and `conditionSource` (`AUTO`, `EVALUATIONS_ONLY` or `CURRENT_DATA_ONLY`).
4. Read them: `GET /list/backtest_runs` (metrics, without trades) and `GET /list/backtest_run?idRun=`
   (with every trade). `GET /list/backtest_run_bars?idRun=` returns the candles the run used
   (`{ bars: [{ time, open, high, low, close, volume }] }`, `time` in UNIX seconds) for the frontend chart.
   `GET /list/backtest_datasets` lists the uploaded datasets.

## Troubleshooting

**Job stuck in "Waiting for a runner to pick up this job"**: the runner is registered but offline.
Start its service (as your sudo user, not as `github-runner`):

```bash
cd /home/github-runner/actions-runner        # F-CTRD: /home/github-runner/actions-runner-fctrd
sudo ./svc.sh install github-runner          # "already installed" is fine
sudo ./svc.sh start
sudo ./svc.sh status                         # active (running) + "Listening for Jobs"
```

If it does not start, read its log:

```bash
sudo journalctl -u 'actions.runner.joaodemata-c-trd.*' -n 50 --no-pager
sudo journalctl -u 'actions.runner.joaodemata-f-ctrd.*' -n 50 --no-pager
```

Usual causes: the folder is not owned by the runner user
(`sudo chown -R github-runner:github-runner /home/github-runner/actions-runner*`) or missing
dependencies (`sudo ./bin/installdependencies.sh` inside the runner folder).

**Caddy lost the frontend sites after a deploy**: the Caddyfile comes from the branch that deployed
last. Promote `develop → qa → sandbox → production` so every branch has the same `deploy/caddy/`.

## Useful commands (from the runner checkout, `deploy/` folder)

```bash
docker compose ps
docker compose logs -f ctrd-prod
docker compose restart ctrd-qa
```

## Backups

Schedule a daily `mongodump` per database and copy it off the VPS (Hostinger snapshots alone are
not a backup of the data).
