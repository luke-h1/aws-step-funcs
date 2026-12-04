# aws-step-funcs

An order fulfilment system on AWS Step Functions, with Go Lambdas and Terraform.
The purpose of this project is to find the limits of Step Functions.
Each design choice pushes into a known constraint.
This file records the constraints and the glue code that each one needs.

## What is in this repository

| State machine | Type | Query language | What it shows |
| --- | --- | --- | --- |
| `order-saga` | Standard | JSONPath | Saga with manual compensation, task token approval, DynamoDB direct integration, nested Express child |
| `order-validate` | Express | JSONPath | Parallel branches, at-least-once execution, child errors that the parent cannot see |
| `bulk-import` | Standard | JSONPath | Distributed Map over a CSV in S3, item batches, ResultWriter output |
| `reconcile` | Standard | JSONata | Paged loop that starts a new copy of itself before the 25,000 event limit |

Other parts:

- `cmd/` contains 12 Lambda entry points. Each one is one zip, built by the `Makefile`.
- `internal/` contains the domain code and the glue code.
- `internal/asl/` contains a contract test between the ASL files and the Go types.
- `terraform/` uses the foam-proxy pattern: S3 backend with `-backend-config`, a lock table, `var.env`, `var.tags`, arm64 `provided.al2023` Lambdas, SNS alarms.
- `.github/` uses the foam-proxy composite actions: install, validate, build, deploy, destroy.

## Flow of an order

```
POST /orders
  -> api Lambda: put order JSON in S3 (claim check), StartExecution(name = orderId)
order-saga
  RecordOrder (DynamoDB putItem)
  Validate (startExecution.sync:2 -> order-validate, Express)
      Parallel: ValidateOrder | FraudCheck  -> Choice on score and total
  IsValid? -- no --> ValidationRejected -> MarkRejected -> Rejected (success)
  ReserveInventory (DynamoDB transaction in Go)
  NeedsApproval? -- yes --> RequestApproval (waitForTaskToken)
                               POST /orders/{id}/approval -> SendTaskSuccess / SendTaskFailure
  ChargePayment (idempotency key from execution name)
  ShipOrder
  MarkCompleted -> Completed
  Compensation: RefundIfCharged -> ReleaseInventory -> AfterCompensation -> MarkRejected | MarkFailed
  Any compensation fault -> CompensationFailed (log metric alarm)
```

## Commands

```sh
make test          # unit tests and ASL contract tests
make lint          # golangci-lint, foam-proxy config
make zips          # build/<function>.zip for every cmd/
make tf-validate   # terraform init -backend=false and validate
scripts/validate-asl.sh   # render each ASL template and call the AWS validator (needs credentials)
```

To deploy by hand:

```sh
make zips
cd terraform
terraform init -backend-config="key=step-funcs/staging.tfstate" -backend-config="bucket=aws-step-funcs-staging-terraform-state"
TF_VAR_env=staging TF_VAR_api_key=change-me terraform apply
../scripts/seed-inventory.sh "$(terraform output -raw inventory_table)"
curl -X POST "$(terraform output -raw base_url)/orders" -H 'x-api-key: change-me' -d @../events/order-big.json
curl -X POST "$(terraform output -raw base_url)/orders/ord_big_1/approval" -H 'x-api-key: change-me' -d '{"approved":true,"approver":"me"}'
curl -X POST "$(terraform output -raw base_url)/imports" -H 'x-api-key: change-me' --data-binary @../events/orders.csv
```

Payment tokens control the fake provider: `tok_decline` declines, `tok_flaky` fails 50% of calls, `tok_fraud_down` makes the fraud check fail.

## Size of the glue

| Part | Lines |
| --- | --- |
| ASL (4 files) | 905 |
| Terraform | 936 |
| Go, not tests | 2,118 |
| Go, of which domain logic (order, fraud, inventory, payment, shipping) | 568 |
| Go tests | 774 |

The business rules are about one quarter of the Go code.
The ASL and the Terraform together are larger than all the Go code.
The ASL has 9 copies of the same Lambda retry block and 9 `ResultSelector` blocks.
ASL has no import, function, or variable for a shared retry policy.

## Constraints that this project hits

