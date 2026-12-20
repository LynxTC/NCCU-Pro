# NCCU Pro 實驗性 AI 功能開發工作紀錄

- **分支名稱**：`feat/ai-experimental`（自 `main` / `42cc4bb` 切出）
- **文件狀態**：對應目前工作區尚未 commit 的完整變更
- **開發日期**：2026-12-19 ～ 2026-12-20
- **涵蓋範圍**：離線語意索引與學程關聯圖譜、個人化課程地圖編製（`Beta`）、AI 智慧學程搜尋（`Beta`）、Groq 雙模型備援鏈、既有重複學程 ID 修正

---

## 一、功能總覽與整體架構

本專案總計收錄 **134 個獨立學程**（`credit_programs.json` 41、`micro_programs.json` 71、`commerce_specialty_programs.json` 17、`taica_programs.json` 5）與 **1,678 門以上不重複課程**。考量資料量輕巧（原始 JSON 約 273 KB），本次刻意**不引入獨立向量資料庫**，改採「離線預計算索引 + Go 記憶體檢索 + 確定性規則引擎 + 多層 LLM 編排」的輕量架構。

```mermaid
flowchart LR
    A["學程 JSON 資料<br/>(134 筆)"] --> B["tools/ai_index/build_index.py<br/>gemini-embedding-001 (768 維)"]
    B --> C["backend/data/ai_index.json<br/>(~1.55 MB)"]
    C --> D["Go 後端 (ai_features.go)<br/>BM25 + 向量 RRF + 規則過濾 + 圖譜"]
    E["既有規則檢核引擎<br/>(checkProgramCompletion)"] --> D
    D --> F["三層 LLM 降級鏈<br/>Gemini → Groq Qwen → Groq GPT-OSS → 離線模式"]
    F --> G["Vue 3 前端<br/>課程地圖 / 智慧搜尋 (Beta)"]
```

