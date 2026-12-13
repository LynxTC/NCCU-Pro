"""Unit tests for the NCCU-Pro ingestion, normalization, and safe-merge pipeline."""

from __future__ import annotations

import importlib.util
import io
import json
import sys
import tempfile
import types
import unittest
import zipfile
from argparse import Namespace
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Optional
from unittest.mock import patch

INGEST_DIR = Path(__file__).resolve().parent
DATA_DIR = INGEST_DIR.parents[1] / "backend" / "data"
if str(INGEST_DIR) not in sys.path:
    sys.path.insert(0, str(INGEST_DIR))

from merger import normalize_text, safe_merge_program, validate_all_data_files  # noqa: E402


def _has_module(name: str) -> bool:
    try:
        return importlib.util.find_spec(name) is not None
    except (ModuleNotFoundError, ValueError):
        return False


HAS_ADAPTER_DEPS = all(
    _has_module(m) for m in ("httpx", "bs4", "lxml", "markdownify", "docx", "openpyxl")
)
HAS_PYDANTIC = _has_module("pydantic")
HAS_GENAI = _has_module("google.genai")


@dataclass
class _ProgramStub:
    payload: dict[str, Any]

    def model_dump(self) -> dict[str, Any]:
        return self.payload


@dataclass
class _ExtractionStub:
    program: _ProgramStub
    change_summary: str = "test update"
    removed_courses: list[str] = field(default_factory=list)
    rule_warnings: list[str] = field(default_factory=list)
    confidence: str = "high"