### 1. Error names are strings across a process boundary

`Retry` and `Catch` match `ErrorEquals` against a string.
For a Go Lambda, aws-lambda-go makes that string from the Go type name with reflection.
If you wrap an error with `fmt.Errorf("...: %w", err)`, Step Functions gets `wrapError`.
Then `Catch: ["PaymentDeclined"]` does not match, and the order goes to the wrong branch.

Glue:

- `internal/sfnerr/sfnerr.go:54` (`Boundary`) unwraps to a typed error and returns `messages.InvokeResponse_Error` with the correct name.
- Every `cmd/*/main.go` wraps its handler with `sfnerr.Handler`.
- `internal/sfnerr/sfnerr_test.go` proves the `wrapError` problem.
- `internal/asl/asl_test.go` (`TestErrorNamesMatchGo`) checks that each custom name in the ASL exists in Go, and that each Go name has a match in the ASL.

Without the contract test, a typo in a JSON file breaks compensation in production with no compile error.

### 2. A nested workflow hides the error name of the child

`order-saga` starts `order-validate` with `startExecution.sync:2`.
A failure in the child arrives in the parent as `States.TaskFailed`.
The real error name is in the `Cause` field, as JSON text inside a string.
The parent cannot `Catch` on `InvalidOrder` or `FraudServiceUnavailable`.

Glue:

- The child catches its own errors and returns `{"valid": false, "reason": ...}` as a successful result.
- The parent uses a `Choice` on `$.validation.result.valid`.
- The parent retries `States.TaskFailed` for all child failures, because it cannot select one (`statemachines/order-saga.asl.json:32`).
- To read the Lambda error message, the child needs two Pass states (`statemachines/order-validate.asl.json:153`). `States.StringToJson($.error.Cause).errorMessage` is not valid. An intrinsic function result cannot have a path after it.

### 3. State data is limited to 256 KiB, and it is visible in history

An order with many lines, or a CSV file, does not fit in the state input.
Glue: the claim-check pattern in `internal/claimcheck`.
The state machine carries `{bucket, key}`, and each Lambda reads the order from S3 again.
`ValidateOrder`, `FraudCheck`, `ReserveInventory`, `ChargePayment` and `ShipOrder` each do one S3 GET for the same object.

There is a second reason for the claim check.
Step Functions keeps every state input and output in the execution history for 90 days.
Any user with console access can read it.
For this reason, the payment token is never in the state data. `payment-charge` reads it from S3.

The claim check adds a lifetime problem.
A Standard execution can run for one year.
The S3 lifecycle rule deletes orders after `claim_check_retention_days`.
Only a Terraform validation in `terraform/variables.tf` connects the two values.

### 4. A missing JSONPath is a fatal error that you cannot catch

If a path such as `$.error.Cause` is not in the state data, the execution fails with `States.Runtime`.
`Catch: ["States.ALL"]` does not catch `States.Runtime`.
No compensation runs.

This project hits the problem in three places:

- `MarkRejected` reads `$.error.Error`. The validation path did not have `$.error`. Glue: the `ValidationRejected` Pass state (`order-saga.asl.json:86`) makes a fake `$.error`.
- `ReleaseInventory` can run before `ReserveInventory` returns a result. It cannot read `$.reservation.reservationId`. Glue: the ASL calculates the reservation ID again with `States.Format` (`order-saga.asl.json:103` and `:370`). The charge idempotency key has the same duplication (`:200` and `:337`).
- When the Distributed Map fails, the error output has no `ResultWriterDetails`. The summary step cannot run on that path, although the result files exist in S3 (`bulk-import.asl.json:78`).

The contract test catches a wrong `$.Payload.<field>` for a Lambda result.
It does not catch a wrong path between two states.

### 5. Compensation is a graph that you draw by hand

Step Functions has no `try`/`finally` and no saga primitive.
Each forward step needs a `Catch` with the correct `ResultPath`, and the correct next compensation step.
The order of compensation must be the reverse of the forward order.
A mistake in one `Next` value causes a refund without a stock release, or the opposite.

Glue:

