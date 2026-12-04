#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp "$root"/statemachines/*.asl.json "$work"/

fn() { echo "\"arn:aws:lambda:eu-west-2:123456789012:function:$1\""; }
vars="{
  fn_validate_order=$(fn validate-order), fn_fraud_check=$(fn fraud-check),
  fn_inventory_reserve=$(fn inventory-reserve), fn_inventory_release=$(fn inventory-release),
  fn_payment_charge=$(fn payment-charge), fn_payment_refund=$(fn payment-refund),
  fn_payment_settle=$(fn payment-settle), fn_request_approval=$(fn request-approval),
  fn_ship_order=$(fn ship-order), fn_import_batch=$(fn import-batch), fn_import_summary=$(fn import-summary),
  validate_state_machine_arn=\"arn:aws:states:eu-west-2:123456789012:stateMachine:order-validate\",
  orders_table=\"orders\", results_bucket=\"results\",
  approval_threshold_minor=50000, fraud_reject_score=80, approval_timeout_seconds=86400,
  import_batch_size=50, import_max_concurrency=10, import_tolerated_failure_percentage=5,
  reconcile_max_iterations=1000
}"
vars="$(tr '\n' ' ' <<<"$vars")"

status=0
for file in "$work"/*.asl.json; do
  name="$(basename "$file" .asl.json)"
  type=STANDARD
  [[ "$name" == "order-validate" ]] && type=EXPRESS
  (cd "$work" && echo "jsonencode(jsondecode(templatefile(\"$name.asl.json\", $vars)))" | terraform console -no-color) \
    | jq -r . > "$work/$name.rendered.json"
  result="$(aws stepfunctions validate-state-machine-definition \
    --definition "file://$work/$name.rendered.json" --type "$type" --output json)"
  echo "$name ($type): $(jq -r .result <<<"$result")"
  jq -r '.diagnostics[]? | "  \(.severity) \(.code) \(.location // "") \(.message)"' <<<"$result"
  [[ "$(jq -r .result <<<"$result")" == "OK" ]] || status=1
done
exit $status
