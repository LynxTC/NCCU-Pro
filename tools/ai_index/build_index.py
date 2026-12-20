#!/usr/bin/env python3
"""Offline semantic index & program similarity graph builder for NCCU-Pro.

Reads backend/data/{credit,micro,commerce_specialty,taica}_programs.json,
computes:
  1. Per-program semantic chunk text (for RAG / embeddings / BM25)
  2. Deterministic flexibility / strictness metrics & tags from declared rules
  3. 768-dim normalized embeddings via Gemini `gemini-embedding-001`
  4. Pairwise program similarity graph (cosine + course Jaccard overlap)

Outputs: backend/data/ai_index.json
"""

from __future__ import annotations

import argparse
import json
import math
import os
import pathlib
import re
import sys
import time
import unicodedata
from typing import Any

ROOT = pathlib.Path(__file__).resolve().parents[2]
DATA_DIR = ROOT / "backend" / "data"
OUTPUT_PATH = DATA_DIR / "ai_index.json"

EMBED_MODEL = "gemini-embedding-001"
EMBED_DIM = 768
BATCH_SIZE = 32
TOP_K_NEIGHBORS = 8


def load_env_local() -> None:
    env_path = ROOT / ".env.local"
    if not env_path.exists():
        return
    for raw in env_path.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        k = k.strip()
        v = v.strip().strip('"').strip("'")
        if k and k not in os.environ:
            os.environ[k] = v


def normalize_course_name(name: str) -> str:
    out: list[str] = []
    for ch in name:
        cp = ord(ch)
        if ch == "\u3000":
            out.append(" ")
        elif (0xFF10 <= cp <= 0xFF19) or (0xFF21 <= cp <= 0xFF3A) or (0xFF41 <= cp <= 0xFF5A):
            out.append(chr(cp - 0xFEE0))
        elif (0xF900 <= cp <= 0xFAFF) or (0x2F800 <= cp <= 0x2FA1F):
            out.append(unicodedata.normalize("NFKC", ch))
        else:
            out.append(ch)
    cleaned = "".join(out).strip()
    # Strip trailing instructor tag like 課程名稱(教師名)
    cleaned = re.sub(r"\([^)]*\)\s*$", "", cleaned).strip()
    return cleaned


def load_all_programs() -> list[dict[str, Any]]:
    """Mirror backend/main.go loadPrograms() so IDs, colleges, and TAICA refs match."""
    records: dict[str, dict[str, Any]] = {}

    file_types = [
        ("credit_programs.json", "credit"),
        ("micro_programs.json", "micro"),
        ("commerce_specialty_programs.json", "specialty"),
    ]

    for filename, p_type in file_types:
        raw = json.loads((DATA_DIR / filename).read_text(encoding="utf-8"))
        for college, college_programs in raw.items():
            if not isinstance(college_programs, dict):
                continue
            for pid, p in college_programs.items():
                name = p.get("name", pid)
                colleges = [college]
                if college == "跨院" and "（" in name and "）" in name:
                    start = name.rfind("（")
                    end = name.rfind("）")
                    if end > start:
                        colleges = [c.strip() for c in name[start + 1 : end].split(" x ") if c.strip()]
                        name = name[:start]
                rec = dict(p)
                rec["id"] = pid
                rec["name"] = name
                rec["type"] = p_type
                rec["colleges"] = colleges
                rec["source_file"] = filename
                records[pid] = rec

    taica_path = DATA_DIR / "taica_programs.json"
    if taica_path.exists():
        taica_raw = json.loads(taica_path.read_text(encoding="utf-8"))
        categories = taica_raw.get("categories", {})
        for college, college_programs in taica_raw.get("programs", {}).items():
            for pid, p in college_programs.items():
                rec = dict(p)
                reqs = []
                for r in p.get("requirements", []):
                    r_copy = dict(r)
                    cat_ref = r_copy.get("category_ref", "")
                    if cat_ref:
                        combined: list[str] = []
                        for ref in cat_ref.split(","):
                            ref = ref.strip()
                            if ref in categories:
                                combined.extend(categories[ref])
                        r_copy["courses"] = combined
                    reqs.append(r_copy)
                rec["requirements"] = reqs
                rec["id"] = pid
                rec["name"] = p.get("name", pid)
                rec["type"] = "credit"
                rec["colleges"] = [college]
                rec["source_file"] = "taica_programs.json"
                records[pid] = rec

    return list(records.values())


