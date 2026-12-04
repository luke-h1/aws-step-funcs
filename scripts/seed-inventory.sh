#!/usr/bin/env bash
set -euo pipefail

table="${1:?usage: seed-inventory.sh <inventory-table> [stock]}"
stock="${2:-100}"

for sku in SKU-A SKU-B SKU-C; do
  aws dynamodb put-item \
    --table-name "$table" \
    --item "{\"sku\":{\"S\":\"$sku\"},\"available\":{\"N\":\"$stock\"}}"
  echo "seeded $sku=$stock"
done
