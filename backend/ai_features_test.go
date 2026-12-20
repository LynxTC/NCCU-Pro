package main

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

func setupTestAIIndex(t *testing.T) {
	t.Helper()
	mustLoadTestData(t)
	idx := &AIIndex{
		SchemaVersion:  1,
		EmbeddingModel: "",
		EmbeddingDim:   0,
		ProgramCount:   3,
		Programs: []AIProgramEntry{
			{
				ID:          "test_ai_micro",
				Name:        "人工智慧基礎微學程",
				Type:        "micro",
				Colleges:    []string{"資訊學院"},
				MinCredits:  9,
				Description: "自由選修人工智慧與資料分析課程達 9 學分",
				BM25Text:    "人工智慧基礎微學程 資訊學院 自由選修 寬鬆 機器學習 資料分析 Python",
				Flexibility: FlexibilityMetrics{
					FlexibilityScore: 90,
					FlexibilityLabel: "寬鬆",
					CoursePoolSize:   30,
					PositiveNotes:    []string{"僅需 9 學分", "不限院別"},
					StrictNotes:      []string{},
				},
				Courses: []string{"機器學習", "資料分析", "計算機程式"},
				Neighbors: []ProgramNeighbor{
					{
						ProgramID:     "test_ai_credit",
						ProgramName:   "人工智慧應用學分學程",
						Type:          "credit",
						Colleges:      []string{"資訊學院"},
						HybridSim:     0.85,
						SharedCount:   2,
						SharedCourses: []string{"機器學習", "資料分析"},
						RelationHint:  "共同核心",
					},
					{
						ProgramID:     "test_biz_analytics",
						ProgramName:   "商業數據分析學程",
						Type:          "credit",
						Colleges:      []string{"商學院"},
						HybridSim:     0.72,
						SharedCount:   1,
						SharedCourses: []string{"資料分析"},
						RelationHint:  "觸類旁通",
					},
				},
			},
			{
				ID:          "test_ai_credit",
				Name:        "人工智慧應用學分學程",
				Type:        "credit",
				Colleges:    []string{"資訊學院"},
				MinCredits:  18,
				Description: "須修畢必修與進階人工智慧課程",
				BM25Text:    "人工智慧應用學分學程 資訊學院 深度學習 機器學習 資料分析 統計學",
				Flexibility: FlexibilityMetrics{
					FlexibilityScore:  54,
					FlexibilityLabel:  "較嚴格",
					CoursePoolSize:    18,
					HasStrictRequired: true,
					PositiveNotes:     []string{"不限院別"},
					StrictNotes:       []string{"含必修科目要求"},
				},
				Courses: []string{"機器學習", "資料分析", "深度學習", "統計學"},
				Neighbors: []ProgramNeighbor{
					{
						ProgramID:     "test_ai_micro",
						ProgramName:   "人工智慧基礎微學程",
						Type:          "micro",
						Colleges:      []string{"資訊學院"},
						HybridSim:     0.85,
						SharedCount:   2,
						SharedCourses: []string{"機器學習", "資料分析"},
						RelationHint:  "共同核心",
					},
				},
			},
			{
				ID:          "test_biz_analytics",
				Name:        "商業數據分析學程",
				Type:        "credit",
				Colleges:    []string{"商學院"},
				MinCredits:  15,
				Description: "結合商管與資料分析",
				BM25Text:    "商業數據分析學程 商學院 行銷管理 財務管理 資料分析",
				Flexibility: FlexibilityMetrics{
					FlexibilityScore: 76,
					FlexibilityLabel: "適中",
					CoursePoolSize:   25,
					PositiveNotes:    []string{"選課選擇多元"},
					StrictNotes:      []string{},
				},
				Courses: []string{"資料分析", "行銷管理", "財務管理"},
				Neighbors: []ProgramNeighbor{
					{
						ProgramID:     "test_ai_micro",
						ProgramName:   "人工智慧基礎微學程",
						Type:          "micro",
						Colleges:      []string{"資訊學院"},
						HybridSim:     0.72,
						SharedCount:   1,
						SharedCourses: []string{"資料分析"},
						RelationHint:  "觸類旁通",
					},
				},
			},
		},
	}
	aiIndex = idx
	aiProgramsByID = map[string]*AIProgramEntry{}
	for i := range idx.Programs {
		aiProgramsByID[idx.Programs[i].ID] = &idx.Programs[i]
	}
	buildBM25Index(idx.Programs)
}