def extract_courses(program: dict[str, Any]) -> tuple[list[str], set[str]]:
    seen_display: dict[str, str] = {}
    for req in program.get("requirements", []):
        for c in req.get("courses", []):
            norm = normalize_course_name(c)
            if norm and norm not in seen_display:
                seen_display[norm] = norm
    for c in program.get("general_education_courses", []) or []:
        norm = normalize_course_name(c)
        if norm and norm not in seen_display:
            seen_display[norm] = norm
    display_list = list(seen_display.values())
    return display_list, set(seen_display.keys())


def compute_flexibility(program: dict[str, Any], course_pool_size: int) -> dict[str, Any]:
    """Derive transparent flexibility score (0..100) from declared program rules."""
    min_credits = float(program.get("min_credits", 0) or 0)
    reqs = program.get("requirements", []) or []
    category_count = len(reqs)

    # Check if there is a mandatory requirement (all or high fraction required)
    has_strict_required = False
    has_full_year_pair = False
    prereq_credits = 0.0
    for r in reqs:
        cat_name = r.get("category", "")
        r_courses = r.get("courses", []) or []
        r_min_count = int(r.get("min_count", 0) or 0)
        r_min_credits = float(r.get("min_credits", 0) or 0)
        if r.get("require_full_year_pair"):
            has_full_year_pair = True
        if cat_name.startswith("先修課程"):
            prereq_credits += r_min_credits
        elif "必修" in cat_name and (r_min_credits > 0 or r_min_count > 0):
            has_strict_required = True
        elif r_courses and r_min_count >= len(r_courses) and len(r_courses) >= 2:
            has_strict_required = True

    mr = program.get("major_restriction")
    has_major_restriction = bool(mr)
    major_restriction_text = mr.get("message", "") if isinstance(mr, dict) else ""

    min_avg_score = float(program.get("min_avg_score", 0) or 0)
    has_min_avg_score = min_avg_score > 0
    max_per_instructor = int(program.get("max_per_instructor", 0) or 0)
    has_ge_cap = bool(program.get("general_education_courses"))
    has_mutually_exclusive = bool(program.get("mutually_exclusive_groups"))
    has_course_rules = bool(program.get("course_rules"))
    has_cross_category_rules = bool(program.get("cross_category_rules"))
    has_conditional_courses = bool(program.get("conditional_courses"))

    # Score starting from 70 (neutral)
    score = 70.0
    positive_notes: list[str] = []
    strict_notes: list[str] = []

    # Credit load factor
    if min_credits <= 9:
        score += 12
        positive_notes.append(f"僅需 {min_credits:g} 學分（輕量）")
    elif min_credits <= 12:
        score += 6
        positive_notes.append(f"學分門檻適中（{min_credits:g} 學分）")
    elif min_credits >= 20:
        score -= 8
        strict_notes.append(f"學分門檻較高（{min_credits:g} 學分）")

    # Course pool choice ratio (larger pool per credit = more flexibility)
    ratio = course_pool_size / max(min_credits, 1.0)
    if ratio >= 3.0 and course_pool_size >= 25:
        score += 12
        positive_notes.append(f"選課池寬廣（{course_pool_size} 門可選）")
    elif ratio >= 1.8:
        score += 5
        positive_notes.append(f"選課選擇多元（{course_pool_size} 門可選）")
    elif course_pool_size > 0 and ratio < 1.0:
        score -= 10
        strict_notes.append(f"可選課程池較窄（{course_pool_size} 門）")

    # Category structure
    if category_count == 1 and not has_strict_required:
        score += 10
        positive_notes.append("單一分類自由選修，無必修綁定")
    elif category_count >= 4:
        score -= 8
        strict_notes.append(f"分類較細（{category_count} 類須分別檢核）")

    if has_strict_required:
        score -= 8
    if prereq_credits > 0:
        score -= 7
        strict_notes.append(f"含先修學分要求（{prereq_credits:g} 學分）")

    # Special strict rules
    if has_major_restriction:
        score -= 10
        strict_notes.append(f"有院別身分限制（{major_restriction_text or '特定院別'}）")
    else:
        positive_notes.append("不限本系/學院身分")

    if has_min_avg_score:
        score -= 10
        strict_notes.append(f"須達平均成績 {min_avg_score:g} 分")
    if max_per_instructor > 0:
        score -= 5
        strict_notes.append(f"同名教師至多認列 {max_per_instructor} 門")
    if has_ge_cap:
        score -= 4
        strict_notes.append("通識課程限認列 1 門")
    if has_mutually_exclusive:
        score -= 5
        strict_notes.append("有同質互斥課程規定")
    if has_course_rules:
        score -= 5
        strict_notes.append("含單科/學年度/學分上限限制")
    if has_cross_category_rules:
        score -= 6
        strict_notes.append("含跨分類合計/涵蓋群數限制")
    if has_conditional_courses:
        score -= 6
        strict_notes.append("含條件式認列課程")
    if has_full_year_pair:
        score -= 6
        strict_notes.append("須修畢全學年（上下學期）配對課程")

    # Check description hints for non-course requirements (events, thesis, internship, etc.)
    desc = program.get("description", "") or ""
    if any(kw in desc for kw in ("講座", "活動", "實習", "專題", "競賽", "英文", "檢定", "證照", "工作坊")):
        score -= 6
        strict_notes.append("說明中提及額外非純課程條件（如講座/實習/檢定/競賽）")

    score_int = max(0, min(100, round(score)))
    if score_int >= 78:
        label = "寬鬆"
    elif score_int >= 58:
        label = "適中"
    else:
        label = "較嚴格"

    return {
        "flexibility_score": score_int,
        "flexibility_label": label,
        "course_pool_size": course_pool_size,
        "pool_to_credit_ratio": round(ratio, 2),
        "category_count": category_count,
        "has_strict_required": has_strict_required,
        "has_major_restriction": has_major_restriction,
        "major_restriction_text": major_restriction_text,
        "has_min_avg_score": has_min_avg_score,
        "min_avg_score": min_avg_score,
        "max_per_instructor": max_per_instructor,
        "has_ge_cap": has_ge_cap,
        "has_mutually_exclusive": has_mutually_exclusive,
        "has_course_rules": has_course_rules,
        "has_cross_category_rules": has_cross_category_rules,
        "has_conditional_courses": has_conditional_courses,
        "has_full_year_pair": has_full_year_pair,
        "positive_notes": positive_notes,
        "strict_notes": strict_notes,
    }


