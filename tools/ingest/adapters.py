"""Unified input adapters: convert heterogeneous web pages, PDFs, Word, Excel, ODT, images, and raw text into a common representation."""

from __future__ import annotations

import hashlib
import io
import json
import mimetypes
import re
import xml.etree.ElementTree as ET
import zipfile
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Optional
from urllib.parse import unquote, urljoin, urlparse

import httpx
from bs4 import BeautifulSoup
from docx import Document
from markdownify import markdownify as md
from openpyxl import load_workbook

MAX_ATTACHMENT_BYTES = 15 * 1024 * 1024
MAX_ATTACHMENTS_PER_PAGE = 5

ATTACHMENT_EXTENSIONS = {".pdf", ".docx", ".xlsx", ".odt", ".png", ".jpg", ".jpeg", ".webp"}
ATTACHMENT_HINTS = ("downloadfile", "attachment", "/uploads/", "regulation", "/xhr/announcements/file/")

TIER1_KEYWORDS = ("科目", "一覽表", "課表", "課程架構", "syllabus", "curriculum")
TIER2_KEYWORDS = ("微學程", "學分學程", "學程", "課程")
TIER3_KEYWORDS = ("細則", "規範", "辦法", "course")
LOW_PRIORITY_KEYWORDS = (
    "申請表",
    "申請書",
    "錄取名單",
    "核准名單",
    "切結書",
    "候選人",
    "推薦表",
    "資料表",
    "遴選",
)
IMG_SYLLABUS_KEYWORDS = ("科目", "課表", "課程", "學程", "架構")
IMG_IGNORE_KEYWORDS = ("logo", "icon", "banner", "avatar", "eye", "back", "top")

FOLLOWUP_MAIN_KEYWORDS = ("申請表", "科目", "課程", "學程", "細則", "規章", "表格", "下載")
FOLLOWUP_NAV_KEYWORDS = ("規章表格", "表單下載", "下載專區", "相關法規", "規章")
FOLLOWUP_PATH_HINTS = ("/documents", "/download")


@dataclass
class BinaryAttachment:
    filename: str
    mime_type: str
    data: bytes
    sha256: str = field(init=False)

    def __post_init__(self) -> None:
        self.sha256 = hashlib.sha256(self.data).hexdigest()


@dataclass
class UnifiedSource:
    source_label: str
    markdown_text: str
    attachments: list[BinaryAttachment] = field(default_factory=list)
    content_hash: str = ""
    http_status: Optional[int] = None
    error: Optional[str] = None

    def compute_hash(self) -> str:
        hasher = hashlib.sha256()
        normalized_text = re.sub(r"\s+", " ", self.markdown_text).strip()
        hasher.update(normalized_text.encode("utf-8"))
        for att_hash in sorted(a.sha256 for a in self.attachments):
            hasher.update(b"|")
            hasher.update(att_hash.encode("ascii"))
        self.content_hash = hasher.hexdigest()
        return self.content_hash


def normalize_gdrive_url(url: str) -> str:
    """Convert Google Drive share links into direct download URLs."""
    match = re.search(r"drive\.google\.com/file/d/([a-zA-Z0-9_-]+)", url)
    if match:
        file_id = match.group(1)
        return f"https://drive.google.com/uc?export=download&id={file_id}"
    return url


def _extract_docx_markdown(data: bytes) -> str:
    doc = Document(io.BytesIO(data))
    parts: list[str] = []

    for para in doc.paragraphs:
        text = para.text.strip()
        if text:
            parts.append(text)

    for table in doc.tables:
        rows_md: list[str] = []
        for idx, row in enumerate(table.rows):
            cells = [re.sub(r"\s+", " ", cell.text).strip().replace("|", "\\|") for cell in row.cells]
            rows_md.append("| " + " | ".join(cells) + " |")
            if idx == 0:
                rows_md.append("| " + " | ".join(["---"] * len(cells)) + " |")
        if rows_md:
            parts.append("\n".join(rows_md))

    return "\n\n".join(parts)


