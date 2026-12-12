"""Unified CLI for NCCU-Pro course ingestion, validation, and semester auto-sync."""

from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import sys
from datetime import datetime, timezone
from pathlib import Path
from typing import TYPE_CHECKING, Any, Optional

# Ensure local sibling imports work regardless of current working directory
sys.path.insert(0, str(Path(__file__).resolve().parent))

from merger import (
    STANDARD_DATA_FILES,
    TAICA_DATA_FILE,
    normalize_text,
    safe_merge_program,
    validate_all_data_files,
)

if TYPE_CHECKING:
    from adapters import UnifiedSource

REPO_ROOT = Path(__file__).resolve().parents[2]
DEFAULT_DATA_DIR = REPO_ROOT / "backend" / "data"
DEFAULT_SNAPSHOTS_PATH = Path(__file__).resolve().parent / "snapshots.json"


def _load_json(path: Path) -> dict[str, Any]:
    return json.loads(path.read_text(encoding="utf-8"))


def _save_json(path: Path, data: dict[str, Any]) -> None:
    path.write_text(json.dumps(data, ensure_ascii=False, indent=4) + "\n", encoding="utf-8")


def _resolve_source(source_arg: str, cache: Optional[dict[str, UnifiedSource]] = None) -> UnifiedSource:
    from adapters import fetch_url, load_local_file, load_raw_text

    if source_arg == "-":
        return load_raw_text(sys.stdin.read(), label="stdin")
    if source_arg.startswith(("http://", "https://")):
        return fetch_url(source_arg, cache=cache)
    local_path = Path(source_arg)
    if local_path.exists():
        return load_local_file(local_path)
    return load_raw_text(source_arg, label="inline-text")


def cmd_validate(args: argparse.Namespace) -> int:
    data_dir = Path(args.data_dir)
    errors = validate_all_data_files(data_dir)
    if errors:
        print(f"驗證失敗，共發現 {len(errors)} 個問題：", file=sys.stderr)
        for err in errors:
            print(f"  - {err}", file=sys.stderr)
        return 1
    print(f"驗證通過：{data_dir} 內所有學程與系所 JSON 均符合規範且符合 NFKC 標準。")
    return 0


def cmd_single(args: argparse.Namespace) -> int:
    data_dir = Path(args.data_dir)
    target_path = data_dir / args.file
    if not target_path.exists():
        print(f"找不到目標檔案: {target_path}", file=sys.stderr)
        return 1

    data = _load_json(target_path)
    is_taica = args.file == TAICA_DATA_FILE
    programs_root = data["programs"] if is_taica else data

    existing = programs_root.get(args.college, {}).get(args.program_id)
    program_name = args.name or (existing.get("name") if existing else None)
    if not program_name:
        print("全新學程請務必提供 --name 參數指定學程名稱。", file=sys.stderr)
        return 1

    source = _resolve_source(args.source)
    if source.error:
        print(f"讀取來源失敗 ({source.source_label}): {source.error}", file=sys.stderr)
        return 1

    from normalizer import extract_program

    extraction = extract_program(
        source=source,
        program_name=program_name,
        existing_program=existing,
        model_name=args.model,
    )
    merged, summary = safe_merge_program(existing, extraction, allow_delete=args.allow_delete)

    if source.source_label.startswith(("http://", "https://")) and not merged.get("url"):
        merged["url"] = source.source_label

    print("=== 萃取結果摘要 ===")
    print(f"學程: {merged['name']} ({args.college} / {args.program_id})")
    print(f"信心度: {extraction.confidence}")
    print(f"變更摘要: {extraction.change_summary}")
    if summary.added_courses:
        print(f"新增課程 ({len(summary.added_courses)}): {', '.join(summary.added_courses)}")
    if summary.missing_from_new:
        print(f"舊版有但新來源未見 ({len(summary.missing_from_new)}): {', '.join(summary.missing_from_new)}")
    if summary.warnings:
        print("規則/人工複核警示:")
        for w in summary.warnings:
            print(f"  - {w}")

    if args.apply:
        if args.college not in programs_root:
            programs_root[args.college] = {}
        programs_root[args.college][args.program_id] = merged
        _save_json(target_path, data)
        print(f"\n已寫入更新至 {target_path}")
    else:
        print("\n=== Dry-Run 輸出 JSON (未寫入，加上 --apply 即寫入檔案) ===")
        print(json.dumps(merged, ensure_ascii=False, indent=4))

    return 0


