"""Unified input adapters: convert heterogeneous web pages, PDFs, Word, Excel, images, and raw text into a common representation."""

from __future__ import annotations

import hashlib
import io
import mimetypes
import re
from dataclasses import dataclass, field
from pathlib import Path
from typing import Optional
from urllib.parse import urljoin, urlparse

import httpx
from bs4 import BeautifulSoup
from docx import Document
from markdownify import markdownify as md
from openpyxl import load_workbook

MAX_ATTACHMENT_BYTES = 15 * 1024 * 1024
MAX_ATTACHMENTS_PER_PAGE = 5

ATTACHMENT_EXTENSIONS = {".pdf", ".docx", ".xlsx", ".png", ".jpg", ".jpeg", ".webp"}
ATTACHMENT_HINTS = ("downloadfile", "attachment", "/uploads/", "regulation")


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


def _guess_extension(url: str, content_type: str) -> str:
    parsed_path = urlparse(url).path.lower()
    for ext in ATTACHMENT_EXTENSIONS:
        if parsed_path.endswith(ext):
            return ext
    ct = content_type.split(";")[0].strip().lower()
    mapping = {
        "application/pdf": ".pdf",
        "application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
        "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": ".xlsx",
        "image/png": ".png",
        "image/jpeg": ".jpg",
        "image/webp": ".webp",
    }
    return mapping.get(ct, "")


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


def _html_to_markdown_and_links(html: str, base_url: str) -> tuple[str, list[str]]:
    soup = BeautifulSoup(html, "lxml")

    base_tag = soup.find("base", href=True)
    effective_base = urljoin(base_url, base_tag["href"].strip()) if base_tag else base_url

    # Collect candidate attachment links before stripping elements
    seen_links: set[str] = set()
    attachment_urls: list[str] = []
    for tag in soup.find_all(["a", "iframe"]):
        raw = tag.get("href") or tag.get("src") or ""
        raw = raw.strip()
        if not raw or not _is_attachment_link(raw):
            continue
        abs_url = normalize_gdrive_url(urljoin(effective_base, raw))
        if abs_url not in seen_links:
            seen_links.add(abs_url)
            attachment_urls.append(abs_url)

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

    markdown = md(str(main_node), heading_style="ATX")
    markdown = re.sub(r"\n{3,}", "\n\n", markdown).strip()
    return markdown, attachment_urls


def _ingest_binary(
    filename: str,
    mime_type: str,
    data: bytes,
    markdown_parts: list[str],
    attachments: list[BinaryAttachment],
) -> None:
    ext = Path(filename).suffix.lower() or _guess_extension(filename, mime_type)
    if ext == ".docx":
        extracted = _extract_docx_markdown(data)
        if extracted:
            markdown_parts.append(f"## 附件內容 ({filename})\n\n{extracted}")
    elif ext == ".xlsx":
        extracted = _extract_xlsx_markdown(data)
        if extracted:
            markdown_parts.append(f"## 試算表內容 ({filename})\n\n{extracted}")
    elif ext in {".pdf", ".png", ".jpg", ".jpeg", ".webp"}:
        resolved_mime = mime_type.split(";")[0].strip() or mimetypes.guess_type(filename)[0] or "application/octet-stream"
        if ext == ".pdf":
            resolved_mime = "application/pdf"
        attachments.append(BinaryAttachment(filename=filename, mime_type=resolved_mime, data=data))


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
            ext = _guess_extension(str(resp.url), content_type)
            markdown_parts: list[str] = []
            attachments: list[BinaryAttachment] = []

            if ext in ATTACHMENT_EXTENSIONS:
                filename = Path(urlparse(str(resp.url)).path).name or f"document{ext}"
                if len(resp.content) <= MAX_ATTACHMENT_BYTES:
                    _ingest_binary(filename, content_type, resp.content, markdown_parts, attachments)
                    if not markdown_parts:
                        markdown_parts.append(f"[二進位附件: {filename} ({content_type})]")
                else:
                    markdown_parts.append(f"[附件過大已略過: {filename} ({len(resp.content)} bytes)]")
            elif "text/html" in content_type.lower() or "<html" in resp.text[:500].lower():
                page_md, att_urls = _html_to_markdown_and_links(resp.text, str(resp.url))
                markdown_parts.append(page_md)

                for att_url in att_urls[:MAX_ATTACHMENTS_PER_PAGE]:
                    try:
                        att_resp = client.get(att_url)
                        if att_resp.status_code >= 400 or len(att_resp.content) > MAX_ATTACHMENT_BYTES:
                            continue
                        att_ct = att_resp.headers.get("content-type", "")
                        att_ext = _guess_extension(str(att_resp.url), att_ct)
                        if att_ext in ATTACHMENT_EXTENSIONS:
                            att_name = Path(urlparse(str(att_resp.url)).path).name or f"attachment{att_ext}"
                            _ingest_binary(att_name, att_ct, att_resp.content, markdown_parts, attachments)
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
    """Load a local PDF, DOCX, XLSX, image, HTML, or text file into UnifiedSource."""
    if not path.exists():
        return UnifiedSource(source_label=str(path), markdown_text="", error=f"找不到檔案: {path}")

    ext = path.suffix.lower()
    raw = path.read_bytes()
    markdown_parts: list[str] = []
    attachments: list[BinaryAttachment] = []

    if ext in {".docx", ".xlsx", ".pdf", ".png", ".jpg", ".jpeg", ".webp"}:
        mime = mimetypes.guess_type(path.name)[0] or "application/octet-stream"
        _ingest_binary(path.name, mime, raw, markdown_parts, attachments)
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