def _extract_xlsx_markdown(data: bytes) -> str:
    wb = load_workbook(io.BytesIO(data), data_only=True, read_only=True)
    parts: list[str] = []
    for sheet_name in wb.sheetnames:
        ws = wb[sheet_name]
        rows = []
        for row in ws.iter_rows(values_only=True):
            if any(cell is not None and str(cell).strip() != "" for cell in row):
                cells = [
                    re.sub(r"\s+", " ", str(cell) if cell is not None else "").strip().replace("|", "\\|")
                    for cell in row
                ]
                rows.append(cells)
        if not rows:
            continue
        col_count = max(len(r) for r in rows)
        lines = [f"### 工作表: {sheet_name}"]
        for idx, r in enumerate(rows):
            padded = r + [""] * (col_count - len(r))
            lines.append("| " + " | ".join(padded) + " |")
            if idx == 0:
                lines.append("| " + " | ".join(["---"] * col_count) + " |")
        parts.append("\n".join(lines))
    wb.close()
    return "\n\n".join(parts)


def _extract_odt_markdown(data: bytes) -> str:
    """Extract paragraphs and tables from an OpenDocument Text (.odt) file as Markdown."""
    with zipfile.ZipFile(io.BytesIO(data)) as zf:
        content_xml = zf.read("content.xml")

    root = ET.fromstring(content_xml)
    parts: list[str] = []

    def local_name(tag: str) -> str:
        return tag.split("}", 1)[-1] if "}" in tag else tag

    def collect_text(elem: ET.Element) -> str:
        return re.sub(r"\s+", " ", "".join(elem.itertext())).strip()

    def walk(parent: ET.Element) -> None:
        for child in parent:
            lname = local_name(child.tag)
            if lname in ("p", "h"):
                txt = collect_text(child)
                if txt:
                    parts.append(txt)
            elif lname == "table":
                rows: list[list[str]] = []
                for row_elem in child:
                    if local_name(row_elem.tag) == "table-row":
                        cells = [
                            collect_text(cell_elem).replace("|", "\\|")
                            for cell_elem in row_elem
                            if local_name(cell_elem.tag) == "table-cell"
                        ]
                        if any(cells):
                            rows.append(cells)
                if rows:
                    col_count = max(len(r) for r in rows)
                    table_lines: list[str] = []
                    for idx, r in enumerate(rows):
                        padded = r + [""] * (col_count - len(r))
                        table_lines.append("| " + " | ".join(padded) + " |")
                        if idx == 0:
                            table_lines.append("| " + " | ".join(["---"] * col_count) + " |")
                    parts.append("\n".join(table_lines))
            else:
                walk(child)

    walk(root)
    return "\n\n".join(parts)


def _detect_binary_ext(
    data: bytes,
    url: str = "",
    content_type: str = "",
    content_disposition: str = "",
) -> str:
    """Detect genuine supported binary format strictly via magic bytes (never trust URL suffix alone)."""
    _ = (url, content_type, content_disposition)
    if data.startswith(b"%PDF-"):
        return ".pdf"
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        return ".png"
    if data.startswith(b"\xff\xd8\xff"):
        return ".jpg"
    if len(data) >= 12 and data[:4] == b"RIFF" and data[8:12] == b"WEBP":
        return ".webp"
    if data.startswith(b"PK\x03\x04"):
        try:
            with zipfile.ZipFile(io.BytesIO(data)) as zf:
                names = set(zf.namelist())
                if "word/document.xml" in names:
                    return ".docx"
                if "xl/workbook.xml" in names:
                    return ".xlsx"
                if "content.xml" in names:
                    return ".odt"
        except zipfile.BadZipFile:
            return ""
    return ""