def type_label(p_type: str) -> str:
    return {"credit": "學分學程", "micro": "微學程", "specialty": "院級專長學程"}.get(p_type, p_type)


def build_chunk_text(program: dict[str, Any], flex: dict[str, Any], courses: list[str]) -> str:
    """Create a rich, readable semantic chunk per program for embedding + BM25."""
    colleges = "、".join(program.get("colleges", []))
    lines = [
        f"學程名稱：{program['name']}",
        f"類型：{type_label(program['type'])}",
        f"設置學院：{colleges}",
        f"最低學分：{float(program.get('min_credits', 0) or 0):g}",
        f"認列彈性：{flex['flexibility_label']}（分數 {flex['flexibility_score']}/100）",
    ]
    desc = (program.get("description") or "").strip()
    if desc:
        lines.append(f"通過條件說明：{desc}")
    if flex["positive_notes"]:
        lines.append("彈性優點：" + "；".join(flex["positive_notes"]))
    if flex["strict_notes"]:
        lines.append("限制條件：" + "；".join(flex["strict_notes"]))

    cat_parts = []
    for r in program.get("requirements", []):
        cat = r.get("category", "")
        c_list = [normalize_course_name(c) for c in (r.get("courses") or []) if c]
        # Keep up to 35 representative courses per category so chunk stays crisp
        sample = "、".join(dict.fromkeys(c_list[:35]))
        suffix = f" 等共 {len(c_list)} 門" if len(c_list) > 35 else ""
        cat_parts.append(f"[{cat}] {sample}{suffix}")
    if cat_parts:
        lines.append("課程分類：" + " / ".join(cat_parts))
    elif courses:
        lines.append("課程清單：" + "、".join(courses[:60]))

    return "\n".join(lines)


def build_bm25_text(program: dict[str, Any], flex: dict[str, Any], courses: list[str]) -> str:
    parts = [
        program["name"],
        program["name"],  # Slight weight boost for name
        type_label(program["type"]),
        " ".join(program.get("colleges", [])),
        program.get("description", "") or "",
        flex["flexibility_label"],
        " ".join(flex["positive_notes"]),
        " ".join(flex["strict_notes"]),
        " ".join(r.get("category", "") for r in program.get("requirements", [])),
        " ".join(courses),
    ]
    return " ".join(p for p in parts if p)


def l2_normalize(vec: list[float]) -> list[float]:
    norm = math.sqrt(sum(x * x for x in vec))
    if norm == 0:
        return vec
    return [x / norm for x in vec]


