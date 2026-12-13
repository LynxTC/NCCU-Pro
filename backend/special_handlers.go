package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// preprocessRequirements 階段 1: 處理學程要求的預處理 (正規化課程名稱、解析教師標記、彙整通識清單)
func preprocessRequirements(program Program) ([]ProgramRequirement, map[string]bool, map[string]bool, map[string]string) {
	localRequirements := make([]ProgramRequirement, len(program.Requirements))
	for i, req := range program.Requirements {
		localRequirements[i] = req
		coursesCopy := make([]string, len(req.Courses))
		copy(coursesCopy, req.Courses)
		localRequirements[i].Courses = coursesCopy
	}

	programCourseNamesClean := make(map[string]bool)
	geCourseNames := make(map[string]bool)
	courseInstructorMap := make(map[string]string)

	hasInstructorLimit := program.MaxPerInstructor > 0

	for i, req := range localRequirements {
		for j, courseName := range req.Courses {
			trimmed := strings.TrimSpace(courseName)
			// 當學程設定同師修課上限時，解析 "課程名稱(教師名)" 格式
			if hasInstructorLimit && strings.Contains(trimmed, "(") && strings.HasSuffix(trimmed, ")") {
				start := strings.LastIndex(trimmed, "(")
				realName := normalizeCourseName(trimmed[:start])
				instructor := strings.TrimSpace(trimmed[start+1 : len(trimmed)-1])

				localRequirements[i].Courses[j] = realName
				courseInstructorMap[realName] = instructor
				programCourseNamesClean[realName] = true
			} else {
				norm := normalizeCourseName(trimmed)
				localRequirements[i].Courses[j] = norm
				programCourseNamesClean[norm] = true
			}
		}
	}

	for _, courseName := range program.GeneralEducationCourses {
		norm := normalizeCourseName(courseName)
		programCourseNamesClean[norm] = true
		geCourseNames[norm] = true
	}

	return localRequirements, programCourseNamesClean, geCourseNames, courseInstructorMap
}

// buildNormalizedSet 將課程名稱列表正規化為快速查詢表
func buildNormalizedSet(courses []string) map[string]bool {
	set := make(map[string]bool, len(courses))
	for _, c := range courses {
		set[normalizeCourseName(c)] = true
	}
	return set
}

// parseAcademicYear 從 "113-1" 格式解析學年度整數
func parseAcademicYear(semester string) (int, bool) {
	parts := strings.Split(semester, "-")
	if len(parts) == 0 {
		return 0, false
	}
	year, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, false
	}
	return year, true
}

// parseSemesterTerm 從 "113-1" 格式解析學期別 ("1" 或 "2")
func parseSemesterTerm(semester string) (string, bool) {
	parts := strings.Split(semester, "-")
	if len(parts) < 2 {
		return "", false
	}
	term := strings.TrimSpace(parts[1])
	if term == "" {
		return "", false
	}
	return term, true
}