- `RefundIfCharged -> ReleaseInventory -> AfterCompensation` (`order-saga.asl.json:330`).
- `AfterCompensation` (`:396`) is a `Choice` on error name strings. It decides if the result is a business rejection or a system failure.
- Every compensation Lambda must be idempotent, and must work when the forward step never ran. `payment.Refund` and `inventory.Release` return "nothing to do" when no record exists.
- A failed compensation goes to `CompensationFailed`. The `ExecutionsFailed` metric cannot separate it from other failures, so `terraform/alarms.tf` adds a log metric filter for it.

`TestGraphIsWired` checks that each `Next` target exists and that each state is reachable.

### 6. Execution names carry the idempotency, with sharp edges

The execution name is the only built-in deduplication.
The name has a maximum of 80 characters and a limited set of characters.
A name stays reserved for 90 days after the execution closes.

`StartExecution` with an existing name has these results:

- Same input, execution still running: success, the same ARN.
- Same input, execution closed: `ExecutionAlreadyExists`.
- Different input: `ExecutionAlreadyExists`.

The caller cannot tell a safe repeat from a real conflict (`internal/imports/batch.go:79`).
The input must be a pure function of the request. A timestamp in the input breaks idempotency.
The API cannot look up an execution by name. `ExecutionArn` builds the ARN from a string (`internal/api/api.go:181`).
EventBridge cannot set an execution name, so an S3 event trigger loses idempotency. The import uses the API and a SHA-256 of the CSV as the name.

### 7. A Standard execution stops at 25,000 history events

One loop iteration in `reconcile` makes about 11 history events.
After about 2,200 pages, the execution fails.

Glue:

- `reconcile` counts its pages. At `reconcile_max_iterations`, it starts a new execution of itself with the cursor and ends (`reconcile.asl.json:68`).
- The new name must not grow each time. The state machine carries the first name as `root` and adds `-g<generation>`.
- The DynamoDB `LastEvaluatedKey` has no JSON type in the state data. `EncodeCursor` turns it into a base64 string (`internal/payment/settle.go:75`).
- The IAM role must allow `states:StartExecution` on its own ARN.

### 8. Terraform: cycles, invalid JSON, and split configuration

- The saga definition needs the Lambda ARNs. The `api` and `import-batch` Lambdas need the saga ARN. A resource reference makes a cycle. Glue: Terraform builds the state machine ARNs as strings (`terraform/lambda.tf:12`). A typo in the name pattern shows only at run time.
- A number placeholder such as `"TimeoutSeconds": ${approval_timeout_seconds}` makes the `.asl.json` file invalid JSON before `templatefile` renders it. Editors show errors. `internal/asl/asl.go:13` replaces these placeholders before the test parses the file.
- `templatefile` fails on a missing variable. It does not fail on an extra variable. All four definitions get one shared variable map.
- Business rules are in three places. The approval threshold is a literal in the ASL `Choice`. The order limit is a Go environment variable. The approval timeout is in the ASL and in the Lambda that sets the token TTL.
- The Lambda configs have different shapes. A `for_each` cannot use an object with mixed attribute types, so it uses the names (`terraform/lambda.tf:164`).

### 9. IAM that you discover at run time

The deploy succeeds without these permissions. The execution fails later.

- `startExecution.sync` needs `events:PutRule`, `events:PutTargets` and `events:DescribeRule` on a rule that AWS manages (`terraform/statemachines.tf:62`).
- `.sync` on an Express child needs `DescribeExecution` on an `express:` ARN, not an `execution:` ARN.
- A Distributed Map starts its children on the parent state machine. The parent role needs `states:StartExecution` on its own ARN (`terraform/statemachines.tf:80`).
- Execution logs need eight `logs:*Delivery*` and resource policy actions on `"*"`.
- Log groups must use the `/aws/vendedlogs/states/` prefix. Other names fill the 5,120 character CloudWatch Logs resource policy limit.
- A DynamoDB transaction needs `PutItem` and `UpdateItem`. There is no `TransactWriteItems` IAM action.

### 10. Each Lambda call returns an envelope

The `lambda:invoke` integration returns `{StatusCode, ExecutedVersion, Payload, SdkHttpMetadata, ...}`.
Every task needs a `ResultSelector` or an `OutputPath` to get `Payload`.
Then it needs a `ResultPath` to keep the input.
These are three fields of JSONPath for each step, and they do not do work.