def cosine_sim(a: list[float], b: list[float]) -> float:
    return sum(x * y for x, y in zip(a, b))


def embed_texts(texts: list[str], api_key: str) -> list[list[float]]:
    from google import genai
    from google.genai import types

    client = genai.Client(api_key=api_key)
    all_vecs: list[list[float]] = []

    for i in range(0, len(texts), BATCH_SIZE):
        batch = texts[i : i + BATCH_SIZE]
        # Respect free-tier 100 embed requests/min quota cleanly (3 * 32 = 96 <= 100)
        if i > 0 and (i % 96 == 0):
            print("  Sleeping 62s to respect embedding RPM quota...")
            time.sleep(62)
        print(f"  Embedding batch {i // BATCH_SIZE + 1}/{(len(texts) + BATCH_SIZE - 1) // BATCH_SIZE} ({len(batch)} items)...")
        for attempt in range(3):
            try:
                resp = client.models.embed_content(
                    model=EMBED_MODEL,
                    contents=batch,
                    config=types.EmbedContentConfig(
                        task_type="RETRIEVAL_DOCUMENT",
                        output_dimensionality=EMBED_DIM,
                    ),
                )
                break
            except Exception as exc:
                if "429" in str(exc) or "RESOURCE_EXHAUSTED" in str(exc):
                    wait = 65
                    print(f"  Rate limited (429), retrying in {wait}s (attempt {attempt + 1}/3)...")
                    time.sleep(wait)
                else:
                    raise
        else:
            raise RuntimeError("Exceeded retry limit while generating embeddings")
        for emb in resp.embeddings:
            all_vecs.append(l2_normalize(list(emb.values)))
    return all_vecs


def build_similarity_graph(
    programs: list[dict[str, Any]],
    course_sets: list[set[str]],
    embeddings: list[list[float]] | None,
) -> dict[str, list[dict[str, Any]]]:
    n = len(programs)
    graph: dict[str, list[dict[str, Any]]] = {}

    for i in range(n):
        candidates: list[dict[str, Any]] = []
        set_i = course_sets[i]
        for j in range(n):
            if i == j:
                continue
            set_j = course_sets[j]
            shared = sorted(set_i & set_j)
            union_len = len(set_i | set_j)
            jaccard = len(shared) / union_len if union_len > 0 else 0.0
            # Also track overlap ratio relative to the smaller program (captures nested micro -> credit!)
            min_len = min(len(set_i), len(set_j))
            containment = len(shared) / min_len if min_len > 0 else 0.0
            course_sim = 0.55 * jaccard + 0.45 * containment

            if embeddings is not None:
                cos = max(0.0, cosine_sim(embeddings[i], embeddings[j]))
                # Rescale typical Gemini cosine similarity band [0.45, 0.90] for sharper ranking
                hybrid = 0.60 * cos + 0.40 * course_sim
            else:
                cos = 0.0
                hybrid = course_sim

            # Determine relation hint
            if containment >= 0.35 or len(shared) >= 5:
                relation_hint = "共同核心"
            elif programs[i]["colleges"] != programs[j]["colleges"]:
                relation_hint = "觸類旁通"
            else:
                relation_hint = "深耕"

            candidates.append(
                {
                    "program_id": programs[j]["id"],
                    "program_name": programs[j]["name"],
                    "type": programs[j]["type"],
                    "colleges": programs[j]["colleges"],
                    "hybrid_sim": round(hybrid, 4),
                    "cosine_sim": round(cos, 4),
                    "jaccard_sim": round(jaccard, 4),
                    "containment_sim": round(containment, 4),
                    "shared_count": len(shared),
                    "shared_courses": shared[:8],
                    "relation_hint": relation_hint,
                }
            )

        candidates.sort(key=lambda x: (x["hybrid_sim"], x["shared_count"]), reverse=True)
        graph[programs[i]["id"]] = candidates[:TOP_K_NEIGHBORS]

    return graph