// filterAndProcessCourses 階段 2: 篩選並套用宣告式課程前處理規則
func filterAndProcessCourses(
	program Program,
	rawCourses []StudentCourse,
	localRequirements *[]ProgramRequirement,
	programCourseNamesClean map[string]bool,
	geCourseNames map[string]bool,
	courseInstructorMap map[string]string,
) ([]StudentCourse, []StudentCourse) {
	_ = localRequirements

	relevantPassed := []StudentCourse{}
	inProgressCourses := []StudentCourse{}

	// A. 基礎篩選
	for _, course := range rawCourses {
		if programCourseNamesClean[course.Name] {
			if course.IsPassed {
				relevantPassed = append(relevantPassed, course)
			} else if course.IsInProgress {
				inProgressCourses = append(inProgressCourses, course)
			}
		}
	}

	// B. 修習中視同已修課程 (allow_in_progress_courses)
	if len(program.AllowInProgressCourses) > 0 {
		allowSet := buildNormalizedSet(program.AllowInProgressCourses)
		remainingInProgress := []StudentCourse{}
		for _, c := range inProgressCourses {
			if allowSet[c.Name] {
				c.IsPassed = true
				relevantPassed = append(relevantPassed, c)
			} else {
				remainingInProgress = append(remainingInProgress, c)
			}
		}
		inProgressCourses = remainingInProgress
	}

	// C. 修習學年度與學期限制 (course_rules.min_year / max_year / semester)
	if len(program.CourseRules) > 0 {
		type termRule struct {
			courses  map[string]bool
			minYear  int
			maxYear  int
			semester string
		}
		var termRules []termRule
		for _, r := range program.CourseRules {
			sem := strings.TrimSpace(r.Semester)
			if r.MinYear > 0 || r.MaxYear > 0 || sem != "" {
				termRules = append(termRules, termRule{
					courses:  buildNormalizedSet(r.Courses),
					minYear:  r.MinYear,
					maxYear:  r.MaxYear,
					semester: sem,
				})
			}
		}
		if len(termRules) > 0 {
			filterByTerm := func(list []StudentCourse) []StudentCourse {
				out := []StudentCourse{}
				for _, c := range list {
					keep := true
					for _, tr := range termRules {
						if tr.courses[c.Name] {
							if tr.minYear > 0 || tr.maxYear > 0 {
								if year, ok := parseAcademicYear(c.Semester); ok {
									if tr.maxYear > 0 && year > tr.maxYear {
										keep = false
										break
									}
									if tr.minYear > 0 && year < tr.minYear {
										keep = false
										break
									}
								}
							}
							if tr.semester != "" {
								term, ok := parseSemesterTerm(c.Semester)
								if !ok || term != tr.semester {
									keep = false
									break
								}
							}
						}
					}
					if keep {
						out = append(out, c)
					}
				}
				return out
			}
			relevantPassed = filterByTerm(relevantPassed)
			inProgressCourses = filterByTerm(inProgressCourses)
		}
	}

	// D. 課程群組最低學分門檻 (course_rules.min_credits，未達門檻整組不予採計)
	for _, r := range program.CourseRules {
		if r.MinCredits <= 0 {
			continue
		}
		ruleSet := buildNormalizedSet(r.Courses)
		groupCredits := 0.0
		for _, c := range relevantPassed {
			if ruleSet[c.Name] {
				groupCredits += c.Credit
			}
		}
		if groupCredits < r.MinCredits {
			var filtered []StudentCourse
			for _, c := range relevantPassed {
				if !ruleSet[c.Name] {
					filtered = append(filtered, c)
				}
			}
			relevantPassed = filtered
		}
	}

	// E. 同一名教師開課上限 (max_per_instructor)
	if program.MaxPerInstructor > 0 {
		sort.SliceStable(relevantPassed, func(i, j int) bool {
			return relevantPassed[i].Credit > relevantPassed[j].Credit
		})
		instructorCounts := make(map[string]int)
		var filtered []StudentCourse
		for _, c := range relevantPassed {
			if instructor, ok := courseInstructorMap[c.Name]; ok && instructor != "" {
				if instructorCounts[instructor] < program.MaxPerInstructor {
					instructorCounts[instructor]++
					filtered = append(filtered, c)
				}
			} else {
				filtered = append(filtered, c)
			}
		}
		relevantPassed = filtered
	}

	// F. 互斥課程群組擇一認列 (mutually_exclusive_groups，優先保留學分最高者)
	for _, group := range program.MutuallyExclusiveGroups {
		groupSet := buildNormalizedSet(group)
		var bestCourse StudentCourse
		found := false
		var others []StudentCourse

		for _, c := range relevantPassed {
			if groupSet[c.Name] {
				if !found || c.Credit > bestCourse.Credit {
					bestCourse = c
					found = true
				}
			} else {
				others = append(others, c)
			}
		}
		relevantPassed = others
		if found {
			relevantPassed = append(relevantPassed, bestCourse)
		}
	}

	// G. 課程群組最高認列學分上限 (course_rules.max_credits)
	for _, r := range program.CourseRules {
		if r.MaxCredits <= 0 {
			continue
		}
		ruleSet := buildNormalizedSet(r.Courses)
		currentTotal := 0.0
		for i := range relevantPassed {
			c := &relevantPassed[i]
			if !ruleSet[c.Name] {
				continue
			}
			if currentTotal >= r.MaxCredits {
				c.Credit = 0
				c.IsCapped = true
			} else if currentTotal+c.Credit > r.MaxCredits {
				allowed := r.MaxCredits - currentTotal
				c.Credit = allowed
				c.IsCapped = true
				currentTotal += allowed
			} else {
				currentTotal += c.Credit
			}
		}
	}

	// H. 通識課程全域限修一門 (優先保留學分最高者)
	var gePassed []StudentCourse
	var otherPassed []StudentCourse
	for _, c := range relevantPassed {
		if geCourseNames[c.Name] {
			gePassed = append(gePassed, c)
		} else {
			otherPassed = append(otherPassed, c)
		}
	}
	if len(gePassed) > 1 {
		sort.SliceStable(gePassed, func(i, j int) bool {
			return gePassed[i].Credit > gePassed[j].Credit
		})
		gePassed = gePassed[:1]
	}
	completedCourses := append(otherPassed, gePassed...)

	return completedCourses, inProgressCourses
}

