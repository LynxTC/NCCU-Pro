package main

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
)

func setupTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	mustLoadTestData(t)

	r := mux.NewRouter()
	r.HandleFunc("/healthcheck", healthCheckHandler).Methods("GET")
	r.HandleFunc("/api/programs", getPrograms).Methods("GET")
	r.HandleFunc("/api/check", checkProgramsHandler).Methods("POST", "OPTIONS")
	r.HandleFunc("/api/recommend", recommendProgramsHandler).Methods("POST", "OPTIONS")

	return httptest.NewServer(commonMiddleware(r))
}

func buildMultipartStudentRequest(t *testing.T, url string, studentJSON string, programIDs string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("student_json", "student.json")
	if err != nil {
		t.Fatalf("CreateFormFile 失敗: %v", err)
	}
	if _, err := io.WriteString(part, studentJSON); err != nil {
		t.Fatalf("寫入 student_json 失敗: %v", err)
	}

	if programIDs != "" {
		if err := writer.WriteField("program_ids", programIDs); err != nil {
			t.Fatalf("寫入 program_ids 失敗: %v", err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("關閉 multipart writer 失敗: %v", err)
	}

	req, err := http.NewRequest(http.MethodPost, url, &body)
	if err != nil {
		t.Fatalf("建立 HTTP Request 失敗: %v", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func TestAPIHealthcheckAndCORS(t *testing.T) {
	srv := setupTestServer(t)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/healthcheck")
	if err != nil {
		t.Fatalf("GET /healthcheck 失敗: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("預期 200 OK，實際 %d", resp.StatusCode)
	}
	raw, _ := io.ReadAll(resp.Body)
	if string(raw) != "OK" {
		t.Fatalf("預期 body 'OK'，實際 %q", string(raw))
	}

	optReq, err := http.NewRequest(http.MethodOptions, srv.URL+"/api/check", nil)
	if err != nil {
		t.Fatalf("建立 OPTIONS 請求失敗: %v", err)
	}
	optResp, err := http.DefaultClient.Do(optReq)
	if err != nil {
		t.Fatalf("OPTIONS /api/check 失敗: %v", err)
	}
	defer optResp.Body.Close()

	if optResp.StatusCode != http.StatusOK {
		t.Fatalf("OPTIONS 預期 200 OK，實際 %d", optResp.StatusCode)
	}
	if got := optResp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("預期 CORS header '*', 實際 %q", got)
	}
}

func TestAPIGetPrograms(t *testing.T) {
	srv := setupTestServer(t)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/programs")
	if err != nil {
		t.Fatalf("GET /api/programs 失敗: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("預期 200 OK，實際 %d", resp.StatusCode)
	}

	var payload map[string]map[string]Program
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("解碼 /api/programs 回應失敗: %v", err)
	}

	if _, exists := payload["跨院"]; exists {
		t.Errorf("跨院分類應已被展開並移除")
	}
	if _, ok := payload["商學院"]["fintech"]; !ok {
		t.Errorf("商學院應包含 fintech 學程")
	}
	if _, ok := payload["商學院"]["patent"]; !ok {
		t.Errorf("跨院學程 patent 應已展開至商學院")
	}
	if _, ok := payload["法學院"]["patent"]; !ok {
		t.Errorf("跨院學程 patent 應已展開至法學院")
	}
	if _, ok := payload["理學院"]["patent"]; !ok {
		t.Errorf("跨院學程 patent 應已展開至理學院")
	}

	taicaProg, ok := payload["TAICA"]["taica_ai_exploration"]
	if !ok {
		t.Fatalf("TAICA 應包含 taica_ai_exploration")
	}
	if len(taicaProg.Requirements) == 0 || len(taicaProg.Requirements[0].Courses) == 0 {
		t.Errorf("TAICA 學程應已注入 category_ref 對應課程清單")
	}
}

func TestAPICheckProgramsAndBadRequest(t *testing.T) {
	srv := setupTestServer(t)
	defer srv.Close()

	studentJSON := `[
		{
			"課業學習": {
				"aboutMe": { "registerMajor": "資訊管理學系" },
				"gradeRecordList": [
					{
						"AcademicYear": "113",
						"gradeRecords": [
							{ "courseName": "計算機概論", "credit": "3", "score": "85", "academicYear": "113", "semester": "1" },
							{ "courseName": "　計算機程式設計　", "credit": "3", "score": "88", "academicYear": "113", "semester": "2" },
							{ "courseName": "用Python學財務計量", "credit": "3", "score": "90", "academicYear": "113", "semester": "1" },
							{ "courseName": "經濟學", "credit": "3", "score": "84", "academicYear": "113", "semester": "1" },
							{ "courseName": "經濟學", "credit": "3", "score": "82", "academicYear": "113", "semester": "2" },
							{ "courseName": "初級會計學（一）", "credit": "3", "score": "86", "academicYear": "113", "semester": "1" },
							{ "courseName": "財務管理", "credit": "3", "score": "85", "academicYear": "113", "semester": "1" },
							{ "courseName": "投資學", "credit": "3", "score": "成績未到或無成績", "academicYear": "113", "semester": "2" }
						]
					}
				]
			}
		}
	]`

	// Missing program_ids -> 400
	badReq := buildMultipartStudentRequest(t, srv.URL+"/api/check", studentJSON, "")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("POST /api/check (bad) 失敗: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("缺少 program_ids 時預期 400，實際 %d", badResp.StatusCode)
	}

	// Valid request for fintech, CIMA, CFA
	req := buildMultipartStudentRequest(t, srv.URL+"/api/check", studentJSON, "fintech,CIMA,CFA")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /api/check 失敗: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /api/check 預期 200，實際 %d: %s", resp.StatusCode, string(raw))
	}

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("讀取 /api/check 回應失敗: %v", err)
	}
	for _, nullField := range []string{`"passedCourses":null`, `"missingCourses":null`, `"categoryResults":null`, `"inProgressCourses":null`} {
		if strings.Contains(string(rawBody), nullField) {
			t.Errorf("/api/check 回應不應包含 %s", nullField)
		}
	}

	var results []CheckResult
	if err := json.Unmarshal(rawBody, &results); err != nil {
		t.Fatalf("解碼 CheckResult 失敗: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("預期回傳 3 筆檢核結果，實際 %d", len(results))
	}

	// fintech: 計算機概論 + 計算機程式設計互斥僅採計 1 門 (3 學分) + 用Python學財務計量 (3 學分) + 財務管理 (3 學分) = 9.0
	fintechRes := results[0]
	if fintechRes.ProgramID != "fintech" || fintechRes.Type != "credit" {
		t.Errorf("fintech 預期 ProgramID='fintech' Type='credit'，實際 ProgramID=%q Type=%q", fintechRes.ProgramID, fintechRes.Type)
	}
	if fintechRes.TotalPassedCredits != "9.0" {
		t.Errorf("fintech 預期 TotalPassedCredits=9.0，實際 %s", fintechRes.TotalPassedCredits)
	}

	// CIMA: 經濟學(6) + 初級會計學（一）(3) = 9.0
	cimaRes := results[1]
	if cimaRes.TotalPassedCredits != "9.0" {
		t.Errorf("CIMA 預期 TotalPassedCredits=9.0，實際 %s", cimaRes.TotalPassedCredits)
	}

	// CFA: allow_in_progress_courses 包含 投資學, 且 財務管理 avgScore = 85 >= 80
	cfaRes := results[2]
	if !cfaRes.AvgScoreRequired || !cfaRes.AvgScoreMet {
		t.Errorf("CFA 應觸發平均成績檢核且達標: required=%v met=%v avg=%s", cfaRes.AvgScoreRequired, cfaRes.AvgScoreMet, cfaRes.AvgScore)
	}
	if cfaRes.ProgramName != "CFA核心學程" {
		t.Errorf("預期 CFA 學程名稱為 CFA核心學程，實際 %s", cfaRes.ProgramName)
	}
}

func TestAPIRecommendPrograms(t *testing.T) {
	srv := setupTestServer(t)
	defer srv.Close()

	studentJSON := `[
		{
			"課業學習": {
				"aboutMe": { "registerMajor": "資訊管理學系" },
				"gradeRecordList": [
					{
						"AcademicYear": "113",
						"gradeRecords": [
							{ "courseName": "初級會計學", "credit": "3", "score": "85", "academicYear": "113", "semester": "1" },
							{ "courseName": "中級會計學", "credit": "3", "score": "84", "academicYear": "113", "semester": "2" },
							{ "courseName": "成本會計", "credit": "3", "score": "82", "academicYear": "113", "semester": "1" },
							{ "courseName": "管理會計", "credit": "3", "score": "88", "academicYear": "113", "semester": "2" },
							{ "courseName": "財務報表分析", "credit": "3", "score": "86", "academicYear": "113", "semester": "1" },
							{ "courseName": "經濟學", "credit": "3", "score": "80", "academicYear": "113", "semester": "1" },
							{ "courseName": "經濟學", "credit": "3", "score": "81", "academicYear": "113", "semester": "2" },
							{ "courseName": "計算機概論", "credit": "3", "score": "90", "academicYear": "113", "semester": "1" },
							{ "courseName": "資料庫管理", "credit": "3", "score": "91", "academicYear": "113", "semester": "2" }
						]
					}
				]
			}
		}
	]`

	req := buildMultipartStudentRequest(t, srv.URL+"/api/recommend", studentJSON, "")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /api/recommend 失敗: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /api/recommend 預期 200，實際 %d: %s", resp.StatusCode, string(raw))
	}

	var recs []Recommendation
	if err := json.NewDecoder(resp.Body).Decode(&recs); err != nil {
		t.Fatalf("解碼 Recommendation 失敗: %v", err)
	}
	if len(recs) == 0 {
		t.Fatalf("預期至少回傳 1 筆推薦結果")
	}

	// Verify sorting and rank bounds
	for i, rec := range recs {
		if rec.Rank < 1 || rec.Rank > 5 {
			t.Errorf("推薦 #%d rank 應介於 1..5，實際 %d", i, rec.Rank)
		}
		if rec.CompletionRate < 0.3 {
			t.Errorf("推薦 %s 完成度應 >= 0.3，實際 %v", rec.ProgramID, rec.CompletionRate)
		}
		if i > 0 {
			prev := recs[i-1]
			if rec.RemainingCredits+0.01 < prev.RemainingCredits {
				t.Errorf("推薦排序錯誤: #%d (%v) < #%d (%v)", i, rec.RemainingCredits, i-1, prev.RemainingCredits)
			}
			if math.Abs(rec.RemainingCredits-prev.RemainingCredits) <= 0.01 && rec.CompletionRate > prev.CompletionRate+0.0001 {
				t.Errorf("同剩餘學分時完成度應遞減")
			}
		}
	}
}

func TestAPIEmptyArraysNotNull(t *testing.T) {
	srv := setupTestServer(t)
	defer srv.Close()

	// 學生僅修一門無關課程：check 與 recommend 皆不應回傳 null 陣列
	studentJSON := `[
		{
			"課業學習": {
				"aboutMe": { "registerMajor": "資訊管理學系" },
				"gradeRecordList": [
					{
						"AcademicYear": "113",
						"gradeRecords": [
							{ "courseName": "體育", "credit": "0", "score": "通過", "academicYear": "113", "semester": "1" }
						]
					}
				]
			}
		}
	]`

	checkReq := buildMultipartStudentRequest(t, srv.URL+"/api/check", studentJSON, "PPESA")
	checkResp, err := http.DefaultClient.Do(checkReq)
	if err != nil {
		t.Fatalf("POST /api/check 失敗: %v", err)
	}
	defer checkResp.Body.Close()
	checkRaw, _ := io.ReadAll(checkResp.Body)
	if checkResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/check 預期 200，實際 %d: %s", checkResp.StatusCode, string(checkRaw))
	}
	for _, nullField := range []string{`"passedCourses":null`, `"missingCourses":null`, `"categoryResults":null`, `"inProgressCourses":null`} {
		if strings.Contains(string(checkRaw), nullField) {
			t.Errorf("無修課紀錄時 /api/check 不應回傳 %s", nullField)
		}
	}

	recReq := buildMultipartStudentRequest(t, srv.URL+"/api/recommend", studentJSON, "")
	recResp, err := http.DefaultClient.Do(recReq)
	if err != nil {
		t.Fatalf("POST /api/recommend 失敗: %v", err)
	}
	defer recResp.Body.Close()
	recRaw, _ := io.ReadAll(recResp.Body)
	if recResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/recommend 預期 200，實際 %d: %s", recResp.StatusCode, string(recRaw))
	}
	if strings.TrimSpace(string(recRaw)) != "[]" {
		t.Errorf("無推薦學程時 /api/recommend 應回傳 [] 而非 null，實際: %s", strings.TrimSpace(string(recRaw)))
	}
}
