package store

import (
	"fmt"
	"strconv"
	"strings"
)

// 任务定时规则（2026-12-15）：tasks.recurrence 存的是一份**标准 5 段 cron**
// 表达式 `分 时 日 月 周`（零依赖手写解析，与前端 frontend/src/recurrence.ts
// 共用同一份 5 段语义文档）。
//
// 两端分工：
//   - 本文件（Go）只做**结构校验**：段数、字符白名单、各字段取值与范围是否合法，
//     用于挡 AI/MCP 写进来的脏数据（写库前调用，非法即中文报错）。
//   - 前端（TS）做**完整语义**：匹配某日、算下次发生、简易↔cron 互转、日历展开。
//
// 取值范围（各字段独立）：
//   分 0-59 | 时 0-23 | 日 1-31 | 月 1-12 | 周 0-7（0 与 7 均为周日）
// 每段允许：`*`、单值、范围 `a-b`、步长 `/n`（`*/n` 或 `a-b/n` 或 `a/n`）、
// 逗号列表（可混用上述形式，如 `1,3-5,10-20/2`）。
//
// 不做的事（与前端一致，避免两端行为漂移）：不解析月份/星期英文缩写（只认
// 数字），不物化发生行，不处理「日 与 周 同时非 * 」时的标准 OR 语义之外的特例
// （匹配由前端做，校验只保证表达式本身合法）。

// cronFieldSpec 描述一个 cron 字段的取值范围与中文名（供校验与错误文案共用）。
type cronFieldSpec struct {
	name string
	min  int
	max  int
}

// cronFieldSpecs 依次对应 分 时 日 月 周 五段。
var cronFieldSpecs = []cronFieldSpec{
	{"分钟", 0, 59},
	{"小时", 0, 23},
	{"日", 1, 31},
	{"月", 1, 12},
	{"星期", 0, 7},
}

// ValidateRecurrence 校验一份定时规则。nil 或空串合法（= 未定时，清除口径）；
// 非空则须是合法 5 段 cron。错误文案为中文，直接回给 GUI/MCP 调用方。
// 导出：store 的写路径（Create/Update）与 MCP 层都调用它做前置校验。
func ValidateRecurrence(recurrence *string) error {
	if recurrence == nil {
		return nil
	}
	expr := strings.TrimSpace(*recurrence)
	if expr == "" {
		return nil
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return fmt.Errorf("定时规则须为 5 段 cron（分 时 日 月 周），当前 %d 段：%q", len(fields), expr)
	}
	for i, field := range fields {
		if err := validateCronField(field, cronFieldSpecs[i]); err != nil {
			return err
		}
	}
	return nil
}

// validateCronField 校验单个字段：逗号切分为多个子项，逐项校验。
func validateCronField(field string, spec cronFieldSpec) error {
	if field == "" {
		return fmt.Errorf("%s 段为空", spec.name)
	}
	for _, item := range strings.Split(field, ",") {
		if err := validateCronItem(item, spec); err != nil {
			return err
		}
	}
	return nil
}

// validateCronItem 校验一项：`*` / `*/n` / 单值 / `a-b` / `a-b/n` / `a/n`。
func validateCronItem(item string, spec cronFieldSpec) error {
	if item == "" {
		return fmt.Errorf("%s 段含空项", spec.name)
	}

	// 拆步长：base[/step]。步长只允许出现一次。
	base, stepStr, hasStep := strings.Cut(item, "/")
	if hasStep {
		if strings.Contains(stepStr, "/") {
			return fmt.Errorf("%s 段 %q 步长格式错误", spec.name, item)
		}
		step, err := strconv.Atoi(stepStr)
		if err != nil || step <= 0 {
			return fmt.Errorf("%s 段 %q 步长须为正整数", spec.name, item)
		}
	}

	if base == "*" {
		return nil // `*` 或 `*/n` 均合法（n>0 已校验）
	}

	// 范围 a-b 或单值 a。
	lo, hi, isRange := strings.Cut(base, "-")
	low, err := parseCronInt(lo, spec, item)
	if err != nil {
		return err
	}
	if isRange {
		high, err := parseCronInt(hi, spec, item)
		if err != nil {
			return err
		}
		if low > high {
			return fmt.Errorf("%s 段 %q 范围起止颠倒", spec.name, item)
		}
	}
	return nil
}

// parseCronInt 解析并校验单值在 [min,max] 内。
func parseCronInt(text string, spec cronFieldSpec, item string) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("%s 段 %q 含非法数字 %q", spec.name, item, text)
	}
	if value < spec.min || value > spec.max {
		return 0, fmt.Errorf("%s 段 %q 取值 %d 超出范围 %d-%d", spec.name, item, value, spec.min, spec.max)
	}
	return value, nil
}