// matchCategoryName 檢查分類名稱是否與規則中的樣式相符
func matchCategoryName(catName, pattern string) bool {
	return catName == pattern || strings.Contains(catName, pattern)
}

// assignOverlapCourses 將同時出現於多個主分類的重疊課程智慧分配至最合適的單一主分類
// 先修課程分類 (前綴為「先修課程」) 獨立比對，不與主分類競爭。
func assignOverlapCourses(program Program, localRequirements []ProgramRequirement, completedCourses []StudentCourse) map[int][]StudentCourse {
	assigned := make(map[int][]StudentCourse, len(localRequirements))

	// 1. 先修課程獨立比對
	isPrereq := make([]bool, len(localRequirements))
	mainCourseToCats := make(map[string][]int)

	for idx, req := range localRequirements {
		if strings.HasPrefix(req.Category, "先修課程") {
			isPrereq[idx] = true
			reqSet := buildNormalizedSet(req.Courses)
			for _, c := range completedCourses {
				if reqSet[c.Name] {
					assigned[idx] = append(assigned[idx], c)
				}
			}
			continue
		}
		seenInReq := make(map[string]bool)
		for _, reqCourse := range req.Courses {
			if !seenInReq[reqCourse] {
				seenInReq[reqCourse] = true
				mainCourseToCats[reqCourse] = append(mainCourseToCats[reqCourse], idx)
			}
		}
	}

	// 統計各主分類目前分配到的獨特課程數與學分
	catUniqueNames := make(map[int]map[string]bool)
	catCredits := make(map[int]float64)
	addCourseToCat := func(catIdx int, c StudentCourse) {
		assigned[catIdx] = append(assigned[catIdx], c)
		if catUniqueNames[catIdx] == nil {
			catUniqueNames[catIdx] = make(map[string]bool)
		}
		catUniqueNames[catIdx][c.Name] = true
		catCredits[catIdx] += c.Credit
	}

	var overlapCourses []StudentCourse
	for _, c := range completedCourses {
		cats := mainCourseToCats[c.Name]
		if len(cats) == 1 {
			addCourseToCat(cats[0], c)
		} else if len(cats) > 1 {
			overlapCourses = append(overlapCourses, c)
		}
	}

	if len(overlapCourses) == 0 {
		return assigned
	}

	// 若多門重疊課同時存在，優先分配高學分課程
	sort.SliceStable(overlapCourses, func(i, j int) bool {
		return overlapCourses[i].Credit > overlapCourses[j].Credit
	})

	isCategoryUnmet := func(idx int) bool {
		req := localRequirements[idx]
		cnt := len(catUniqueNames[idx])
		cred := catCredits[idx]
		if req.MinCount > 0 && cnt < req.MinCount {
			return true
		}
		if req.MinCredits > 0 && cred < req.MinCredits {
			return true
		}
		return false
	}

	isCategoryAtCap := func(idx int) bool {
		req := localRequirements[idx]
		cnt := len(catUniqueNames[idx])
		cred := catCredits[idx]
		if req.MaxCount > 0 && cnt >= req.MaxCount {
			return true
		}
		if req.MaxCredits > 0 && cred >= req.MaxCredits {
			return true
		}
		return false
	}

	// 評估某分類是否能推進尚未達成的 CrossCategoryRule
	helpsUnsatisfiedCrossRule := func(catIdx int) bool {
		catName := localRequirements[catIdx].Category
		for _, rule := range program.CrossCategoryRules {
			inRule := false
			for _, pat := range rule.Categories {
				if matchCategoryName(catName, pat) {
					inRule = true
					break
				}
			}
			if !inRule {
				continue
			}

			if rule.MinTotalCount > 0 {
				uniqueAcrossRule := make(map[string]bool)
				for idx, req := range localRequirements {
					if isPrereq[idx] {
						continue
					}
					matched := false
					for _, pat := range rule.Categories {
						if matchCategoryName(req.Category, pat) {
							matched = true
							break
						}
					}
					if matched {
						for name := range catUniqueNames[idx] {
							uniqueAcrossRule[name] = true
						}
					}
				}
				if len(uniqueAcrossRule) < rule.MinTotalCount {
					return true
				}
			}

			if rule.MinMatchedCategories > 0 {
				matchedCount := 0
				for _, pat := range rule.Categories {
					patMet := false
					for idx, req := range localRequirements {
						if !isPrereq[idx] && matchCategoryName(req.Category, pat) && len(catUniqueNames[idx]) > 0 {
							patMet = true
							break
						}
					}
					if patMet {
						matchedCount++
					}
				}
				if matchedCount < rule.MinMatchedCategories && len(catUniqueNames[catIdx]) == 0 {
					return true
				}
			}
		}
		return false
	}

	for _, c := range overlapCourses {
		cats := mainCourseToCats[c.Name]
		bestIdx := cats[0]
		bestScore := -1000000

		for pos, idx := range cats {
			score := 0
			if isCategoryUnmet(idx) {
				// 最優先滿足尚未達標的分類，並優先給課程數較少的分類
				score += 10000 - len(catUniqueNames[idx])*10
			} else if helpsUnsatisfiedCrossRule(idx) {
				// 其次推進尚未達標的跨群規則
				score += 5000 - len(catUniqueNames[idx])*10
			} else if !isCategoryAtCap(idx) {
				// 最後分給尚未觸及上限的分類 (偏好較後面的選修類)
				score += 1000 + pos
			} else {
				score += pos
			}

			if score > bestScore {
				bestScore = score
				bestIdx = idx
			}
		}

		addCourseToCat(bestIdx, c)
	}

	return assigned
}