func TestTokenizeForBM25(t *testing.T) {
	toks := tokenizeForBM25("人工智慧AI分析")
	found := map[string]bool{}
	for _, tok := range toks {
		found[tok] = true
	}
	for _, want := range []string{"人", "人工", "智慧", "ai", "分析"} {
		if !found[want] {
			t.Fatalf("expected token %q in %v", want, toks)
		}
	}
}

func TestHybridSearchFlexibilityFilterAndSort(t *testing.T) {
	setupTestAIIndex(t)
	results, usedVec := hybridSearchPrograms(context.Background(), SearchOptions{
		Query:        "人工智慧 認列比較寬鬆",
		OnlyFlexible: true,
		SortBy:       "flexibility",
		TopK:         5,
		UseVector:    false,
	}, nil)
	if usedVec {
		t.Fatalf("expected usedVec=false when UseVector=false")
	}
	if len(results) == 0 {
		t.Fatalf("expected non-empty flexible results")
	}
	if results[0].Entry.ID != "test_ai_micro" {
		t.Fatalf("expected test_ai_micro ranked first, got %s", results[0].Entry.ID)
	}
	for _, r := range results {
		if r.Entry.Flexibility.FlexibilityScore < 72 {
			t.Fatalf("expected flexibility >= 72 with OnlyFlexible=true, got %d for %s", r.Entry.Flexibility.FlexibilityScore, r.Entry.ID)
		}
	}
}

func TestAIHandlersLocalFallback(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GROQ_API_KEY", "")
	setupTestAIIndex(t)

	// 1. /api/ai/status
	req := httptest.NewRequest(http.MethodGet, "/api/ai/status", nil)
	rec := httptest.NewRecorder()
	aiStatusHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status HTTP %d", rec.Code)
	}
	var status AIStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	if !status.IndexLoaded || status.ProgramCount != 3 || status.LLMEnabled || status.GroqEnabled {
		t.Fatalf("unexpected status: %+v", status)
	}

	// 2. /api/curriculum-map (user-centered with extracurricular potential)
	var mapBody bytes.Buffer
	mw := multipart.NewWriter(&mapBody)
	_ = mw.WriteField("interest_tags", "寫作與創作")
	_ = mw.WriteField("extra_profile", "平常在外面寫小說投稿")
	_ = mw.Close()
	req = httptest.NewRequest(http.MethodPost, "/api/curriculum-map", &mapBody)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	curriculumMapHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("curriculum-map HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var mapResp CurriculumMapResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &mapResp); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}
	if mapResp.Mode != "graph-local" || len(mapResp.Nodes) < 2 || len(mapResp.RoadmapSteps) == 0 {
		t.Fatalf("unexpected map response: mode=%s nodes=%d steps=%d", mapResp.Mode, len(mapResp.Nodes), len(mapResp.RoadmapSteps))
	}
	if mapResp.Nodes[0].Tier != 1 || mapResp.Nodes[0].SourceType != "potential" {
		t.Fatalf("expected user-centered tier-1 potential node, got %+v", mapResp.Nodes[0])
	}

	// 4. /api/smart-search (missing query -> 400)
	var emptyBody bytes.Buffer
	ew := multipart.NewWriter(&emptyBody)
	_ = ew.Close()
	req = httptest.NewRequest(http.MethodPost, "/api/smart-search", &emptyBody)
	req.Header.Set("Content-Type", ew.FormDataContentType())
	rec = httptest.NewRecorder()
	smartSearchHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty query, got %d", rec.Code)
	}

	// 5. /api/smart-search (valid query -> local hybrid fallback)
	var searchBody bytes.Buffer
	sw := multipart.NewWriter(&searchBody)
	_ = sw.WriteField("query", "有哪些認列寬鬆的微學程")
	_ = sw.Close()
	req = httptest.NewRequest(http.MethodPost, "/api/smart-search", &searchBody)
	req.Header.Set("Content-Type", sw.FormDataContentType())
	rec = httptest.NewRecorder()
	smartSearchHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("smart-search HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var sResp SmartSearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &sResp); err != nil {
		t.Fatalf("unmarshal search: %v", err)
	}
	if sResp.SearchMode != "hybrid-local" || len(sResp.MatchedPrograms) == 0 || len(sResp.ToolCalls) == 0 {
		t.Fatalf("unexpected search response: %+v", sResp)
	}
}

