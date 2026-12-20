package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// --- AI Index & Graph Data Structures ---

type FlexibilityMetrics struct {
	FlexibilityScore      int      `json:"flexibility_score"`
	FlexibilityLabel      string   `json:"flexibility_label"`
	CoursePoolSize        int      `json:"course_pool_size"`
	PoolToCreditRatio     float64  `json:"pool_to_credit_ratio"`
	CategoryCount         int      `json:"category_count"`
	HasStrictRequired     bool     `json:"has_strict_required"`
	HasMajorRestriction   bool     `json:"has_major_restriction"`
	MajorRestrictionText  string   `json:"major_restriction_text"`
	HasMinAvgScore        bool     `json:"has_min_avg_score"`
	MinAvgScore           float64  `json:"min_avg_score"`
	MaxPerInstructor      int      `json:"max_per_instructor"`
	HasGECap              bool     `json:"has_ge_cap"`
	HasMutuallyExclusive  bool     `json:"has_mutually_exclusive"`
	HasCourseRules        bool     `json:"has_course_rules"`
	HasCrossCategoryRules bool     `json:"has_cross_category_rules"`
	HasConditionalCourses bool     `json:"has_conditional_courses"`
	HasFullYearPair       bool     `json:"has_full_year_pair"`
	PositiveNotes         []string `json:"positive_notes"`
	StrictNotes           []string `json:"strict_notes"`
}

type ProgramNeighbor struct {
	ProgramID      string   `json:"program_id"`
	ProgramName    string   `json:"program_name"`
	Type           string   `json:"type"`
	Colleges       []string `json:"colleges"`
	HybridSim      float64  `json:"hybrid_sim"`
	CosineSim      float64  `json:"cosine_sim"`
	JaccardSim     float64  `json:"jaccard_sim"`
	ContainmentSim float64  `json:"containment_sim"`
	SharedCount    int      `json:"shared_count"`
	SharedCourses  []string `json:"shared_courses"`
	RelationHint   string   `json:"relation_hint"`
}

type AIProgramEntry struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Type        string             `json:"type"`
	Colleges    []string           `json:"colleges"`
	MinCredits  float64            `json:"min_credits"`
	URL         string             `json:"url"`
	Description string             `json:"description"`
	ChunkText   string             `json:"chunk_text"`
	BM25Text    string             `json:"bm25_text"`
	Flexibility FlexibilityMetrics `json:"flexibility"`
	Courses     []string           `json:"courses"`
	Neighbors   []ProgramNeighbor  `json:"neighbors"`
	Embedding   []float64          `json:"embedding,omitempty"`
}

type AIIndex struct {
	SchemaVersion  int              `json:"schema_version"`
	EmbeddingModel string           `json:"embedding_model"`
	EmbeddingDim   int              `json:"embedding_dim"`
	ProgramCount   int              `json:"program_count"`
	Programs       []AIProgramEntry `json:"programs"`
}

// --- API Response Types ---

type AIStatusResponse struct {
	IndexLoaded    bool   `json:"indexLoaded"`
	ProgramCount   int    `json:"programCount"`
	HasEmbeddings  bool   `json:"hasEmbeddings"`
	EmbeddingModel string `json:"embeddingModel"`
	LLMEnabled     bool   `json:"llmEnabled"`
	LLMModel       string `json:"llmModel"`
	GroqEnabled    bool   `json:"groqEnabled"`
	GroqModel      string `json:"groqModel"`
}

type CurriculumMapNode struct {
	ProgramID        string   `json:"programID"`
	ProgramName      string   `json:"programName"`
	Type             string   `json:"type"`
	Colleges         []string `json:"colleges"`
	URL              string   `json:"url"`
	Role             string   `json:"role"`                 // "deepen" | "cross"
	SourceType       string   `json:"sourceType,omitempty"` // "transcript" | "potential" | "both" | "explore"
	Tier             int      `json:"tier"`                 // 1 (direct from user), 2 (outer extension)
	MinCredits       float64  `json:"minCredits"`
	PassedCredits    float64  `json:"passedCredits"`
	RemainingCredits float64  `json:"remainingCredits"`
	CompletionRate   float64  `json:"completionRate"`
	IsCompleted      bool     `json:"isCompleted"`
	IsRestricted     bool     `json:"isRestricted"`
	FlexibilityScore int      `json:"flexibilityScore"`
	FlexibilityLabel string   `json:"flexibilityLabel"`
	Reason           string   `json:"reason"`
	SuggestedCourses []string `json:"suggestedCourses"`
}

type CurriculumMapEdge struct {
	Source        string   `json:"source"`
	Target        string   `json:"target"`
	Relation      string   `json:"relation"` // "深耕" | "觸類旁通" | "共同核心"
	Similarity    float64  `json:"similarity"`
	SharedCount   int      `json:"sharedCount"`
	SharedCourses []string `json:"sharedCourses"`
	Rationale     string   `json:"rationale"`
}

type RoadmapStep struct {
	Phase            int      `json:"phase"`
	Title            string   `json:"title"`
	ProgramIDs       []string `json:"programIDs"`
	EstimatedCredits float64  `json:"estimatedCredits"`
	Courses          []string `json:"courses"`
	Advice           string   `json:"advice"`
}

type CurriculumMapResponse struct {
	Mode         string              `json:"mode"` // "hybrid+llm" | "graph-local"
	HasStudent   bool                `json:"hasStudent"`
	Summary      string              `json:"summary"`
	Nodes        []CurriculumMapNode `json:"nodes"`
	Edges        []CurriculumMapEdge `json:"edges"`
	RoadmapSteps []RoadmapStep       `json:"roadmapSteps"`
}

type SmartSearchMatchedProgram struct {
	ProgramID        string   `json:"programID"`
	ProgramName      string   `json:"programName"`
	Type             string   `json:"type"`
	Colleges         []string `json:"colleges"`
	URL              string   `json:"url"`
	MinCredits       float64  `json:"minCredits"`
	FlexibilityScore int      `json:"flexibilityScore"`
	FlexibilityLabel string   `json:"flexibilityLabel"`
	FlexibilityNotes []string `json:"flexibilityNotes"`
	StrictNotes      []string `json:"strictNotes"`
	Score            float64  `json:"score"`
	HasStudentData   bool     `json:"hasStudentData"`
	CompletionRate   float64  `json:"completionRate"`
	PassedCredits    float64  `json:"passedCredits"`
	RemainingCredits float64  `json:"remainingCredits"`
	IsCompleted      bool     `json:"isCompleted"`
	IsRestricted     bool     `json:"isRestricted"`
	MatchedCourses   []string `json:"matchedCourses"`
	WhyMatch         string   `json:"whyMatch"`
}

type ToolCallTrace struct {
	Name    string `json:"name"`
	Args    string `json:"args"`
	Summary string `json:"summary"`
}

type SmartSearchResponse struct {
	Query               string                      `json:"query"`
	SearchMode          string                      `json:"searchMode"` // "hybrid+llm" | "hybrid-local"
	HasStudent          bool                        `json:"hasStudent"`
	Answer              string                      `json:"answer"`
	MatchedPrograms     []SmartSearchMatchedProgram `json:"matchedPrograms"`
	ToolCalls           []ToolCallTrace             `json:"toolCalls"`
	FollowUpSuggestions []string                    `json:"followUpSuggestions"`
}

// --- Global AI State ---

var (
	aiIndex        *AIIndex
	aiProgramsByID map[string]*AIProgramEntry
	bm25DocTF      map[string]map[string]int
	bm25DocLen     map[string]int
	bm25AvgDocLen  float64
	bm25IDF        map[string]float64
	aiHTTPClient   = &http.Client{Timeout: 45 * time.Second}
)

const (
	defaultGeminiModel = "gemini-3.5-flash-lite"
	defaultGroqModel   = "qwen/qwen3.8-27b"
	groqChatEndpoint   = "https://api.groq.com/openai/v1/chat/completions"
)

// loadEnvLocalIfMissing loads key=value pairs from ../.env.local or .env.local if not already set in env.
func loadEnvLocalIfMissing() {
	candidates := []string{".env.local", filepath.Join("..", ".env.local")}
	for _, path := range candidates {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.SplitN(line, "=", 2)
			if len(parts) != 2 {
				continue
			}
			k := strings.TrimSpace(parts[0])
			v := strings.Trim(strings.TrimSpace(parts[1]), `"'`)
			if k != "" && os.Getenv(k) == "" {
				_ = os.Setenv(k, v)
			}
		}
		_ = f.Close()
		break
	}
}

func getGeminiAPIKey() string {
	return strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
}

func getGeminiModel() string {
	if m := strings.TrimSpace(os.Getenv("GEMINI_MODEL")); m != "" {
		return m
	}
	return defaultGeminiModel
}

func getGroqAPIKey() string {
	return strings.TrimSpace(os.Getenv("GROQ_API_KEY"))
}

func getGroqModel() string {
	if m := strings.TrimSpace(os.Getenv("GROQ_MODEL")); m != "" {
		return m
	}
	return defaultGroqModel
}

func loadAIIndex() error {
	loadEnvLocalIfMissing()

	path := filepath.Join("data", "ai_index.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		// Graceful degradation: AI index is optional
		aiIndex = nil
		aiProgramsByID = map[string]*AIProgramEntry{}
		return err
	}

	var idx AIIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return fmt.Errorf("無法解析 %s: %w", path, err)
	}

	aiIndex = &idx
	aiProgramsByID = make(map[string]*AIProgramEntry, len(idx.Programs))
	for i := range idx.Programs {
		entry := &idx.Programs[i]
		aiProgramsByID[entry.ID] = entry
	}
	buildBM25Index(idx.Programs)
	return nil
}

// --- Tokenization & BM25 ---