// filterFullYearPairCourses 過濾僅修單一學期的語言/成對課程，僅保留同一課程名稱同時具備 -1 與 -2 學期紀錄者
func filterFullYearPairCourses(courses []StudentCourse, customMsg string) ([]StudentCourse, bool, string) {
	type semPair struct {
		hasSem1 bool
		hasSem2 bool
		sem1    []StudentCourse
		sem2    []StudentCourse
	}
	pairMap := make(map[string]*semPair)
	for _, c := range courses {
		p, ok := pairMap[c.Name]
		if !ok {
			p = &semPair{}
			pairMap[c.Name] = p
		}
		if strings.HasSuffix(c.Semester, "-1") {
			p.hasSem1 = true
			p.sem1 = append(p.sem1, c)
		} else if strings.HasSuffix(c.Semester, "-2") {
			p.hasSem2 = true
			p.sem2 = append(p.sem2, c)
		}
	}

	valid := []StudentCourse{}
	var removedNames []string
	for name, p := range pairMap {
		if p.hasSem1 && p.hasSem2 {
			valid = append(valid, p.sem1...)
			valid = append(valid, p.sem2...)
		} else {
			removedNames = append(removedNames, name)
		}
	}

	if len(removedNames) == 0 {
		return valid, false, ""
	}
	sort.Strings(removedNames)
	baseMsg := customMsg
	if baseMsg == "" {
		baseMsg = "須修畢同一課程之第一學期及第二學期方能認列"
	}
	msg := fmt.Sprintf("%s（以下課程僅修單一學期，不予計入：%s）", baseMsg, strings.Join(removedNames, "、"))
	return valid, true, msg
}