def _iter_programs(data_dir: Path):
    for filename in STANDARD_DATA_FILES:
        path = data_dir / filename
        data = _load_json(path)
        yield path, filename, data, data

    taica_path = data_dir / TAICA_DATA_FILE
    if taica_path.exists():
        taica_data = _load_json(taica_path)
        yield taica_path, TAICA_DATA_FILE, taica_data, taica_data.get("programs", {})


def _prefetch_urls(
    data_dir: Path,
    only_pid: Optional[str] = None,
    workers: int = 8,
) -> dict[str, UnifiedSource]:
    from adapters import fetch_url

    url_cache: dict[str, UnifiedSource] = {}
    target_urls: list[str] = []
    seen_target_urls: set[str] = set()
    for _, _, _, programs_root in _iter_programs(data_dir):
        for _, progs in programs_root.items():
            for pid, prog in progs.items():
                if only_pid and pid != only_pid:
                    continue
                url = (prog.get("url") or "").strip()
                if url and url not in seen_target_urls:
                    seen_target_urls.add(url)
                    target_urls.append(url)

    if workers > 1 and len(target_urls) > 1:
        with ThreadPoolExecutor(max_workers=workers) as executor:
            futures = {url: executor.submit(fetch_url, url) for url in target_urls}
            for url, future in futures.items():
                url_cache[url] = future.result()

    return url_cache


