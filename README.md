# aws-step-funcs

Order fulfilment on Step Functions + Go Lambdas + Terraform. Built to find where Step Functions hurts.

**TL;DR:** glue + infra outweigh business logic about 6 to 1. Good for long waits and direct AWS calls. Bad when most steps are Lambdas passing domain data around.

## Run it

```sh
make test          # unit + ASL contract tests
make lint
make zips          # build/<fn>.zip per cmd/
make tf-validate
scripts/validate-asl.sh   # AWS validator, needs creds
```

Deploy by hand:

```sh
make zips && cd terraform
terraform init -backend-config="key=step-funcs/staging.tfstate" -backend-config="bucket=aws-step-funcs-staging-terraform-state"
TF_VAR_env=staging TF_VAR_api_key=change-me terraform apply
../scripts/seed-inventory.sh "$(terraform output -raw inventory_table)"
curl -X POST "$(terraform output -raw base_url)/orders" -H 'x-api-key: change-me' -d @../events/order-big.json
curl -X POST "$(terraform output -raw base_url)/orders/ord_big_1/approval" -H 'x-api-key: change-me' -d '{"approved":true,"approver":"me"}'
curl -X POST "$(terraform output -raw base_url)/imports" -H 'x-api-key: change-me' --data-binary @../events/orders.csv
```

Fake payment tokens: `tok_decline` declines, `tok_flaky` fails 50%, `tok_fraud_down` breaks fraud check.

## What's here

| State machine | Type | Lang | Shows |
| --- | --- | --- | --- |
| `order-saga` | Standard | JSONPath | saga, task token approval, DynamoDB direct, nested Express child |
| `order-validate` | Express | JSONPath | parallel, at-least-once, hidden child errors |
| `bulk-import` | Standard | JSONPath | Distributed Map over S3 CSV |
| `reconcile` | Standard | JSONata | loop that restarts itself before 25k events |

- `cmd/` - 12 Lambdas, one zip each
- `internal/` - domain code + glue
- `internal/asl/` - contract test: ASL vs Go types
- `terraform/`, `.github/` - infra + CI

## Architecture

Three entry points, four workflows. Each workflow has its own diagram below.

```mermaid
flowchart LR
  post["POST /orders"] --> saga["order-saga"]
  csv["POST /imports"] --> bulk["bulk-import"]
  cron["Daily schedule"] --> reconcile["reconcile"]
  saga --> validate["order-validate"]
  bulk -- one saga per row --> saga
```

### 1. Place an order

```mermaid
flowchart TB
  api["API: save order to S3, start saga"] --> v["Validate<br/>Express child: validate-order + fraud-check"]
  v --> r["Reserve stock<br/>Dynamo: inventory"]
  r --> big{"Big order?"}
  big -- yes --> h["Wait for a human<br/>POST /orders/{id}/approval"]
  big -- no --> c
  h --> c["Charge card<br/>Dynamo: payments"]
  c --> s["Ship"]
  s --> done(["Completed"])
  r & h & c & s -. fails .-> undo["Undo in reverse<br/>refund, then release stock"]
  undo --> rej(["Rejected or Failed"])
```

- Every step re-reads the order from S3. Only `{bucket, key}` travels in state.
- The saga writes order status to `Dynamo: orders`.

### 2. Bulk import a CSV

```mermaid
flowchart TB
  api["API: save CSV to S3, start bulk-import"] --> map["Distributed Map<br/>reads CSV in batches of rows"]
  map --> batch["import-batch, per batch<br/>starts one order-saga per row"]
  batch --> results["Map writes results to S3"]
  results --> summary["import-summary<br/>counts started, duplicates, rejected"]
```

### 3. Settle payments

```mermaid
flowchart LR
  cron["EventBridge Scheduler"] --> rec["reconcile (JSONata)"]
  rec --> settle["payment-settle<br/>one page per loop"]
  settle --> dyn[("Dynamo: payments")]
  rec -- "after N pages, start a fresh copy" --> rec
```