def _extract_filename_from_cd(content_disposition: str) -> str:
    """Parse filename*=UTF-8''... or filename="..." from Content-Disposition header."""
    if not content_disposition:
        return ""
    m_ext = re.search(r"filename\*\s*=\s*(?:UTF-8''|utf-8'')([^;\r\n]+)", content_disposition)
    if m_ext:
        return Path(unquote(m_ext.group(1).strip().strip('"'))).name
    m_basic = re.search(r'filename\s*=\s*"([^"]+)"|filename\s*=\s*([^;\r\n]+)', content_disposition, re.I)
    if m_basic:
        raw = (m_basic.group(1) or m_basic.group(2) or "").strip().strip('"')
        return Path(unquote(raw)).name
    return ""


def _extract_pdf_from_viewer_html(html: str, base_url: str) -> Optional[str]:
    """Unwrap HTML PDF.js / announcement viewer wrappers to find the direct PDF URL."""
    patterns = (
        r'["\'](/uploads/bulletin_file/file/[^"\'\s<>]+\.pdf(?:\?[^"\'\s<>]*)?)["\']',
        r'DEFAULT_URL\s*=\s*["\']([^"\']+\.pdf(?:\?[^"\']*)?)["\']',
        r'<iframe[^>]+src=["\']([^"\']+\.pdf(?:\?[^"\']*)?)["\']',
    )
    for pat in patterns:
        match = re.search(pat, html, re.I)
        if match:
            return urljoin(base_url, match.group(1).strip())
    return None


def _is_html_payload(data: bytes, content_type: str = "") -> bool:
    if "text/html" in content_type.lower():
        return True
    head = data.lstrip()[:20].lower()
    return head.startswith((b"<!doctype", b"<html"))


def _is_attachment_link(href: str) -> bool:
    lower = href.lower()
    if lower.startswith(("mailto:", "javascript:", "#")):
        return False
    parsed_path = urlparse(lower).path
    if any(parsed_path.endswith(ext) for ext in ATTACHMENT_EXTENSIONS):
        return True
    if "drive.google.com/file/d/" in lower:
        return True
    return any(hint in lower for hint in ATTACHMENT_HINTS)


def _score_attachment_candidate(
    text: str,
    url: str,
    context_terms: Optional[list[str]] = None,
) -> int:
    combined = f"{text} {unquote(url)}".lower()
    score = 0
    if any(k in combined for k in TIER1_KEYWORDS):
        score += 30
    if any(k in combined for k in TIER2_KEYWORDS):
        score += 15
    if any(k in combined for k in TIER3_KEYWORDS):
        score += 8
    if context_terms:
        for term in context_terms:
            if term and term.lower() in combined:
                score += 20
    if any(k in combined for k in LOW_PRIORITY_KEYWORDS):
        score -= 10
    return score


def _extract_nuxt_directus_links(html: str, base_url: str) -> list[tuple[str, str]]:
    """Extract Directus file asset URLs embedded in Nuxt 3 __NUXT_DATA__ payloads."""
    m_data = re.search(r'<script[^>]*id="__NUXT_DATA__"[^>]*>(.*?)</script>', html, re.S | re.I)
    if not m_data:
        return []

    try:
        arr: Any = json.loads(m_data.group(1))
    except Exception:
        return []
    if not isinstance(arr, list):
        return []

    api_base = urljoin(base_url, "/cms/")
    m_cfg = re.search(r'api:\s*\{\s*base:\s*["\']([^"\']+)["\']', html)
    if m_cfg:
        api_base = urljoin(base_url, m_cfg.group(1).strip())
    if not api_base.endswith("/"):
        api_base += "/"

    def resolve(val: Any) -> Any:
        if isinstance(val, int) and 0 <= val < len(arr):
            return arr[val]
        return val

    results: list[tuple[str, str]] = []
    seen: set[str] = set()
    for item in arr:
        if not isinstance(item, dict) or "name" not in item or "files" not in item:
            continue
        name = resolve(item["name"])
        files_val = resolve(item["files"])
        if not isinstance(name, str) or not isinstance(files_val, list):
            continue
        for f_ref in files_val:
            f_obj = resolve(f_ref)
            if not isinstance(f_obj, dict) or "directus_files_id" not in f_obj:
                continue
            file_id = resolve(f_obj["directus_files_id"])
            if not isinstance(file_id, str) or not file_id.strip():
                continue
            asset_url = urljoin(api_base, f"assets/{file_id.strip()}")
            if asset_url not in seen:
                seen.add(asset_url)
                results.append((name.strip(), asset_url))
    return results


