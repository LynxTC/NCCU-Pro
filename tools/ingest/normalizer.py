"""Single LLM normalization core using Gemini Structured Output."""

from __future__ import annotations

import json
import os
from pathlib import Path
from typing import Any, Optional

from google import genai
from google.genai import types

from adapters import UnifiedSource
from schema import ExtractionResult

DEFAULT_MODEL = "gemini-3.5-flash-lite"
MAX_MARKDOWN_CHARS = 120_000

SYSTEM_PROMPT = """你是國立政治大學 (NCCU) 學分學程與微學程課程規則結構化專家。
你的任務是將異質的學程公告內容（網頁 Markdown、PDF 原檔、Word/Excel 表格、或截圖）精準轉換為系統統一的 JSON Schema。

請嚴格遵守以下規則：
1. **鎖定目標學程**：如果來源文件同時列出多個學程（例如「學士班 vs 碩士班」或「人工智慧/多媒體/資安」），**只萃取目標學程名稱 (`target_program_name`) 對應的規則與課程**，切勿混入其他學程的課程。
2. **純淨課程名稱（避免統稱佔位）**：
   - `courses` 陣列只放「實際可於選課／成績單系統比對到的純課程名稱」，不要包含學分數、開課系所、選必別、教師名或備註。
   - **唯一例外**：若該學程規定「同一位教師開設之課程至多認列 N 門」（`max_per_instructor > 0`），才在課程名稱後方加上半形括號教師名，例如 `東南亞發展與治理(楊昊)`。
   - 若一格內寫「A 或 B」、「A / B」代表兩門不同課名且各自獨立存在於選課系統，請拆分為兩筆課名。
   - **辨識統稱／佔位課名**：若新文件僅寫集合統稱（例如「原住民族語言（一）／（二）」、「任選本院英語授課課程」、「本系選修課程」），而 `existing_program` 對應分類已展開為實際課名清單，**禁止**將該統稱放進 `courses`，也**禁止**把既有具體課名列入 `removed_courses`；請直接保留該分類既有具體課名，並在 `rule_warnings` 註記「文件僅列統稱，請人工確認有無新增語種或開課」即可。
3. **嚴格保留既有分類名稱與門檻數值**：
   - 若提供 `existing_program` JSON，只要語意相同，**必須逐字沿用**其 `requirements[].category` 命名（不可自行改寫或增減字元），僅補充或修正分類內的課程與數字；唯有官網確實新增或重組全新分類時才調整，並在 `change_summary` 說明。
   - 若 `existing_program` 該分類已有 `min_count`、`min_credits`、`max_count`、`max_credits`，除非新文件明確修改該單一分類門檻，否則請保留原數值，勿歸零。
   - 若同一選修學分池拆成多個分類（例如「學士班」與「碩士班」共用 12 學分，僅要求碩士班至少 1 門），**切勿**把總學分（如 `12.0`）設在單一子分類上，應維持 `min_count: 1`。
   - 若總學分與各分類學分門檻未變動，請沿用 `existing_program.description` 精簡描述，勿改寫成冗長段落。
4. **安全加法原則 (Additive-first)**：若 `existing_program` 中有舊課程未出現在新文件中，仍請在 `removed_courses` 明確列出（可能是已停開但舊生仍認列的課程）。
5. **將特殊規則直接對應至宣告式欄位**（不要留給人工寫程式）：
   - 通識課程（全學程至多認列一門）→ 同時列入 `general_education_courses` 與對應分類 `courses`。
   - 同教師限修 N 門 → 設定 `max_per_instructor`。
   - 互斥課程群組擇一認列（例如「計算機概論/計算機程式設計/計算機程式」擇一）→ 設定 `mutually_exclusive_groups`。
   - 單科或群組學分上限/下限或修習學年/學期限制 → 設定 `course_rules` (`max_credits`, `min_credits`, `max_year`, `min_year`, `semester`)；其中若科目表為表示「僅認列該學年課的上半/下半學期（實際成績單課名並無 `(上)`/`(下)`）」而在課名後方加上 `(上)` 或 `(下)`，請於 `courses` 僅保留純課名（不含 `(上)`/`(下)`），並在 `course_rules` 設定 `semester: "1"`（僅認上學期 `-1`）或 `semester: "2"`（僅認下學期 `-2`）。
   - 須修畢同一語言/課程上下學期 (-1 與 -2) → 在該分類設定 `require_full_year_pair: true`。
   - 跨分類合計至少 N 門或至少涵蓋 N 群 → 設定 `cross_category_rules`。
   - 條件式課程（修 A 課須同時修 B 分類至少 1 門）→ 設定 `conditional_courses`。
   - 修習中視同已修畢 → 設定 `allow_in_progress_courses`。
   - 最低平均成績門檻 → 設定 `min_avg_score`。
   - 院別修習資格限制（限商學院 / 限非商學院）→ 設定 `major_restriction`。
6. **無法表達的規定**：若公告有上述欄位仍無法精準表達的特殊條文（例如「須先通過程式檢定」、「須參加講座 6 場」），請寫入 `rule_warnings` 提醒人工複核。
"""