func TestParseQueryConstraintsAndHighCredits(t *testing.T) {
	opts := parseQueryConstraints("我想要超過35學分要求的學程")
	if opts.MinMinCredits < 35.0 || opts.SortBy != "credits_desc" {
		t.Fatalf("unexpected parsed opts: %+v", opts)
	}

	opts2 := parseQueryConstraints("有哪些不限學院、沒有平均成績要求且9學分以下的微學程？")
	if opts2.ProgramType != "micro" || !opts2.ExcludeRestricted || !opts2.ExcludeAvgScore || opts2.MaxMinCredits != 9.0 {
		t.Fatalf("unexpected parsed opts2: %+v", opts2)
	}

	mustLoadTestData(t)
	if err := loadAIIndex(); err != nil {
		t.Skipf("ai_index.json not available: %v", err)
	}
	results, _ := hybridSearchPrograms(context.Background(), SearchOptions{
		Query:         opts.Query,
		MinMinCredits: opts.MinMinCredits,
		SortBy:        opts.SortBy,
		TopK:          opts.TopK,
		UseVector:     false,
	}, nil)
	if len(results) != 3 {
		t.Fatalf("expected 3 programs > 35 credits (CIMA 66, mathematical_finance 51, actuarial_statistics 38), got %d", len(results))
	}
	if results[0].Entry.ID != "CIMA" || results[1].Entry.ID != "mathematical_finance" || results[2].Entry.ID != "actuarial_statistics" {
		t.Fatalf("unexpected ordering: %s, %s, %s", results[0].Entry.ID, results[1].Entry.ID, results[2].Entry.ID)
	}
}

func TestCurriculumMapChangesWithGoal(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GROQ_API_KEY", "")
	setupTestAIIndex(t)

	runMap := func(goal string) CurriculumMapResponse {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		_ = w.WriteField("goal", goal)
		_ = w.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/curriculum-map", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		rec := httptest.NewRecorder()
		curriculumMapHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("curriculum-map HTTP %d: %s", rec.Code, rec.Body.String())
		}
		var out CurriculumMapResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return out
	}

	m1 := runMap("人工智慧")
	m2 := runMap("商業數據分析 行銷管理")
	if len(m1.Nodes) == 0 || len(m2.Nodes) == 0 {
		t.Fatalf("expected non-empty maps")
	}
	if m1.Nodes[0].ProgramID == m2.Nodes[0].ProgramID {
		t.Fatalf("expected different anchor nodes for different goals, both got %s", m1.Nodes[0].ProgramID)
	}
}

func TestSyncRoadmapStepsWithTiers(t *testing.T) {
	nodes := []CurriculumMapNode{
		{ProgramID: "p1", Tier: 1, MinCredits: 15, SuggestedCourses: []string{"課A"}},
		{ProgramID: "p2", Tier: 1, MinCredits: 9, SuggestedCourses: []string{"課B"}},
		{ProgramID: "p3", Tier: 2, MinCredits: 12, SuggestedCourses: []string{"課C"}},
	}
	base := buildDefaultRoadmap(nodes)
	// Simulate LLM swapping p2 from tier 1 into phase 2
	llm := []RoadmapStep{
		{Phase: 1, Title: "第一圈主軸", ProgramIDs: []string{"p1"}, EstimatedCredits: 15, Advice: "先修基礎"},
		{Phase: 2, Title: "第二圈延伸", ProgramIDs: []string{"p2", "p3"}, EstimatedCredits: 21, Advice: "再向外延伸"},
	}
	synced := syncRoadmapStepsWithTiers(base, llm, nodes)
	if len(synced) != 2 {
		t.Fatalf("expected 2 phases, got %d", len(synced))
	}
	if len(synced[0].ProgramIDs) != 2 || synced[0].EstimatedCredits != 24 || synced[0].Title != "第一圈主軸" {
		t.Fatalf("phase 1 mismatch: %+v", synced[0])
	}
	if len(synced[1].ProgramIDs) != 1 || synced[1].ProgramIDs[0] != "p3" || synced[1].EstimatedCredits != 12 {
		t.Fatalf("phase 2 mismatch: %+v", synced[1])
	}
}
