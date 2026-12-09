#!/usr/bin/env bash
# LOCAL only: rebuild one client's bot from its sheet export and run the answer check.
#
#   client_check.sh <client-folder>
#
# The client folder (kept outside this public repository, e.g. the private
# workspace's clients/<name>/) holds:
#   client.json        {"name", "local_account_id", "forbid": ["ครับ"]}
#   sheet/Knowledge_Base.csv, sheet/Question_Variations.csv   (sheet exports)
#   profile.json       the business profile, written by hand
#   cases-extra.json   optional hand-written behaviour cases (no account_id needed)
#
# Steps:
#   1. client_setup.py turns the sheet into kb.json, feed.csv and loose cases (build/)
#   2. the loose cases and cases-extra.json are joined into build/all-cases.json
#   3. this account's earlier seeded FAQs are removed from the LOCAL database
#   4. answer-eval seeds profile.json + kb.json into the LOCAL account and runs every case
# Results: <client-folder>/build/result.txt and result.json.
#
# Environment (defaults match the README "Local environment"):
#   IMAGE (aisvc:after)  AISVC_ENV (<workspace>/local/ai-service.env)
#   SETTINGS_VOLUME (aisvc-eval-haiku)  NETWORK (chatwoot-local_default)
#   LOCAL_PG_CONTAINER (chatwoot-local-postgres-1)
set -euo pipefail

dir="$(cd "${1:?usage: client_check.sh <client-folder>}" && pwd)"
here="$(cd "$(dirname "$0")" && pwd)"
build="$dir/build"
image="${IMAGE:-aisvc:after}"
envfile="${AISVC_ENV:-$(cd "$here/../../../../../.." && pwd)/local/ai-service.env}"
pg="${LOCAL_PG_CONTAINER:-chatwoot-local-postgres-1}"

account="$(python3 -c 'import json,sys; print(int(json.load(open(sys.argv[1]))["local_account_id"]))' "$dir/client.json")"
forbid=()
while IFS= read -r f; do
  if [ -n "$f" ]; then forbid+=(--forbid "$f"); fi
done < <(python3 -c 'import json,sys; print("\n".join(json.load(open(sys.argv[1])).get("forbid", [])))' "$dir/client.json")

echo "LOCAL: client=$(basename "$dir") account=$account image=$image"
mkdir -p "$build"
python3 "$here/client_setup.py" --kb "$dir/sheet/Knowledge_Base.csv" --variations "$dir/sheet/Question_Variations.csv" \
  --account "$account" --out "$build" ${forbid[@]+"${forbid[@]}"}
cp "$dir/profile.json" "$build/profile.json"

python3 - "$build/cases.json" "$dir/cases-extra.json" "$account" "$build/all-cases.json" <<'EOF'
import json, os, sys
cases = json.load(open(sys.argv[1], encoding="utf-8"))
if os.path.exists(sys.argv[2]):
    for c in json.load(open(sys.argv[2], encoding="utf-8")):
        c["account_id"] = int(sys.argv[3])
        cases.append(c)
json.dump(cases, open(sys.argv[4], "w", encoding="utf-8"), ensure_ascii=False, indent=1)
print(f"cases: {len(cases)}")
EOF

# LOCAL database only: drop this account's earlier seeded FAQs, so a shorter
# sheet leaves no stale rows. answer-eval refuses accounts with real knowledge.
docker exec "$pg" sh -c "psql -U \${POSTGRES_USER:-postgres} -d ai_service -v ON_ERROR_STOP=1 -qAtc \"delete from kb_documents where account_id = $account and source_key like 'answer-eval-seed-%'\""

docker run --rm --network "${NETWORK:-chatwoot-local_default}" -v "${SETTINGS_VOLUME:-aisvc-eval-haiku}":/data \
  --env-file "$envfile" -e LANGFUSE_BASE_URL= -e LANGFUSE_PUBLIC_KEY= -e LANGFUSE_SECRET_KEY= \
  -v "$build":/out --entrypoint /answer-eval "$image" \
  -seed-account "$account" -seed-kb /out/kb.json -seed-profile /out/profile.json \
  -account "$account" -cases /out/all-cases.json -min-pass 0 -skip-rate-limited -min-completed 1 \
  -json /out/result.json > "$build/result.txt" 2>&1 || true

grep -E "^FAIL|why:|^Passed|^RAG|^Style|invented" "$build/result.txt" || tail -20 "$build/result.txt"