### 1. 離線語意索引與學程關聯圖譜（`tools/ai_index/build_index.py`）
- 展開 `taica_programs.json` 的 `category_ref` 共用課程池，並拆分「跨院」學院名稱（與 `backend/main.go` 邏輯一致）。
- 以 `gemini-embedding-001` 產生 **768 維 L2 正規化向量**，內建既有 `ai_index.json` 快取重用機制（未變動的 `chunk_text` 直接沿用）。
- 結合**餘弦相似度（0.60）＋ 課程重疊度（0.40，含 Jaccard 與 containment）**計算每個學程的 top-8 相鄰節點與共用課程。
- 從宣告式規則確定性推導 **0–100 `flexibility_score`**（學分門檻、課程池大小、分類數、院別限制、平均成績門檻、同名教師上限、通識上限、互斥課群、跨分類／條件規則等）。
- 產出 [backend/data/ai_index.json](file:///d:/Users/Talim/NCCU-Pro/backend/data/ai_index.json)（約 **1,584 KB**）。

### 2. 後端 API 與 AI 編排（`backend/ai_features.go`）
純 Go 標準庫實作（無新增 `go.mod` 依賴），新增 3 個端點（另曾建立並依需求移除 `/api/programs/graph`）：

| 方法 | 路徑 | 說明 |
| :--- | :--- | :--- |
| `GET` | `/api/ai/status` | 回報索引載入狀態、學程數、向量模型、Gemini 與 Groq 啟用狀態與模型名稱 |
| `POST` | `/api/curriculum-map` | 以**「你（使用者）」**為中心，結合修課紀錄（選填）＋課外潛能標籤／描述／學習目標，選出「初步選擇」（`tier: 1`）與「後續延伸」（`tier: 2`）學程，並透過 CoT + Structured Outputs 產出路徑總結與階段建議 |
| `POST` | `/api/smart-search` | 確定性條件解析（`parseQueryConstraints`）＋ Hybrid RAG（Vector + BM25 + RRF）＋ Gemini 多輪 Function Calling（`search_programs`、`get_program_details`、`find_similar_programs`、`get_student_progress_summary`）＋ Structured Outputs 整理回覆；附帶透明 Tool Trace |

**隱私原則**：送交外部 LLM 的學生修課紀錄皆先去識別化，僅包含課名、學分、學期與通過／修習中狀態，不含姓名、學號或原始全人 JSON。

### 3. 前端實驗頁籤（Vue 3 + Tailwind CSS）
- **[CurriculumMapView.vue](file:///d:/Users/Talim/NCCU-Pro/frontend/src/components/CurriculumMapView.vue)**：
  - 引導式「課外潛能與興趣」補充區：9 組可複選標籤（如 `寫作／小說投稿`、`程式／Side Project` 等）、自由文字課外經歷／作品欄位、探索方向與一鍵靈感範例。
  - **以「你」為中心向上展開的力導向課程地圖**：無固定圓弧；節點顏色純粹區分 **「初步選擇」（綠）** 與 **「後續延伸」（藍）**；柔性徑向距離帶確保藍色永遠比綠色離「你」遠；學程彼此距離隨相似度拉近或拉遠。
  - 統一連線顏色為 `#78716c`，提供「顯示連線數值」切換與標籤防重疊物理模擬；點選任一節點於**圖旁右側欄**顯示學分門檻、認列彈性、修課進度、推薦原因、建議課程與關聯學程跳轉。
  - 下方階段卡片統一稱為 **「初步選擇」** 與 **「後續延伸」**，與地圖節點一一對應。
- **[SmartSearchView.vue](file:///d:/Users/Talim/NCCU-Pro/frontend/src/components/SmartSearchView.vue)**：
  - 自然語言搜尋列、範例提問膠囊、可展開的「補充課外表現／作品潛能（選填）」欄位、隱私提醒橫幅。
  - 顯示 AI 綜合回答（安全 token 解析標題、條列、粗體、分隔線與超連結，不使用 `v-html`）、可展開的 Tool Trace、含彈性分數與修課進度的結果卡片，以及資料答得出來的延伸提問。

---

## 二、使用的 AI 模型與降級機制

本次導入共使用 **4 個模型**：

| 用途 | 供應商 | 模型 ID | 角色／順位 | 定義位置與覆寫變數 |
| :--- | :--- | :--- | :--- | :--- |
| **文本向量化（Embeddings）** | Google Gemini | `gemini-embedding-001` | 離線建索引（768 維，`RETRIEVAL_DOCUMENT`）與即時查詢嵌入（`RETRIEVAL_QUERY`） | [build_index.py](file:///d:/Users/Talim/NCCU-Pro/tools/ai_index/build_index.py#L31) |
| **主推理／對話模型** | Google Gemini | `gemini-3.5-flash-lite` | **第 1 順位**：課程地圖 CoT + Structured Outputs、智慧搜尋多輪 Function Calling + JSON Schema 整理 | [ai_features.go](file:///d:/Users/Talim/NCCU-Pro/backend/ai_features.go#L197)（`GEMINI_MODEL`） |
| **第 1 備援推理模型** | Groq | `qwen/qwen3.8-27b` | **第 2 順位**：Gemini 遇 `429`／`503`／錯誤或未設定時自動切換 | [ai_features.go](file:///d:/Users/Talim/NCCU-Pro/backend/ai_features.go#L198)（`GROQ_MODEL`） |
| **第 2 備援推理模型** | Groq | `openai/gpt-oss-120b` | **第 3 順位**：`qwen/qwen3.8-27b` 遇 `429`／`503`（如 OTPM 上限）時自動切換 | [ai_features.go](file:///d:/Users/Talim/NCCU-Pro/backend/ai_features.go#L836-L839) |

**完整降級鏈**：
```text
gemini-3.5-flash-lite → qwen/qwen3.8-27b → openai/gpt-oss-120b → 離線 Hybrid RAG / 圖譜模式
```
- 若在 `.env.local` 設定 `GROQ_MODEL=openai/gpt-oss-120b`，Groq 內部備援順序會自動對調為 `openai/gpt-oss-120b` → `qwen/qwen3.8-27b`。
- **Groq 選擇考量**：Groq 無原生 Embedding API，故向量化仍維持使用 Gemini；實測兩款 Groq 模型在 JSON mode 下皆無混入 `<think>` 思考標籤且繁中品質良好。

---

## 三、開發時遇到的問題與解決方法

以下依類別整理本次開發與實測過程中實際遇到的 **15 個問題**與對應解法：

### A. 模型、API 與額度限流

#### 1. `gemini-embedding-001` 批次嵌入觸發 `429 RESOURCE_EXHAUSTED`
- **現象**：執行 `build_index.py` 嵌入第 4 批時失敗，回傳 Gemini 免費層 `embed_content_free_tier_requests` 上限為 **100 次／分鐘**。
- **解決方法**：
  - 調整每批 32 筆，每滿 96 筆（3 批 ≤ 100）主動 `time.sleep(62)`，並加上最多 3 次的 429 指數等待重試。
  - 後續再加入**既有 embedding 快取重用**（比對 `chunk_text`），未變動學程不再重複打 API（例如修正重複 ID 後重建索引時，132 筆直接重用，僅嵌入 2 筆，數秒完成）。

#### 2. `gemini-2.5-flash` 對新帳號回傳 `404 NOT_FOUND`
- **現象**：實機 Smoke Test 時，`/api/curriculum-map` 與 `/api/smart-search` 皆靜默降級回離線模式。直接探測 API 後回傳 `This model models/gemini-2.5-flash is no longer available to new users. Please update your code to use models/gemini-3.5-flash-lite`。
- **解決方法**：
  - 將 `defaultGeminiModel` 改為 `gemini-3.5-flash-lite`（並保留 `GEMINI_MODEL` 環境變數可覆寫）。
  - 在 Gemini 與 Groq 失敗降級處加上明確的 `fmt.Printf` 錯誤日誌，避免靜默吞錯難以排查。

#### 3. Gemini 3.x Function Calling 回傳 `400` 缺少 `thought_signature`
- **現象**：`/api/smart-search` 進入多輪工具呼叫時回傳 `Function call is missing a thought_signature in functionCall parts`。
- **解決方法**：
  - 在 Go 的 `geminiPart` struct 新增 `Thought bool` 與 `ThoughtSignature string`（`json:"thoughtSignature,omitempty"`），將模型回傳的 `functionCall` 原樣回傳至下一輪對話。
  - 整理草稿文字 `draftAnswer` 時過濾 `p.Thought == true` 的內部思考片段。

#### 4. Groq 帳號可用清單沒有 `llama-3.3-70b-versatile`
- **現象**：初期規劃以 `llama-3.3-70b-versatile` 作為 Groq 預設備援，但查詢使用者帳號 `/openai/v1/models` 後發現清單僅包含 `qwen/qwen3.8-27b`、`openai/gpt-oss-120b` 等模型。
- **解決方法**：將 `defaultGroqModel` 改為繁體中文表現突出且額度友善的 `qwen/qwen3.8-27b`，並實測驗證其 JSON mode 輸出格式乾淨。

#### 5. Gemini `503 UNAVAILABLE` 尖峰 + Groq `qwen/qwen3.8-27b` OTPM 1,000 上限 `429`
- **現象**：實測時同時遇到 Gemini 暫時性高負載 `503`，以及緊接著呼叫 Groq `qwen/qwen3.8-27b` 時觸發每分鐘輸出 Token 上限（`OTPM: Limit 1000, Used 701, Requested 349. Please try again in 3s`），導致連續兩次請求容易掉回離線模式。
- **解決方法**：
  - 確認並非每日額度耗盡（探測確認 Gemini `HTTP 200`、Groq 兩款模型皆剩 97～99 / 100 次請求與近 8,000 tokens）。
  - 在 `callGroqJSON` 實作**雙模型自動切換（Model Cascade）**：首選模型遇 `429` 或 `503` 時，自動改打另一組獨立額度池（`qwen/qwen3.8-27b` ↔ `openai/gpt-oss-120b`），並在每次重試前確實關閉 HTTP body 避免連線洩漏。

#### 6. Python `urllib` 探測 Groq 被 Cloudflare `403 error code: 1010` 擋下
- **現象**：用 Python `urllib` 檢查 Groq 限流標頭時回傳 `403 / error code: 1010`（Go 的 `http.Client` 則正常）。
- **解決方法**：於健康檢查腳本補上自訂 `User-Agent` 標頭後即可正常取得 `x-ratelimit-*` 標頭。

---

### B. 資料品質、RAG 檢索與幻覺控制

#### 7. `museum` 與 `translation_cross_cultural` 在學分學程與微學程間 ID 碰撞（134 → 132）
- **現象**：`build_index.py` 載入後只剩 132 筆唯一學程。排查發現 `museum` 與 `translation_cross_cultural` 同時存在於 `credit_programs.json` 與 `micro_programs.json`；且 `backend/main.go` 使用 Go `map` 遍歷載檔，會造成**正式環境隨機互相覆蓋**的既有 Bug。
- **解決方法**：
  - 保留學分學程原 ID，將微學程鍵名比照既有 `_credit` 慣例加上 `_micro` 後綴：`museum_micro`、`translation_cross_cultural_micro`。
  - 同步更新 `tools/ingest/snapshots.json` 並重建 `ai_index.json`，恢復完整的 **134 個獨立 ID**（`museum` ↔ `museum_micro` 相似度 `0.8988`／共用 21 門；`translation_cross_cultural` ↔ `translation_cross_cultural_micro` 相似度 `0.9841`／共用 163 門）。
  - 通過 `tools/ingest/cli.py validate` 驗證。

#### 8. 預設探索節點 ID 錯字（`"digital_humanities"`）
- **現象**：未上傳修課紀錄且未填課外資料時，預設第一圈只出現 3 個學程而非預期的 4 個。
- **解決方法**：確認真實 ID 後，將 `ai_features.go` 中的 `"digital_humanities"` 修正為 `"digital_humanities_technique_application"`。

#### 9. 智慧搜尋「我想要超過35學分要求的學程」查不到結果
- **現象**：資料庫實際上有 3 個學程超過 35 學分（`CIMA` 66、`數理財務` 51、`精算統計` 38），但 Groq 備援誠實回覆候選學程中沒有任何符合者（最高僅 26 學分）。
- **原因**：傳統 Vector + BM25 檢索不擅長數值比較，預檢索 `top-8` 時這 3 筆根本沒被撈進候選池；且原本只有 `max_min_credits` 沒有下限篩選與降冪排序。
- **解決方法**：
  - 新增確定性條件解析 `parseQueryConstraints()`，於 RAG 預檢索前自動抽取學分上下限（`超過/大於/高於/>/以上/至少`、`低於/少於/未滿/</以下/不超過`）、學程類型、不限學院、無平均成績門檻與排序方向。
  - 在 `SearchOptions` 與 Gemini `search_programs` Tool Schema 擴充 `min_min_credits`、`exclude_restricted`、`exclude_avg_score` 與 `sort_by: "credits_desc"`，並把偵測出的篩選條件顯示在 Tool Trace。
  - 新增單元測試 `TestParseQueryConstraintsAndHighCredits` 直接對真實 `ai_index.json` 驗證回傳 `CIMA (66)` → `mathematical_finance (51)` → `actuarial_statistics (38)`。

#### 10. AI 針對「如何線上申請這些學程？」編造不存在的 iNCCU 操作步驟
- **現象**：點擊延伸提問后，AI 憑一般印象編出 iNCCU 選單路徑與申請步驟，且回覆混雜未渲染的 `###`、`---`、`[文字](網址)` Markdown 語法。
- **原因**：資料庫並未收錄行政申請流程、表單或截止日期，但原提示詞未明確限制回答邊界；且前端原本只解析 `**粗體**`。
- **解決方法**：
  - 同步收緊 Gemini 與 Groq 的 System / Synthesis Prompt，**嚴禁編造資料庫未收錄的申請流程、iNCCU 選單名稱或截止日期**；遇此類提問須誠實說明未收錄並引導至官網或設置單位／教務處。
  - 限制 `followUpSuggestions` 僅產生本系統資料庫答得出來的問題。
  - 在 `SmartSearchView.vue` 實作安全 token 渲染（不使用 `v-html`），正確顯示標題、條列、粗體、分隔線與可點擊超連結。

#### 11. 已上傳修課紀錄時，填寫「學習目標」課程地圖不會變化
- **現象**：使用者無論怎麼修改「學習目標或興趣領域」，產出的課程地圖節點完全不變。
- **原因**：後端原邏輯寫成 `if len(anchors) == 0 && goal != ""`，只要上傳了修課紀錄，前一段就先填滿了 2 個起點，導致 `goal` 完全沒有參與節點挑選。
- **解決方法**：
  - 重構 `curriculumMapHandler` 為**以「你」為中心**的雙軌配額機制：同時接收 `interest_tags`、`extra_profile`、`goal` 與 `student_json`，即使已上傳修課紀錄，也會在第一圈保留名額給課外潛能／目標契合的學程（並對第二圈相鄰排序加入目標權重）。
  - 實測輸入「在外面寫小說投稿」，即使修課學分為 0，第一圈仍能精準推薦 **`應用中文學分學程`** 與 **`文青創意英文微學程`**。
  - 另依需求移除「含必修科目要求」提醒（自 `build_index.py` 與 `ai_index.json` 內 63 筆學程清除，保留向量與彈性分數）。

#### 12. 課程地圖圓圈層級與下方 Phase 1 / Phase 2 文字描述不符
- **現象**：地圖上 `人力資源管理學程（碩士班）` 與 `常民、社會與文化資產微學程` 位在內圈（`tier: 1`），但下方 AI 生成的 Phase 卡片卻把它們放進 **Phase 2**。
- **原因**：直接信任 LLM 回傳的 `roadmapSteps.programIDs`，模型自行重新分組了階段。
- **解決方法**：
  - 新增確定性校正函式 `syncRoadmapStepsWithTiers()`，強制 `Phase 1` 固定等於所有 `tier == 1` 節點、`Phase 2` 固定等於所有 `tier == 2` 節點並重新加總學分，僅保留 LLM 撰寫的標題、建議與課程。
  - 強化提示詞並將前後端用語統一為 **「初步選擇」** 與 **「後續延伸」**。

---

### C. 前端快取、互動與 SVG 視覺排版

#### 13. Service Worker 舊快取攔截開發模組，導致未上傳時介面沒更新
- **現象**：修改前端後，未上傳修課紀錄的課程地圖介面未隨之更新；且在該頁上傳／清除檔案時地圖不會自動重繪。
- **原因**：`frontend/service-worker.js` 原先的 `Stale-While-Revalidate` 策略無差別快取所有 `fetch`（包含 `/src/` Vite 模組與 `/api/` 甚至 `POST`）；且 `CurriculumMapView.vue` 缺少對 `props.studentFile` 的 `watch`。
- **解決方法**：
  - 在 `service-worker.js` 排除非 `GET`、`/api/`、`/@`、`/src/` 與 `/node_modules/`，並將快取升版為 `program-checker-swr-v2` 自動清除舊快取。
  - 補上 `watch(() => props.studentFile, () => fetchCurriculumMap())`，並讓範例膠囊點擊後直接觸發重繪。

#### 14. 放射狀樹狀圖退化成水平直線並重疊；改成半圓後又調整為自由距離彈力圖
- **演進與問題**：
  1. 初期 BFS 扇形遞迴遇上「單線長鏈狀子樹」時，每層都取扇形正中央，導致全部節點黏在 `0°`／`180°` 水平直線上；且彈出式 Modal 會遮擋圖表。
  2. 改為向上半圓展開＋**圖旁右側欄**顯示細節後，又發現使用者偏好**移除固定圓弧、以顏色區分階段、以距離表達相似度**。
  3. 切換成自由力導向模擬後，發生 **`商情預測與財務分析微學程`（藍）被 3 條彈簧合力拉到綠色節點與「你」之間**。
- **解決方法**：
  - 改採零依賴確定性彈力＋斥力模擬（~240 次迭代），彈簧理想長度與相似度成反比（越像越近）。
  - 加入**柔性徑向距離帶**：`初步選擇`（綠）固定維持在距「你」`175–255 px`、`後續延伸`（藍）維持在 `340–475 px`，既非死板圓弧，也從數學上保證藍色不會跑到綠色前面。
  - 統一所有連線顏色為中性色 `#78716c`，節點細節固定顯示於右側欄。

#### 15. 線段數值標籤被圓圈遮住、相互疊合，且開側欄後整張圖縮太小
- **現象**：
  1. 標籤畫在節點之前（SVG Z-order 問題），被圓圈與學程名稱蓋住。
  2. 內圈標籤往外延伸撞到外圈節點與線段字。
  3. 寫死 `viewBox="0 0 1120 620"` 造成左右留白過大，打開右側欄後整張圖縮到一半以下，字體與 `%` 膠囊全部黏在一起看不清楚；且關掉側欄時線段字跟著消失。
- **解決方法**：
  - 將線段標籤移到 SVG **最上層**，改用精簡 `%` 膠囊（`44×21px`），完整關係文字與共用課名於右側欄顯示，並新增「顯示連線數值」按鈕支援全寬檢視。
  - 加入 **60 次迭代的 2D 標籤防重疊物理模擬**（閃避其他膠囊與所有節點圓圈，移位超過 `16px` 時補上極淡引導虛線）。
  - **自動裁切 SVG `viewBox`** 貼合實際節點邊界＋必要邊距，同時提高斥力至 `26000`、最小節點間距 `a.r + b.r + 112`，使整張圖放大約 2 倍且清晰不擁擠。

---

## 四、變更檔案清單

| 狀態 | 檔案 | 說明 |
| :--- | :--- | :--- |
| 新增 | [tools/ai_index/build_index.py](file:///d:/Users/Talim/NCCU-Pro/tools/ai_index/build_index.py) | 離線向量索引、彈性評分與相似度圖譜建置腳本（含快取重用與 429 節流） |
| 新增 | [backend/data/ai_index.json](file:///d:/Users/Talim/NCCU-Pro/backend/data/ai_index.json) | 134 筆學程之預計算 768 維向量、關聯圖譜與規則彈性資料（~1.55 MB） |
| 新增 | [backend/ai_features.go](file:///d:/Users/Talim/NCCU-Pro/backend/ai_features.go) | Hybrid RAG、條件解析、Gemini Function Calling、Groq 雙模型備援、課程地圖與智慧搜尋 API |
| 新增 | [backend/ai_features_test.go](file:///d:/Users/Talim/NCCU-Pro/backend/ai_features_test.go) | BM25、彈性篩選、數值條件、目標變化、Phase-Tier 同步與離線降級單元測試 |
| 新增 | [frontend/src/components/CurriculumMapView.vue](file:///d:/Users/Talim/NCCU-Pro/frontend/src/components/CurriculumMapView.vue) | 以「你」為中心的個人化力導向課程地圖與引導式課外潛能補充介面 |
| 新增 | [frontend/src/components/SmartSearchView.vue](file:///d:/Users/Talim/NCCU-Pro/frontend/src/components/SmartSearchView.vue) | AI 智慧學程搜尋介面、安全 Markdown 渲染、Tool Trace 與課外潛能選填欄 |
| 修改 | [backend/main.go](file:///d:/Users/Talim/NCCU-Pro/backend/main.go) | 啟動時載入 `ai_index.json`（選用，不阻斷既有服務）並註冊 3 個 AI API 路由 |
| 修改 | [backend/data/micro_programs.json](file:///d:/Users/Talim/NCCU-Pro/backend/data/micro_programs.json) | 拆分重複 ID 為 `museum_micro` 與 `translation_cross_cultural_micro` |
| 修改 | [tools/ingest/snapshots.json](file:///d:/Users/Talim/NCCU-Pro/tools/ingest/snapshots.json) | 同步更新上述兩筆微學程的快照鍵名 |
| 修改 | [frontend/src/App.vue](file:///d:/Users/Talim/NCCU-Pro/frontend/src/App.vue) | 新增 `課程地圖 (Beta)` 與 `智慧搜尋 (Beta)` 頁籤 |
| 修改 | [frontend/service-worker.js](file:///d:/Users/Talim/NCCU-Pro/frontend/service-worker.js) | 排除非 `GET`／`/api/`／Vite 開發模組快取並升版至 `swr-v2` |

---

## 五、驗證紀錄

- **資料驗證**：`python tools/ingest/cli.py validate` → 通過（134 筆學程皆符合規範與 NFKC 標準）。
- **後端單元測試**：`cd backend && go test -v -count=1 ./...` → **24 / 24 全部通過**（含原有規則引擎測試與新增的 AI 功能測試：`TestTokenizeForBM25`、`TestHybridSearchFlexibilityFilterAndSort`、`TestAIHandlersLocalFallback`、`TestParseQueryConstraintsAndHighCredits`、`TestCurriculumMapChangesWithGoal`、`TestSyncRoadmapStepsWithTiers`）。
- **前端生產建置**：`cd frontend && npm run build` → 成功（最新建置耗時 `492ms`）。
- **實機端對端驗證**：
  - `/api/ai/status`：確認 `indexLoaded: true`、`programCount: 134`、`hasEmbeddings: true`、`llmEnabled: true`、`groqEnabled: true`。
  - **Gemini 主路徑**：`/api/smart-search` 實測回傳 `mode=hybrid+llm` 與完整 `toolCalls`；「如何線上申請」問題成功誠實拒絕編造流程；「寫小說投稿」成功於零學分狀況下推薦 `應用中文學分學程`。
  - **Groq 備援路徑**：刻意注入無效 Gemini Key 後，實測 `qwen/qwen3.8-27b`（`3.26s`）與 `openai/gpt-oss-120b`（`1.60s`）皆成功回傳 `mode=hybrid+groq` 且 JSON 乾淨無異常。
  - **數值條件檢索**：實測「我想要超過35學分要求的學程」精準回傳 `CIMA (66)`、`mathematical_finance (51)`、`actuarial_statistics (38)`。

---

## 六、環境設定與後續建議

### 環境變數（本地 `.env.local` 與 Render 環境設定）
```env
GEMINI_API_KEY=你的_Gemini_金鑰
GROQ_API_KEY=gsk_你的_Groq_金鑰   # 選填，自動啟用雙模型備援
# 選填模型覆寫
GEMINI_MODEL=gemini-3.5-flash-lite
GROQ_MODEL=qwen/qwen3.8-27b
```
（`.env.local` 已被 `.gitignore` 排除，不會被提交。）

### 後續可選優化方向
1. **納入官方申請辦法知識庫**：將政大教務處與各學院的學程申請流程／時程整理成文件併入 RAG，即可讓智慧搜尋正確回答行政流程問題。
2. **將「課外潛能」與「智慧推薦」串接**：未來可考慮將使用者填寫的興趣標籤與課外經歷同步保存於瀏覽器 `localStorage`（不落地於伺服器），切換頁籤時免重複輸入。
3. **單獨拆出重複 ID 修正 PR**：`micro_programs.json` 與 `snapshots.json` 的 `museum_micro`／`translation_cross_cultural_micro` 修正解決了 `main` 分支既有的隨機覆蓋問題，很適合先行合併回 `main`。
4. **注意**：若欲正式對外上線，請再次確認 Gemini / Groq 該層級（免費或付費）之資料使用條款，並在介面持續保留去識別化隱私揭露。