def _extract_page_context_terms(html: str) -> list[str]:
    """Extract program name keywords from headings/title to score shared-page attachments."""
    soup = BeautifulSoup(html, "lxml")
    terms: list[str] = []
    seen: set[str] = set()
    texts: list[str] = []
    if soup.title:
        texts.append(soup.title.get_text(" ", strip=True))
    for tag in soup.find_all(["h1", "h2", "h3"]):
        texts.append(tag.get_text(" ", strip=True))

    for txt in texts:
        for match in re.findall(r"[「【]([^」】]{3,25})[」】]", txt):
            cleaned = match.strip()
            if ("學程" in cleaned or "課程" in cleaned) and cleaned not in seen:
                seen.add(cleaned)
                terms.append(cleaned)
        for match in re.findall(r"([^\s「」【】，。；：、]{2,20}(?:微學程|學分學程|專業學程|碩士學程|學程))", txt):
            cleaned = match.strip()
            if 3 <= len(cleaned) <= 25 and cleaned not in seen:
                seen.add(cleaned)
                terms.append(cleaned)
    return terms


def _find_followup_page_links(html: str, base_url: str) -> list[str]:
    """Find up to 2 same-origin sub-pages likely hosting syllabus tables or regulation forms."""
    soup = BeautifulSoup(html, "lxml")
    base_tag = soup.find("base", href=True)
    effective_base = urljoin(base_url, base_tag["href"].strip()) if base_tag else base_url
    base_netloc = urlparse(base_url).netloc.lower()
    base_clean = base_url.split("#", 1)[0].rstrip("/")

    for tag in soup(["script", "style", "noscript", "svg"]):
        tag.decompose()

    # Priority B candidates across full page (including nav) before decomposing nav/header/footer
    priority_b: list[str] = []
    seen_all: set[str] = set()
    for a in soup.find_all("a", href=True):
        raw = a["href"].strip()
        if not raw or raw.startswith(("#", "mailto:", "javascript:")):
            continue
        abs_url = urljoin(effective_base, raw).split("#", 1)[0]
        if urlparse(abs_url).netloc.lower() != base_netloc:
            continue
        if abs_url.rstrip("/") == base_clean or _is_attachment_link(abs_url):
            continue
        text = re.sub(r"\s+", " ", a.get_text(" ", strip=True))
        path_lower = urlparse(abs_url).path.lower()
        if any(k in text for k in FOLLOWUP_NAV_KEYWORDS) or any(h in path_lower for h in FOLLOWUP_PATH_HINTS):
            if abs_url not in seen_all:
                seen_all.add(abs_url)
                priority_b.append(abs_url)

    for tag in soup(["nav", "header", "footer"]):
        tag.decompose()

    main_node = (
        soup.select_one("main")
        or soup.select_one("article")
        or soup.select_one(".PageDoc")
        or soup.select_one(".page-content")
        or soup.select_one("#content")
        or soup.body
        or soup
    )

    priority_a: list[str] = []
    seen_a: set[str] = set()
    for a in main_node.find_all("a", href=True):
        raw = a["href"].strip()
        if not raw or raw.startswith(("#", "mailto:", "javascript:")):
            continue
        abs_url = urljoin(effective_base, raw).split("#", 1)[0]
        if urlparse(abs_url).netloc.lower() != base_netloc:
            continue
        if abs_url.rstrip("/") == base_clean or _is_attachment_link(abs_url):
            continue
        text = re.sub(r"\s+", " ", a.get_text(" ", strip=True))
        if any(k in text for k in FOLLOWUP_MAIN_KEYWORDS):
            if abs_url not in seen_a:
                seen_a.add(abs_url)
                priority_a.append(abs_url)

    combined: list[str] = []
    for u in priority_a + priority_b:
        if u not in combined:
            combined.append(u)
        if len(combined) >= 2:
            break
    return combined


