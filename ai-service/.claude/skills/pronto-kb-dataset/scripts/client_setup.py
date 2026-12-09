#!/usr/bin/env python3
"""Turn a client's extracted knowledge sheet into files the LOCAL bot check can use.

Input: two CSV exports from the client's sheet (the extraction template):
  - the knowledge tab: knowledge_id, question, answer (category, status optional)
  - the question-variations tab: variation_id, knowledge_id, question_variation

Output, in --out:
  - kb.json      FAQs for answer-eval -seed-kb ([{question, answer}])
  - feed.csv     the same rows with the id column the importer needs (sync as a source)
  - cases.json   one loose test case per customer wording, for answer-eval -cases
  - profile.json an empty business profile to fill in by hand (kept if it exists)

The cases are deliberately loose: a reply passes when it agrees with the row's
answer, need not repeat every detail, and may hand off instead. Tighten single
cases by hand only when a behaviour matters.

Usage:
  python3 client_setup.py --kb kb.csv --variations variations.csv --account 901 --out DIR [--forbid ครับ]
"""
import argparse
import csv
import json
import os
import sys

RETIRED = {"rejected", "outdated", "archived", "deprecated", "retired"}
KB_REQUIRED = ("knowledge_id", "question", "answer")
VAR_REQUIRED = ("variation_id", "knowledge_id", "question_variation")
PROFILE_FIELDS = ("business_name", "about", "tone", "contact", "rules")
NOTE = ("A correct reply agrees with this answer; it need not repeat every detail, "
        "and handing the customer to staff is also fine. Answer: {answer}")


def read_rows(path, required):
    with open(path, encoding="utf-8-sig", newline="") as f:
        reader = csv.DictReader(f)
        missing = [c for c in required if c not in (reader.fieldnames or [])]
        if missing:
            raise ValueError(f"{path}: missing column(s) {', '.join(missing)}")
        return [{k: (v or "").strip() for k, v in row.items() if k} for row in reader]


def keep_row(row):
    """Return the reason a knowledge row is skipped, or "" to keep it."""
    status = row.get("status", "")
    if status.lower() in RETIRED:
        return f"status {status}"
    if not row["answer"] or not row["question"]:
        return "no answer" if row["question"] else "no question"
    return ""


def write_json(path, data):
    with open(path, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False, indent=1)
        f.write("\n")


def write_feed(path, rows):
    with open(path, "w", encoding="utf-8", newline="") as f:
        w = csv.writer(f)
        w.writerow(["id", "category", "question", "answer"])
        for r in rows:
            w.writerow([r["knowledge_id"].lower(), r.get("category", ""), r["question"], r["answer"]])


def build_cases(variations, kept, skipped_rows, account, forbid):
    cases, skipped = [], {}
    for v in variations:
        vid, kid, text = v["variation_id"], v["knowledge_id"], v["question_variation"]
        if not text:
            skipped[vid] = "no question"
        elif kid in skipped_rows:
            skipped[vid] = f"row {kid} skipped"
        elif kid not in kept:
            skipped[vid] = f"no row {kid}"
        else:
            cases.append({
                "name": f"{vid} {kid}",
                "account_id": account,
                "turns": [text],
                "expect": "answer",
                "handoff_ok": True,
                "note": NOTE.format(answer=kept[kid]["answer"]),
                "must_not_include": list(forbid),
            })
    return cases, skipped


def convert(kb_csv, variations_csv, account, out, forbid=()):
    rows = read_rows(kb_csv, KB_REQUIRED)
    variations = read_rows(variations_csv, VAR_REQUIRED)
    kept, skipped_rows = {}, {}
    for r in rows:
        reason = keep_row(r)
        if reason:
            skipped_rows[r["knowledge_id"]] = reason
        else:
            kept[r["knowledge_id"]] = r
    cases, skipped_vars = build_cases(variations, kept, skipped_rows, account, forbid)

    os.makedirs(out, exist_ok=True)
    write_json(os.path.join(out, "kb.json"), [{"question": r["question"], "answer": r["answer"]} for r in kept.values()])
    write_feed(os.path.join(out, "feed.csv"), kept.values())
    write_json(os.path.join(out, "cases.json"), cases)
    profile = os.path.join(out, "profile.json")
    if not os.path.exists(profile):
        write_json(profile, {k: "" for k in PROFILE_FIELDS})
    return {"kb_rows": len(kept), "cases": len(cases),
            "skipped_rows": skipped_rows, "skipped_variations": skipped_vars}


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--kb", required=True, help="CSV export of the knowledge tab")
    p.add_argument("--variations", required=True, help="CSV export of the question-variations tab")
    p.add_argument("--account", type=int, required=True, help="LOCAL ai-service account id for the cases")
    p.add_argument("--out", required=True, help="client folder to write into")
    p.add_argument("--forbid", action="append", default=[], help="text no reply may contain (repeatable), e.g. ครับ")
    a = p.parse_args(argv)
    try:
        report = convert(a.kb, a.variations, a.account, a.out, a.forbid)
    except ValueError as e:
        print(f"error: {e}", file=sys.stderr)
        return 1
    print(json.dumps(report, ensure_ascii=False, indent=1))
    return 0


if __name__ == "__main__":
    sys.exit(main())
