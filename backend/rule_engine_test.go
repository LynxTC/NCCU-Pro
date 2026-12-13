package main

import (
	"testing"
)

func mustLoadTestData(t *testing.T) {
	t.Helper()
	if err := loadPrograms(); err != nil {
		t.Fatalf("loadPrograms() 失敗: %v", err)
	}
	if err := loadDepartments(); err != nil {
		t.Fatalf("loadDepartments() 失敗: %v", err)
	}
}

func makeCourse(name string, credit float64, score string, semester string) StudentCourse {
	norm := normalizeCourseName(name)
	return StudentCourse{
		Name:         norm,
		Credit:       credit,
		Score:        score,
		IsPassed:     isPassed(score),
		IsInProgress: isInProgress(score),
		Semester:     semester,
	}
}

func findCategoryResult(t *testing.T, res CheckResult, category string) CategoryResult {
	t.Helper()
	for _, cat := range res.CategoryResults {
		if cat.Category == category {
			return cat
		}
	}
	t.Fatalf("找不到分類結果 %q (學程: %s)", category, res.ProgramName)
	return CategoryResult{}
}

func TestLoadAllProgramsAndDepartments(t *testing.T) {
	mustLoadTestData(t)

	if len(programs) == 0 {
		t.Fatal("programs 不應為空")
	}
	if len(collegeMajors["商學院"]) == 0 {
		t.Fatal("商學院系所清單不應為空")
	}

	for id, p := range programs {
		if p.Name == "" {
			t.Errorf("學程 %s 缺少 name", id)
		}
		if p.MinCredits <= 0 {
			t.Errorf("學程 %s (%s) min_credits 應 > 0，實際為 %v", id, p.Name, p.MinCredits)
		}
		if len(p.Requirements) == 0 {
			t.Errorf("學程 %s (%s) requirements 不應為空", id, p.Name)
		}
		for _, req := range p.Requirements {
			if req.Category == "" {
				t.Errorf("學程 %s 有空分類名稱", id)
			}
		}
	}
}