class TestNormalizationAndValidation(unittest.TestCase):
    def test_normalize_text_preserves_cjk_punctuation(self) -> None:
        self.assertEqual(normalize_text("  程式設計類課程  "), "程式設計類課程")
        self.assertEqual(normalize_text("機率與統計"), "機率與統計")
        self.assertEqual(normalize_text("\u3000數位鑑識\u3000"), "數位鑑識")
        self.assertEqual(normalize_text("\uf981性"), "女性")
        self.assertEqual(normalize_text("\ufa01量"), "度量")
        self.assertEqual(normalize_text("１９世紀Ｘ計畫"), "19世紀X計畫")
        self.assertEqual(normalize_text("計算機程式設計（一）：基礎"), "計算機程式設計（一）：基礎")

    def test_validate_real_backend_data(self) -> None:
        errors = validate_all_data_files(DATA_DIR)
        self.assertEqual(errors, [], f"預期真實資料全部通過驗證，實際錯誤: {errors}")

    def test_validate_catches_typos_and_compat_chars(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_dir = Path(tmp)
            bad_program = {
                "商學院": {
                    "sample": {
                        "name": "測試學程",
                        "min_credits": 9.0,
                        "typo_field": True,
                        "requirements": [
                            {
                                "category": "必修",
                                "courses": ["數位鑑\uf9fc"],
                            }
                        ],
                    }
                }
            }
            (tmp_dir / "credit_programs.json").write_text(
                json.dumps(bad_program, ensure_ascii=False), encoding="utf-8"
            )
            for fn in ("micro_programs.json", "commerce_specialty_programs.json"):
                (tmp_dir / fn).write_text("{}", encoding="utf-8")
            (tmp_dir / "taica_programs.json").write_text(
                '{"categories": {}, "programs": {}}', encoding="utf-8"
            )
            (tmp_dir / "departments_grouped.json").write_text("{}", encoding="utf-8")

            errors = validate_all_data_files(tmp_dir)
            joined = "\n".join(errors)
            self.assertIn("typo_field", joined)
            self.assertIn("數位鑑", joined)

    def test_validate_course_rules_semester(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_dir = Path(tmp)
            data = {
                "社科院": {
                    "sem_ok": {
                        "name": "學期限制測試",
                        "min_credits": 6.0,
                        "course_rules": [{"courses": ["憲法"], "semester": "1"}],
                        "requirements": [{"category": "必修", "courses": ["憲法"]}],
                    },
                    "sem_bad": {
                        "name": "無效學期測試",
                        "min_credits": 6.0,
                        "course_rules": [{"courses": ["憲法"], "semester": "3"}],
                        "requirements": [{"category": "必修", "courses": ["憲法"]}],
                    },
                }
            }
            (tmp_dir / "credit_programs.json").write_text(
                json.dumps(data, ensure_ascii=False), encoding="utf-8"
            )
            for fn in ("micro_programs.json", "commerce_specialty_programs.json"):
                (tmp_dir / fn).write_text("{}", encoding="utf-8")
            (tmp_dir / "taica_programs.json").write_text(
                '{"categories": {}, "programs": {}}', encoding="utf-8"
            )
            (tmp_dir / "departments_grouped.json").write_text("{}", encoding="utf-8")

            errors = validate_all_data_files(tmp_dir)
            joined = "\n".join(errors)
            self.assertNotIn("sem_ok", joined)
            self.assertIn("sem_bad.course_rules[0].semester", joined)


class TestSafeMergeProgram(unittest.TestCase):
    def test_additive_first_preserves_old_courses_rules_and_categories(self) -> None:
        existing = {
            "name": "金融科技專長學程",
            "min_credits": 15.0,
            "description": "舊說明",
            "url": "https://example.nccu.edu.tw/fintech",
            "mutually_exclusive_groups": [["計算機概論", "計算機程式設計"]],
            "major_restriction": {
                "mode": "only",
                "college": "商學院",
                "message": "僅限商學院學生",
            },
            "requirements": [
                {
                    "category": "必修課程",
                    "min_credits": 3.0,
                    "courses": ["金融科技導論", "已停開舊課"],
                },
                {
                    "category": "舊保留分類",
                    "min_count": 1,
                    "courses": ["歷史認列課"],
                },
            ],
        }
        extraction = _ExtractionStub(
            program=_ProgramStub(
                {
                    "name": "金融科技專長學程",
                    "min_credits": 15.0,
                    "description": "新說明",
                    "url": "",
                    "requirements": [
                        {
                            "category": "必修課程",
                            "min_credits": 3.0,
                            "courses": ["金融科技導論", "生成式ＡＩ應用"],
                        }
                    ],
                }
            ),
            removed_courses=["已停開舊課"],
            rule_warnings=["新增選修限制待確認"],
        )

        merged, summary = safe_merge_program(existing, extraction, allow_delete=False)
        self.assertTrue(summary.changed)
        self.assertEqual(merged["url"], "https://example.nccu.edu.tw/fintech")
        self.assertIn("mutually_exclusive_groups", merged)
        self.assertIn("major_restriction", merged)
        self.assertEqual(
            merged["requirements"][0]["courses"],
            ["金融科技導論", "已停開舊課", "生成式AI應用"],
        )
        self.assertEqual(len(merged["requirements"]), 2)
        self.assertEqual(merged["requirements"][1]["category"], "舊保留分類")
        self.assertIn("[必修課程] 生成式AI應用", summary.added_courses)
        self.assertIn("[必修課程] 已停開舊課", summary.missing_from_new)
        self.assertTrue(any("舊保留分類" in w for w in summary.warnings))
        self.assertIn("新增選修限制待確認", summary.warnings)

    def test_allow_delete_removes_unlisted_courses_and_categories(self) -> None:
        existing = {
            "name": "測試學程",
            "min_credits": 6.0,
            "requirements": [
                {"category": "必修", "courses": ["課A", "課B"]},
                {"category": "舊分類", "courses": ["課C"]},
            ],
        }
        extraction = _ExtractionStub(
            program=_ProgramStub(
                {
                    "name": "測試學程",
                    "min_credits": 6.0,
                    "requirements": [{"category": "必修", "courses": ["課B", "課D"]}],
                }
            )
        )
        merged, _ = safe_merge_program(existing, extraction, allow_delete=True)
        self.assertEqual(len(merged["requirements"]), 1)
        self.assertEqual(merged["requirements"][0]["courses"], ["課B", "課D"])

    def test_new_program_initializes_compact_dict(self) -> None:
        extraction = _ExtractionStub(
            program=_ProgramStub(
                {
                    "name": "新學程",
                    "min_credits": 9.0,
                    "description": "修滿 9 學分",
                    "url": "https://example.nccu.edu.tw/new",
                    "requirements": [
                        {
                            "category": "選修",
                            "min_credits": 9.0,
                            "courses": ["課程類一", "課程類一"],
                        }
                    ],
                }
            )
        )
        merged, summary = safe_merge_program(None, extraction)
        self.assertTrue(summary.changed)
        self.assertEqual(merged["requirements"][0]["courses"], ["課程類一"])
        self.assertEqual(summary.added_courses, ["課程類一"])

    def test_preserves_thresholds_and_description_when_omitted_or_unchanged(self) -> None:
        existing = {
            "name": "測試學程",
            "min_credits": 15.0,
            "description": "修習達 15 學分",
            "url": "https://example.nccu.edu.tw",
            "requirements": [
                {"category": "群修課程", "min_credits": 3.0, "min_count": 1, "courses": ["課A"]}
            ],
        }
        extraction = _ExtractionStub(
            program=_ProgramStub(
                {
                    "name": "測試學程",
                    "min_credits": 15.0,
                    "description": "一段被重寫的很長描述",
                    "url": "https://example.nccu.edu.tw",
                    "requirements": [
                        {"category": "群修課程", "min_credits": 3.0, "min_count": 0, "courses": ["課A"]}
                    ],
                }
            )
        )
        merged, summary = safe_merge_program(existing, extraction)
        self.assertEqual(merged["requirements"][0]["min_count"], 1)
        self.assertEqual(merged["description"], "修習達 15 學分")
        self.assertFalse(summary.changed)

        extraction_changed = _ExtractionStub(
            program=_ProgramStub(
                {
                    "name": "測試學程",
                    "min_credits": 16.0,
                    "description": "修習達 16 學分",
                    "requirements": [
                        {"category": "群修課程", "min_credits": 4.0, "min_count": 1, "courses": ["課A"]}
                    ],
                }
            )
        )
        merged2, summary2 = safe_merge_program(existing, extraction_changed)
        self.assertTrue(summary2.changed)
        self.assertEqual(merged2["description"], "修習達 16 學分")
        self.assertTrue(any("min_credits" in w for w in summary2.warnings))

    def test_preserves_course_rules_semester_on_compact_and_merge(self) -> None:
        extraction = _ExtractionStub(
            program=_ProgramStub(
                {
                    "name": "PPESA",
                    "min_credits": 19.0,
                    "course_rules": [{"courses": ["中華民國憲法及政府"], "semester": "1"}],
                    "requirements": [
                        {"category": "群B：政治", "min_count": 1, "courses": ["中華民國憲法及政府"]}
                    ],
                }
            )
        )
        merged, summary = safe_merge_program(None, extraction)
        self.assertTrue(summary.changed)
        self.assertEqual(
            merged["course_rules"],
            [{"courses": ["中華民國憲法及政府"], "semester": "1"}],
        )


@unittest.skipUnless(HAS_ADAPTER_DEPS, "Optional adapter dependencies not installed")
class TestAdapters(unittest.TestCase):
    def test_normalize_gdrive_url(self) -> None:
        from adapters import normalize_gdrive_url

        self.assertEqual(
            normalize_gdrive_url("https://drive.google.com/file/d/1AbC_xyz-99/view?usp=sharing"),
            "https://drive.google.com/uc?export=download&id=1AbC_xyz-99",
        )
        self.assertEqual(
            normalize_gdrive_url("https://www.nccu.edu.tw/test.pdf"),
            "https://www.nccu.edu.tw/test.pdf",
        )

    def test_html_to_markdown_and_links(self) -> None:
        from adapters import _html_to_markdown_and_links

        html = """
        <html>
          <head><script>alert(1)</script><style>.x{}</style></head>
          <body>
            <nav>導覽列應該被移除</nav>
            <main>
              <h1>金融科技學程</h1>
              <table><tr><th>科目</th><th>學分</th></tr><tr><td>程式設計</td><td>3</td></tr></table>
              <a href="/uploads/rules.pdf">課程表PDF</a>
              <a href="DownloadFile.ashx?id=123">下載Word</a>
              <a href="https://drive.google.com/file/d/abc123/view">雲端附件</a>
              <a href="mailto:test@nccu.edu.tw">Email</a>
            </main>
            <footer>頁尾應該被移除</footer>
          </body>
        </html>
        """
        md_text, links = _html_to_markdown_and_links(html, "https://example.nccu.edu.tw/page/1")
        self.assertIn("金融科技學程", md_text)
        self.assertIn("程式設計", md_text)
        self.assertNotIn("導覽列應該被移除", md_text)
        self.assertNotIn("頁尾應該被移除", md_text)
        self.assertEqual(
            links,
            [
                "https://example.nccu.edu.tw/uploads/rules.pdf",
                "https://example.nccu.edu.tw/page/DownloadFile.ashx?id=123",
                "https://drive.google.com/uc?export=download&id=abc123",
            ],
        )

    def test_html_respects_base_href(self) -> None:
        from adapters import _html_to_markdown_and_links

        html = """
        <html>
          <head><base href="https://european.nccu.edu.tw/"/></head>
          <body>
            <main>
              <a href="upload/23/doc/41866/rules.pdf">施行細則PDF</a>
            </main>
          </body>
        </html>
        """
        _, links = _html_to_markdown_and_links(
            html, "https://european.nccu.edu.tw/PageDoc/Detail?fid=6640&id=41866"
        )
        self.assertEqual(links, ["https://european.nccu.edu.tw/upload/23/doc/41866/rules.pdf"])

    def test_detect_binary_ext_magic_bytes_and_rejects_fake_pdf_html(self) -> None:
        from adapters import _detect_binary_ext

        self.assertEqual(
            _detect_binary_ext(b"%PDF-1.5\n...", "https://drive.usercontent.google.com/download", "application/octet-stream"),
            ".pdf",
        )
        self.assertEqual(
            _detect_binary_ext(b"   <!DOCTYPE html><html>viewer</html>", "https://www.law.nccu.edu.tw/xhr/file/rules.pdf", "text/html"),
            "",
        )
        self.assertEqual(_detect_binary_ext(b"\x89PNG\r\n\x1a\n...", "img.png"), ".png")
        self.assertEqual(_detect_binary_ext(b"\xff\xd8\xff\xe0...", "img.jpg"), ".jpg")

    def test_extract_pdf_from_viewer_html(self) -> None:
        from adapters import _extract_pdf_from_viewer_html

        viewer_html = """
        <!DOCTYPE html><html><script>
        var pdfUrl = '/uploads/bulletin_file/file/6849395cdca3a34381bf4ded/rules.pdf';
        </script></html>
        """
        resolved = _extract_pdf_from_viewer_html(
            viewer_html, "https://www.law.nccu.edu.tw/xhr/announcements/file/6849395cdca3a34381bf4ded/rules.pdf"
        )
        self.assertEqual(
            resolved,
            "https://www.law.nccu.edu.tw/uploads/bulletin_file/file/6849395cdca3a34381bf4ded/rules.pdf",
        )

    def test_odt_extraction(self) -> None:
        from adapters import _detect_binary_ext, _extract_odt_markdown

        odt_xml = (
            '<?xml version="1.0" encoding="UTF-8"?>'
            '<office:document-content '
            'xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" '
            'xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" '
            'xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0">'
            "<office:body><office:text>"
            "<text:p>德語文化微學程科目表</text:p>"
            "<table:table>"
            "<table:table-row><table:table-cell><text:p>科目</text:p></table:table-cell>"
            "<table:table-cell><text:p>學分</text:p></table:table-cell></table:table-row>"
            "<table:table-row><table:table-cell><text:p>德國文化概論</text:p></table:table-cell>"
            "<table:table-cell><text:p>4</text:p></table:table-cell></table:table-row>"
            "</table:table>"
            "</office:text></office:body></office:document-content>"
        )
        buf = io.BytesIO()
        with zipfile.ZipFile(buf, "w") as zf:
            zf.writestr("content.xml", odt_xml)
        odt_bytes = buf.getvalue()
        self.assertEqual(_detect_binary_ext(odt_bytes, "rules.odt"), ".odt")
        md_out = _extract_odt_markdown(odt_bytes)
        self.assertIn("德語文化微學程科目表", md_out)
        self.assertIn("| 德國文化概論 | 4 |", md_out)

    def test_attachment_priority_and_syllabus_img(self) -> None:
        from adapters import _html_to_markdown_and_links

        html = """
        <html><body><main>
          <a href="/uploads/form.docx">微學程修讀申請表</a>
          <a href="/uploads/courses.pdf">修習科目一覽表</a>
          <img alt="Site Logo" src="/assets/logo.png"/>
          <img alt="115-1 人文創新學分學程 課程表" src="/upload/86/doc/42670/115-1_schedule.jpg"/>
        </main></body></html>
        """
        _, links = _html_to_markdown_and_links(html, "https://ccis.nccu.edu.tw/PageDoc?fid=13560")
        self.assertEqual(links[0], "https://ccis.nccu.edu.tw/uploads/courses.pdf")
        self.assertIn("https://ccis.nccu.edu.tw/upload/86/doc/42670/115-1_schedule.jpg", links)
        self.assertNotIn("https://ccis.nccu.edu.tw/assets/logo.png", links)

    def test_nuxt_directus_extraction_and_tiered_priority(self) -> None:
        from adapters import _html_to_markdown_and_links

        nuxt_data = json.dumps(
            [
                {"rows": 1},
                [2, 5],
                {"name": 3, "files": [4]},
                "X實驗學院組織辦法",
                {"directus_files_id": "11111111-1111-1111-1111-111111111111"},
                {"name": 6, "files": [7]},
                "【行動實踐微學程】修習科目一覽表",
                {"directus_files_id": "22222222-2222-2222-2222-222222222222"},
            ],
            ensure_ascii=False,
        )
        html = (
            "<html><head>"
            "<script>window.__NUXT__={};window.__NUXT__.config={public:{api:{base:\"https://x.nccu.edu.tw/cms/\"}}};</script>"
            f'<script id="__NUXT_DATA__" type="application/json">{nuxt_data}</script>'
            "</head><body><main>法規</main></body></html>"
        )
        _, links = _html_to_markdown_and_links(html, "https://x.nccu.edu.tw/about-college/regulations?page=2")
        self.assertEqual(
            links,
            [
                "https://x.nccu.edu.tw/cms/assets/22222222-2222-2222-2222-222222222222",
                "https://x.nccu.edu.tw/cms/assets/11111111-1111-1111-1111-111111111111",
            ],
        )

    def test_find_followup_page_links_and_context_terms(self) -> None:
        from adapters import _extract_page_context_terms, _find_followup_page_links

        html = """
        <html>
          <head><title>民族學系 - 原住民族發展微學程</title></head>
          <body>
            <nav><a href="/documents">規章表格</a></nav>
            <main>
              <h1>國立政治大學民族學系「原住民族發展微學程」施行細則</h1>
              <a href="/zh_tw/News/form-123">財工學程申請表</a>
              <a href="https://external.example.com/other">外部連結</a>
            </main>
          </body>
        </html>
        """
        terms = _extract_page_context_terms(html)
        self.assertIn("原住民族發展微學程", terms)
        followups = _find_followup_page_links(html, "https://ctid.nccu.edu.tw/news/20")
        self.assertEqual(
            followups,
            [
                "https://ctid.nccu.edu.tw/zh_tw/News/form-123",
                "https://ctid.nccu.edu.tw/documents",
            ],
        )

    def test_docx_and_xlsx_extraction_and_local_files(self) -> None:
        from docx import Document
        from openpyxl import Workbook

        from adapters import _extract_docx_markdown, _extract_xlsx_markdown, load_local_file, load_raw_text

        doc = Document()
        doc.add_paragraph("微學程修業規定")
        tbl = doc.add_table(rows=2, cols=2)
        tbl.cell(0, 0).text = "科目名稱"
        tbl.cell(0, 1).text = "學分"
        tbl.cell(1, 0).text = "資料探勘"
        tbl.cell(1, 1).text = "3"
        docx_buf = io.BytesIO()
        doc.save(docx_buf)
        docx_md = _extract_docx_markdown(docx_buf.getvalue())
        self.assertIn("微學程修業規定", docx_md)
        self.assertIn("| 資料探勘 | 3 |", docx_md)

        wb = Workbook()
        ws = wb.active
        ws.title = "認列科目"
        ws.append(["科目", "必選修"])
        ws.append(["機器學習", "選修"])
        xlsx_buf = io.BytesIO()
        wb.save(xlsx_buf)
        xlsx_md = _extract_xlsx_markdown(xlsx_buf.getvalue())
        self.assertIn("### 工作表: 認列科目", xlsx_md)
        self.assertIn("| 機器學習 | 選修 |", xlsx_md)

        src1 = load_raw_text("  課程A\n\n課程B  ")
        src2 = load_raw_text("課程A 課程B")
        self.assertEqual(src1.content_hash, src2.content_hash)

        with tempfile.TemporaryDirectory() as tmp:
            pdf_path = Path(tmp) / "sample.pdf"
            pdf_path.write_bytes(b"%PDF-1.4\n%test\n")
            pdf_src = load_local_file(pdf_path)
            self.assertIsNone(pdf_src.error)
            self.assertEqual(len(pdf_src.attachments), 1)
            self.assertEqual(pdf_src.attachments[0].mime_type, "application/pdf")
            self.assertTrue(pdf_src.content_hash)


@unittest.skipUnless(HAS_PYDANTIC, "pydantic not installed")
class TestPydanticSchemaInterop(unittest.TestCase):
    def test_extraction_result_validates_and_merges(self) -> None:
        from schema import ExtractionResult

        payload = {
            "program": {
                "name": "測試跨領域學程",
                "min_credits": 12.0,
                "description": "修畢 12 學分",
                "url": "https://example.nccu.edu.tw",
                "requirements": [
                    {"category": "必修課程", "min_credits": 6.0, "courses": ["程式設計", "資料結構"]}
                ],
                "cross_category_rules": [
                    {
                        "label": "跨群要求",
                        "categories": ["必修課程"],
                        "min_total_count": 2,
                    }
                ],
            },
            "change_summary": "新增兩門課",
            "removed_courses": [],
            "rule_warnings": [],
            "confidence": "high",
        }
        res = ExtractionResult.model_validate(payload)
        merged, summary = safe_merge_program(None, res)
        self.assertTrue(summary.changed)
        self.assertEqual(merged["name"], "測試跨領域學程")
        self.assertEqual(merged["cross_category_rules"][0]["min_total_count"], 2)

    @unittest.skipUnless(HAS_GENAI, "google-genai not installed")
    def test_gemini_t_schema_conversion(self) -> None:
        from google.genai import _transformers
        from schema import ExtractionResult

        converted = _transformers.t_schema(None, ExtractionResult)
        self.assertIsNotNone(converted)
        self.assertIn("program", converted.properties)


class TestBatchSweep(unittest.TestCase):
    def test_rate_limit_detection_and_retry(self) -> None:
        from cli import _call_extract_with_retry, _is_rate_limit_error

        self.assertTrue(_is_rate_limit_error(RuntimeError("429 RESOURCE_EXHAUSTED")))
        self.assertFalse(_is_rate_limit_error(RuntimeError("404 NOT_FOUND")))

        attempts = {"count": 0}

        def flaky_extract(**kwargs: Any) -> str:
            attempts["count"] += 1
            if attempts["count"] == 1:
                raise RuntimeError("429 RESOURCE_EXHAUSTED")
            return "ok"

        self.assertEqual(
            _call_extract_with_retry(
                flaky_extract,
                source=None,
                program_name="p",
                existing_program={},
                model_name=None,
                retry_wait=0,
            ),
            "ok",
        )
        self.assertEqual(attempts["count"], 2)

        def always_429(**kwargs: Any) -> str:
            raise RuntimeError("429 RESOURCE_EXHAUSTED")

        with self.assertRaises(RuntimeError):
            _call_extract_with_retry(
                always_429,
                source=None,
                program_name="p",
                existing_program={},
                model_name=None,
                retry_wait=0,
            )

    def test_unsynced_only_resumes_across_batches(self) -> None:
        from cli import cmd_sync

        with tempfile.TemporaryDirectory() as tmp:
            tmp_dir = Path(tmp)
            data_dir = tmp_dir / "data"
            data_dir.mkdir()

            credit_data = {
                "商學院": {
                    "prog_a": {
                        "name": "學程A",
                        "min_credits": 6.0,
                        "url": "https://example.nccu.edu.tw/a",
                        "requirements": [{"category": "必修", "courses": ["課A1"]}],
                    },
                    "prog_b": {
                        "name": "學程B",
                        "min_credits": 6.0,
                        "url": "https://example.nccu.edu.tw/b",
                        "requirements": [{"category": "必修", "courses": ["課B1"]}],
                    },
                }
            }
            (data_dir / "credit_programs.json").write_text(
                json.dumps(credit_data, ensure_ascii=False), encoding="utf-8"
            )
            for fn in ("micro_programs.json", "commerce_specialty_programs.json"):
                (data_dir / fn).write_text("{}", encoding="utf-8")
            (data_dir / "taica_programs.json").write_text(
                '{"categories": {}, "programs": {}}', encoding="utf-8"
            )
            (data_dir / "departments_grouped.json").write_text("{}", encoding="utf-8")

            snapshots_path = tmp_dir / "snapshots.json"
            snapshots_path.write_text(
                json.dumps(
                    {
                        "credit_programs.json:商學院:prog_a": {
                            "url": "https://example.nccu.edu.tw/a",
                            "content_hash": "hash_a",
                        },
                        "credit_programs.json:商學院:prog_b": {
                            "url": "https://example.nccu.edu.tw/b",
                            "content_hash": "hash_b",
                        },
                    },
                    ensure_ascii=False,
                ),
                encoding="utf-8",
            )

            called: list[str] = []

            def fake_fetch_url(url: str, cache: Any = None, timeout: float = 25.0) -> Any:
                return types.SimpleNamespace(
                    source_label=url,
                    markdown_text="dummy",
                    attachments=[],
                    content_hash="hash_a" if url.endswith("/a") else "hash_b",
                    error=None,
                )

            def fake_extract_program(
                source: Any, program_name: str, existing_program: Any = None, model_name: Any = None
            ) -> Any:
                called.append(program_name)
                req = dict(existing_program["requirements"][0])
                req["courses"] = list(req["courses"]) + [f"{program_name}_新課"]
                return _ExtractionStub(
                    program=_ProgramStub(
                        {
                            "name": program_name,
                            "min_credits": 6.0,
                            "url": existing_program["url"],
                            "requirements": [req],
                        }
                    )
                )

            fake_adapters = types.ModuleType("adapters")
            fake_adapters.fetch_url = fake_fetch_url
            fake_normalizer = types.ModuleType("normalizer")
            fake_normalizer.extract_program = fake_extract_program

            with patch.dict(sys.modules, {"adapters": fake_adapters, "normalizer": fake_normalizer}):
                args_batch1 = Namespace(
                    data_dir=str(data_dir),
                    snapshots=str(snapshots_path),
                    init_snapshots=False,
                    only=None,
                    limit=1,
                    unsynced_only=True,
                    llm_delay=0.0,
                    force=False,
                    dry_run=False,
                    allow_delete=False,
                    model=None,
                    report=None,
                    workers=1,
                )
                self.assertEqual(cmd_sync(args_batch1), 0)
                self.assertEqual(called, ["學程A"])

                snaps_after_1 = json.loads(snapshots_path.read_text(encoding="utf-8"))
                self.assertIn("llm_synced_at", snaps_after_1["credit_programs.json:商學院:prog_a"])
                self.assertNotIn("llm_synced_at", snaps_after_1["credit_programs.json:商學院:prog_b"])

                self.assertEqual(cmd_sync(args_batch1), 0)
                self.assertEqual(called, ["學程A", "學程B"])

                snaps_after_2 = json.loads(snapshots_path.read_text(encoding="utf-8"))
                self.assertIn("llm_synced_at", snaps_after_2["credit_programs.json:商學院:prog_b"])


if __name__ == "__main__":
    unittest.main()
