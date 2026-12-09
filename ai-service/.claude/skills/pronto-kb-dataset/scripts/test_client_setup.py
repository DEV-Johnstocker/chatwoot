"""Tests for client_setup.py. Run: python3 -m unittest discover -s .claude/skills/pronto-kb-dataset/scripts"""
import csv
import json
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import client_setup  # noqa: E402

KB = (
    "knowledge_id,category,question,answer,status\n"
    "KB-0001,วิธีสั่งซื้อ,ซื้อต้องใช้อะไร?,ใช้สำเนาบัตรประชาชน,Pending Review\n"
    "KB-0002,ราคา,โปรเก่า?,ราคา 93300,Outdated\n"
    "KB-0003,ติดต่อ,ติดต่อทางไหน?,,Active\n"
    "KB-0004,ที่ตั้ง,อยู่ที่ไหน?,กาญจนบุรี,\n"
)
VARIATIONS = (
    "variation_id,knowledge_id,question_variation\n"
    "VAR-0001,KB-0001,เตรียมอะไรบ้างคะ\n"
    "VAR-0002,KB-0002,โปรเก่ายังได้ไหม\n"
    "VAR-0003,KB-0004,ที่ไหนคะ\n"
    "VAR-0004,KB-9999,ไม่มีในชีต\n"
    "VAR-0005,KB-0004,\n"
)


def write(text):
    f = tempfile.NamedTemporaryFile("w", suffix=".csv", delete=False, encoding="utf-8")
    f.write(text)
    f.close()
    return f.name


class Convert(unittest.TestCase):
    def setUp(self):
        self.out = tempfile.mkdtemp()
        self.report = client_setup.convert(write(KB), write(VARIATIONS), account=901, out=self.out, forbid=["ครับ"])

    def load(self, name):
        with open(os.path.join(self.out, name), encoding="utf-8") as f:
            return json.load(f)

    def test_kb_keeps_answered_rows_that_are_not_retired(self):
        # Arrange: setUp converted the sheet
        # Act
        kb = self.load("kb.json")
        # Assert
        self.assertEqual(kb, [
            {"question": "ซื้อต้องใช้อะไร?", "answer": "ใช้สำเนาบัตรประชาชน"},
            {"question": "อยู่ที่ไหน?", "answer": "กาญจนบุรี"},
        ])

    def test_feed_csv_has_the_id_column_the_importer_needs(self):
        # Arrange
        path = os.path.join(self.out, "feed.csv")
        # Act
        with open(path, encoding="utf-8", newline="") as f:
            rows = list(csv.DictReader(f))
        # Assert
        self.assertEqual([r["id"] for r in rows], ["kb-0001", "kb-0004"])
        self.assertEqual(rows[0]["category"], "วิธีสั่งซื้อ")
        self.assertEqual(rows[0]["answer"], "ใช้สำเนาบัตรประชาชน")

    def test_each_variation_of_a_kept_row_becomes_a_loose_case(self):
        # Arrange
        cases = self.load("cases.json")
        # Act
        first = cases[0]
        # Assert
        self.assertEqual([c["name"] for c in cases], ["VAR-0001 KB-0001", "VAR-0003 KB-0004"])
        self.assertEqual(first["turns"], ["เตรียมอะไรบ้างคะ"])
        self.assertEqual(first["expect"], "answer")
        self.assertTrue(first["handoff_ok"])
        self.assertEqual(first["account_id"], 901)
        self.assertEqual(first["must_not_include"], ["ครับ"])
        self.assertIn("ใช้สำเนาบัตรประชาชน", first["note"])
        self.assertIn("need not", first["note"])

    def test_report_counts_what_was_skipped_and_why(self):
        # Arrange: setUp converted the sheet
        # Act
        r = self.report
        # Assert
        self.assertEqual(r["kb_rows"], 2)
        self.assertEqual(r["cases"], 2)
        self.assertEqual(r["skipped_rows"], {"KB-0002": "status Outdated", "KB-0003": "no answer"})
        self.assertEqual(r["skipped_variations"], {"VAR-0002": "row KB-0002 skipped", "VAR-0004": "no row KB-9999", "VAR-0005": "no question"})


class Headers(unittest.TestCase):
    def test_missing_required_column_is_refused(self):
        # Arrange
        kb = write("knowledge_id,question\nKB-1,q\n")
        # Act / Assert
        with self.assertRaisesRegex(ValueError, "answer"):
            client_setup.convert(kb, write(VARIATIONS), account=1, out=tempfile.mkdtemp())

    def test_existing_profile_is_never_overwritten(self):
        # Arrange
        out = tempfile.mkdtemp()
        with open(os.path.join(out, "profile.json"), "w", encoding="utf-8") as f:
            f.write('{"business_name": "kept"}')
        # Act
        client_setup.convert(write(KB), write(VARIATIONS), account=1, out=out)
        # Assert
        with open(os.path.join(out, "profile.json"), encoding="utf-8") as f:
            self.assertEqual(json.load(f), {"business_name": "kept"})

    def test_new_client_gets_an_empty_profile_to_fill_in(self):
        # Arrange
        out = tempfile.mkdtemp()
        # Act
        client_setup.convert(write(KB), write(VARIATIONS), account=1, out=out)
        # Assert
        with open(os.path.join(out, "profile.json"), encoding="utf-8") as f:
            self.assertEqual(sorted(json.load(f)), ["about", "business_name", "contact", "rules", "tone"])


if __name__ == "__main__":
    unittest.main()
