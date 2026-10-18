#!/usr/bin/env bash
# Sends one request per response code defined for the Product endpoints.
# Usage: BASE_URL=http://localhost:8080 ./test-endpoints.sh
# The 500 case needs the server started with ENABLE_FAULT_INJECTION=true.
BASE_URL="${BASE_URL:-http://localhost:8080}"
pass=0; fail=0

check() {
  local label="$1" expected="$2"; shift 2
  local tmp code
  tmp=$(mktemp)
  code=$(curl -s -o "$tmp" -w '%{http_code}' "$@")
  if [[ "$code" == "$expected" ]]; then
    echo "PASS [$code] $label"; pass=$((pass+1))
  else
    echo "FAIL [got $code, want $expected] $label"; fail=$((fail+1))
  fi
  [[ -s "$tmp" ]] && echo "       $(cat "$tmp")"
  rm -f "$tmp"
}

body() {  # body <product_id> [sku]
  printf '{"product_id":%s,"sku":"%s","manufacturer":"Acme Corporation","category_id":456,"weight":1250,"some_other_id":789}' \
    "$1" "${2:-ABC-123-XYZ}"
}
JSON=(-H "Content-Type: application/json")

echo "== GET /products/{productId} =="
check "existing product"                 200 "$BASE_URL/products/1"
check "product does not exist"           404 "$BASE_URL/products/999999"
check "non-integer productId"            404 "$BASE_URL/products/abc"
check "simulated internal error"         500 -H "X-Simulate-Error: 500" "$BASE_URL/products/1"

echo "== POST /products/{productId}/details =="
check "valid update"                     204 -X POST "${JSON[@]}" -d "$(body 1)" "$BASE_URL/products/1/details"
check "read back the update"             200 "$BASE_URL/products/1"
check "productId = 0 in path"            400 -X POST "${JSON[@]}" -d "$(body 0)" "$BASE_URL/products/0/details"
check "malformed JSON"                   400 -X POST "${JSON[@]}" -d '{"product_id": 1,' "$BASE_URL/products/1/details"
check "empty body"                       400 -X POST "${JSON[@]}" "$BASE_URL/products/1/details"
check "missing required fields"          400 -X POST "${JSON[@]}" -d '{"product_id":1,"sku":"X"}' "$BASE_URL/products/1/details"
check "wrong type (weight as string)"    400 -X POST "${JSON[@]}" -d '{"product_id":1,"sku":"X","manufacturer":"M","category_id":1,"weight":"heavy","some_other_id":1}' "$BASE_URL/products/1/details"
check "negative weight"                  400 -X POST "${JSON[@]}" -d '{"product_id":1,"sku":"X","manufacturer":"M","category_id":1,"weight":-5,"some_other_id":1}' "$BASE_URL/products/1/details"
check "sku longer than 100 chars"        400 -X POST "${JSON[@]}" -d "$(body 1 "$(printf 'A%.0s' {1..101})")" "$BASE_URL/products/1/details"
check "body id != path id"               400 -X POST "${JSON[@]}" -d "$(body 2)" "$BASE_URL/products/1/details"
check "product does not exist"           404 -X POST "${JSON[@]}" -d "$(body 999999)" "$BASE_URL/products/999999/details"
check "simulated internal error"         500 -X POST "${JSON[@]}" -H "X-Simulate-Error: 500" -d "$(body 1)" "$BASE_URL/products/1/details"

echo; echo "$pass passed, $fail failed"