// processStandardRequirements 處理學程分類要求計算 (核心通用邏輯)
func processStandardRequirements(program Program, localRequirements []ProgramRequirement, completedCourses []StudentCourse) ([]CategoryResult, float64) {
	categoryResults := []CategoryResult{}
	effectiveTotalCredits := 0.0

	assignedCourses := assignOverlapCourses(program, localRequirements, completedCourses)

	for idx, req := range localRequirements {
		passedInThisCategory := assignedCourses[idx]
		if passedInThisCategory == nil {
			passedInThisCategory = []StudentCourse{}
		}

		limitExceeded := false
		exceededMsg := ""

		// 若該分類規定須上下學期成對修畢 (例如族語、東南亞語)
		if req.RequireFullYearPair && len(passedInThisCategory) > 0 {
			var pairExceeded bool
			var pairMsg string
			passedInThisCategory, pairExceeded, pairMsg = filterFullYearPairCourses(passedInThisCategory, req.FullYearPairMessage)
			if pairExceeded {
				limitExceeded = true
				exceededMsg = pairMsg
			}
		}

		// 依學分由高到低排序，使 MaxCount / MaxCredits 優先採計高學分課程
		sort.SliceStable(passedInThisCategory, func(i, j int) bool {
			return passedInThisCategory[i].Credit > passedInThisCategory[j].Credit
		})

		uniquePassedCourseNames := make(map[string]bool)
		passedCreditsInCategory := 0.0
		hasCappedCourse := false
		for _, c := range passedInThisCategory {
			uniquePassedCourseNames[c.Name] = true
			passedCreditsInCategory += c.Credit
			if c.IsCapped {
				hasCappedCourse = true
			}
		}
		passedCount := len(uniquePassedCourseNames)

		// 計算未修課程
		missingCourses := []string{}
		for _, reqCourse := range req.Courses {
			if !uniquePassedCourseNames[reqCourse] {
				missingCourses = append(missingCourses, reqCourse)
			}
		}

		// 計算該分類貢獻的有效學分 (處理 MaxCount 和 MaxCredits)
		creditsContributingToTotal := 0.0
		countContributing := 0

		for _, c := range passedInThisCategory {
			if req.MaxCount > 0 && countContributing >= req.MaxCount {
				limitExceeded = true
				exceededMsg = fmt.Sprintf("超過門數上限 (至多 %d 門)", req.MaxCount)
				break
			}

			addedCredit := c.Credit
			if req.MaxCredits > 0 {
				if creditsContributingToTotal+addedCredit > req.MaxCredits {
					addedCredit = req.MaxCredits - creditsContributingToTotal
					limitExceeded = true
					exceededMsg = fmt.Sprintf("超過學分上限 (至多 %.1f 學分)", req.MaxCredits)
				}
			}

			if addedCredit > 0 {
				creditsContributingToTotal += addedCredit
				countContributing++
			} else if req.MaxCredits > 0 && creditsContributingToTotal >= req.MaxCredits {
				limitExceeded = true
				exceededMsg = fmt.Sprintf("超過學分上限 (至多 %.1f 學分)", req.MaxCredits)
				break
			}
		}
		if !strings.HasPrefix(req.Category, "先修課程") {
			effectiveTotalCredits += creditsContributingToTotal
		}

		if hasCappedCourse && !limitExceeded {
			limitExceeded = true
			exceededMsg = "部分課程因超過分項要求學分上限而不計分或減修"
		}
		if req.MaxCount > 0 && passedCount > req.MaxCount && !limitExceeded {
			limitExceeded = true
			exceededMsg = fmt.Sprintf("超過門數上限 (至多 %d 門)", req.MaxCount)
		}
		if req.MaxCredits > 0 && passedCreditsInCategory > req.MaxCredits && !limitExceeded {
			limitExceeded = true
			exceededMsg = fmt.Sprintf("超過學分上限 (至多 %.1f 學分)", req.MaxCredits)
		}

		// 判斷該分類是否符合要求
		isMet := passedCount >= req.MinCount
		if req.MinCredits > 0 && passedCreditsInCategory < req.MinCredits {
			isMet = false
		}

		// 若先修課程未設定門數或學分下限，預設須修滿列表內所有科目
		if strings.HasPrefix(req.Category, "先修課程") && len(req.Courses) > 0 {
			if req.MinCount == 0 && req.MinCredits == 0 {
				req.MinCount = len(req.Courses)
				isMet = passedCount >= len(req.Courses)
			}
		}

		categoryResults = append(categoryResults, CategoryResult{
			Category:        req.Category,
			RequiredCount:   req.MinCount,
			RequiredCredits: req.MinCredits,
			PassedCount:     passedCount,
			PassedCredits:   passedCreditsInCategory,
			IsMet:           isMet,
			PassedCourses:   passedInThisCategory,
			MissingCourses:  missingCourses,
			LimitExceeded:   limitExceeded,
			ExceededMessage: exceededMsg,
		})
	}

	return categoryResults, effectiveTotalCredits
}