def _html_to_markdown_and_links(
    html: str,
    base_url: str,
    context_terms: Optional[list[str]] = None,
) -> tuple[str, list[str]]:
    soup = BeautifulSoup(html, "lxml")

    base_tag = soup.find("base", href=True)
    effective_base = urljoin(base_url, base_tag["href"].strip()) if base_tag else base_url

    candidates_by_url: dict[str, tuple[int, int]] = {}
    order = 0

    def add_candidate(abs_url: str, text: str) -> None:
        nonlocal order
        score = _score_attachment_candidate(text, abs_url, context_terms=context_terms)
        if abs_url not in candidates_by_url:
            order += 1
            candidates_by_url[abs_url] = (score, order)
        elif score > candidates_by_url[abs_url][0]:
            candidates_by_url[abs_url] = (score, candidates_by_url[abs_url][1])

    for tag in soup.find_all(["a", "iframe"]):
        raw = tag.get("href") or tag.get("src") or ""
        raw = raw.strip()
        if not raw or not _is_attachment_link(raw):
            continue
        abs_url = normalize_gdrive_url(urljoin(effective_base, raw))
        add_candidate(abs_url, tag.get_text(" ", strip=True))

    for nuxt_name, nuxt_url in _extract_nuxt_directus_links(html, effective_base):
        add_candidate(nuxt_url, nuxt_name)

    for tag in soup(["script", "style", "noscript", "svg", "nav", "footer"]):
        tag.decompose()

    main_node = (
        soup.select_one("main")
        or soup.select_one("article")
        or soup.select_one(".PageDoc")
        or soup.select_one(".page-content")
        or soup.select_one("#content")
        or soup.body
        or soup
    )

    # Also capture syllabus table images embedded directly in main_node (e.g. ccis.nccu.edu.tw course table JPGs)
    for img in main_node.find_all("img", src=True):
        raw_src = img["src"].strip()
        lower_src = raw_src.lower()
        if not raw_src or lower_src.startswith("data:") or ".svg" in urlparse(lower_src).path:
            continue
        alt_text = (img.get("alt") or "").strip()
        combined = f"{alt_text} {unquote(lower_src)}"
        if any(bad in combined.lower() for bad in IMG_IGNORE_KEYWORDS):
            continue
        if any(good in combined for good in IMG_SYLLABUS_KEYWORDS):
            abs_url = urljoin(effective_base, raw_src)
            add_candidate(abs_url, alt_text)

    sorted_urls = [
        u for u, _ in sorted(candidates_by_url.items(), key=lambda kv: (-kv[1][0], kv[1][1]))
    ]

    markdown = md(str(main_node), heading_style="ATX")
    markdown = re.sub(r"\n{3,}", "\n\n", markdown).strip()
    return markdown, sorted_urls