def _load_local_env() -> None:
    """Load KEY=VALUE pairs from repo-root .env.local if present without overwriting existing env vars."""
    env_path = Path(__file__).resolve().parents[2] / ".env.local"
    if not env_path.exists():
        return
    for raw_line in env_path.read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key, val = line.split("=", 1)
        key = key.strip()
        val = val.strip().strip('"').strip("'")
        if key and val:
            os.environ.setdefault(key, val)


def extract_program(
    source: UnifiedSource,
    program_name: str,
    existing_program: Optional[dict[str, Any]] = None,
    model_name: Optional[str] = None,
) -> ExtractionResult:
    """Normalize a UnifiedSource into an ExtractionResult via Gemini."""
    _load_local_env()
    api_key = os.environ.get("GEMINI_API_KEY", "").strip()
    if not api_key:
        raise RuntimeError("環境變數 GEMINI_API_KEY 未設定，請先設定您的 Gemini API Key。")

    resolved_model = (model_name or "").strip() or os.environ.get("GEMINI_MODEL", "").strip() or DEFAULT_MODEL
    client = genai.Client(api_key=api_key)

    existing_block = (
        json.dumps(existing_program, ensure_ascii=False, indent=2)
        if existing_program is not None
        else "null (此為全新匯入的學程)"
    )

    markdown_body = source.markdown_text
    if len(markdown_body) > MAX_MARKDOWN_CHARS:
        markdown_body = markdown_body[:MAX_MARKDOWN_CHARS] + "\n\n...[內容過長已截斷]..."

    prompt_text = (
        f"目標學程名稱 (target_program_name): {program_name}\n"
        f"資料來源 (source): {source.source_label}\n\n"
        f"### 現有學程 JSON (existing_program)\n```json\n{existing_block}\n```\n\n"
        f"### 最新來源文件文字/表格 (Markdown)\n{markdown_body or '(無文字內容，請直接解析附加之 PDF/圖片檔案)'}\n"
    )

    contents: list[Any] = [prompt_text]
    for att in source.attachments:
        contents.append(types.Part.from_bytes(data=att.data, mime_type=att.mime_type))

    response = client.models.generate_content(
        model=resolved_model,
        contents=contents,
        config=types.GenerateContentConfig(
            system_instruction=SYSTEM_PROMPT,
            response_mime_type="application/json",
            response_schema=ExtractionResult,
            temperature=0.1,
        ),
    )

    if getattr(response, "parsed", None) is not None and isinstance(response.parsed, ExtractionResult):
        return response.parsed

    raw_text = (response.text or "").strip()
    if not raw_text:
        raise RuntimeError("Gemini 回傳空白內容，無法解析結構化結果。")
    return ExtractionResult.model_validate_json(raw_text)