The direct DynamoDB integration removes one Lambda, but it adds typed JSON.
A number must be a string: `{"N.$": "States.Format('{}', $.payment.amountMinor)"}`.

### 11. Express workflows

- Express runs at least once. Every task in `order-validate` must be idempotent.
- Express keeps no execution history. Without logs at level `ALL` with execution data, you cannot see a failure.
- Express has a maximum of 5 minutes, so a human approval cannot happen in Express.

### 12. Distributed Map

- The CSV reader gives each column as a string. `ParseRow` converts the numbers (`internal/imports/batch.go`).
- CSV has no nested data. Each import row is an order with one line. JSONL input can solve this.
- An error from a batch Lambda fails the full batch, and the retry repeats each row. Thus the batch Lambda returns results for each row and fails only on infrastructure errors.
- `MaxConcurrency` limits the child executions. It does not limit the sagas that the children start. A 100,000 row CSV starts 100,000 sagas as fast as the children run.
- The ResultWriter files contain each child output as a JSON string in a JSON file. `DecodeChildOutput` decodes it two times (`internal/imports/summary.go:124`).

### 13. Task tokens

- The token is about 1 KB of text. You must store it in your own table (`internal/approval`).
- If the notification is lost, the execution waits until `TimeoutSeconds`.
- A Lambda retry on the `waitForTaskToken` state makes a new token. The stored token must be overwritten.
- `SendTaskSuccess` on an old token returns `TaskTimedOut`, `TaskDoesNotExist` or `InvalidToken`. The API must map these to HTTP 410 (`internal/approval/approval.go:154`).
- The approval output has no schema. `approval.Decision` is a Go struct that nothing enforces on the ASL side.
- `SendTaskFailure` sets the error name. The `ApprovalRejected` string is in Go and in the ASL.

### 14. Versions and in-flight executions

An execution keeps the definition that it started with.
The Lambda ARNs in the definition are not qualified, so a running execution calls the newest Lambda code.
After a deploy, an old definition can send an old payload shape to new code.
To prevent this, you must publish Lambda versions and put qualified ARNs in each definition version.
This project does not do that, so the Go input types must stay backward compatible.

### 15. Local tests

There is no local runtime that matches the service.
Step Functions Local is no longer supported, and it did not support all integrations.
This project tests what it can:

- Go unit tests for each Lambda with fakes.
- The ASL contract test in `internal/asl`.
- `scripts/validate-asl.sh` calls the `ValidateStateMachineDefinition` API on the rendered templates.

The `TestState` API can run one state against AWS. A full saga test needs a deployed environment.

## JSONata compared to JSONPath

`reconcile` uses JSONata. It needs less glue than the JSONPath machines:

- `Assign` keeps variables between states. JSONPath must keep all data in one JSON document and use `ResultPath` to avoid loss.
- Arithmetic and defaults are expressions, for example `$iteration + 1`. JSONPath needs `States.MathAdd` and Pass states.
- `$states.result.Payload.nextCursor` reads the Lambda result without `ResultSelector`.

The constraints in sections 4, 6 and 7 stay the same.
A wrong JSONata expression is also a `States.Runtime` error.

## Summary

Step Functions gives these for no code: durable waits, retries with backoff, a visual history, task tokens and a managed fan-out.
The cost is a second program in JSON with no types, no reuse and no local runtime.
The contract between that program and the Go code is a set of strings.
In this project, the glue and the infrastructure are larger than the business logic by about 4 to 1.

Step Functions is a good fit when a workflow waits for a long time, or calls AWS services directly with little data.
It is a poor fit when most steps are Lambdas that pass domain data to each other.

## What is not verified

No AWS credentials were available when this project was built. These items have no deploy test:

- The project was not deployed. `terraform validate` passes, and all four templates render to valid JSON.
- The AWS validator did not check the ASL. Run `scripts/validate-asl.sh` first.
- These items have the highest risk: `ItemBatcher.BatchInput` with a path in JSONPath, the IAM resource for `SendTaskSuccess`, and the `express:` ARN for `.sync` on an Express child.