def cmd_sync(args: argparse.Namespace) -> int:
    from adapters import fetch_url
    from normalizer import extract_program

    data_dir = Path(args.data_dir)
    snapshots_path = Path(args.snapshots)
    snapshots: dict[str, dict[str, Any]] = {}
    if snapshots_path.exists():
        snapshots = _load_json(snapshots_path)

    url_cache = _prefetch_urls(data_dir, only_pid=args.only, workers=args.workers)

    updated_items: list[dict[str, Any]] = []
    skipped_unchanged = 0
    broken_urls: list[dict[str, str]] = []
    processed_llm = 0
    init_count = 0
    total_attachments_detected = 0

    for path, filename, full_data, programs_root in _iter_programs(data_dir):
        file_dirty = False
        is_taica = filename == TAICA_DATA_FILE

        for college, progs in programs_root.items():
            for pid, prog in progs.items():
                if args.only and pid != args.only:
                    continue
                url = (prog.get("url") or "").strip()
                if not url:
                    continue

                snap_key = f"{filename}:{college}:{pid}"
                source = fetch_url(url, cache=url_cache)
                if source.error:
                    broken_urls.append(
                        {"program": prog.get("name", pid), "id": pid, "url": url, "error": source.error}
                    )
                    continue

                prev_hash = snapshots.get(snap_key, {}).get("content_hash")
                total_attachments_detected += len(source.attachments)
                if args.init_snapshots:
                    snapshots[snap_key] = {
                        "url": url,
                        "content_hash": source.content_hash,
                        "checked_at": datetime.now(timezone.utc).isoformat(),
                    }
                    init_count += 1
                    continue

                if prev_hash == source.content_hash and not args.force:
                    skipped_unchanged += 1
                    continue

                if args.limit and processed_llm >= args.limit:
                    continue

                if is_taica:
                    # TAICA 採用共用課程池 categories，偵測異動後列入報告人工確認避免覆寫 category_ref
                    updated_items.append(
                        {
                            "file": filename,
                            "college": college,
                            "id": pid,
                            "name": prog.get("name", pid),
                            "url": url,
                            "summary": "來源頁面內容有異動 (TAICA 共用課程池架構，請人工核對 categories)",
                            "added": [],
                            "missing": [],
                            "warnings": ["TAICA 課程池需人工對照更新 taica_programs.json"],
                            "confidence": "medium",
                        }
                    )
                    snapshots[snap_key] = {
                        "url": url,
                        "content_hash": source.content_hash,
                        "checked_at": datetime.now(timezone.utc).isoformat(),
                    }
                    continue

                processed_llm += 1
                try:
                    extraction = extract_program(
                        source=source,
                        program_name=prog.get("name", pid),
                        existing_program=prog,
                        model_name=args.model,
                    )
                    merged, summary = safe_merge_program(
                        prog, extraction, allow_delete=args.allow_delete
                    )
                    if summary.changed and not args.dry_run:
                        progs[pid] = merged
                        file_dirty = True

                    if summary.changed or summary.missing_from_new or summary.warnings:
                        updated_items.append(
                            {
                                "file": filename,
                                "college": college,
                                "id": pid,
                                "name": prog.get("name", pid),
                                "url": url,
                                "summary": extraction.change_summary,
                                "added": summary.added_courses,
                                "missing": summary.missing_from_new,
                                "warnings": summary.warnings,
                                "confidence": extraction.confidence,
                            }
                        )

                    if not args.dry_run:
                        snapshots[snap_key] = {
                            "url": url,
                            "content_hash": source.content_hash,
                            "checked_at": datetime.now(timezone.utc).isoformat(),
                        }
                except Exception as exc:
                    broken_urls.append(
                        {"program": prog.get("name", pid), "id": pid, "url": url, "error": f"LLM 解析錯誤: {exc}"}
                    )

        if file_dirty and not args.dry_run:
            _save_json(path, full_data)

    if not args.dry_run:
        _save_json(snapshots_path, snapshots)

    if args.init_snapshots:
        report_lines = [
            "## NCCU-Pro URL 雜湊快照基線建立結果",
            "",
            f"- **已建立/更新快照**：{init_count} 個學程",
            f"- **偵測到二進位附件（PDF/圖片）**：{total_attachments_detected} 份",
            f"- **網址失效或擷取失敗**：{len(broken_urls)} 個學程",
            "",
        ]
    else:
        report_lines = [
            "## NCCU-Pro 學程自動更新報告",
            "",
            f"- **未異動略過**：{skipped_unchanged} 個學程",
            f"- **偵測到異動 / 提醒**：{len(updated_items)} 個學程",
            f"- **網址失效或擷取失敗**：{len(broken_urls)} 個學程",
            "",
        ]

    if updated_items:
        report_lines.append("### 異動學程明細")
        for item in updated_items:
            report_lines.append(
                f"#### {item['name']} (`{item['id']}` · {item['file']})"
            )
            report_lines.append(f"- **來源**：{item['url']}")
            report_lines.append(f"- **信心度**：`{item['confidence']}`｜**摘要**：{item['summary']}")
            if item["added"]:
                report_lines.append(f"- **新增課程**：{', '.join(item['added'])}")
            if item["missing"]:
                report_lines.append(
                    f"- **待確認（舊 JSON 有但新文件未出現，依安全原則未自動刪除）**：{', '.join(item['missing'])}"
                )
            if item["warnings"]:
                for w in item["warnings"]:
                    report_lines.append(f"- ⚠️ **警示**：{w}")
            report_lines.append("")

    if broken_urls:
        report_lines.append("### 無法存取或解析失敗的來源")
        for b in broken_urls:
            report_lines.append(f"- **{b['program']}** (`{b['id']}`): {b['url']} — `{b['error']}`")
        report_lines.append("")

    report_text = "\n".join(report_lines)
    print(report_text)

    if args.report:
        Path(args.report).write_text(report_text, encoding="utf-8")

    return 0


