"""Pydantic schemas aligned 1:1 with the Go backend declarative rule engine."""

from __future__ import annotations

from typing import Literal, Optional

from pydantic import BaseModel, Field


class ProgramRequirementSchema(BaseModel):
    category: str = Field(..., description="分類名稱，例如：必修課程、選修課程、群A、先修課程")
    category_ref: Optional[str] = Field(
        default=None, description="僅供 TAICA 學程引用共用課程池使用"
    )
    min_count: int = Field(default=0, ge=0, description="最低須修習門數 (0 表示不限)")
    max_count: int = Field(default=0, ge=0, description="至多採計門數 (0 表示不限)")
    max_credits: float = Field(default=0.0, ge=0.0, description="至多採計學分 (0 表示不限)")
    min_credits: float = Field(default=0.0, ge=0.0, description="最低須修習學分 (0 表示不限)")
    require_full_year_pair: bool = Field(
        default=False,
        description="是否須修畢同一課程上下學期 (-1 與 -2) 方能認列 (例如族語/東南亞語)",
    )
    full_year_pair_message: Optional[str] = Field(
        default=None, description="上下學期成對檢核失敗時顯示的提示訊息"
    )
    courses: list[str] = Field(default_factory=list, description="認列課程名稱清單")


class CourseRuleSchema(BaseModel):
    courses: list[str] = Field(default_factory=list, description="套用此規則的課程名稱清單")
    max_credits: float = Field(default=0.0, ge=0.0, description="群組累計最高採計學分")
    min_credits: float = Field(default=0.0, ge=0.0, description="群組累計最低修習學分 (未達不採計)")
    max_year: int = Field(default=0, ge=0, description="至多認列至該民國學年度 (含)")
    min_year: int = Field(default=0, ge=0, description="至少須從該民國學年度 (含) 起修習")
    semester: Optional[Literal["1", "2"]] = Field(
        default=None,
        description="僅認列特定學期：'1'=第一學期/上學期(-1)、'2'=第二學期/下學期(-2)",
    )


class CrossCategoryRuleSchema(BaseModel):
    label: str = Field(..., description="前端顯示的跨分類檢核項目名稱")
    categories: list[str] = Field(default_factory=list, description="參與計算的分類名稱或關鍵字")
    min_total_count: int = Field(default=0, ge=0, description="跨分類合計至少須修習門數")
    min_matched_categories: int = Field(
        default=0, ge=0, description="至少須涵蓋幾個不同分類 (各分類至少 1 門)"
    )
    insert_after: Optional[str] = Field(
        default=None, description="插入於哪個分類結果之後 (選填)"
    )
    fail_message: Optional[str] = Field(default=None, description="未達標時顯示的說明")


class ConditionalCourseRuleSchema(BaseModel):
    course: str = Field(..., description="受條件限制的課程名稱")
    target_category: str = Field(..., description="該課程所屬分類名稱")
    requires_category: str = Field(..., description="須同時達成的目標分類名稱")
    min_count: int = Field(default=1, ge=1, description="目標分類至少須修畢門數")
    fail_message: Optional[str] = Field(default=None, description="未達成前置條件時的提示訊息")


class MajorRestrictionSchema(BaseModel):
    mode: Literal["only", "exclude"] = Field(
        ..., description="only=僅限該院學生；exclude=排除該院學生"
    )
    college: str = Field(..., description="對應 departments_grouped.json 的學院名稱，例如：商學院")
    message: str = Field(..., description="不符合學籍資格時的提示訊息")


class ProgramSchema(BaseModel):
    name: str = Field(..., description="學程完整名稱")
    min_credits: float = Field(..., ge=0.0, description="學程最低畢業/取得證書總學分")
    description: str = Field(default="", description="學程通過條件精簡說明")
    url: str = Field(default="", description="官方網頁或檔案來源網址")
    general_education_courses: list[str] = Field(
        default_factory=list, description="全域限修一門的通識課程名稱清單"
    )
    max_per_instructor: int = Field(
        default=0, ge=0, description="同一名教師開課至多認列門數 (若為 >0，課名可帶 (教師名))"
    )
    mutually_exclusive_groups: list[list[str]] = Field(
        default_factory=list, description="同性質互斥課程群組，每組僅擇一認列"
    )
    course_rules: list[CourseRuleSchema] = Field(
        default_factory=list, description="單科或群組學分上下限 / 學年度／學期限制"
    )
    allow_in_progress_courses: list[str] = Field(
        default_factory=list, description="修習中(尚無成績)亦視同已修畢的特定課程"
    )
    cross_category_rules: list[CrossCategoryRuleSchema] = Field(
        default_factory=list, description="跨分類門數合計或涵蓋群數要求"
    )
    conditional_courses: list[ConditionalCourseRuleSchema] = Field(
        default_factory=list, description="須搭配另一分類課程始得認列的條件課程"
    )
    min_avg_score: float = Field(default=0.0, ge=0.0, description="認列課程最低學分加權平均分數門檻")
    major_restriction: Optional[MajorRestrictionSchema] = Field(
        default=None, description="特定學院修習身分限制"
    )
    requirements: list[ProgramRequirementSchema] = Field(
        default_factory=list, description="各分類課程與門數/學分要求"
    )


class ExtractionResult(BaseModel):
    program: ProgramSchema
    change_summary: str = Field(..., description="本次解析摘要與主要異動說明 (繁體中文)")
    removed_courses: list[str] = Field(
        default_factory=list,
        description="舊版 JSON 有列出、但本次新來源文件未出現的課程名稱",
    )
    rule_warnings: list[str] = Field(
        default_factory=list,
        description="若文件出現無法直接對應至既有 JSON 欄位的特殊規定或模糊處，於此警示人工複核",
    )
    confidence: Literal["high", "medium", "low"] = Field(
        default="high", description="模型對本次結構化萃取完整度與正確性的信心程度"
    )
