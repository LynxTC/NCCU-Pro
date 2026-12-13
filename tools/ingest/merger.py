"""Safe NFKC normalization, additive-first JSON merging, and offline schema validation."""

from __future__ import annotations

import json
import unicodedata
from dataclasses import dataclass, field
from pathlib import Path
from typing import TYPE_CHECKING, Any, Optional

if TYPE_CHECKING:
    from schema import ExtractionResult, ProgramSchema

STANDARD_DATA_FILES = (
    "credit_programs.json",
    "micro_programs.json",
    "commerce_specialty_programs.json",
)
TAICA_DATA_FILE = "taica_programs.json"
DEPARTMENTS_FILE = "departments_grouped.json"

ALLOWED_PROGRAM_KEYS = {
    "name",
    "min_credits",
    "description",
    "url",
    "requirements",
    "general_education_courses",
    "max_per_instructor",
    "mutually_exclusive_groups",
    "course_rules",
    "allow_in_progress_courses",
    "cross_category_rules",
    "conditional_courses",
    "min_avg_score",
    "major_restriction",
}

ALLOWED_REQUIREMENT_KEYS = {
    "category",
    "category_ref",
    "min_count",
    "max_count",
    "max_credits",
    "min_credits",
    "require_full_year_pair",
    "full_year_pair_message",
    "courses",
}

RULE_FIELDS_PRESERVED_IF_OMITTED = (
    "max_per_instructor",
    "mutually_exclusive_groups",
    "course_rules",
    "allow_in_progress_courses",
    "cross_category_rules",
    "conditional_courses",
    "min_avg_score",
    "major_restriction",
)


@dataclass
class MergeSummary:
    added_courses: list[str] = field(default_factory=list)
    missing_from_new: list[str] = field(default_factory=list)
    warnings: list[str] = field(default_factory=list)
    changed: bool = False


def normalize_text(text: str) -> str:
    """Normalize PDF CJK compatibility ideographs, fullwidth alphanumerics, and spaces without altering CJK punctuation like （） or ：."""
    out: list[str] = []
    for ch in text:
        code = ord(ch)
        if ch == "\u3000":
            out.append(" ")
        elif (0xFF10 <= code <= 0xFF19) or (0xFF21 <= code <= 0xFF3A) or (0xFF41 <= code <= 0xFF5A):
            out.append(chr(code - 0xFEE0))
        elif (0xF900 <= code <= 0xFAFF) or (0x2F800 <= code <= 0x2FA1F):
            out.append(unicodedata.normalize("NFKC", ch))
        else:
            out.append(ch)
    return "".join(out).strip()


def _dedupe_preserve_order(items: list[str]) -> list[str]:
    seen: set[str] = set()
    result: list[str] = []
    for item in items:
        norm = normalize_text(item)
        if norm and norm not in seen:
            seen.add(norm)
            result.append(norm)
    return result


def _compact_requirement(req: dict[str, Any]) -> dict[str, Any]:
    out: dict[str, Any] = {"category": normalize_text(req["category"])}
    if req.get("category_ref"):
        out["category_ref"] = normalize_text(req["category_ref"])
    if req.get("min_credits", 0) > 0:
        out["min_credits"] = float(req["min_credits"])
    if req.get("min_count", 0) > 0:
        out["min_count"] = int(req["min_count"])
    if req.get("max_count", 0) > 0:
        out["max_count"] = int(req["max_count"])
    if req.get("max_credits", 0) > 0:
        out["max_credits"] = float(req["max_credits"])
    if req.get("require_full_year_pair"):
        out["require_full_year_pair"] = True
        if req.get("full_year_pair_message"):
            out["full_year_pair_message"] = normalize_text(req["full_year_pair_message"])
    out["courses"] = _dedupe_preserve_order(list(req.get("courses") or []))
    return out