func tokenizeForBM25(text string) []string {
	lower := strings.ToLower(text)
	var tokens []string
	var asciiBuf strings.Builder
	var cjkRun []rune

	flushASCII := func() {
		if asciiBuf.Len() > 0 {
			tokens = append(tokens, asciiBuf.String())
			asciiBuf.Reset()
		}
	}
	flushCJK := func() {
		if len(cjkRun) == 0 {
			return
		}
		for _, r := range cjkRun {
			tokens = append(tokens, string(r))
		}
		for i := 0; i < len(cjkRun)-1; i++ {
			tokens = append(tokens, string(cjkRun[i:i+2]))
		}
		cjkRun = cjkRun[:0]
	}

	for _, r := range lower {
		switch {
		case unicode.Is(unicode.Han, r):
			flushASCII()
			cjkRun = append(cjkRun, r)
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			flushCJK()
			asciiBuf.WriteRune(r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return tokens
}

func buildBM25Index(entries []AIProgramEntry) {
	bm25DocTF = make(map[string]map[string]int, len(entries))
	bm25DocLen = make(map[string]int, len(entries))
	docFreq := make(map[string]int)
	totalLen := 0

	for _, e := range entries {
		toks := tokenizeForBM25(e.BM25Text)
		tf := make(map[string]int, len(toks))
		for _, t := range toks {
			tf[t]++
		}
		bm25DocTF[e.ID] = tf
		bm25DocLen[e.ID] = len(toks)
		totalLen += len(toks)
		for t := range tf {
			docFreq[t]++
		}
	}
	if len(entries) > 0 {
		bm25AvgDocLen = float64(totalLen) / float64(len(entries))
	}
	bm25IDF = make(map[string]float64, len(docFreq))
	n := float64(len(entries))
	for t, df := range docFreq {
		bm25IDF[t] = math.Log((n-float64(df)+0.5)/(float64(df)+0.5) + 1.0)
	}
}

func computeBM25Score(programID string, queryTokens []string) float64 {
	tf := bm25DocTF[programID]
	if tf == nil {
		return 0
	}
	dl := float64(bm25DocLen[programID])
	const k1 = 1.5
	const b = 0.75
	score := 0.0
	for _, tok := range queryTokens {
		f := float64(tf[tok])
		if f == 0 {
			continue
		}
		idf := bm25IDF[tok]
		denom := f + k1*(1.0-b+b*(dl/math.Max(bm25AvgDocLen, 1.0)))
		score += idf * (f * (k1 + 1.0)) / denom
	}
	return score
}

func cosineSimilarity(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

func queryMentionsFlexibility(q string) bool {
	keywords := []string{"寬鬆", "不嚴格", "沒有那麼嚴格", "彈性", "好過", "容易", "簡單", "門檻低", "輕鬆", "CP值", "cp值", "好修", "限制少"}
	for _, kw := range keywords {
		if strings.Contains(q, kw) {
			return true
		}
	}
	return false
}

// --- Hybrid Retrieval Engine ---

type SearchOptions struct {
	Query             string
	ProgramType       string // "", "credit", "micro", "specialty"
	College           string
	MinMinCredits     float64
	MaxMinCredits     float64
	OnlyFlexible      bool
	ExcludeRestricted bool
	ExcludeAvgScore   bool
	SortBy            string // "relevance", "flexibility", "credits", "credits_desc"
	TopK              int
	UseVector         bool
}

var (
	reCreditsGTPrefix = regexp.MustCompile(`(?:超過|大於|高於|>)\s*(\d+(?:\.\d+)?)\s*學分?`)
	reCreditsGEPrefix = regexp.MustCompile(`(?:至少|不低於|不少於|>=|≥)\s*(\d+(?:\.\d+)?)\s*學分?`)
	reCreditsGESuffix = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*學分\s*(?:以上|起)`)
	reCreditsLTPrefix = regexp.MustCompile(`(?:低於|少於|未滿|<)\s*(\d+(?:\.\d+)?)\s*學分?`)
	reCreditsLEPrefix = regexp.MustCompile(`(?:不超過|至多|最多|<=|≤)\s*(\d+(?:\.\d+)?)\s*學分?`)
	reCreditsLESuffix = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*學分\s*(?:以下|以內|內)`)
)

// parseQueryConstraints extracts deterministic numeric and rule-based filters from natural-language queries
// so RAG retrieval never misses exact constraints like "超過35學分" or "不限學院".
func parseQueryConstraints(query string) SearchOptions {
	opts := SearchOptions{
		Query:     query,
		TopK:      8,
		UseVector: true,
	}
	q := strings.ReplaceAll(strings.ToLower(query), "　", " ")

	// Lower bound on min_credits
	if m := reCreditsGTPrefix.FindStringSubmatch(q); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			opts.MinMinCredits = v + 0.01
		}
	} else if m := reCreditsGEPrefix.FindStringSubmatch(q); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			opts.MinMinCredits = v
		}
	} else if m := reCreditsGESuffix.FindStringSubmatch(q); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			opts.MinMinCredits = v
		}
	}

	// Upper bound on min_credits
	if m := reCreditsLTPrefix.FindStringSubmatch(q); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			opts.MaxMinCredits = math.Max(0.01, v-0.01)
		}
	} else if m := reCreditsLEPrefix.FindStringSubmatch(q); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			opts.MaxMinCredits = v
		}
	} else if m := reCreditsLESuffix.FindStringSubmatch(q); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			opts.MaxMinCredits = v
		}
	}

	// Program type hints (only when unambiguous)
	hasMicro := strings.Contains(q, "微學程")
	hasCredit := strings.Contains(q, "學分學程")
	hasSpecialty := strings.Contains(q, "專長學程") || strings.Contains(q, "院級專長")
	if hasMicro && !hasCredit && !hasSpecialty {
		opts.ProgramType = "micro"
	} else if hasCredit && !hasMicro && !hasSpecialty {
		opts.ProgramType = "credit"
	} else if hasSpecialty && !hasMicro && !hasCredit {
		opts.ProgramType = "specialty"
	}

	// Rule restriction exclusions
	for _, kw := range []string{"不限學院", "不限科系", "不限院別", "不限身分", "全校都可", "跨院都可"} {
		if strings.Contains(q, kw) {
			opts.ExcludeRestricted = true
			break
		}
	}
	for _, kw := range []string{"沒有平均成績", "無平均成績", "不限成績", "沒有成績門檻", "無成績要求"} {
		if strings.Contains(q, kw) {
			opts.ExcludeAvgScore = true
			break
		}
	}

	// Sort hints
	switch {
	case strings.Contains(q, "學分最多") || strings.Contains(q, "門檻最高") || strings.Contains(q, "最高學分") || (opts.MinMinCredits > 0 && opts.MaxMinCredits == 0):
		opts.SortBy = "credits_desc"
	case strings.Contains(q, "學分最少") || strings.Contains(q, "門檻最低") || strings.Contains(q, "最低學分"):
		opts.SortBy = "credits"
	case queryMentionsFlexibility(q):
		opts.SortBy = "flexibility"
	}

	return opts
}

type RankedProgram struct {
	Entry          *AIProgramEntry
	HybridScore    float64
	BM25Score      float64
	VectorScore    float64
	MatchedCourses []string
}