def main() -> int:
    parser = argparse.ArgumentParser(description="Build NCCU-Pro offline AI index")
    parser.add_argument("--no-embed", action="store_true", help="Skip Gemini embeddings (Jaccard/rules only)")
    parser.add_argument("--output", default=str(OUTPUT_PATH), help="Output JSON path")
    args = parser.parse_args()

    load_env_local()
    programs = load_all_programs()
    print(f"Loaded {len(programs)} programs from {DATA_DIR}")

    courses_per_prog: list[list[str]] = []
    course_sets: list[set[str]] = []
    flex_list: list[dict[str, Any]] = []
    chunks: list[str] = []
    bm25_texts: list[str] = []

    for p in programs:
        c_list, c_set = extract_courses(p)
        courses_per_prog.append(c_list)
        course_sets.append(c_set)
        flex = compute_flexibility(p, len(c_set))
        flex_list.append(flex)
        chunks.append(build_chunk_text(p, flex, c_list))
        bm25_texts.append(build_bm25_text(p, flex, c_list))

    embeddings: list[list[float]] | None = None
    api_key = os.environ.get("GEMINI_API_KEY", "").strip()
    out_path = pathlib.Path(args.output)
    if not args.no_embed and api_key:
        # Reuse cached embeddings for unchanged program chunks to save quota & time
        cached_by_chunk: dict[str, list[float]] = {}
        if out_path.exists():
            try:
                old_payload = json.loads(out_path.read_text(encoding="utf-8"))
                if old_payload.get("embedding_model") == EMBED_MODEL and old_payload.get("embedding_dim") == EMBED_DIM:
                    for old_e in old_payload.get("programs", []):
                        emb = old_e.get("embedding")
                        ct = old_e.get("chunk_text")
                        if emb and len(emb) == EMBED_DIM and ct:
                            cached_by_chunk[ct] = emb
            except Exception:
                pass

        missing_indices = [i for i, ct in enumerate(chunks) if ct not in cached_by_chunk]
        if not missing_indices:
            print(f"Reusing all {len(chunks)} cached embeddings from {out_path.name}")
            embeddings = [l2_normalize(cached_by_chunk[ct]) for ct in chunks]
        else:
            print(f"Reusing {len(chunks) - len(missing_indices)} cached embeddings; embedding {len(missing_indices)} new/changed via {EMBED_MODEL}...")
            new_vecs = embed_texts([chunks[i] for i in missing_indices], api_key)
            for idx, vec in zip(missing_indices, new_vecs):
                cached_by_chunk[chunks[idx]] = vec
            embeddings = [l2_normalize(cached_by_chunk[ct]) for ct in chunks]
    else:
        reason = "--no-embed specified" if args.no_embed else "GEMINI_API_KEY not set"
        print(f"Skipping embeddings ({reason}); building rule + course-overlap index.")

    print("Computing pairwise program similarity graph...")
    sim_graph = build_similarity_graph(programs, course_sets, embeddings)

    entries = []
    for idx, p in enumerate(programs):
        entry: dict[str, Any] = {
            "id": p["id"],
            "name": p["name"],
            "type": p["type"],
            "colleges": p["colleges"],
            "min_credits": float(p.get("min_credits", 0) or 0),
            "url": p.get("url", ""),
            "description": p.get("description", ""),
            "chunk_text": chunks[idx],
            "bm25_text": bm25_texts[idx],
            "flexibility": flex_list[idx],
            "courses": courses_per_prog[idx],
            "neighbors": sim_graph[p["id"]],
        }
        if embeddings is not None:
            entry["embedding"] = [round(v, 5) for v in embeddings[idx]]
        entries.append(entry)

    payload = {
        "schema_version": 1,
        "embedding_model": EMBED_MODEL if embeddings is not None else "",
        "embedding_dim": EMBED_DIM if embeddings is not None else 0,
        "program_count": len(entries),
        "programs": entries,
    }

    out_path = pathlib.Path(args.output)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    out_path.write_text(json.dumps(payload, ensure_ascii=False, separators=(",", ":")), encoding="utf-8")
    size_kb = out_path.stat().st_size / 1024
    print(f"Wrote {out_path} ({size_kb:.1f} KB)")

    # Print quick sanity report
    sorted_flex = sorted(entries, key=lambda e: e["flexibility"]["flexibility_score"], reverse=True)
    print("\nTop 5 most flexible programs:")
    for e in sorted_flex[:5]:
        f = e["flexibility"]
        print(f"  [{f['flexibility_score']}] {e['name']} ({type_label(e['type'])}, {e['min_credits']:g}學分, {f['course_pool_size']}門)")

    print("\nSample neighbor clusters:")
    for sample_name in ["人工智慧", "金融科技", "數位", "資料科學"]:
        match = next((e for e in entries if sample_name in e["name"]), None)
        if match:
            nbrs = ", ".join(f"{n['program_name']}({n['hybrid_sim']:.2f},共用{n['shared_count']}門)" for n in match["neighbors"][:3])
            print(f"  {match['name']} -> {nbrs}")

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