def _schema_to_compact_dict(program: ProgramSchema) -> dict[str, Any]:
    raw = program.model_dump()
    out: dict[str, Any] = {
        "name": normalize_text(raw["name"]),
        "min_credits": float(raw["min_credits"]),
        "description": normalize_text(raw.get("description", "")),
        "url": raw.get("url", "").strip(),
    }

    if raw.get("max_per_instructor", 0) > 0:
        out["max_per_instructor"] = int(raw["max_per_instructor"])
    if raw.get("min_avg_score", 0) > 0:
        out["min_avg_score"] = float(raw["min_avg_score"])
    if raw.get("major_restriction"):
        mr = raw["major_restriction"]
        out["major_restriction"] = {
            "mode": mr["mode"],
            "college": normalize_text(mr["college"]),
            "message": normalize_text(mr["message"]),
        }
    if raw.get("mutually_exclusive_groups"):
        groups = [_dedupe_preserve_order(g) for g in raw["mutually_exclusive_groups"] if g]
        if groups:
            out["mutually_exclusive_groups"] = groups
    if raw.get("course_rules"):
        rules = []
        for r in raw["course_rules"]:
            rule_d: dict[str, Any] = {"courses": _dedupe_preserve_order(r.get("courses") or [])}
            for k in ("max_credits", "min_credits"):
                if r.get(k, 0) > 0:
                    rule_d[k] = float(r[k])
            for k in ("max_year", "min_year"):
                if r.get(k, 0) > 0:
                    rule_d[k] = int(r[k])
            sem = normalize_text(str(r.get("semester") or ""))
            if sem in ("1", "2"):
                rule_d["semester"] = sem
            if rule_d["courses"]:
                rules.append(rule_d)
        if rules:
            out["course_rules"] = rules
    if raw.get("allow_in_progress_courses"):
        aip = _dedupe_preserve_order(raw["allow_in_progress_courses"])
        if aip:
            out["allow_in_progress_courses"] = aip
    if raw.get("cross_category_rules"):
        cc_rules = []
        for r in raw["cross_category_rules"]:
            d: dict[str, Any] = {
                "label": normalize_text(r["label"]),
                "categories": [normalize_text(c) for c in r.get("categories") or []],
            }
            if r.get("min_total_count", 0) > 0:
                d["min_total_count"] = int(r["min_total_count"])
            if r.get("min_matched_categories", 0) > 0:
                d["min_matched_categories"] = int(r["min_matched_categories"])
            if r.get("insert_after"):
                d["insert_after"] = normalize_text(r["insert_after"])
            if r.get("fail_message"):
                d["fail_message"] = normalize_text(r["fail_message"])
            cc_rules.append(d)
        if cc_rules:
            out["cross_category_rules"] = cc_rules
    if raw.get("conditional_courses"):
        conds = []
        for r in raw["conditional_courses"]:
            d = {
                "course": normalize_text(r["course"]),
                "target_category": normalize_text(r["target_category"]),
                "requires_category": normalize_text(r["requires_category"]),
                "min_count": int(r.get("min_count", 1)),
            }
            if r.get("fail_message"):
                d["fail_message"] = normalize_text(r["fail_message"])
            conds.append(d)
        if conds:
            out["conditional_courses"] = conds
    if raw.get("general_education_courses"):
        ge = _dedupe_preserve_order(raw["general_education_courses"])
        if ge:
            out["general_education_courses"] = ge

    out["requirements"] = [_compact_requirement(r) for r in raw.get("requirements") or []]
    return out