func findMatchedCourseNames(entry *AIProgramEntry, query string, studentCourses []StudentCourse) []string {
	qLower := strings.ToLower(strings.TrimSpace(query))
	seen := map[string]bool{}
	var out []string

	// Courses matching student's passed courses
	if len(studentCourses) > 0 {
		passedSet := map[string]bool{}
		for _, sc := range studentCourses {
			if sc.IsPassed {
				passedSet[sc.Name] = true
			}
		}
		for _, c := range entry.Courses {
			if passedSet[c] && !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	// Courses matching query terms
	if qLower != "" && len(out) < 8 {
		qToks := tokenizeForBM25(qLower)
		for _, c := range entry.Courses {
			if seen[c] {
				continue
			}
			cLower := strings.ToLower(c)
			if strings.Contains(cLower, qLower) {
				seen[c] = true
				out = append(out, c)
				continue
			}
			for _, t := range qToks {
				if len([]rune(t)) >= 2 && strings.Contains(cLower, t) {
					seen[c] = true
					out = append(out, c)
					break
				}
			}
			if len(out) >= 10 {
				break
			}
		}
	}
	if out == nil {
		out = []string{}
	}
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

func hybridSearchPrograms(ctx context.Context, opts SearchOptions, studentCourses []StudentCourse) ([]RankedProgram, bool) {
	if aiIndex == nil || len(aiIndex.Programs) == 0 {
		return nil, false
	}
	if opts.TopK <= 0 {
		opts.TopK = 10
	}

	var filtered []*AIProgramEntry
	for i := range aiIndex.Programs {
		e := &aiIndex.Programs[i]
		if opts.ProgramType != "" && e.Type != opts.ProgramType {
			continue
		}
		if opts.College != "" {
			match := false
			for _, c := range e.Colleges {
				if strings.Contains(c, opts.College) {
					match = true
					break
				}
			}
			if !match {
				continue
			}
		}
		if opts.MinMinCredits > 0 && e.MinCredits < opts.MinMinCredits {
			continue
		}
		if opts.MaxMinCredits > 0 && e.MinCredits > opts.MaxMinCredits {
			continue
		}
		if opts.ExcludeRestricted && e.Flexibility.HasMajorRestriction {
			continue
		}
		if opts.ExcludeAvgScore && e.Flexibility.HasMinAvgScore {
			continue
		}
		if opts.OnlyFlexible && e.Flexibility.FlexibilityScore < 72 {
			continue
		}
		filtered = append(filtered, e)
	}
	if len(filtered) == 0 {
		return []RankedProgram{}, false
	}

	queryToks := tokenizeForBM25(opts.Query)
	var queryVec []float64
	usedVector := false
	if opts.UseVector && opts.Query != "" && aiIndex.EmbeddingModel != "" && getGeminiAPIKey() != "" {
		if vec, err := embedQuery(ctx, opts.Query); err == nil && len(vec) == aiIndex.EmbeddingDim {
			queryVec = vec
			usedVector = true
		}
	}

	type scored struct {
		entry  *AIProgramEntry
		bm25   float64
		vector float64
		hybrid float64
	}
	items := make([]scored, len(filtered))
	for i, e := range filtered {
		bm := 0.0
		if len(queryToks) > 0 {
			bm = computeBM25Score(e.ID, queryToks)
			if strings.Contains(strings.ToLower(e.Name), strings.ToLower(strings.TrimSpace(opts.Query))) {
				bm += 8.0
			}
		}
		vec := 0.0
		if usedVector {
			vec = cosineSimilarity(queryVec, e.Embedding)
		}
		items[i] = scored{entry: e, bm25: bm, vector: vec}
	}

	// Reciprocal Rank Fusion (RRF) when query is present
	const rrfK = 40.0
	if strings.TrimSpace(opts.Query) != "" {
		bmOrder := make([]int, len(items))
		vecOrder := make([]int, len(items))
		for i := range items {
			bmOrder[i] = i
			vecOrder[i] = i
		}
		sort.Slice(bmOrder, func(i, j int) bool { return items[bmOrder[i]].bm25 > items[bmOrder[j]].bm25 })
		sort.Slice(vecOrder, func(i, j int) bool { return items[vecOrder[i]].vector > items[vecOrder[j]].vector })

		for rank, idx := range bmOrder {
			if items[idx].bm25 > 0 {
				items[idx].hybrid += 1.0 / (rrfK + float64(rank+1))
			}
		}
		if usedVector {
			for rank, idx := range vecOrder {
				items[idx].hybrid += 1.25 / (rrfK + float64(rank+1))
			}
		}
	}

	// Boost flexibility when query signals leniency
	wantsFlexible := queryMentionsFlexibility(opts.Query) || opts.OnlyFlexible || opts.SortBy == "flexibility"
	if wantsFlexible {
		for i := range items {
			flexBoost := (float64(items[i].entry.Flexibility.FlexibilityScore) / 100.0) * 0.035
			items[i].hybrid += flexBoost
		}
	}

	sort.Slice(items, func(i, j int) bool {
		switch opts.SortBy {
		case "flexibility":
			if items[i].entry.Flexibility.FlexibilityScore != items[j].entry.Flexibility.FlexibilityScore {
				return items[i].entry.Flexibility.FlexibilityScore > items[j].entry.Flexibility.FlexibilityScore
			}
		case "credits":
			if math.Abs(items[i].entry.MinCredits-items[j].entry.MinCredits) > 0.01 {
				return items[i].entry.MinCredits < items[j].entry.MinCredits
			}
		case "credits_desc":
			if math.Abs(items[i].entry.MinCredits-items[j].entry.MinCredits) > 0.01 {
				return items[i].entry.MinCredits > items[j].entry.MinCredits
			}
		}
		if math.Abs(items[i].hybrid-items[j].hybrid) > 1e-6 {
			return items[i].hybrid > items[j].hybrid
		}
		return items[i].entry.Flexibility.FlexibilityScore > items[j].entry.Flexibility.FlexibilityScore
	})

	limit := opts.TopK
	if limit > len(items) {
		limit = len(items)
	}
	results := make([]RankedProgram, 0, limit)
	for i := 0; i < limit; i++ {
		it := items[i]
		results = append(results, RankedProgram{
			Entry:          it.entry,
			HybridScore:    math.Round(it.hybrid*10000) / 10000,
			BM25Score:      math.Round(it.bm25*100) / 100,
			VectorScore:    math.Round(it.vector*1000) / 1000,
			MatchedCourses: findMatchedCourseNames(it.entry, opts.Query, studentCourses),
		})
	}
	return results, usedVector
}

// --- Gemini REST Client ---

func embedQuery(ctx context.Context, query string) ([]float64, error) {
	apiKey := getGeminiAPIKey()
	if apiKey == "" || aiIndex == nil || aiIndex.EmbeddingModel == "" {
		return nil, fmt.Errorf("embedding unavailable")
	}
	url := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:embedContent?key=%s", aiIndex.EmbeddingModel, apiKey)
	body := map[string]any{
		"model": "models/" + aiIndex.EmbeddingModel,
		"content": map[string]any{
			"parts": []map[string]string{{"text": query}},
		},
		"taskType":             "RETRIEVAL_QUERY",
		"outputDimensionality": aiIndex.EmbeddingDim,
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := aiHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		errBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("embed HTTP %d: %s", resp.StatusCode, string(errBytes))
	}
	var parsed struct {
		Embedding struct {
			Values []float64 `json:"values"`
		} `json:"embedding"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	return parsed.Embedding.Values, nil
}

type geminiPart struct {
	Text             string              `json:"text,omitempty"`
	Thought          bool                `json:"thought,omitempty"`
	ThoughtSignature string              `json:"thoughtSignature,omitempty"`
	FunctionCall     *geminiFunctionCall `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResp `json:"functionResponse,omitempty"`
}

type geminiFunctionCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

type geminiFunctionResp struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiGenerateRequest struct {
	SystemInstruction *geminiContent   `json:"systemInstruction,omitempty"`
	Contents          []geminiContent  `json:"contents"`
	Tools             []map[string]any `json:"tools,omitempty"`
	GenerationConfig  map[string]any   `json:"generationConfig,omitempty"`
}

type geminiGenerateResponse struct {
	Candidates []struct {
		Content geminiContent `json:"content"`
	} `json:"candidates"`
}

func callGemini(ctx context.Context, reqBody geminiGenerateRequest) (*geminiGenerateResponse, error) {
	apiKey := getGeminiAPIKey()
	if apiKey == "" {
		return nil, fmt.Errorf("GEMINI_API_KEY not configured")
	}
	url := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", getGeminiModel(), apiKey)
	b, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := aiHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		errBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("gemini HTTP %d: %s", resp.StatusCode, string(errBytes))
	}
	var out geminiGenerateResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

func callGroqJSON(ctx context.Context, sysPrompt, userPrompt string, temperature float64) (string, error) {
	apiKey := getGroqAPIKey()
	if apiKey == "" {
		return "", fmt.Errorf("GROQ_API_KEY not configured")
	}

	// Build model cascade so a 429 OTPM spike on one model seamlessly tries the other bucket
	primary := getGroqModel()
	models := []string{primary}
	if primary != "openai/gpt-oss-120b" {
		models = append(models, "openai/gpt-oss-120b")
	} else {
		models = append(models, "qwen/qwen3.8-27b")
	}

	var lastErr error
	for _, model := range models {
		payload := map[string]any{
			"model": model,
			"messages": []map[string]string{
				{"role": "system", "content": sysPrompt},
				{"role": "user", "content": userPrompt},
			},
			"temperature":     temperature,
			"response_format": map[string]string{"type": "json_object"},
		}
		b, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, groqChatEndpoint, bytes.NewReader(b))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+apiKey)
		resp, err := aiHTTPClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			errBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("groq (%s) HTTP %d: %s", model, resp.StatusCode, string(errBytes))
			// On 429 / 503, try next Groq model bucket
			if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
				fmt.Printf("groq model fallback: %s hit HTTP %d, trying next model\n", model, resp.StatusCode)
				continue
			}
			return "", lastErr
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		err = json.NewDecoder(resp.Body).Decode(&parsed)
		_ = resp.Body.Close()
		if err != nil {
			return "", err
		}
		if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
			lastErr = fmt.Errorf("empty groq (%s) response", model)
			continue
		}
		return parsed.Choices[0].Message.Content, nil
	}
	return "", lastErr
}

// --- Shared Student Progress Helper ---

type studentProgressSnapshot struct {
	ProgramID        string
	Result           CheckResult
	PassedCredits    float64
	MinCredits       float64
	RemainingCredits float64
	CompletionRate   float64
	IsRestricted     bool
	MissingSample    []string
}

func computeAllStudentProgress(courses []StudentCourse, major string) map[string]studentProgressSnapshot {
	out := make(map[string]studentProgressSnapshot, len(programs))
	for id, prog := range programs {
		res := checkProgramCompletion(id, courses, major)
		restricted, _ := isMajorRestricted(prog, major)
		passed, _ := strconv.ParseFloat(res.TotalPassedCredits, 64)
		minC, _ := strconv.ParseFloat(res.MinRequiredCredits, 64)
		rem := minC - passed
		if rem < 0 {
			rem = 0
		}
		rate := 0.0
		if minC > 0 {
			rate = math.Min(1.0, passed/minC)
		}
		var missing []string
		seen := map[string]bool{}
		for _, cat := range res.CategoryResults {
			if cat.IsMet {
				continue
			}
			for _, m := range cat.MissingCourses {
				if !seen[m] {
					seen[m] = true
					missing = append(missing, m)
					if len(missing) >= 6 {
						break
					}
				}
			}
			if len(missing) >= 6 {
				break
			}
		}
		out[id] = studentProgressSnapshot{
			ProgramID:        id,
			Result:           res,
			PassedCredits:    passed,
			MinCredits:       minC,
			RemainingCredits: rem,
			CompletionRate:   rate,
			IsRestricted:     restricted,
			MissingSample:    missing,
		}
	}
	return out
}

func tryParseOptionalStudent(r *http.Request) ([]StudentCourse, string, bool) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return nil, "", false
	}
	file, _, err := r.FormFile("student_json")
	if err != nil {
		return nil, "", false
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil || len(data) == 0 {
		return nil, "", false
	}
	courses, major, err := loadStudentData(data)
	if err != nil {
		return nil, "", false
	}
	return courses, major, true
}

func anonymizeStudentCourses(courses []StudentCourse) []map[string]any {
	out := make([]map[string]any, 0, len(courses))
	seen := map[string]bool{}
	for _, c := range courses {
		if !c.IsPassed && !c.IsInProgress {
			continue
		}
		key := fmt.Sprintf("%s|%v|%v", c.Name, c.IsPassed, c.IsInProgress)
		if seen[key] {
			continue
		}
		seen[key] = true
		status := "passed"
		if c.IsInProgress {
			status = "in_progress"
		}
		out = append(out, map[string]any{
			"name":     c.Name,
			"credit":   c.Credit,
			"semester": c.Semester,
			"status":   status,
		})
	}
	return out
}