def cmd_audit(args: argparse.Namespace) -> int:
    """Audit whether each program's URL yields extractable course text or genuine syllabus attachments."""
    from adapters import fetch_url

    data_dir = Path(args.data_dir)
    taica_categories: dict[str, list[str]] = {}
    taica_path = data_dir / TAICA_DATA_FILE
    if taica_path.exists():
        taica_categories = _load_json(taica_path).get("categories") or {}

    url_cache = _prefetch_urls(data_dir, only_pid=args.only, workers=args.workers)

    text_ok: list[dict[str, Any]] = []
    pdf_ok: list[dict[str, Any]] = []
    image_ok: list[dict[str, Any]] = []
    blind_spots: list[dict[str, Any]] = []
    errors: list[dict[str, Any]] = []
    invalid_pdf_count = 0

    for _, filename, _, programs_root in _iter_programs(data_dir):
        is_taica = filename == TAICA_DATA_FILE
        for _, progs in programs_root.items():
            for pid, prog in progs.items():
                if args.only and pid != args.only:
                    continue
                name = prog.get("name", pid)
                url = (prog.get("url") or "").strip()
                if not url:
                    errors.append({"id": pid, "name": name, "url": "", "error": "缺少 url"})
                    continue

                courses: list[str] = []
                for req in prog.get("requirements") or []:
                    if is_taica and req.get("category_ref"):
                        for ref in [r.strip() for r in req["category_ref"].split(",") if r.strip()]:
                            for c in taica_categories.get(ref, []):
                                courses.append(normalize_text(c))
                    for c in req.get("courses") or []:
                        courses.append(normalize_text(c.split("(")[0]))
                courses = list(dict.fromkeys(c for c in courses if len(c) >= 2))

                src = fetch_url(url, cache=url_cache)
                if src.error:
                    errors.append({"id": pid, "name": name, "url": url, "error": src.error})
                    continue

                for att in src.attachments:
                    if att.mime_type == "application/pdf" and not att.data.startswith(b"%PDF-"):
                        invalid_pdf_count += 1

                norm_md = normalize_text(src.markdown_text)
                matched = sum(1 for c in courses if c in norm_md)
                pdfs = [a.filename for a in src.attachments if a.mime_type == "application/pdf"]
                imgs = [a.filename for a in src.attachments if a.mime_type.startswith("image/")]
                ratio = matched / max(len(courses), 1)

                entry = {
                    "id": pid,
                    "name": name,
                    "url": url,
                    "matched": matched,
                    "total": len(courses),
                    "md_len": len(src.markdown_text),
                    "pdfs": pdfs,
                    "imgs": imgs,
                }
                if ratio >= 0.3 or matched >= 3:
                    text_ok.append(entry)
                elif pdfs:
                    pdf_ok.append(entry)
                elif imgs:
                    image_ok.append(entry)
                else:
                    blind_spots.append(entry)

    total = len(text_ok) + len(pdf_ok) + len(image_ok) + len(blind_spots) + len(errors)
    extractable = len(text_ok) + len(pdf_ok) + len(image_ok)
    lines = [
        "## NCCU-Pro 科目表可萃取性稽核報告",
        "",
        f"- **總學程數**：{total}",
        f"- **可實質萃取總計**：{extractable} / {total}",
        f"  - `TEXT_OK`（HTML/Word/Excel/ODT 文字含科目表）：{len(text_ok)}",
        f"  - `PDF_OK`（附帶有效 PDF 原檔）：{len(pdf_ok)}",
        f"  - `IMAGE_OK`（附帶科目表圖片）：{len(image_ok)}",
        f"- **BLIND_SPOT**（網頁可連但未抓到科目表文字或附件）：{len(blind_spots)}",
        f"- **ERROR**（網址失敗或無效）：{len(errors)}",
        f"- **假 PDF 檢查（非 %PDF- 標頭數量）**：{invalid_pdf_count}",
        "",
    ]
    if blind_spots:
        lines.append("### BLIND_SPOT 清單")
        for b in blind_spots:
            lines.append(
                f"- **{b['name']}** (`{b['id']}`): matched={b['matched']}/{b['total']}, md_len={b['md_len']} — {b['url']}"
            )
        lines.append("")
    if errors:
        lines.append("### ERROR 清單")
        for e in errors:
            lines.append(f"- **{e['name']}** (`{e['id']}`): `{e['error']}` — {e['url']}")
        lines.append("")

    report_text = "\n".join(lines)
    print(report_text)
    if args.report:
        Path(args.report).write_text(report_text, encoding="utf-8")
    return 1 if invalid_pdf_count > 0 else 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="NCCU-Pro 一體化課程匯入與定期同步工具")
    parser.add_argument("--data-dir", default=str(DEFAULT_DATA_DIR), help="backend/data 目錄路徑")

    sub = parser.add_subparsers(dest="command", required=True)

    p_val = sub.add_parser("validate", help="離線檢查所有學程 JSON 結構與 NFKC 字元")
    p_val.set_defaults(func=cmd_validate)

    p_single = sub.add_parser("single", help="從單一網址、本地檔案 (PDF/Word/Excel/圖片) 或文字匯入/更新學程")
    p_single.add_argument("--source", required=True, help="URL、本地檔案路徑、'-'(標準輸入) 或直接傳入文字")
    p_single.add_argument("--file", required=True, help="目標 JSON 檔名 (如 credit_programs.json)")
    p_single.add_argument("--college", required=True, help="學院名稱 (如 商學院)")
    p_single.add_argument("--program-id", required=True, help="學程 ID (如 fintech)")
    p_single.add_argument("--name", default=None, help="學程完整名稱 (新學程必填)")
    p_single.add_argument("--model", default=None, help="Gemini 模型名稱 (預設 gemini-3.5-flash-lite)")
    p_single.add_argument("--apply", action="store_true", help="將結果寫入目標 JSON 檔案")
    p_single.add_argument("--allow-delete", action="store_true", help="允許刪除新來源未列出的舊課程")
    p_single.set_defaults(func=cmd_single)

    p_sync = sub.add_parser("sync", help="批次檢查所有學程 url 異動並自動更新")
    p_sync.add_argument("--snapshots", default=str(DEFAULT_SNAPSHOTS_PATH), help="雜湊快照檔路徑")
    p_sync.add_argument("--init-snapshots", action="store_true", help="僅抓取來源建立 hash 快照基線，不呼叫 LLM")
    p_sync.add_argument("--only", default=None, help="僅針對單一 program_id 執行")
    p_sync.add_argument("--limit", type=int, default=0, help="最多呼叫 LLM 解析幾個有異動的學程 (0=不限)")
    p_sync.add_argument("--force", action="store_true", help="忽略 hash 快照強制重新解析")
    p_sync.add_argument("--dry-run", action="store_true", help="只印出更新報告，不寫回 JSON 與快照")
    p_sync.add_argument("--allow-delete", action="store_true", help="允許刪除新來源未列出的舊課程")
    p_sync.add_argument("--model", default=None, help="Gemini 模型名稱 (預設 gemini-3.5-flash-lite)")
    p_sync.add_argument("--report", default=None, help="輸出 Markdown 報告檔案路徑")
    p_sync.add_argument("--workers", type=int, default=8, help="同時抓取網址的執行緒數量 (預設 8)")
    p_sync.set_defaults(func=cmd_sync)

    p_audit = sub.add_parser("audit", help="稽核所有學程網址是否能實質萃取出科目表文字或有效附件")
    p_audit.add_argument("--only", default=None, help="僅針對單一 program_id 執行")
    p_audit.add_argument("--workers", type=int, default=8, help="同時抓取網址的執行緒數量 (預設 8)")
    p_audit.add_argument("--report", default=None, help="輸出 Markdown 報告檔案路徑")
    p_audit.set_defaults(func=cmd_audit)

    return parser


def main() -> int:
    parser = build_parser()
    args = parser.parse_args()
    return args.func(args)


if __name__ == "__main__":
    raise SystemExit(main())