def safe_merge_program(
    existing: Optional[dict[str, Any]],
    extraction: ExtractionResult,
    allow_delete: bool = False,
) -> tuple[dict[str, Any], MergeSummary]:
    """Merge extracted program schema into existing JSON safely (additive-first by default)."""
    summary = MergeSummary()
    extracted = _schema_to_compact_dict(extraction.program)

    if existing is None:
        summary.changed = True
        for req in extracted["requirements"]:
            summary.added_courses.extend(req["courses"])
        summary.warnings.extend(extraction.rule_warnings)
        return extracted, summary

    merged: dict[str, Any] = {
        "name": extracted["name"] or normalize_text(existing.get("name", "")),
        "min_credits": extracted["min_credits"] or existing.get("min_credits", 0.0),
        "description": extracted["description"] or normalize_text(existing.get("description", "")),
        "url": existing.get("url") or extracted.get("url", ""),
    }

    # Preserve existing declarative rule fields if extraction omitted them, and warn on conflicts
    for field_name in RULE_FIELDS_PRESERVED_IF_OMITTED:
        if field_name in extracted and extracted[field_name]:
            merged[field_name] = extracted[field_name]
        elif field_name in existing and existing[field_name]:
            merged[field_name] = existing[field_name]

    # General education courses
    old_ge = _dedupe_preserve_order(existing.get("general_education_courses") or [])
    new_ge = extracted.get("general_education_courses") or []
    if allow_delete:
        merged_ge = new_ge
    else:
        merged_ge = list(old_ge)
        for c in new_ge:
            if c not in merged_ge:
                merged_ge.append(c)
                summary.added_courses.append(f"[通識] {c}")
        for c in old_ge:
            if new_ge and c not in new_ge:
                summary.missing_from_new.append(f"[通識] {c}")
    if merged_ge:
        merged["general_education_courses"] = merged_ge

    # Requirements merging
    old_reqs = [_compact_requirement(r) for r in existing.get("requirements") or []]
    new_reqs = extracted["requirements"]
    old_by_cat = {r["category"]: r for r in old_reqs}
    matched_old_cats: set[str] = set()
    merged_reqs: list[dict[str, Any]] = []

    for new_r in new_reqs:
        cat = new_r["category"]
        old_r = old_by_cat.get(cat)
        if old_r is None:
            merged_reqs.append(new_r)
            summary.added_courses.extend(new_r["courses"])
            continue

        matched_old_cats.add(cat)
        combined_r = dict(new_r)
        if old_r.get("category_ref"):
            combined_r["category_ref"] = old_r["category_ref"]
        if old_r.get("require_full_year_pair") and not combined_r.get("require_full_year_pair"):
            combined_r["require_full_year_pair"] = True
            if old_r.get("full_year_pair_message"):
                combined_r["full_year_pair_message"] = old_r["full_year_pair_message"]

        if not allow_delete:
            for thresh_key in ("min_count", "min_credits", "max_count", "max_credits"):
                old_val = old_r.get(thresh_key, 0)
                new_val = combined_r.get(thresh_key, 0)
                if old_val > 0 and not new_val:
                    combined_r[thresh_key] = old_val
                elif combined_r.get(thresh_key, 0) != old_val:
                    summary.warnings.append(
                        f"分類「{cat}」之 {thresh_key} 由 {old_val} 變更為 {combined_r.get(thresh_key, 0)}，請人工複核"
                    )

        old_courses = old_r["courses"]
        new_courses = new_r["courses"]
        if allow_delete:
            combined_r["courses"] = new_courses
        else:
            merged_courses = list(old_courses)
            for c in new_courses:
                if c not in merged_courses:
                    merged_courses.append(c)
                    summary.added_courses.append(f"[{cat}] {c}")
            for c in old_courses:
                if c not in new_courses:
                    summary.missing_from_new.append(f"[{cat}] {c}")
            combined_r["courses"] = merged_courses

        merged_reqs.append(combined_r)

    if not allow_delete:
        for old_r in old_reqs:
            if old_r["category"] not in matched_old_cats:
                merged_reqs.append(old_r)
                summary.warnings.append(
                    f"舊分類「{old_r['category']}」未出現在新文件萃取結果中，依安全原則暫予保留"
                )

    merged["requirements"] = merged_reqs

    old_min_credits = existing.get("min_credits")
    if merged["min_credits"] != old_min_credits:
        summary.warnings.append(
            f"學程總學分 min_credits 由 {old_min_credits} 變更為 {merged['min_credits']}，請人工複核"
        )

    thresholds_changed = merged["min_credits"] != old_min_credits
    if not thresholds_changed:
        old_thresh_map = {
            r["category"]: {k: r.get(k, 0) for k in ("min_count", "min_credits", "max_count", "max_credits")}
            for r in old_reqs
        }
        new_thresh_map = {
            r["category"]: {k: r.get(k, 0) for k in ("min_count", "min_credits", "max_count", "max_credits")}
            for r in merged_reqs
        }
        thresholds_changed = old_thresh_map != new_thresh_map

    existing_desc = normalize_text(existing.get("description", ""))
    if existing_desc and not thresholds_changed:
        merged["description"] = existing_desc
    for rc in extraction.removed_courses:
        norm_rc = normalize_text(rc)
        if norm_rc and norm_rc not in summary.missing_from_new:
            summary.missing_from_new.append(norm_rc)
    summary.warnings.extend(extraction.rule_warnings)

    summary.changed = json.dumps(existing, ensure_ascii=False, sort_keys=True) != json.dumps(
        merged, ensure_ascii=False, sort_keys=True
    )
    return merged, summary


def _check_nfkc(value: str, context: str, errors: list[str]) -> None:
    if normalize_text(value) != value.strip():
        errors.append(f"{context}: 含 PDF 相容表意字元或全形英數空白 -> {value!r}")