func programTypeLabel(t string) string {
	switch t {
	case "micro":
		return "微學程"
	case "credit":
		return "學分學程"
	case "specialty":
		return "院級專長學程"
	default:
		return t
	}
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// --- Handlers ---

func aiStatusHandler(w http.ResponseWriter, r *http.Request) {
	status := AIStatusResponse{
		IndexLoaded: aiIndex != nil,
		LLMEnabled:  getGeminiAPIKey() != "",
		LLMModel:    getGeminiModel(),
		GroqEnabled: getGroqAPIKey() != "",
		GroqModel:   getGroqModel(),
	}
	if aiIndex != nil {
		status.ProgramCount = aiIndex.ProgramCount
		status.HasEmbeddings = aiIndex.EmbeddingModel != "" && aiIndex.EmbeddingDim > 0
		status.EmbeddingModel = aiIndex.EmbeddingModel
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(status)
}

// --- User-Centered Curriculum Map Endpoint ---

type CurriculumMapMeta struct {
	HasProfile   bool     `json:"hasProfile"`
	InterestTags []string `json:"interestTags"`
	ExtraProfile string   `json:"extraProfile"`
	Goal         string   `json:"goal"`
}

func parseInterestTags(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	seen := map[string]bool{}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func buildCombinedProfileQuery(tags []string, extraProfile, goal string) string {
	var parts []string
	if len(tags) > 0 {
		parts = append(parts, strings.Join(tags, " "))
	}
	if strings.TrimSpace(extraProfile) != "" {
		parts = append(parts, strings.TrimSpace(extraProfile))
	}
	if strings.TrimSpace(goal) != "" {
		parts = append(parts, strings.TrimSpace(goal))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func curriculumMapHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if aiIndex == nil {
		http.Error(w, "AI 索引尚未建立，請先執行 tools/ai_index/build_index.py", http.StatusServiceUnavailable)
		return
	}

	studentCourses, major, hasStudent := tryParseOptionalStudent(r)
	goal := strings.TrimSpace(r.FormValue("goal"))
	extraProfile := strings.TrimSpace(r.FormValue("extra_profile"))
	interestTags := parseInterestTags(r.FormValue("interest_tags"))
	profileQuery := buildCombinedProfileQuery(interestTags, extraProfile, goal)
	hasProfile := profileQuery != ""

	var progress map[string]studentProgressSnapshot
	if hasStudent {
		progress = computeAllStudentProgress(studentCourses, major)
	}

	// Step 1: Score all programs against extracurricular / interest profile (semantic vector + BM25)
	profileScoreMap := map[string]float64{}
	var profileMatches []RankedProgram
	if hasProfile {
		pOpts := parseQueryConstraints(profileQuery)
		pOpts.TopK = 40
		profileMatches, _ = hybridSearchPrograms(r.Context(), pOpts, studentCourses)
		for rank, rp := range profileMatches {
			profileScoreMap[rp.Entry.ID] = 1.0 - float64(rank)/float64(len(profileMatches)+1)
		}
	}

	// Build transcript progress ranking
	type rankedProg struct {
		id   string
		rate float64
		pass float64
	}
	var transcriptRanked []rankedProg
	transcriptSet := map[string]bool{}
	if hasStudent {
		for id, snap := range progress {
			if _, ok := aiProgramsByID[id]; !ok || snap.IsRestricted {
				continue
			}
			if snap.PassedCredits > 0 {
				transcriptRanked = append(transcriptRanked, rankedProg{id: id, rate: snap.CompletionRate, pass: snap.PassedCredits})
			}
		}
		sort.Slice(transcriptRanked, func(i, j int) bool {
			if math.Abs(transcriptRanked[i].rate-transcriptRanked[j].rate) > 0.01 {
				return transcriptRanked[i].rate > transcriptRanked[j].rate
			}
			return transcriptRanked[i].pass > transcriptRanked[j].pass
		})
		for i, item := range transcriptRanked {
			if i >= 6 {
				break
			}
			transcriptSet[item.id] = true
		}
	}

	// Step 2: Pick Tier 1 direct branches radiating straight from "你 (使用者)"
	// Balances extracurricular potential (even with 0 transcript credits!) AND transcript progress.
	seenNode := map[string]bool{}
	nodes := make([]CurriculumMapNode, 0, 10)
	edges := make([]CurriculumMapEdge, 0, 14)
	edgeSeen := map[string]bool{}

	makeNode := func(id, role, sourceType string, tier int, reason string) CurriculumMapNode {
		e := aiProgramsByID[id]
		node := CurriculumMapNode{
			ProgramID:        e.ID,
			ProgramName:      e.Name,
			Type:             e.Type,
			Colleges:         e.Colleges,
			URL:              e.URL,
			Role:             role,
			SourceType:       sourceType,
			Tier:             tier,
			MinCredits:       e.MinCredits,
			FlexibilityScore: e.Flexibility.FlexibilityScore,
			FlexibilityLabel: e.Flexibility.FlexibilityLabel,
			Reason:           reason,
			SuggestedCourses: []string{},
		}
		if hasStudent {
			if snap, ok := progress[id]; ok {
				node.PassedCredits = round1(snap.PassedCredits)
				node.RemainingCredits = round1(snap.RemainingCredits)
				node.CompletionRate = round2(snap.CompletionRate)
				node.IsCompleted = snap.Result.IsCompleted
				node.IsRestricted = snap.IsRestricted
				if len(snap.MissingSample) > 0 {
					node.SuggestedCourses = snap.MissingSample
				}
			}
		}
		if len(node.SuggestedCourses) == 0 && len(e.Courses) > 0 {
			limit := 4
			if len(e.Courses) < limit {
				limit = len(e.Courses)
			}
			node.SuggestedCourses = e.Courses[:limit]
		}
		return node
	}

	var tier1 []string
	tier1Max := 4
	potentialAdded := 0
	potentialQuota := tier1Max
	if hasStudent && len(transcriptRanked) > 0 {
		potentialQuota = 2
	}

	// 2a. Potential / extracurricular matches first (e.g., "在外面寫小說投稿" -> 應用中文學分學程!)
	if hasProfile && len(profileMatches) > 0 {
		for _, rp := range profileMatches {
			if potentialAdded >= potentialQuota || len(tier1) >= tier1Max {
				break
			}
			pid := rp.Entry.ID
			if seenNode[pid] {
				continue
			}
			if hasStudent && progress[pid].IsRestricted {
				continue
			}
			seenNode[pid] = true
			tier1 = append(tier1, pid)
			potentialAdded++

			sourceType := "potential"
			role := "cross"
			reason := fmt.Sprintf("呼應你補充的課外表現／興趣「%s」", profileQuery)
			if len([]rune(reason)) > 55 {
				reason = "高度呼應你補充的課外潛能、作品經驗或學習目標"
			}
			if hasStudent && progress[pid].PassedCredits > 0 {
				sourceType = "both"
				role = "deepen"
				reason = fmt.Sprintf("課外潛能與修課紀錄雙向契合（已修 %.1f/%.1f 學分）", progress[pid].PassedCredits, progress[pid].MinCredits)
			} else if hasStudent {
				reason += "（雖全人紀錄尚無認列學分，仍值得作為潛能主軸探索）"
			}
			nodes = append(nodes, makeNode(pid, role, sourceType, 1, reason))
		}
	}

	// 2b. Fill remaining Tier 1 slots with strongest transcript progress programs
	if hasStudent {
		for _, item := range transcriptRanked {
			if len(tier1) >= tier1Max {
				break
			}
			if seenNode[item.id] {
				continue
			}
			seenNode[item.id] = true
			tier1 = append(tier1, item.id)

			sourceType := "transcript"
			reason := fmt.Sprintf("依修課紀錄已修 %.1f/%.1f 學分，適合作為紮實起點", item.pass, aiProgramsByID[item.id].MinCredits)
			if progress[item.id].Result.IsCompleted {
				reason = fmt.Sprintf("已修畢（%.1f/%.1f 學分），可作為向外延伸的堅實基礎", item.pass, aiProgramsByID[item.id].MinCredits)
			}
			if hasProfile && profileScoreMap[item.id] >= 0.45 {
				sourceType = "both"
				reason = fmt.Sprintf("修課進度（%.1f/%.1f 學分）與你的興趣目標雙向契合", item.pass, aiProgramsByID[item.id].MinCredits)
			}
			nodes = append(nodes, makeNode(item.id, "deepen", sourceType, 1, reason))
		}
	}

	// 2c. If still short (e.g., no student file & short profile), add remaining profile hits or diverse starters
	if len(tier1) < tier1Max && hasProfile {
		for _, rp := range profileMatches {
			if len(tier1) >= tier1Max {
				break
			}
			pid := rp.Entry.ID
			if seenNode[pid] || (hasStudent && progress[pid].IsRestricted) {
				continue
			}
			seenNode[pid] = true
			tier1 = append(tier1, pid)
			nodes = append(nodes, makeNode(pid, "cross", "potential", 1, "高度符合你補充的課外潛能或學習目標"))
		}
	}
	if len(tier1) == 0 {
		for _, candidate := range []string{"taica_ai_exploration", "fintech", "applied_chinese", "digital_humanities_technique_application"} {
			if _, ok := aiProgramsByID[candidate]; !ok || seenNode[candidate] {
				continue
			}
			seenNode[candidate] = true
			tier1 = append(tier1, candidate)
			nodes = append(nodes, makeNode(candidate, "deepen", "explore", 1, "熱門跨領域代表學程，可作為探索起點"))
			if len(tier1) >= 4 {
				break
			}
		}
	}

	// Step 3: Expand Tier 2 outer branches from Tier 1 via similarity graph (biased toward profileQuery)
	rankNeighbors := func(nbrs []ProgramNeighbor) []ProgramNeighbor {
		out := make([]ProgramNeighbor, len(nbrs))
		copy(out, nbrs)
		if hasProfile && len(profileScoreMap) > 0 {
			sort.Slice(out, func(i, j int) bool {
				si := 0.55*out[i].HybridSim + 0.45*profileScoreMap[out[i].ProgramID]
				sj := 0.55*out[j].HybridSim + 0.45*profileScoreMap[out[j].ProgramID]
				return si > sj
			})
		}
		return out
	}

	tier2Count := 0
	for _, t1id := range tier1 {
		t1 := aiProgramsByID[t1id]
		for _, nbr := range rankNeighbors(t1.Neighbors) {
			if seenNode[nbr.ProgramID] {
				continue
			}
			ne, ok := aiProgramsByID[nbr.ProgramID]
			if !ok {
				continue
			}
			if hasStudent && progress[nbr.ProgramID].IsRestricted {
				continue
			}
			seenNode[nbr.ProgramID] = true
			role := "cross"
			if ne.Type == "credit" && nbr.RelationHint != "觸類旁通" {
				role = "deepen"
			}
			sourceType := "explore"
			if hasProfile && profileScoreMap[nbr.ProgramID] >= 0.4 {
				sourceType = "potential"
			} else if hasStudent && transcriptSet[nbr.ProgramID] {
				sourceType = "transcript"
			}
			if hasProfile && profileScoreMap[nbr.ProgramID] >= 0.4 && hasStudent && progress[nbr.ProgramID].PassedCredits > 0 {
				sourceType = "both"
			}
			reason := fmt.Sprintf("從「%s」延伸（相似度 %.0f%%", t1.Name, nbr.HybridSim*100)
			if nbr.SharedCount > 0 {
				reason += fmt.Sprintf("、共用 %d 門", nbr.SharedCount)
			}
			reason += "）"
			if hasStudent && progress[nbr.ProgramID].RemainingCredits > 0 {
				reason += fmt.Sprintf("，尚需 %.1f 學分", progress[nbr.ProgramID].RemainingCredits)
			}
			nodes = append(nodes, makeNode(nbr.ProgramID, role, sourceType, 2, reason))
			shared := nbr.SharedCourses
			if shared == nil {
				shared = []string{}
			}
			edges = append(edges, CurriculumMapEdge{
				Source:        t1id,
				Target:        nbr.ProgramID,
				Relation:      nbr.RelationHint,
				Similarity:    nbr.HybridSim,
				SharedCount:   nbr.SharedCount,
				SharedCourses: shared,
				Rationale:     reason,
			})
			edgeSeen[t1id+"|"+nbr.ProgramID] = true
			tier2Count++
			break
		}
		if tier2Count >= 4 {
			break
		}
	}

	// Add strong cross-edges between selected nodes
	for _, n1 := range nodes {
		e := aiProgramsByID[n1.ProgramID]
		for _, nbr := range e.Neighbors {
			if !seenNode[nbr.ProgramID] || n1.ProgramID == nbr.ProgramID {
				continue
			}
			if edgeSeen[n1.ProgramID+"|"+nbr.ProgramID] || edgeSeen[nbr.ProgramID+"|"+n1.ProgramID] {
				continue
			}
			if nbr.HybridSim >= 0.68 || nbr.SharedCount >= 3 {
				edgeSeen[n1.ProgramID+"|"+nbr.ProgramID] = true
				shared := nbr.SharedCourses
				if shared == nil {
					shared = []string{}
				}
				edges = append(edges, CurriculumMapEdge{
					Source:        n1.ProgramID,
					Target:        nbr.ProgramID,
					Relation:      nbr.RelationHint,
					Similarity:    nbr.HybridSim,
					SharedCount:   nbr.SharedCount,
					SharedCourses: shared,
					Rationale:     fmt.Sprintf("彼此領域相近（共用 %d 門）", nbr.SharedCount),
				})
			}
		}
	}

	// Deterministic roadmap fallback
	roadmap := buildDefaultRoadmap(nodes)
	summary := buildDefaultMapSummary(nodes, hasStudent, profileQuery)
	mode := "graph-local"

	// Step 4: Enrich with Gemini CoT + Structured Outputs, falling back to Groq if configured
	var enriched *llmMapEnrichment
	if getGeminiAPIKey() != "" {
		res, err := enrichCurriculumMapWithLLM(r.Context(), nodes, edges, hasStudent, profileQuery, interestTags, extraProfile, studentCourses)
		if err != nil {
			fmt.Printf("curriculum-map Gemini fallback: %v\n", err)
		} else {
			enriched = res
			mode = "hybrid+llm"
		}
	}
	if enriched == nil && getGroqAPIKey() != "" {
		res, err := enrichCurriculumMapWithGroq(r.Context(), nodes, edges, hasStudent, profileQuery, interestTags, extraProfile, studentCourses)
		if err != nil {
			fmt.Printf("curriculum-map Groq fallback: %v\n", err)
		} else {
			enriched = res
			mode = "hybrid+groq"
		}
	}
	if enriched != nil {
		if enriched.Summary != "" {
			summary = enriched.Summary
		}
		nodeReasonMap := map[string]struct {
			Reason  string
			Courses []string
		}{}
		for _, nr := range enriched.NodeInsights {
			nodeReasonMap[nr.ProgramID] = struct {
				Reason  string
				Courses []string
			}{Reason: nr.Reason, Courses: nr.SuggestedCourses}
		}
		for i := range nodes {
			if ins, ok := nodeReasonMap[nodes[i].ProgramID]; ok {
				if ins.Reason != "" {
					nodes[i].Reason = ins.Reason
				}
				if len(ins.Courses) > 0 {
					nodes[i].SuggestedCourses = ins.Courses
				}
			}
		}
		if len(enriched.RoadmapSteps) > 0 {
			roadmap = syncRoadmapStepsWithTiers(roadmap, enriched.RoadmapSteps, nodes)
		}
		for _, er := range enriched.EdgeRationales {
			for i := range edges {
				if edges[i].Source == er.Source && edges[i].Target == er.Target && er.Rationale != "" {
					edges[i].Rationale = er.Rationale
				}
			}
		}
	}

	_ = json.NewEncoder(w).Encode(CurriculumMapResponse{
		Mode:         mode,
		HasStudent:   hasStudent,
		Summary:      summary,
		Nodes:        nodes,
		Edges:        edges,
		RoadmapSteps: roadmap,
	})
}

func buildDefaultMapSummary(nodes []CurriculumMapNode, hasStudent bool, profileQuery string) string {
	if len(nodes) == 0 {
		return "尚無足夠資料建立課程地圖。"
	}
	potentialCount := 0
	transcriptCount := 0
	bothCount := 0
	crossCount := 0
	for _, n := range nodes {
		if n.Tier == 1 {
			switch n.SourceType {
			case "potential":
				potentialCount++
			case "transcript":
				transcriptCount++
			case "both":
				bothCount++
			}
		}
		if n.Role == "cross" {
			crossCount++
		}
	}
	var basis []string
	if hasStudent {
		basis = append(basis, "你的修課紀錄")
	}
	if profileQuery != "" {
		basis = append(basis, "你補充的課外表現／興趣潛能")
	}
	if len(basis) == 0 {
		basis = append(basis, "代表性跨領域學程")
	}
	detail := ""
	if potentialCount+bothCount > 0 {
		detail = fmt.Sprintf("（含 %d 個由課外潛能發掘的學程、%d 個課內外雙向契合學程）", potentialCount, bothCount)
	} else if transcriptCount > 0 {
		detail = fmt.Sprintf("（含 %d 個依修課進度推薦的學程）", transcriptCount)
	}
	return fmt.Sprintf("以「你」為中心出發，綜合%s，為你往外發散規劃 %d 個學程%s，其中包含 %d 個跨領域觸類旁通節點。", strings.Join(basis, "與"), len(nodes), detail, crossCount)
}

func buildDefaultRoadmap(nodes []CurriculumMapNode) []RoadmapStep {
	phases := []struct {
		phase int
		title string
		tier  int
		desc  string
	}{
		{1, "初步選擇：從「你」出發的主軸學程", 1, "結合校內既有修課基礎與你補充的課外潛能，優先切入最貼近你的學程。"},
		{2, "後續延伸：向外深耕與觸類旁通", 2, "利用初步選擇學程的共用課程與相近屬性，進一步延伸至進階學分學程或跨學院領域。"},
	}
	var steps []RoadmapStep
	for _, p := range phases {
		var pids []string
		var courses []string
		seenC := map[string]bool{}
		totalRem := 0.0
		for _, n := range nodes {
			if n.Tier != p.tier {
				continue
			}
			pids = append(pids, n.ProgramID)
			rem := n.RemainingCredits
			if rem == 0 && n.PassedCredits == 0 {
				rem = n.MinCredits
			}
			totalRem += rem
			for _, c := range n.SuggestedCourses {
				if !seenC[c] && len(courses) < 6 {
					seenC[c] = true
					courses = append(courses, c)
				}
			}
		}
		if len(pids) == 0 {
			continue
		}
		if courses == nil {
			courses = []string{}
		}
		steps = append(steps, RoadmapStep{
			Phase:            p.phase,
			Title:            p.title,
			ProgramIDs:       pids,
			EstimatedCredits: round1(totalRem),
			Courses:          courses,
			Advice:           p.desc,
		})
	}
	return steps
}

// syncRoadmapStepsWithTiers guarantees visual ring (node.Tier) and text roadmap (step.Phase)
// always agree 100%: Phase 1 contains strictly tier==1 nodes, Phase 2 contains strictly tier==2 nodes.
func syncRoadmapStepsWithTiers(baseSteps, llmSteps []RoadmapStep, nodes []CurriculumMapNode) []RoadmapStep {
	llmByPhase := map[int]RoadmapStep{}
	for _, s := range llmSteps {
		llmByPhase[s.Phase] = s
	}
	out := make([]RoadmapStep, 0, len(baseSteps))
	for _, base := range baseSteps {
		merged := base
		if ls, ok := llmByPhase[base.Phase]; ok {
			if strings.TrimSpace(ls.Title) != "" {
				merged.Title = ls.Title
			}
			if strings.TrimSpace(ls.Advice) != "" {
				merged.Advice = ls.Advice
			}
			if len(ls.Courses) > 0 {
				merged.Courses = ls.Courses
			}
		}
		// Always keep deterministic ProgramIDs & EstimatedCredits matched to node.Tier
		out = append(out, merged)
	}
	_ = nodes
	return out
}

type llmMapEnrichment struct {
	Summary      string `json:"summary"`
	NodeInsights []struct {
		ProgramID        string   `json:"programID"`
		Reason           string   `json:"reason"`
		SuggestedCourses []string `json:"suggestedCourses"`
	} `json:"nodeInsights"`
	EdgeRationales []struct {
		Source    string `json:"source"`
		Target    string `json:"target"`
		Rationale string `json:"rationale"`
	} `json:"edgeRationales"`
	RoadmapSteps []RoadmapStep `json:"roadmapSteps"`
}

func enrichCurriculumMapWithLLM(
	ctx context.Context,
	nodes []CurriculumMapNode,
	edges []CurriculumMapEdge,
	hasStudent bool,
	profileQuery string,
	interestTags []string,
	extraProfile string,
	studentCourses []StudentCourse,
) (*llmMapEnrichment, error) {
	nodeCtx := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		nodeCtx = append(nodeCtx, map[string]any{
			"programID":        n.ProgramID,
			"programName":      n.ProgramName,
			"type":             programTypeLabel(n.Type),
			"colleges":         n.Colleges,
			"tier":             n.Tier,
			"role":             n.Role,
			"sourceType":       n.SourceType,
			"minCredits":       n.MinCredits,
			"passedCredits":    n.PassedCredits,
			"remainingCredits": n.RemainingCredits,
			"flexibilityScore": n.FlexibilityScore,
			"suggestedCourses": n.SuggestedCourses,
		})
	}
	edgeCtx := make([]map[string]any, 0, len(edges))
	for _, e := range edges {
		edgeCtx = append(edgeCtx, map[string]any{
			"source":        e.Source,
			"target":        e.Target,
			"relation":      e.Relation,
			"similarity":    e.Similarity,
			"sharedCount":   e.SharedCount,
			"sharedCourses": e.SharedCourses,
		})
	}

	var anonSample []string
	if hasStudent {
		for _, c := range studentCourses {
			if c.IsPassed && len(anonSample) < 25 {
				anonSample = append(anonSample, c.Name)
			}
		}
	}

	promptObj := map[string]any{
		"profileSummary":    profileQuery,
		"interestTags":      interestTags,
		"extraProfile":      extraProfile,
		"hasStudent":        hasStudent,
		"passedCourseNames": anonSample,
		"nodes":             nodeCtx,
		"edges":             edgeCtx,
	}
	promptBytes, _ := json.Marshal(promptObj)

	sysPrompt := `你是政大 NCCU Pro 的課程地圖規劃顧問。這張課程地圖以「你（學生本人）」為唯一中心向外發散。
請以繁體中文進行內部思考，絕不編造資料中沒有的課程、學分數字或行政流程。
特別注意：全人修課紀錄無法反映學生在課外的潛能與作品（例如寫小說投稿、社團、競賽、Side Project）。
分析步驟：
1. 若學生有提供 extraProfile 或 interestTags，請明確肯定這些課外表現，並說明標記為 sourceType="potential" 或 "both" 的學程如何把這些隱性潛能轉化為正式學程認證（即使目前修課學分為 0）。
2. 評估「初步選擇」（tier 1，直接從「你」出發）與「後續延伸」（tier 2，向外深耕或觸類旁通）的關聯與共用課程。
3. 產出 2 個務實的修習階段 roadmapSteps：phase 1（「初步選擇」）的 programIDs 必須「完全等於」所有 tier=1 的節點；phase 2（「後續延伸」）的 programIDs 必須「完全等於」所有 tier=2 的節點，不可任意對調或遺漏；敘述中請統一使用「初步選擇」與「後續延伸」稱呼，避免寫「第一圈／第二圈／Tier 1／Tier 2」。
4. 嚴格遵守輸出 JSON Schema，所有 programID 必須來自輸入節點。`

	schema := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"summary": map[string]any{"type": "STRING"},
			"nodeInsights": map[string]any{
				"type": "ARRAY",
				"items": map[string]any{
					"type": "OBJECT",
					"properties": map[string]any{
						"programID":        map[string]any{"type": "STRING"},
						"reason":           map[string]any{"type": "STRING"},
						"suggestedCourses": map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
					},
					"required": []string{"programID", "reason"},
				},
			},
			"edgeRationales": map[string]any{
				"type": "ARRAY",
				"items": map[string]any{
					"type": "OBJECT",
					"properties": map[string]any{
						"source":    map[string]any{"type": "STRING"},
						"target":    map[string]any{"type": "STRING"},
						"rationale": map[string]any{"type": "STRING"},
					},
					"required": []string{"source", "target", "rationale"},
				},
			},
			"roadmapSteps": map[string]any{
				"type": "ARRAY",
				"items": map[string]any{
					"type": "OBJECT",
					"properties": map[string]any{
						"phase":            map[string]any{"type": "INTEGER"},
						"title":            map[string]any{"type": "STRING"},
						"programIDs":       map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
						"estimatedCredits": map[string]any{"type": "NUMBER"},
						"courses":          map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
						"advice":           map[string]any{"type": "STRING"},
					},
					"required": []string{"phase", "title", "programIDs", "estimatedCredits", "advice"},
				},
			},
		},
		"required": []string{"summary", "nodeInsights", "roadmapSteps"},
	}

	resp, err := callGemini(ctx, geminiGenerateRequest{
		SystemInstruction: &geminiContent{Parts: []geminiPart{{Text: sysPrompt}}},
		Contents:          []geminiContent{{Role: "user", Parts: []geminiPart{{Text: string(promptBytes)}}}},
		GenerationConfig: map[string]any{
			"temperature":      0.3,
			"responseMimeType": "application/json",
			"responseSchema":   schema,
		},
	})
	if err != nil {
		return nil, err
	}
	if len(resp.Candidates) == 0 || len(resp.Candidates[0].Content.Parts) == 0 {
		return nil, fmt.Errorf("empty gemini response")
	}
	var out llmMapEnrichment
	if err := json.Unmarshal([]byte(resp.Candidates[0].Content.Parts[0].Text), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func enrichCurriculumMapWithGroq(
	ctx context.Context,
	nodes []CurriculumMapNode,
	edges []CurriculumMapEdge,
	hasStudent bool,
	profileQuery string,
	interestTags []string,
	extraProfile string,
	studentCourses []StudentCourse,
) (*llmMapEnrichment, error) {
	var anonSample []string
	if hasStudent {
		for _, c := range studentCourses {
			if c.IsPassed && len(anonSample) < 25 {
				anonSample = append(anonSample, c.Name)
			}
		}
	}
	promptBytes, _ := json.Marshal(map[string]any{
		"profileSummary":    profileQuery,
		"interestTags":      interestTags,
		"extraProfile":      extraProfile,
		"hasStudent":        hasStudent,
		"passedCourseNames": anonSample,
		"nodes":             nodes,
		"edges":             edges,
	})
	sysPrompt := `你是政大 NCCU Pro 的課程地圖規劃顧問。這張地圖以「你（學生本人）」為中心向外發散。請以繁體中文根據輸入資料輸出單一 JSON 物件，不要編造資料中沒有的 programID、課程或學分數字。
若學生有提供 extraProfile 或 interestTags（如寫小說投稿、社團、競賽），請明確連結到 sourceType 為 "potential" 或 "both" 的學程推薦理由中。
重要：roadmapSteps 中 phase 1（「初步選擇」）的 programIDs 必須「完全等於」所有 tier=1 節點，phase 2（「後續延伸」）的 programIDs 必須「完全等於」所有 tier=2 節點，不可對調或遺漏；敘述中請統一使用「初步選擇」與「後續延伸」稱呼。
格式必須包含：
{
  "summary": "以「你」為中心的整體路徑說明",
  "nodeInsights": [{"programID": "原輸入ID", "reason": "推薦原因", "suggestedCourses": ["課名"]}],
  "edgeRationales": [{"source": "原ID", "target": "原ID", "rationale": "連結原因"}],
  "roadmapSteps": [{"phase": 1, "title": "階段標題", "programIDs": ["原ID"], "estimatedCredits": 9, "courses": ["課名"], "advice": "建議說明"}]
}`
	raw, err := callGroqJSON(ctx, sysPrompt, string(promptBytes), 0.3)
	if err != nil {
		return nil, err
	}
	var out llmMapEnrichment
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Smart Search Endpoint (Hybrid RAG + Function Calling + Structured Synthesis) ---

func buildSmartSearchTools() []map[string]any {
	return []map[string]any{
		{
			"functionDeclarations": []map[string]any{
				{
					"name":        "search_programs",
					"description": "使用混合檢索（語意向量 + BM25 關鍵字 + 規則過濾）搜尋政大學程資料庫。適用於找特定領域、認列較寬鬆/嚴格、特定學院或學分門檻的學程。",
					"parameters": map[string]any{
						"type": "OBJECT",
						"properties": map[string]any{
							"query":           map[string]any{"type": "STRING", "description": "搜尋領域或關鍵字"},
							"program_type":       map[string]any{"type": "STRING", "description": "學程類型：micro（微學程）、credit（學分學程）、specialty（商學院專長學程），留空則不限"},
							"college":            map[string]any{"type": "STRING", "description": "學院名稱，例如 商學院、資訊學院、文學院"},
							"min_min_credits":    map[string]any{"type": "NUMBER", "description": "學程最低學分要求需大於等於此數值（例如找超過 35 學分時設為 35.01）"},
							"max_min_credits":    map[string]any{"type": "NUMBER", "description": "最高可接受的學分門檻"},
							"exclude_restricted": map[string]any{"type": "BOOLEAN", "description": "若使用者想找不限學院/身分的學程，設為 true"},
							"exclude_avg_score":  map[string]any{"type": "BOOLEAN", "description": "若使用者想找沒有平均成績門檻的學程，設為 true"},
							"only_flexible":      map[string]any{"type": "BOOLEAN", "description": "若使用者想找認列寬鬆、限制少的學程，設為 true"},
							"sort_by":            map[string]any{"type": "STRING", "description": "排序依據：relevance、flexibility、credits（由少到多）或 credits_desc（由多到少）"},
							"top_k":              map[string]any{"type": "INTEGER", "description": "回傳筆數（預設 8）"},
						},
						"required": []string{"query"},
					},
				},
				{
					"name":        "get_program_details",
					"description": "查詢單一學程的完整認列規定、彈性分析與限制條件；若使用者有上傳修課紀錄，會同步回傳精確的 Go 規則引擎檢核結果。",
					"parameters": map[string]any{
						"type": "OBJECT",
						"properties": map[string]any{
							"program_id": map[string]any{"type": "STRING", "description": "學程 ID"},
						},
						"required": []string{"program_id"},
					},
				},
				{
					"name":        "find_similar_programs",
					"description": "查詢學程領域關聯圖譜中，與指定學程最相近或共用課程最多的關聯學程（觸類旁通／深耕）。",
					"parameters": map[string]any{
						"type": "OBJECT",
						"properties": map[string]any{
							"program_id": map[string]any{"type": "STRING", "description": "基準學程 ID"},
						},
						"required": []string{"program_id"},
					},
				},
				{
					"name":        "get_student_progress_summary",
					"description": "讀取使用者已上傳的去識別化修課摘要（已修課程、院別歸屬與完成度最高的前 10 個學程）。",
					"parameters": map[string]any{
						"type":       "OBJECT",
						"properties": map[string]any{},
					},
				},
			},
		},
	}
}

func stringArg(args map[string]any, key string) string {
	if v, ok := args[key]; ok {
		if s, ok := v.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func floatArg(args map[string]any, key string) float64 {
	if v, ok := args[key]; ok {
		switch x := v.(type) {
		case float64:
			return x
		case int:
			return float64(x)
		case string:
			f, _ := strconv.ParseFloat(x, 64)
			return f
		}
	}
	return 0
}

func boolArg(args map[string]any, key string) bool {
	if v, ok := args[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return false
}

func smartSearchHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if aiIndex == nil {
		http.Error(w, "AI 索引尚未建立，請先執行 tools/ai_index/build_index.py", http.StatusServiceUnavailable)
		return
	}

	studentCourses, major, hasStudent := tryParseOptionalStudent(r)
	query := strings.TrimSpace(r.FormValue("query"))
	if query == "" {
		http.Error(w, "請輸入搜尋需求", http.StatusBadRequest)
		return
	}
	extraProfile := strings.TrimSpace(r.FormValue("extra_profile"))
	interestTags := parseInterestTags(r.FormValue("interest_tags"))
	effectiveQuery := buildCombinedProfileQuery(interestTags, extraProfile, query)

	var progress map[string]studentProgressSnapshot
	if hasStudent {
		progress = computeAllStudentProgress(studentCourses, major)
	}

	// Track candidate pool for grounded result cards
	candidateMap := map[string]*SmartSearchMatchedProgram{}
	toMatchedCard := func(e *AIProgramEntry, score float64, matchedCourses []string, why string) SmartSearchMatchedProgram {
		flexNotes := e.Flexibility.PositiveNotes
		if flexNotes == nil {
			flexNotes = []string{}
		}
		strictNotes := e.Flexibility.StrictNotes
		if strictNotes == nil {
			strictNotes = []string{}
		}
		if matchedCourses == nil {
			matchedCourses = []string{}
		}
		card := SmartSearchMatchedProgram{
			ProgramID:        e.ID,
			ProgramName:      e.Name,
			Type:             e.Type,
			Colleges:         e.Colleges,
			URL:              e.URL,
			MinCredits:       e.MinCredits,
			FlexibilityScore: e.Flexibility.FlexibilityScore,
			FlexibilityLabel: e.Flexibility.FlexibilityLabel,
			FlexibilityNotes: flexNotes,
			StrictNotes:      strictNotes,
			Score:            score,
			HasStudentData:   hasStudent,
			MatchedCourses:   matchedCourses,
			WhyMatch:         why,
		}
		if hasStudent {
			if snap, ok := progress[e.ID]; ok {
				card.CompletionRate = round2(snap.CompletionRate)
				card.PassedCredits = round1(snap.PassedCredits)
				card.RemainingCredits = round1(snap.RemainingCredits)
				card.IsCompleted = snap.Result.IsCompleted
				card.IsRestricted = snap.IsRestricted
			}
		}
		return card
	}

	toolTraces := []ToolCallTrace{}

	// Always run baseline Hybrid RAG search with deterministic structured constraint parsing first
	prefetchOpts := parseQueryConstraints(query)
	prefetchOpts.Query = effectiveQuery
	baseResults, usedVec := hybridSearchPrograms(r.Context(), prefetchOpts, studentCourses)
	ragTag := "BM25+規則"
	if usedVec {
		ragTag = "向量語意+BM25+規則"
	}
	traceArgsMap := map[string]any{"query": query, "top_k": prefetchOpts.TopK}
	if prefetchOpts.ProgramType != "" {
		traceArgsMap["program_type"] = prefetchOpts.ProgramType
	}
	if prefetchOpts.MinMinCredits > 0 {
		traceArgsMap["min_min_credits"] = round2(prefetchOpts.MinMinCredits)
	}
	if prefetchOpts.MaxMinCredits > 0 {
		traceArgsMap["max_min_credits"] = round2(prefetchOpts.MaxMinCredits)
	}
	if prefetchOpts.ExcludeRestricted {
		traceArgsMap["exclude_restricted"] = true
	}
	if prefetchOpts.ExcludeAvgScore {
		traceArgsMap["exclude_avg_score"] = true
	}
	if prefetchOpts.SortBy != "" {
		traceArgsMap["sort_by"] = prefetchOpts.SortBy
	}
	traceArgsBytes, _ := json.Marshal(traceArgsMap)
	toolTraces = append(toolTraces, ToolCallTrace{
		Name:    "hybrid_rag_prefetch",
		Args:    string(traceArgsBytes),
		Summary: fmt.Sprintf("預檢索完成（%s），取得 %d 個候選學程", ragTag, len(baseResults)),
	})
	for _, rp := range baseResults {
		card := toMatchedCard(rp.Entry, rp.HybridScore, rp.MatchedCourses, strings.Join(rp.Entry.Flexibility.PositiveNotes, "；"))
		candidateMap[rp.Entry.ID] = &card
	}

	executeTool := func(fc *geminiFunctionCall) (map[string]any, string) {
		switch fc.Name {
		case "search_programs":
			q := stringArg(fc.Args, "query")
			if q == "" {
				q = query
			}
			topK := int(floatArg(fc.Args, "top_k"))
			if topK <= 0 || topK > 12 {
				topK = 8
			}
			results, vecOK := hybridSearchPrograms(r.Context(), SearchOptions{
				Query:             q,
				ProgramType:       stringArg(fc.Args, "program_type"),
				College:           stringArg(fc.Args, "college"),
				MinMinCredits:     floatArg(fc.Args, "min_min_credits"),
				MaxMinCredits:     floatArg(fc.Args, "max_min_credits"),
				ExcludeRestricted: boolArg(fc.Args, "exclude_restricted"),
				ExcludeAvgScore:   boolArg(fc.Args, "exclude_avg_score"),
				OnlyFlexible:      boolArg(fc.Args, "only_flexible"),
				SortBy:            stringArg(fc.Args, "sort_by"),
				TopK:              topK,
				UseVector:         true,
			}, studentCourses)
			out := make([]map[string]any, 0, len(results))
			for _, rp := range results {
				card := toMatchedCard(rp.Entry, rp.HybridScore, rp.MatchedCourses, "")
				candidateMap[rp.Entry.ID] = &card
				item := map[string]any{
					"program_id":        rp.Entry.ID,
					"name":              rp.Entry.Name,
					"type":              programTypeLabel(rp.Entry.Type),
					"colleges":          rp.Entry.Colleges,
					"min_credits":       rp.Entry.MinCredits,
					"flexibility_score": rp.Entry.Flexibility.FlexibilityScore,
					"flexibility_label": rp.Entry.Flexibility.FlexibilityLabel,
					"positive_notes":    rp.Entry.Flexibility.PositiveNotes,
					"strict_notes":      rp.Entry.Flexibility.StrictNotes,
					"matched_courses":   rp.MatchedCourses,
					"description":       rp.Entry.Description,
				}
				if hasStudent {
					if snap, ok := progress[rp.Entry.ID]; ok {
						item["passed_credits"] = round1(snap.PassedCredits)
						item["remaining_credits"] = round1(snap.RemainingCredits)
						item["completion_rate"] = round2(snap.CompletionRate)
						item["is_restricted"] = snap.IsRestricted
					}
				}
				out = append(out, item)
			}
			mode := "BM25"
			if vecOK {
				mode = "Vector+BM25"
			}
			return map[string]any{"results": out, "mode": mode}, fmt.Sprintf("檢索到 %d 個學程（%s）", len(out), mode)

		case "get_program_details":
			pid := stringArg(fc.Args, "program_id")
			e, ok := aiProgramsByID[pid]
			if !ok {
				return map[string]any{"error": "找不到指定學程 ID"}, "找不到該學程"
			}
			card := toMatchedCard(e, 1.0, findMatchedCourseNames(e, query, studentCourses), "")
			candidateMap[e.ID] = &card
			resp := map[string]any{
				"program_id":  e.ID,
				"name":        e.Name,
				"type":        programTypeLabel(e.Type),
				"colleges":    e.Colleges,
				"min_credits": e.MinCredits,
				"description": e.Description,
				"flexibility": e.Flexibility,
				"chunk_text":  e.ChunkText,
			}
			if hasStudent {
				if snap, ok := progress[pid]; ok {
					resp["student_check"] = map[string]any{
						"passed_credits":    round1(snap.PassedCredits),
						"remaining_credits": round1(snap.RemainingCredits),
						"completion_rate":   round2(snap.CompletionRate),
						"is_completed":      snap.Result.IsCompleted,
						"is_restricted":     snap.IsRestricted,
						"restriction_msg":   snap.Result.RestrictionMessage,
						"missing_sample":    snap.MissingSample,
					}
				}
			}
			return resp, fmt.Sprintf("讀取「%s」詳細規則", e.Name)

		case "find_similar_programs":
			pid := stringArg(fc.Args, "program_id")
			e, ok := aiProgramsByID[pid]
			if !ok {
				return map[string]any{"error": "找不到指定學程 ID"}, "找不到該學程"
			}
			limit := 6
			if len(e.Neighbors) < limit {
				limit = len(e.Neighbors)
			}
			return map[string]any{"base_program": e.Name, "neighbors": e.Neighbors[:limit]}, fmt.Sprintf("找到「%s」的 %d 個關聯學程", e.Name, limit)

		case "get_student_progress_summary":
			if !hasStudent {
				return map[string]any{"has_student": false, "message": "使用者尚未上傳修課紀錄"}, "未上傳修課紀錄"
			}
			type ranked struct {
				id   string
				snap studentProgressSnapshot
			}
			var arr []ranked
			for id, snap := range progress {
				if snap.PassedCredits > 0 {
					arr = append(arr, ranked{id: id, snap: snap})
				}
			}
			sort.Slice(arr, func(i, j int) bool {
				if math.Abs(arr[i].snap.CompletionRate-arr[j].snap.CompletionRate) > 0.01 {
					return arr[i].snap.CompletionRate > arr[j].snap.CompletionRate
				}
				return arr[i].snap.PassedCredits > arr[j].snap.PassedCredits
			})
			top := make([]map[string]any, 0, 10)
			for i := 0; i < len(arr) && i < 10; i++ {
				it := arr[i]
				if e, ok := aiProgramsByID[it.id]; ok {
					top = append(top, map[string]any{
						"program_id":        it.id,
						"name":              e.Name,
						"type":              programTypeLabel(e.Type),
						"passed_credits":    round1(it.snap.PassedCredits),
						"remaining_credits": round1(it.snap.RemainingCredits),
						"completion_rate":   round2(it.snap.CompletionRate),
						"is_restricted":     it.snap.IsRestricted,
					})
				}
			}
			passedCount := 0
			for _, c := range studentCourses {
				if c.IsPassed {
					passedCount++
				}
			}
			return map[string]any{
				"has_student":         true,
				"passed_course_count": passedCount,
				"top_progress":        top,
				"anonymized_courses":  anonymizeStudentCourses(studentCourses),
			}, fmt.Sprintf("讀取去識別化修課摘要（已修 %d 門）", passedCount)
		}
		return map[string]any{"error": "unknown tool"}, "未知工具"
	}

	// Live LLM flow: Gemini Function-Calling primary, Groq RAG+JSON fallback
	var synth *smartSearchSynthesis
	searchMode := "hybrid-local"

	if getGeminiAPIKey() != "" {
		res, traces, err := runSmartSearchAgent(r.Context(), query, hasStudent, baseResults, executeTool)
		if err != nil {
			fmt.Printf("smart-search Gemini fallback: %v\n", err)
		} else {
			synth = res
			toolTraces = append(toolTraces, traces...)
			searchMode = "hybrid+llm"
		}
	}
	if synth == nil && getGroqAPIKey() != "" {
		res, err := synthesizeSmartSearchWithGroq(r.Context(), query, hasStudent, baseResults, progress)
		if err != nil {
			fmt.Printf("smart-search Groq fallback: %v\n", err)
		} else {
			synth = res
			toolTraces = append(toolTraces, ToolCallTrace{
				Name:    "groq_fallback_synthesis",
				Args:    fmt.Sprintf(`{"model":%q}`, getGroqModel()),
				Summary: "Gemini 無法使用或未設定，已自動切換 Groq 進行高速整理回覆",
			})
			searchMode = "hybrid+groq"
		}
	}
	if synth != nil {
		cards := make([]SmartSearchMatchedProgram, 0, len(synth.RecommendedPrograms))
		seenOut := map[string]bool{}
		for _, rec := range synth.RecommendedPrograms {
			e, ok := aiProgramsByID[rec.ProgramID]
			if !ok || seenOut[rec.ProgramID] {
				continue
			}
			seenOut[rec.ProgramID] = true
			if existing, ok := candidateMap[rec.ProgramID]; ok {
				existing.WhyMatch = rec.WhyMatch
				cards = append(cards, *existing)
			} else {
				cards = append(cards, toMatchedCard(e, 0.0, findMatchedCourseNames(e, query, studentCourses), rec.WhyMatch))
			}
		}
		if len(cards) == 0 {
			for _, rp := range baseResults {
				cards = append(cards, *candidateMap[rp.Entry.ID])
			}
		}
		followUps := synth.FollowUpSuggestions
		if followUps == nil {
			followUps = []string{}
		}
		_ = json.NewEncoder(w).Encode(SmartSearchResponse{
			Query:               query,
			SearchMode:          searchMode,
			HasStudent:          hasStudent,
			Answer:              synth.Answer,
			MatchedPrograms:     cards,
			ToolCalls:           toolTraces,
			FollowUpSuggestions: followUps,
		})
		return
	}

	// Local fallback mode (Hybrid RAG without LLM)
	cards := make([]SmartSearchMatchedProgram, 0, len(baseResults))
	for _, rp := range baseResults {
		cards = append(cards, *candidateMap[rp.Entry.ID])
	}
	answer := buildLocalSearchAnswer(query, cards, hasStudent)
	_ = json.NewEncoder(w).Encode(SmartSearchResponse{
		Query:           query,
		SearchMode:      "hybrid-local",
		HasStudent:      hasStudent,
		Answer:          answer,
		MatchedPrograms: cards,
		ToolCalls:       toolTraces,
		FollowUpSuggestions: []string{
			"有哪些認列寬鬆、不限科系的微學程？",
			"我想修資料分析與 AI 相關的跨領域學程",
			"哪些學程學分門檻最低、沒有平均成績要求？",
		},
	})
}

type smartSearchSynthesis struct {
	Answer              string `json:"answer"`
	RecommendedPrograms []struct {
		ProgramID string `json:"programID"`
		WhyMatch  string `json:"whyMatch"`
	} `json:"recommendedPrograms"`
	FollowUpSuggestions []string `json:"followUpSuggestions"`
}

func synthesizeSmartSearchWithGroq(
	ctx context.Context,
	query string,
	hasStudent bool,
	baseResults []RankedProgram,
	progress map[string]studentProgressSnapshot,
) (*smartSearchSynthesis, error) {
	items := make([]map[string]any, 0, len(baseResults))
	for _, rp := range baseResults {
		item := map[string]any{
			"programID":         rp.Entry.ID,
			"name":              rp.Entry.Name,
			"type":              programTypeLabel(rp.Entry.Type),
			"colleges":          rp.Entry.Colleges,
			"minCredits":        rp.Entry.MinCredits,
			"flexibilityScore":  rp.Entry.Flexibility.FlexibilityScore,
			"flexibilityLabel":  rp.Entry.Flexibility.FlexibilityLabel,
			"positiveNotes":     rp.Entry.Flexibility.PositiveNotes,
			"strictNotes":       rp.Entry.Flexibility.StrictNotes,
			"matchedCourses":    rp.MatchedCourses,
			"description":       rp.Entry.Description,
		}
		if hasStudent {
			if snap, ok := progress[rp.Entry.ID]; ok {
				item["passedCredits"] = round1(snap.PassedCredits)
				item["remainingCredits"] = round1(snap.RemainingCredits)
				item["completionRate"] = round2(snap.CompletionRate)
				item["isRestricted"] = snap.IsRestricted
			}
		}
		items = append(items, item)
	}
	payloadBytes, _ := json.Marshal(map[string]any{
		"query":      query,
		"hasStudent": hasStudent,
		"candidates": items,
	})
	sysPrompt := `你是「NCCU Pro 智慧學程搜尋助理」。請以繁體中文根據提供的混合檢索候選學程資料，輸出單一 JSON 物件，絕不可捏造不存在的 programID 或數字。
嚴格事實原則（非常重要）：
1. 本資料庫僅收錄「學程名稱、學分門檻、課程清單、認列規則與官方網址」，未收錄校內行政申請流程、iNCCU 選單路徑、截止日期、紙本/線上申請表單等資訊。
2. 若使用者詢問申請方式、流程、時程、系統操作或其他資料庫沒有的資訊，必須明確說明「本系統目前未收錄該項行政流程資訊，無法提供確切步驟」，不可自行臆測或編造系統畫面/選單名稱，並建議前往相關學程官方網址或洽設置單位/教務處確認。
3. followUpSuggestions 的 3 個延伸提問必須是本系統資料庫「答得出來」的問題（如領域篩選、學分門檻、認列規則、課程重疊、修課進度），不要建議詢問申請流程或截止日期。
4. answer 欄位請用簡潔自然段落或「・」條列，不要使用 ###、--- 或 [文字](網址) 等 Markdown 語法。
格式必須包含：
{
  "answer": "重點清楚且嚴格依據資料的繁體中文回答",
  "recommendedPrograms": [{"programID": "原候選ID", "whyMatch": "符合原因"}],
  "followUpSuggestions": ["資料可回答的延伸提問1", "延伸提問2", "延伸提問3"]
}`
	raw, err := callGroqJSON(ctx, sysPrompt, string(payloadBytes), 0.2)
	if err != nil {
		return nil, err
	}
	var out smartSearchSynthesis
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func runSmartSearchAgent(
	ctx context.Context,
	query string,
	hasStudent bool,
	baseResults []RankedProgram,
	executeTool func(*geminiFunctionCall) (map[string]any, string),
) (*smartSearchSynthesis, []ToolCallTrace, error) {
	// Compact prefetch summary so model sees real candidates right away
	prefetch := make([]map[string]any, 0, len(baseResults))
	for _, rp := range baseResults {
		prefetch = append(prefetch, map[string]any{
			"program_id":        rp.Entry.ID,
			"name":              rp.Entry.Name,
			"type":              programTypeLabel(rp.Entry.Type),
			"colleges":          rp.Entry.Colleges,
			"min_credits":       rp.Entry.MinCredits,
			"flexibility_score": rp.Entry.Flexibility.FlexibilityScore,
			"flexibility_label": rp.Entry.Flexibility.FlexibilityLabel,
		})
	}
	prefetchBytes, _ := json.Marshal(prefetch)

	sysPrompt := `你是「NCCU Pro 智慧學程搜尋助理」。請用繁體中文回答政大學生的跨領域與學程規則提問。
工作原則：
1. 請先透過工具查詢真實資料（特別是若使用者詢問特定條件、認列寬鬆度，可呼叫 search_programs 設 only_flexible=true 或 sort_by="flexibility"、min_min_credits/max_min_credits 等；若有修課紀錄 hasStudent=true，務必呼叫 get_student_progress_summary 比對）。
2. 進行內部逐步推理：比對認列限制（院別限制、平均成績門檻、同名教師上限、通識限制、課程池大小、必修比重）與已修課程，絕不可捏造不存在的學程 ID、課程或學分數字。
3. 嚴格事實原則（禁止腦補行政流程）：本系統資料庫僅收錄「學程名稱、學分門檻、課程清單、認列規則與官方網址」，未收錄確切的線上／紙本申請流程、iNCCU 選單路徑、截止日期或承辦表單。若使用者詢問這些資料庫中沒有的資訊，必須明確告知「目前資料庫未收錄確切申請流程／時程，無法確定各學程規定」，切勿憑一般印象編造 iNCCU 操作步驟，並引導至該學程的官方網址或設置單位／教務處確認。
4. 延伸提問只可建議本系統資料答得出來的問題（如領域探索、學分門檻、認列彈性、課程重疊、個人修課進度），不要建議「如何線上申請」或「申請期限」。
5. 回覆內容清晰精煉，請用自然段落或「・」條列，避免使用 ###、--- 或 [文字](網址) 等原始 Markdown 語法。`

	initialUser := fmt.Sprintf("使用者提問：%s\n是否已上傳修課紀錄：%v\n初步混合檢索候選：%s\n請主動使用工具取得精確資料後，整理出最終回答。", query, hasStudent, string(prefetchBytes))
	contents := []geminiContent{{Role: "user", Parts: []geminiPart{{Text: initialUser}}}}
	tools := buildSmartSearchTools()
	var traces []ToolCallTrace

	// Bounded multi-turn tool-calling loop
	var draftAnswer string
	for step := 0; step < 4; step++ {
		resp, err := callGemini(ctx, geminiGenerateRequest{
			SystemInstruction: &geminiContent{Parts: []geminiPart{{Text: sysPrompt}}},
			Contents:          contents,
			Tools:             tools,
			GenerationConfig:  map[string]any{"temperature": 0.2},
		})
		if err != nil {
			return nil, traces, err
		}
		if len(resp.Candidates) == 0 {
			return nil, traces, fmt.Errorf("empty candidates")
		}
		modelContent := resp.Candidates[0].Content
		modelContent.Role = "model"
		contents = append(contents, modelContent)

		var funcCalls []*geminiFunctionCall
		var texts []string
		for _, p := range modelContent.Parts {
			if p.FunctionCall != nil {
				funcCalls = append(funcCalls, p.FunctionCall)
			}
			if p.Text != "" && !p.Thought {
				texts = append(texts, p.Text)
			}
		}

		if len(funcCalls) == 0 {
			draftAnswer = strings.Join(texts, "\n")
			break
		}

		respParts := make([]geminiPart, 0, len(funcCalls))
		for _, fc := range funcCalls {
			result, summary := executeTool(fc)
			argsJSON, _ := json.Marshal(fc.Args)
			traces = append(traces, ToolCallTrace{
				Name:    fc.Name,
				Args:    string(argsJSON),
				Summary: summary,
			})
			respParts = append(respParts, geminiPart{
				FunctionResponse: &geminiFunctionResp{
					Name:     fc.Name,
					Response: result,
				},
			})
		}
		contents = append(contents, geminiContent{Role: "user", Parts: respParts})
	}

	// Structured Outputs synthesis pass (guarantees strict JSON schema cleanly)
	schema := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"answer": map[string]any{"type": "STRING"},
			"recommendedPrograms": map[string]any{
				"type": "ARRAY",
				"items": map[string]any{
					"type": "OBJECT",
					"properties": map[string]any{
						"programID": map[string]any{"type": "STRING"},
						"whyMatch":  map[string]any{"type": "STRING"},
					},
					"required": []string{"programID", "whyMatch"},
				},
			},
			"followUpSuggestions": map[string]any{
				"type":  "ARRAY",
				"items": map[string]any{"type": "STRING"},
			},
		},
		"required": []string{"answer", "recommendedPrograms", "followUpSuggestions"},
	}

	synthContents := append(contents, geminiContent{
		Role: "user",
		Parts: []geminiPart{{
			Text: fmt.Sprintf("請根據上方所有工具查詢結果與草稿回答，嚴格以 JSON Schema 整理出最終回覆。recommendedPrograms 最多 6 筆且 programID 必須完全符合工具回傳的真實 ID；嚴禁編造資料庫中不存在的申請流程、iNCCU 選單名稱或截止日期；answer 請勿包含 ###、--- 或 [文字](網址) 語法；followUpSuggestions 提供 3 個本資料庫能回答的延伸提問（不可問申請流程或截止日期）。\n草稿參考：%s", draftAnswer),
		}},
	})
	resp, err := callGemini(ctx, geminiGenerateRequest{
		SystemInstruction: &geminiContent{Parts: []geminiPart{{Text: "你是精準的資料整理助手，只輸出符合 JSON Schema 的繁體中文內容，絕不捏造學程 ID 或資料庫未收錄的行政流程。"}}},
		Contents:          synthContents,
		GenerationConfig: map[string]any{
			"temperature":      0.1,
			"responseMimeType": "application/json",
			"responseSchema":   schema,
		},
	})
	if err != nil {
		// Graceful fallback if synthesis call fails after tool loop succeeded
		if draftAnswer != "" {
			return &smartSearchSynthesis{
				Answer:              draftAnswer,
				FollowUpSuggestions: []string{},
			}, traces, nil
		}
		return nil, traces, err
	}
	if len(resp.Candidates) == 0 || len(resp.Candidates[0].Content.Parts) == 0 {
		return nil, traces, fmt.Errorf("empty synthesis response")
	}
	var out smartSearchSynthesis
	if err := json.Unmarshal([]byte(resp.Candidates[0].Content.Parts[0].Text), &out); err != nil {
		return &smartSearchSynthesis{
			Answer:              draftAnswer,
			FollowUpSuggestions: []string{},
		}, traces, nil
	}
	return &out, traces, nil
}

func buildLocalSearchAnswer(query string, cards []SmartSearchMatchedProgram, hasStudent bool) string {
	if len(cards) == 0 {
		return fmt.Sprintf("目前針對「%s」找不到完全符合的學程，建議放寬關鍵字再試試看。", query)
	}
	top := cards
	if len(top) > 5 {
		top = top[:5]
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("已透過混合檢索針對「%s」找出以下最相關的學程（目前為離線檢索模式）：\n\n", query))
	for i, c := range top {
		b.WriteString(fmt.Sprintf("%d. **%s**（%s｜最低 %.0f 學分｜認列彈性：%s %d/100）", i+1, c.ProgramName, programTypeLabel(c.Type), c.MinCredits, c.FlexibilityLabel, c.FlexibilityScore))
		if hasStudent && c.PassedCredits > 0 {
			b.WriteString(fmt.Sprintf(" — 已修 %.1f 學分（完成度 %.0f%%）", c.PassedCredits, c.CompletionRate*100))
		}
		b.WriteString("\n")
	}
	return b.String()
}