def _ingest_binary(
    filename: str,
    mime_type: str,
    data: bytes,
    markdown_parts: list[str],
    attachments: list[BinaryAttachment],
    ext: Optional[str] = None,
) -> bool:
    detected_ext = ext if ext is not None else _detect_binary_ext(data, filename, mime_type)
    if not detected_ext:
        return False

    if detected_ext == ".docx":
        extracted = _extract_docx_markdown(data)
        if extracted:
            markdown_parts.append(f"## 附件內容 ({filename})\n\n{extracted}")
        return True
    if detected_ext == ".xlsx":
        extracted = _extract_xlsx_markdown(data)
        if extracted:
            markdown_parts.append(f"## 試算表內容 ({filename})\n\n{extracted}")
        return True
    if detected_ext == ".odt":
        extracted = _extract_odt_markdown(data)
        if extracted:
            markdown_parts.append(f"## ODT 附件內容 ({filename})\n\n{extracted}")
        return True
    if detected_ext in {".pdf", ".png", ".jpg", ".jpeg", ".webp"}:
        ext_mime = {
            ".pdf": "application/pdf",
            ".png": "image/png",
            ".jpg": "image/jpeg",
            ".jpeg": "image/jpeg",
            ".webp": "image/webp",
        }[detected_ext]
        attachments.append(BinaryAttachment(filename=filename, mime_type=ext_mime, data=data))
        return True
    return False


def _resolve_filename(url: str, cd_header: str, ext: str, default_stem: str = "document") -> str:
    cd_name = _extract_filename_from_cd(cd_header)
    if cd_name:
        return cd_name
    url_name = Path(urlparse(url).path).name
    if url_name and "." in url_name:
        return url_name
    return f"{default_stem}{ext}"


def _fetch_attachments_from_urls(
    client: httpx.Client,
    att_urls: list[str],
    markdown_parts: list[str],
    attachments: list[BinaryAttachment],
) -> int:
    ingested_count = 0
    for att_url in att_urls[:MAX_ATTACHMENTS_PER_PAGE]:
        try:
            att_resp = client.get(att_url)
            if att_resp.status_code >= 400 or len(att_resp.content) > MAX_ATTACHMENT_BYTES:
                continue

            att_ct = att_resp.headers.get("content-type", "")
            att_cd = att_resp.headers.get("content-disposition", "")
            att_ext = _detect_binary_ext(att_resp.content, str(att_resp.url), att_ct, att_cd)

            if not att_ext and _is_html_payload(att_resp.content, att_ct):
                unwrapped_pdf = _extract_pdf_from_viewer_html(att_resp.text, str(att_resp.url))
                if unwrapped_pdf:
                    att_resp = client.get(unwrapped_pdf)
                    if att_resp.status_code >= 400 or len(att_resp.content) > MAX_ATTACHMENT_BYTES:
                        continue
                    att_ct = att_resp.headers.get("content-type", "")
                    att_cd = att_resp.headers.get("content-disposition", "")
                    att_ext = _detect_binary_ext(
                        att_resp.content, str(att_resp.url), att_ct, att_cd
                    )

            if att_ext:
                att_name = _resolve_filename(
                    str(att_resp.url), att_cd, att_ext, default_stem="attachment"
                )
                if _ingest_binary(
                    att_name,
                    att_ct,
                    att_resp.content,
                    markdown_parts,
                    attachments,
                    ext=att_ext,
                ):
                    ingested_count += 1
        except Exception:
            continue
    return ingested_count