def _validate_program_obj(prog_id: str, prog: Any, errors: list[str], source_file: str) -> None:
    prefix = f"{source_file} -> {prog_id}"
    if not isinstance(prog, dict):
        errors.append(f"{prefix}: 學程必須為 JSON 物件")
        return

    unknown_keys = set(prog.keys()) - ALLOWED_PROGRAM_KEYS
    if unknown_keys:
        errors.append(f"{prefix}: 發現未定義或拼字錯誤欄位 {sorted(unknown_keys)}")

    if not prog.get("name"):
        errors.append(f"{prefix}: 缺少 name")
    else:
        _check_nfkc(prog["name"], f"{prefix}.name", errors)

    min_credits = prog.get("min_credits")
    if not isinstance(min_credits, (int, float)) or min_credits <= 0:
        errors.append(f"{prefix}: min_credits 必須大於 0 (實際: {min_credits!r})")

    reqs = prog.get("requirements")
    if not isinstance(reqs, list) or len(reqs) == 0:
        errors.append(f"{prefix}: requirements 不可為空")
        return

    for idx, req in enumerate(reqs):
        r_prefix = f"{prefix}.requirements[{idx}]"
        if not isinstance(req, dict):
            errors.append(f"{r_prefix}: 必須為物件")
            continue
        unknown_req_keys = set(req.keys()) - ALLOWED_REQUIREMENT_KEYS
        if unknown_req_keys:
            errors.append(f"{r_prefix}: 發現未定義或拼字錯誤欄位 {sorted(unknown_req_keys)}")
        if not req.get("category"):
            errors.append(f"{r_prefix}: 缺少 category")
        else:
            _check_nfkc(req["category"], f"{r_prefix}.category", errors)
        for c in req.get("courses") or []:
            _check_nfkc(c, f"{r_prefix}.courses", errors)

    for c in prog.get("general_education_courses") or []:
        _check_nfkc(c, f"{prefix}.general_education_courses", errors)

    for idx, rule in enumerate(prog.get("course_rules") or []):
        cr_prefix = f"{prefix}.course_rules[{idx}]"
        if not isinstance(rule, dict):
            errors.append(f"{cr_prefix}: 必須為物件")
            continue
        for c in rule.get("courses") or []:
            _check_nfkc(c, f"{cr_prefix}.courses", errors)
        sem = rule.get("semester")
        if sem not in (None, "", "1", "2"):
            errors.append(f"{cr_prefix}.semester 必須為 '1' 或 '2' (實際: {sem!r})")


def validate_all_data_files(data_dir: Path) -> list[str]:
    """Validate all backend program JSON files for schema, key typos, and NFKC cleanliness."""
    errors: list[str] = []

    for filename in STANDARD_DATA_FILES:
        path = data_dir / filename
        if not path.exists():
            errors.append(f"缺少資料檔: {path}")
            continue
        try:
            content = json.loads(path.read_text(encoding="utf-8"))
        except Exception as exc:
            errors.append(f"{filename}: JSON 解析失敗: {exc}")
            continue
        if not isinstance(content, dict):
            errors.append(f"{filename}: 頂層必須為物件")
            continue
        for college, progs in content.items():
            if not isinstance(progs, dict):
                errors.append(f"{filename}[{college}]: 必須為物件")
                continue
            for pid, prog in progs.items():
                _validate_program_obj(pid, prog, errors, filename)

    taica_path = data_dir / TAICA_DATA_FILE
    if not taica_path.exists():
        errors.append(f"缺少資料檔: {taica_path}")
    else:
        try:
            taica = json.loads(taica_path.read_text(encoding="utf-8"))
            categories = taica.get("categories") or {}
            for cat_name, courses in categories.items():
                _check_nfkc(cat_name, f"{TAICA_DATA_FILE}.categories", errors)
                for c in courses:
                    _check_nfkc(c, f"{TAICA_DATA_FILE}.categories[{cat_name}]", errors)
            for college, progs in (taica.get("programs") or {}).items():
                for pid, prog in progs.items():
                    _validate_program_obj(pid, prog, errors, TAICA_DATA_FILE)
                    for req in prog.get("requirements") or []:
                        ref_str = req.get("category_ref", "")
                        if ref_str:
                            for ref in [r.strip() for r in ref_str.split(",")]:
                                if ref not in categories:
                                    errors.append(
                                        f"{TAICA_DATA_FILE} -> {pid}: category_ref {ref!r} 不存在於 categories"
                                    )
        except Exception as exc:
            errors.append(f"{TAICA_DATA_FILE}: JSON 解析失敗: {exc}")

    dept_path = data_dir / DEPARTMENTS_FILE
    if not dept_path.exists():
        errors.append(f"缺少資料檔: {dept_path}")
    else:
        try:
            json.loads(dept_path.read_text(encoding="utf-8"))
        except Exception as exc:
            errors.append(f"{DEPARTMENTS_FILE}: JSON 解析失敗: {exc}")

    return errors