### Alarms

Failed executions and `CompensationFailed` go to CloudWatch alarms, then SNS email.

## Order flow

```
POST /orders -> api: order JSON to S3, StartExecution(name = orderId)
order-saga
  RecordOrder -> Validate (order-validate, Express) -> IsValid?
    no  -> Rejected
    yes -> ReserveInventory -> NeedsApproval? -> RequestApproval (task token)
        -> ChargePayment -> ShipOrder -> Completed
  on error: [RefundIfCharged ->] ReleaseInventory -> Rejected | Failed
  compensation error -> CompensationFailed (alarm)
```

## The glue tax

| Part | Lines |
| --- | --- |
| ASL (4 files) | 899 |
| Terraform | 929 |
| Go (non-test) | 2,087 |
| Go domain logic (order, fraud, inventory, payment, shipping) | 569 |
| Go tests | 774 |

- Business rules = ~1/4 of the Go.
- Glue (ASL + Terraform + non-domain Go) = ~3,350 lines vs 569 domain.
- ASL + Terraform > all the Go.
- Same Lambda retry block copy-pasted 9 times. ASL has no imports, functions or variables.

## Problems with Step Functions

Each one: **problem**, then the glue it forced.

### 1. Error names are strings

`Catch` matches on a string. Wrap a Go error with `%w` and Step Functions sees `wrapError`, so `Catch: ["PaymentDeclined"]` misses and the order takes the wrong branch. A typo in the JSON breaks compensation with no compile error.

Glue: `sfnerr.Handler` unwraps to the right name. `TestErrorNamesMatchGo` checks ASL and Go names match both ways.

### 2. Nested workflows hide child errors

Child failure shows up in the parent as `States.TaskFailed`. Real name is buried in `Cause` as stringified JSON. Can't `Catch` on it.

Glue: child catches its own errors and returns `{"valid": false}` as success. Parent branches with `Choice`. Reading the error message takes two Pass states, because `States.StringToJson(...).field` isn't allowed.

### 3. 256 KiB state limit, and everything is in history

Big orders and CSVs don't fit. All state is stored in history for 90 days, readable by anyone with `states:GetExecutionHistory`.

Glue: claim check. State carries `{bucket, key}`, each Lambda re-reads S3 (5 GETs for one order). Saga state never holds the payment token. S3 deletes orders after 30 days. Only a Terraform validation keeps the approval timeout shorter than that.

Gap: `bulk-import` does put tokens in state. CSV rows carry `paymentToken` into the Map child input.

### 4. Missing path = uncatchable crash

Read a path that isn't there and you get `States.Runtime`. `States.ALL` doesn't catch it. No compensation runs.

Hit 3 times:
- `MarkRejected` reads `$.error` on a path with no error. Glue: Pass state fakes one.
- `ReleaseInventory` can run before reserve returned an ID. Glue: rebuild the ID with `States.Format` (duplicated).
- Failed Distributed Map has no `ResultWriterDetails`, so the summary can't run.

The contract test can't catch a bad path between two states.

### 5. Compensation is hand-drawn

No `try/finally`, no saga primitive. Every step needs a `Catch`, a `ResultPath` and the right next step, in reverse order. One wrong `Next` = refund without stock release.

Glue: every compensation Lambda is idempotent and safe if the forward step never ran. `TestGraphIsWired` checks targets exist and states are reachable. Separate log metric to alarm on `CompensationFailed`, because `ExecutionsFailed` can't tell it apart.

### 6. Idempotency lives in the execution name

Only dedup is the name: 80 chars max, limited charset, reserved 90 days.

Same name gives:
- same input, running: success
- same input, closed: `ExecutionAlreadyExists`
- different input: `ExecutionAlreadyExists`