def fetch_url(
    url: str,
    cache: Optional[dict[str, UnifiedSource]] = None,
    timeout: float = 25.0,
) -> UnifiedSource:
    """Fetch a web page or direct document URL and normalize it into UnifiedSource."""
    if cache is not None and url in cache:
        return cache[url]

    target_url = normalize_gdrive_url(url)
    headers = {
        "User-Agent": "Mozilla/5.0 (compatible; NCCU-Pro-Ingest/1.0; +https://github.com)",
        "Accept-Language": "zh-TW,zh;q=0.9,en;q=0.8",
    }

    try:
        with httpx.Client(follow_redirects=True, timeout=timeout, headers=headers) as client:
            resp = client.get(target_url)
            status = resp.status_code
            if status >= 400:
                src = UnifiedSource(
                    source_label=url,
                    markdown_text="",
                    http_status=status,
                    error=f"HTTP {status}",
                )
                if cache is not None:
                    cache[url] = src
                return src

            content_type = resp.headers.get("content-type", "")
            content_disp = resp.headers.get("content-disposition", "")
            detected_ext = _detect_binary_ext(resp.content, str(resp.url), content_type, content_disp)
            markdown_parts: list[str] = []
            attachments: list[BinaryAttachment] = []

            if detected_ext:
                filename = _resolve_filename(str(resp.url), content_disp, detected_ext)
                if len(resp.content) <= MAX_ATTACHMENT_BYTES:
                    _ingest_binary(
                        filename,
                        content_type,
                        resp.content,
                        markdown_parts,
                        attachments,
                        ext=detected_ext,
                    )
                    if not markdown_parts:
                        markdown_parts.append(f"[二進位附件: {filename} ({content_type or detected_ext})]")
                else:
                    markdown_parts.append(f"[附件過大已略過: {filename} ({len(resp.content)} bytes)]")
            elif _is_html_payload(resp.content, content_type):
                context_terms = _extract_page_context_terms(resp.text)
                page_md, att_urls = _html_to_markdown_and_links(
                    resp.text, str(resp.url), context_terms=context_terms
                )
                markdown_parts.append(page_md)

                ingested = _fetch_attachments_from_urls(client, att_urls, markdown_parts, attachments)
                if ingested == 0:
                    for sub_url in _find_followup_page_links(resp.text, str(resp.url)):
                        try:
                            sub_resp = client.get(sub_url)
                            if sub_resp.status_code >= 400 or not _is_html_payload(
                                sub_resp.content, sub_resp.headers.get("content-type", "")
                            ):
                                continue
                            _, sub_att_urls = _html_to_markdown_and_links(
                                sub_resp.text, str(sub_resp.url), context_terms=context_terms
                            )
                            if not sub_att_urls:
                                continue
                            if _fetch_attachments_from_urls(
                                client, sub_att_urls, markdown_parts, attachments
                            ) > 0:
                                break
                        except Exception:
                            continue
            else:
                markdown_parts.append(resp.text.strip())

            src = UnifiedSource(
                source_label=url,
                markdown_text="\n\n".join(p for p in markdown_parts if p),
                attachments=attachments,
                http_status=status,
            )
            src.compute_hash()
    except Exception as exc:
        src = UnifiedSource(source_label=url, markdown_text="", error=str(exc))

    if cache is not None:
        cache[url] = src
    return src


def load_local_file(path: Path) -> UnifiedSource:
    """Load a local PDF, DOCX, XLSX, ODT, image, HTML, or text file into UnifiedSource."""
    if not path.exists():
        return UnifiedSource(source_label=str(path), markdown_text="", error=f"找不到檔案: {path}")

    ext = path.suffix.lower()
    raw = path.read_bytes()
    markdown_parts: list[str] = []
    attachments: list[BinaryAttachment] = []

    detected_ext = _detect_binary_ext(raw, path.name)
    if detected_ext:
        mime = mimetypes.guess_type(path.name)[0] or "application/octet-stream"
        _ingest_binary(path.name, mime, raw, markdown_parts, attachments, ext=detected_ext)
        if not markdown_parts:
            markdown_parts.append(f"[本地附件: {path.name}]")
    elif ext in {".html", ".htm"}:
        page_md, _ = _html_to_markdown_and_links(raw.decode("utf-8", errors="replace"), "")
        markdown_parts.append(page_md)
    else:
        markdown_parts.append(raw.decode("utf-8", errors="replace").strip())

    src = UnifiedSource(
        source_label=str(path),
        markdown_text="\n\n".join(p for p in markdown_parts if p),
        attachments=attachments,
    )
    src.compute_hash()
    return src


def load_raw_text(text: str, label: str = "raw-text") -> UnifiedSource:
    """Wrap raw pasted text into UnifiedSource."""
    src = UnifiedSource(source_label=label, markdown_text=text.strip())
    src.compute_hash()
    return src