// postprocessResults 階段 3: 處理計算後的通用規則 (條件課程、跨群檢核、平均成績、系所限制)
func postprocessResults(
	program Program,
	studentMajor string,
	categoryResults []CategoryResult,
	effectiveTotalCredits float64,
) ([]CategoryResult, bool, string, bool, string, bool, string, float64) {
	allCategoriesMet := true
	for _, res := range categoryResults {
		if !res.IsMet {
			allCategoriesMet = false
			break
		}
	}

	// A. 條件式課程認列檢查 (conditional_courses)
	for _, rule := range program.ConditionalCourses {
		targetCourse := normalizeCourseName(rule.Course)
		targetIdx, reqIdx := -1, -1
		for i, res := range categoryResults {
			if matchCategoryName(res.Category, rule.TargetCategory) {
				targetIdx = i
			}
			if matchCategoryName(res.Category, rule.RequiresCategory) {
				reqIdx = i
			}
		}
		if targetIdx == -1 {
			continue
		}

		hasTarget := false
		for _, c := range categoryResults[targetIdx].PassedCourses {
			if c.Name == targetCourse {
				hasTarget = true
				break
			}
		}
		if !hasTarget {
			continue
		}

		reqMet := reqIdx != -1 && categoryResults[reqIdx].PassedCount >= rule.MinCount
		if !reqMet {
			newPassed := []StudentCourse{}
			uniqueNames := make(map[string]bool)
			newCredits := 0.0
			removedCredits := 0.0
			for _, c := range categoryResults[targetIdx].PassedCourses {
				if c.Name == targetCourse {
					removedCredits += c.Credit
				} else {
					newPassed = append(newPassed, c)
					uniqueNames[c.Name] = true
					newCredits += c.Credit
				}
			}
			categoryResults[targetIdx].PassedCourses = newPassed
			categoryResults[targetIdx].PassedCount = len(uniqueNames)
			categoryResults[targetIdx].PassedCredits = newCredits
			effectiveTotalCredits -= removedCredits

			res := &categoryResults[targetIdx]
			res.IsMet = res.PassedCount >= res.RequiredCount && (res.RequiredCredits <= 0 || res.PassedCredits >= res.RequiredCredits)
			res.LimitExceeded = true
			if rule.FailMessage != "" {
				res.ExceededMessage = rule.FailMessage
			}
			if !res.IsMet {
				allCategoriesMet = false
			}
		}
	}

	// B. 跨分類合計與涵蓋群數規則 (cross_category_rules)
	for _, rule := range program.CrossCategoryRules {
		var requiredVal, passedVal int
		if rule.MinTotalCount > 0 {
			requiredVal = rule.MinTotalCount
			uniquePassed := make(map[string]bool)
			for _, res := range categoryResults {
				if res.HideCourseList {
					continue
				}
				for _, pat := range rule.Categories {
					if matchCategoryName(res.Category, pat) {
						for _, c := range res.PassedCourses {
							uniquePassed[c.Name] = true
						}
						break
					}
				}
			}
			passedVal = len(uniquePassed)
		} else if rule.MinMatchedCategories > 0 {
			requiredVal = rule.MinMatchedCategories
			for _, pat := range rule.Categories {
				for _, res := range categoryResults {
					if !res.HideCourseList && matchCategoryName(res.Category, pat) && res.PassedCount > 0 {
						passedVal++
						break
					}
				}
			}
		} else {
			continue
		}

		isMet := passedVal >= requiredVal
		msg := ""
		if !isMet {
			allCategoriesMet = false
			msg = rule.FailMessage
		}

		newResult := CategoryResult{
			Category:        rule.Label,
			RequiredCount:   requiredVal,
			PassedCount:     passedVal,
			PassedCredits:   0,
			IsMet:           isMet,
			LimitExceeded:   false,
			ExceededMessage: msg,
			PassedCourses:   []StudentCourse{},
			MissingCourses:  []string{},
			HideCourseList:  true,
		}

		insertIdx := -1
		if rule.InsertAfter != "" {
			for i, res := range categoryResults {
				if matchCategoryName(res.Category, rule.InsertAfter) {
					insertIdx = i + 1
				}
			}
		}
		if insertIdx != -1 && insertIdx <= len(categoryResults) {
			categoryResults = append(categoryResults[:insertIdx], append([]CategoryResult{newResult}, categoryResults[insertIdx:]...)...)
		} else {
			categoryResults = append(categoryResults, newResult)
		}
	}

	// C. 平均成績檢核 (min_avg_score)
	avgScoreRequired := false
	avgScoreStr := "0.0"
	avgScoreMet := false
	avgScoreThreshold := ""

	if program.MinAvgScore > 0 {
		avgScoreRequired = true
		avgScoreThreshold = fmt.Sprintf("%g", program.MinAvgScore)

		totalScoreCredit := 0.0
		totalCreditForAvg := 0.0
		uniqueCoursesForAvg := make(map[string]bool)

		for _, res := range categoryResults {
			if res.HideCourseList || strings.Contains(res.Category, "先修") || res.Category == "通識課程 (全域限制)" {
				continue
			}
			for _, c := range res.PassedCourses {
				key := c.Name + "-" + c.Semester
				if !uniqueCoursesForAvg[key] {
					uniqueCoursesForAvg[key] = true
					if s, err := strconv.ParseFloat(c.Score, 64); err == nil {
						totalScoreCredit += s * c.Credit
						totalCreditForAvg += c.Credit
					}
				}
			}
		}

		avg := 0.0
		if totalCreditForAvg > 0 {
			avg = totalScoreCredit / totalCreditForAvg
		}
		avgScoreStr = fmt.Sprintf("%.2f", avg)
		avgScoreMet = avg >= program.MinAvgScore
	}

	// D. 院別/學籍身分限制 (major_restriction)
	restrictionMessage := ""
	if restricted, msg := isMajorRestricted(program, studentMajor); restricted {
		allCategoriesMet = false
		restrictionMessage = msg
	}

	return categoryResults, allCategoriesMet, restrictionMessage, avgScoreRequired, avgScoreStr, avgScoreMet, avgScoreThreshold, effectiveTotalCredits
}