You can't tell a safe retry from a real conflict. A timestamp in input breaks it. No lookup by name. An EventBridge rule can't set a name, so S3 triggers lose idempotency. Import uses the API and a SHA-256 of the CSV as the name.

### 7. 25,000 history event cap

`reconcile` uses ~9 events per page (Terraform budgets 11 for retries). It would die after ~2,700 pages.

Glue: count pages, start a fresh copy of itself with the cursor (`root-g<n>` naming so names don't grow). Base64 the DynamoDB cursor. Role needs `StartExecution` on itself.

### 8. Terraform fights it

- Saga needs Lambda ARNs, Lambdas need saga ARN: cycle. Glue: build ARNs as strings. Typos show at runtime.
- `${number}` placeholders make `.asl.json` invalid JSON. Editors complain, tests pre-process.
- `templatefile` ignores extra vars, so one shared var map for all four.
- Business rules split up: approval threshold in ASL (rendered by Terraform), order limit in a Go env var, approval timeout in both ASL and the approval Lambda.

### 9. IAM you find out about at runtime

Deploy succeeds. Execution fails later.

- `.sync` needs `events:PutRule/PutTargets/DescribeRule` on an AWS-managed rule.
- `.sync` on Express needs `express:` ARN, not `execution:`.
- Distributed Map needs `StartExecution` on its own ARN.
- Logging needs 8 `logs:` delivery and resource policy actions on `"*"`, and the `/aws/vendedlogs/states/` prefix or you hit the 5,120 char policy limit.
- DynamoDB transactions need `PutItem` + `UpdateItem`. No `TransactWriteItems` action exists.

### 10. Lambda envelope noise

Every Lambda result comes wrapped in `{StatusCode, Payload, ...}`. Each task needs `ResultSelector` (or `OutputPath`) + `ResultPath`: JSONPath plumbing that does no work. DynamoDB direct saves a Lambda but numbers must be strings (`{"N.$": "States.Format(...)"}`).

### 11. Express gotchas

- At-least-once. Every task must be idempotent.
- No history. Without `ALL` logging you're blind.
- 5 min max. No human approvals.

### 12. Distributed Map gotchas

- CSV columns are all strings. Manual parsing.
- CSV is flat. One line per order.
- One bad row fails the batch, retry re-runs every row. Glue: return per-row results, only throw on infra errors.
- `MaxConcurrency` doesn't limit the sagas children start. 100k rows = 100k sagas.
- Result files hold JSON-in-a-string. Decode twice.

### 13. Task tokens

- ~1 KB token, store it yourself.
- Lost notification = wait until timeout.
- Retry makes a new token, overwrite the stored one.
- Stale token returns 3 different errors. Map all to HTTP 410.
- Approval output has no schema. `ApprovalRejected` string lives in Go and ASL.

### 14. Deploys vs in-flight executions

Running executions keep the old definition but call the newest Lambda (unqualified ARNs). Old payload shape hits new code. This project doesn't publish versions, so Go input types must stay backward compatible.

### 15. No local runtime

Step Functions Local is unsupported and never covered everything. Testing here = Go unit tests + ASL contract test + AWS validator. `TestState` runs one state. A full saga needs a real deploy.

## JSONata vs JSONPath

`reconcile` (JSONata) needs less glue:

- `Assign` keeps variables. No `ResultPath` juggling. (`Assign` works in JSONPath too, but the JSONPath machines here don't use it.)
- `$iteration + 1` instead of `States.MathAdd` + Pass states.
- `$states.result.Payload.x` instead of `ResultSelector`.

Problems 4, 6 and 7 don't go away. A bad JSONata expression is still `States.Runtime`.

## Not verified

Never deployed. No AWS creds when built.

- `terraform validate` passes. Templates render to valid JSON.
- ASL not checked by AWS yet. Run `scripts/validate-asl.sh` first.
- Highest risk: `ItemBatcher.BatchInput` with JSONPath, IAM resource for `SendTaskSuccess`, `express:` ARN for `.sync`.
