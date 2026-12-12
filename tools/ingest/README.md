# NCCU-Pro 一體化課程匯入與自動同步工具 (`tools/ingest`)

面對校內各單位提供格式不一的學程資料（CMS 網頁、獨立站 HTML、附掛 PDF、Word、Excel、Google Drive 連結、甚至截圖或公告純文字），本工具透過統一的轉接層 (`adapters.py`) 與 Gemini 結構化萃取 (`normalizer.py`)，將所有來源輸出為後端通用規則引擎可直接執行的標準 JSON。

## 環境安裝

需 Python 3.11+：

```bash
pip install -r tools/ingest/requirements.txt
```

進行 AI 解析或自動同步前，請設定 Gemini API Key：

```powershell
$env:GEMINI_API_KEY="your-api-key"
```

---

## 常用指令

### 1. 離線驗證所有學程 JSON（不需 API Key）

檢查 JSON 語法、欄位拼字、必填欄位與 Unicode NFKC 正規化：

```bash
python tools/ingest/cli.py validate
```

### 2. 單筆匯入 / 更新（支援網址、PDF、Word、Excel、圖片、純文字）

```bash
# 從官方網頁或 PDF 網址匯入（預覽 Diff，不寫入）
python tools/ingest/cli.py single \
  --source "https://www.ftrc.nccu.edu.tw/fintech/display/4" \
  --file credit_programs.json \
  --college 商學院 \
  --program-id fintech

# 從系所寄來的本地 PDF / Word / Excel / 截圖匯入並直接寫入檔案 (--apply)
python tools/ingest/cli.py single \
  --source "./公告附件.pdf" \
  --file micro_programs.json \
  --college 文學院 \
  --program-id library_data_science \
  --apply

# 直接從剪貼簿或標準輸入讀取公告文字
Get-Content ./note.txt | python tools/ingest/cli.py single \
  --source - \
  --file credit_programs.json \
  --college 法學院 \
  --program-id new_program \
  --name "新設法學學分學程" \
  --apply
```

### 3. 全學程每學期自動同步 (`sync`)

```bash
# 首次使用建議先建立雜湊快照基線（只抓網頁算 hash，不會呼叫 Gemini）
python tools/ingest/cli.py sync --init-snapshots

# 之後每次執行只會對「內容 hash 有變動」的學程呼叫 Gemini，並產出 Markdown 報告
python tools/ingest/cli.py sync --report sync_report.md
```

---

## 安全機制

- **Additive-first（只加不亂刪）**：除非明確加上 `--allow-delete`，否則新來源沒出現的舊課名不會被自動刪除，而是列在報告的「待確認清單」由人工決策（保護大三、大四學長姐已修畢之歷史認列課程）。
- **NFKC 正規化**：自動消除從 PDF 複製常見的相容表意字元（如 `類` → `類`、`機率` → `機率`）與全形英數。
- **規則警示**：若遇到尚未被後端宣告式 Schema 涵蓋的新特殊條文，模型會填入 `rule_warnings` 提醒人工複核。