func TestNormalizeCourseName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"  程式設計類課程  ", "程式設計類課程"},
		{"機率與統計", "機率與統計"},
		{"跨界專題－Ｘ計畫", "跨界專題－X計畫"},
		{"１９世紀西方人在臺灣的旅行圖像", "19世紀西方人在臺灣的旅行圖像"},
		{"\u3000數位鑑識\u3000", "數位鑑識"},
		{"\uF981性", "女性"},
		{"\uFA01量", "度量"},
		{"計算機程式設計（一）", "計算機程式設計（一）"},
	}
	for _, tc := range cases {
		if got := normalizeCourseName(tc.in); got != tc.want {
			t.Errorf("normalizeCourseName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMutuallyExclusiveAndCrossCategoryFintech(t *testing.T) {
	mustLoadTestData(t)

	// 計算機概論 + 計算機程式設計互斥僅採計 1 門；用Python學財務計量 應補齊 群A+群B >= 2 的需求，其餘重疊課進 選修C
	courses := []StudentCourse{
		makeCourse("計算機概論", 3, "85", "112-1"),
		makeCourse("計算機程式設計", 3, "88", "112-2"),
		makeCourse("用Python學財務計量", 3, "90", "113-1"),
		makeCourse("金融科技趨勢與創新", 3, "84", "113-1"),
		makeCourse("人工智慧概論", 3, "82", "113-2"),
		makeCourse("區塊鏈技術與應用", 3, "86", "113-2"),
	}

	res := checkProgramCompletion("fintech", courses, "資訊管理學系")
	catA := findCategoryResult(t, res, "群A：資訊課程")
	catB := findCategoryResult(t, res, "群B：金融課程")
	catC := findCategoryResult(t, res, "選修C：金融科技課程")
	cross := findCategoryResult(t, res, "群A + 群B 總修習門數")

	if catA.PassedCount != 2 {
		t.Errorf("群A 應為 2 門 (計概互斥擇一 + 用Python補跨群規則)，實際 %d", catA.PassedCount)
	}
	if catB.PassedCount != 0 {
		t.Errorf("群B 應為 0 門，實際 %d", catB.PassedCount)
	}
	if !cross.IsMet || cross.PassedCount != 2 {
		t.Errorf("群A+群B 總門數應達標 (=2)，實際 IsMet=%v PassedCount=%d", cross.IsMet, cross.PassedCount)
	}
	if catC.PassedCount != 3 || !catC.IsMet {
		t.Errorf("選修C 應達標 (3門)，實際 IsMet=%v PassedCount=%d", catC.IsMet, catC.PassedCount)
	}
	if res.TotalPassedCredits != "15.0" {
		t.Errorf("總採計學分應為 15.0 (扣除互斥課 3 學分)，實際 %s", res.TotalPassedCredits)
	}
}

func TestCourseRulesPatentCapsAndOverlap(t *testing.T) {
	mustLoadTestData(t)

	courses := []StudentCourse{
		makeCourse("微積分", 4, "80", "111-1"),      // 上限 2 學分
		makeCourse("民法概要", 3, "85", "112-1"),     // 重疊於商學院與法學院
		makeCourse("民法總則", 4, "82", "112-2"),     // 民法系列合計上限 6 學分 -> 剩下 3 學分
		makeCourse("專利實務", 3, "88", "113-1"),     // 商學院
		makeCourse("普通物理學（一）", 3, "75", "111-1"), // 理學院
	}

	res := checkProgramCompletion("patent", courses, "物理學系")
	bus := findCategoryResult(t, res, "商學院")
	law := findCategoryResult(t, res, "法學院（民法課程最多採計 6 學分）")

	// 商學院已有專利實務，民法概要應自動分配給尚未有其他課的法學院，使兩院均達標
	if !bus.IsMet || !law.IsMet {
		t.Errorf("商學院與法學院應皆達標，實際 商=%v 法=%v", bus.IsMet, law.IsMet)
	}
	// 微積分(2) + 民法(6) + 專利實務(3) + 普物(3) = 14.0
	if res.TotalPassedCredits != "14.0" {
		t.Errorf("Patent 總學分應為 14.0，實際 %s", res.TotalPassedCredits)
	}
}

func TestCourseRulesYearLimitAI(t *testing.T) {
	mustLoadTestData(t)

	res113 := checkProgramCompletion("AI_interdisciplinary_credit", []StudentCourse{
		makeCourse("語料處理", 3, "85", "113-2"),
	}, "資訊科學系")
	app113 := findCategoryResult(t, res113, "人工智慧應用課群（Min 1 門）")
	if app113.PassedCount != 1 {
		t.Errorf("113 學年度修習語料處理應認列，實際 %d", app113.PassedCount)
	}

	res114 := checkProgramCompletion("AI_interdisciplinary_credit", []StudentCourse{
		makeCourse("語料處理", 3, "85", "114-1"),
	}, "資訊科學系")
	app114 := findCategoryResult(t, res114, "人工智慧應用課群（Min 1 門）")
	if app114.PassedCount != 0 {
		t.Errorf("114 學年度修習語料處理應不認列，實際 %d", app114.PassedCount)
	}
}

func TestCourseRulesMinCreditsAndMajorRestrictionCIMA(t *testing.T) {
	mustLoadTestData(t)

	// 經濟學僅 3 學分 (< 6) 應不予採計；非商學院學生應顯示資格限制
	resLowEcon := checkProgramCompletion("CIMA", []StudentCourse{
		makeCourse("經濟學", 3, "80", "112-1"),
		makeCourse("成本管理會計（一）", 3, "85", "112-1"),
	}, "中國文學系")

	if resLowEcon.TotalPassedCredits != "3.0" {
		t.Errorf("經濟學未達 6 學分應不計入，總學分應為 3.0，實際 %s", resLowEcon.TotalPassedCredits)
	}
	if resLowEcon.RestrictionMessage == "" {
		t.Error("非商學院學生修習 CIMA 應有 RestrictionMessage")
	}

	// 經濟學修滿 6 學分 + 商學院學生
	resFullEcon := checkProgramCompletion("CIMA", []StudentCourse{
		makeCourse("經濟學", 3, "80", "112-1"),
		makeCourse("經濟學", 3, "82", "112-2"),
		makeCourse("成本管理會計（一）", 3, "85", "112-1"),
	}, "會計學系")
	if resFullEcon.TotalPassedCredits != "9.0" {
		t.Errorf("經濟學修滿 6 學分應採計，總學分應為 9.0，實際 %s", resFullEcon.TotalPassedCredits)
	}
	if resFullEcon.RestrictionMessage != "" {
		t.Errorf("商學院學生不應受限，實際訊息: %s", resFullEcon.RestrictionMessage)
	}
}

func TestFullYearPairRequirement(t *testing.T) {
	mustLoadTestData(t)

	// 僅修一學期：不認列且標記 LimitExceeded
	resOneSem := checkProgramCompletion("southeast_asia_culture_religion_interdisciplinary", []StudentCourse{
		makeCourse("初級越語", 3, "85", "113-1"),
	}, "宗教研究所")
	langOne := findCategoryResult(t, resOneSem, "語言領域（群修）")
	if langOne.IsMet || langOne.PassedCount != 0 || !langOne.LimitExceeded {
		t.Errorf("單一學期初級越語不應認列且須標記 LimitExceeded，實際 IsMet=%v Passed=%d Exceeded=%v",
			langOne.IsMet, langOne.PassedCount, langOne.LimitExceeded)
	}

	// 修畢上下學期：認列 6 學分且達標
	resTwoSem := checkProgramCompletion("southeast_asia_culture_religion_interdisciplinary", []StudentCourse{
		makeCourse("初級越語", 3, "85", "113-1"),
		makeCourse("初級越語", 3, "88", "113-2"),
	}, "宗教研究所")
	langTwo := findCategoryResult(t, resTwoSem, "語言領域（群修）")
	if !langTwo.IsMet || langTwo.PassedCredits != 6.0 {
		t.Errorf("上下學期初級越語應認列 6 學分且達標，實際 IsMet=%v Credits=%v",
			langTwo.IsMet, langTwo.PassedCredits)
	}
}

func TestMaxPerInstructor(t *testing.T) {
	mustLoadTestData(t)

	// 楊昊老師共 4 門課，至多採計 2 門
	res := checkProgramCompletion("southeast_asian_area_studies", []StudentCourse{
		makeCourse("東南亞發展與治理", 3, "85", "112-1"),
		makeCourse("東南亞社會與人文", 2, "85", "112-2"),
		makeCourse("東南亞國際關係專題", 3, "90", "113-1"),
		makeCourse("中國與東南亞政經發展", 3, "88", "113-2"),
	}, "外交學系")

	if res.TotalPassedCredits != "6.0" {
		t.Errorf("同一教師上限 2 門 (應優先選兩門 3 學分 = 6.0)，實際 %s", res.TotalPassedCredits)
	}
}

func TestConditionalCourseAndCrossCategoryHRM(t *testing.T) {
	mustLoadTestData(t)

	// 僅修 組織行為專題研究 而無 行為類 程序課程：不予認列
	resNoBeh := checkProgramCompletion("human_resource_management_master", []StudentCourse{
		makeCourse("組織行為專題研究", 3, "88", "113-1"),
	}, "企業管理學系")
	reqPsych := findCategoryResult(t, resNoBeh, "必修：管理心理學")
	if reqPsych.IsMet || reqPsych.PassedCount != 0 || !reqPsych.LimitExceeded {
		t.Errorf("未修行為類時組織行為專題研究應不認列，實際 IsMet=%v Passed=%d Exceeded=%v",
			reqPsych.IsMet, reqPsych.PassedCount, reqPsych.LimitExceeded)
	}

	// 補修 領導 (行為類)：組織行為專題研究 恢復認列
	resWithBeh := checkProgramCompletion("human_resource_management_master", []StudentCourse{
		makeCourse("組織行為專題研究", 3, "88", "113-1"),
		makeCourse("領導", 3, "85", "113-2"),
	}, "企業管理學系")
	reqPsych2 := findCategoryResult(t, resWithBeh, "必修：管理心理學")
	if !reqPsych2.IsMet || reqPsych2.PassedCount != 1 {
		t.Errorf("有修行為類時組織行為專題研究應認列，實際 IsMet=%v Passed=%d",
			reqPsych2.IsMet, reqPsych2.PassedCount)
	}
}

func TestMinAvgScoreAndAllowInProgressCFA(t *testing.T) {
	mustLoadTestData(t)

	// 中級會計學（二）修習中應視同已修；但總平均 < 80 應判定 AvgScoreMet=false
	resLowAvg := checkProgramCompletion("CFA", []StudentCourse{
		makeCourse("財務管理", 3, "70", "112-1"),
		makeCourse("投資學", 3, "成績未到或無成績", "113-1"),
		makeCourse("中級會計學（二）", 3, "成績未到或無成績", "113-1"),
	}, "財務管理學系")
	if !resLowAvg.AvgScoreRequired || resLowAvg.AvgScoreMet {
		t.Errorf("CFA 平均 70 應未達 80 門檻，實際 Required=%v Met=%v Avg=%s",
			resLowAvg.AvgScoreRequired, resLowAvg.AvgScoreMet, resLowAvg.AvgScore)
	}
	reqMid := findCategoryResult(t, resLowAvg, "必修課程：中級會計學")
	if reqMid.PassedCount != 1 {
		t.Errorf("CFA 修習中課程應視為已修，實際 PassedCount=%d", reqMid.PassedCount)
	}
}

func TestMajorRestrictionExcludeAndGE(t *testing.T) {
	mustLoadTestData(t)

	resBiz := checkProgramCompletion("foreign_language_student_business_primer", []StudentCourse{}, "企業管理學系")
	if resBiz.RestrictionMessage == "" || resBiz.AllCategoriesMet {
		t.Error("商學院學生檢核外語專長商管學程應受限")
	}

	resLit := checkProgramCompletion("foreign_language_student_business_primer", []StudentCourse{}, "中國文學系")
	if resLit.RestrictionMessage != "" {
		t.Errorf("文學院學生不應受限，實際: %s", resLit.RestrictionMessage)
	}

	// 現代社會的身體與性別：兩門通識僅採計學分最高一門
	resGE := checkProgramCompletion("modern_society_body_gender", []StudentCourse{
		makeCourse("自我、身體、文化", 2, "85", "112-1"),
		makeCourse("同志生命美學", 3, "88", "112-2"),
	}, "歷史學系")
	if resGE.TotalPassedCredits != "3.0" {
		t.Errorf("兩門通識應僅認列最高 3.0 學分，實際 %s", resGE.TotalPassedCredits)
	}
}

func TestCrossCategoryMinMatchedGroupsPrecisionHealth(t *testing.T) {
	mustLoadTestData(t)

	resOneGroup := checkProgramCompletion("interdisciplinary_precision_health", []StudentCourse{
		makeCourse("睡眠醫學", 2, "85", "113-1"),
	}, "心理學系")
	cross1 := findCategoryResult(t, resOneGroup, "跨群選修要求 (A-D群至少兩群)")
	if cross1.IsMet || cross1.PassedCount != 1 {
		t.Errorf("僅修一群應未達標，實際 IsMet=%v PassedCount=%d", cross1.IsMet, cross1.PassedCount)
	}

	resTwoGroups := checkProgramCompletion("interdisciplinary_precision_health", []StudentCourse{
		makeCourse("睡眠醫學", 2, "85", "113-1"),
		makeCourse("全球衛生治理", 3, "88", "113-2"),
	}, "心理學系")
	cross2 := findCategoryResult(t, resTwoGroups, "跨群選修要求 (A-D群至少兩群)")
	if !cross2.IsMet || cross2.PassedCount != 2 {
		t.Errorf("修畢兩群應達標，實際 IsMet=%v PassedCount=%d", cross2.IsMet, cross2.PassedCount)
	}
}

func TestCourseRulesSemesterPPESA(t *testing.T) {
	mustLoadTestData(t)

	// 上學期 (-1) 之「中華民國憲法及政府」應認列
	resSem1 := checkProgramCompletion("PPESA", []StudentCourse{
		makeCourse("中華民國憲法及政府", 2, "85", "113-1"),
	}, "政治學系")
	grpSem1 := findCategoryResult(t, resSem1, "群B：政治")
	if !grpSem1.IsMet || grpSem1.PassedCount != 1 {
		t.Errorf("上學期 (113-1) 中華民國憲法及政府應認列於群B：政治，實際 IsMet=%v PassedCount=%d", grpSem1.IsMet, grpSem1.PassedCount)
	}

	// 下學期 (-2) 之「中華民國憲法及政府」不應認列
	resSem2 := checkProgramCompletion("PPESA", []StudentCourse{
		makeCourse("中華民國憲法及政府", 2, "88", "113-2"),
	}, "政治學系")
	grpSem2 := findCategoryResult(t, resSem2, "群B：政治")
	if grpSem2.IsMet || grpSem2.PassedCount != 0 {
		t.Errorf("下學期 (113-2) 中華民國憲法及政府不應認列於群B：政治，實際 IsMet=%v PassedCount=%d", grpSem2.IsMet, grpSem2.PassedCount)
	}

	// 修習中課程同樣受 semester="1" 限制
	resInProg2 := checkProgramCompletion("PPESA", []StudentCourse{
		makeCourse("中華民國憲法及政府", 2, "成績未到或無成績", "114-2"),
	}, "政治學系")
	if len(resInProg2.InProgressCourses) != 0 {
		t.Errorf("下學期 (114-2) 修習中之中華民國憲法及政府不應計入 InProgressCourses，實際 %d", len(resInProg2.InProgressCourses))
	}

	resInProg1 := checkProgramCompletion("PPESA", []StudentCourse{
		makeCourse("中華民國憲法及政府", 2, "成績未到或無成績", "114-1"),
	}, "政治學系")
	if len(resInProg1.InProgressCourses) != 1 {
		t.Errorf("上學期 (114-1) 修習中之中華民國憲法及政府應計入 InProgressCourses 長度為 1，實際 %d", len(resInProg1.InProgressCourses))
	}
}
