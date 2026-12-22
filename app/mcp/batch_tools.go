package mcp

import (
	"context"

	"todo-mcp/app/store"
)

// 批量工具（2026-12-09 方向B3）：一次请求处理多条任务，减少 AI 逐条调用的
// 往返。MCP 层循环调用既有 repo 方法，不新增 store 语义；每条独立成败，单条
// 失败不影响其余，结果按入参顺序逐条回显（含 ok/id/task 或 error）。
const batchCreateSchema = `{
  "type": "object",
  "properties": {
    "tasks": { "type": "array", "minItems": 1, "maxItems": 100, "items": {
      "type": "object",
      "properties": {
        "title":       { "type": "string", "minLength": 1, "maxLength": 500, "description": "任务标题（必填）" },
        "description": { "type": "string", "maxLength": 5000, "description": "任务详情（可选）" },
        "priority":    { "type": "integer", "enum": [0, 1, 2, 3], "default": 0, "description": "优先级：0=无 1=低 2=中 3=高" },
        "due_at":      { "type": "string", "format": "date-time", "description": "到期时间，RFC3339（可选）" },
        "start_at":    { "type": "string", "format": "date-time", "description": "开始日期，RFC3339（可选）" },
        "recurrence":  { "type": "string", "description": "定时/重复规则，5 段 cron「分 时 日 月 周」（可选；如 0 9 * * 1-5）" },
        "run_at":      { "type": "string", "format": "date-time", "description": "单次定时执行时刻，RFC3339（可选；到点由 GUI 调起 AI 助手会话执行）" },
        "values":      { "type": "object", "additionalProperties": true, "description": "自定义字段值，见 list_fields" }
      },
      "required": ["title"],
      "additionalProperties": false
    }, "description": "要创建的任务列表（1~100 条）" }
  },
  "required": ["tasks"],
  "additionalProperties": false
}`

const batchUpdateSchema = `{
  "type": "object",
  "properties": {
    "ids":        { "type": "array", "minItems": 1, "maxItems": 200, "items": { "type": "string" }, "description": "要更新的任务 id 列表（1~200 个）" },
    "title":       { "type": "string", "minLength": 1, "maxLength": 500, "description": "新标题（可选）" },
    "description": { "type": ["string", "null"], "maxLength": 5000, "description": "新详情；传 null 清空（可选）" },
    "priority":    { "type": "integer", "enum": [0, 1, 2, 3], "description": "新优先级（可选）" },
    "due_at":      { "type": ["string", "null"], "format": "date-time", "description": "新到期时间；传 null 清除（可选）" },
    "start_at":    { "type": ["string", "null"], "format": "date-time", "description": "新开始日期；传 null 清除（可选）" },
    "recurrence":  { "type": ["string", "null"], "description": "新定时规则，5 段 cron；传 null（或空串）清除定时（可选）" },
    "run_at":      { "type": ["string", "null"], "format": "date-time", "description": "新单次定时执行时刻，RFC3339；传 null 清除（可选）" },
    "values":      { "type": ["object", "null"], "additionalProperties": true, "description": "自定义字段值；传 null 清空某字段值（可选）" }
  },
  "required": ["ids"],
  "additionalProperties": false
}`

const batchIDsSchema = `{
  "type": "object",
  "properties": {
    "ids": { "type": "array", "minItems": 1, "maxItems": 200, "items": { "type": "string" }, "description": "任务 id 列表（1~200 个）" }
  },
  "required": ["ids"],
  "additionalProperties": false
}`

// batchMaxItems 与 batchUpdateSchema/batchIDsSchema 的 maxItems 对齐；batch_create 上限 100。
const (
	batchCreateMax = 100
	batchUpdateMax = 200
)

// registerBatchTools 注册三个批量工具。批量语义在 MCP 层编排：不引入新 store
// 调用形态，单条失败降级为该条 error，不打断整批（与逐条调用的净效果一致）。
func registerBatchTools(reg *toolRegistry, repo *store.TaskRepo) {
	addTypedTool(reg, "batch_create", "一次创建多条任务（1~100 条）：每条独立成败，单条失败不影响其余",
		batchCreateSchema, batchCreateSchema,
		func(in batchCreateInput) error {
			if len(in.Tasks) == 0 {
				return invalidParams("tasks 不能为空")
			}
			if len(in.Tasks) > batchCreateMax {
				return invalidParams("tasks 一次最多 %d 条", batchCreateMax)
			}
			for i, t := range in.Tasks {
				if blankTitle(t.Title) {
					return invalidParams("第 %d 条任务标题不能为空白", i+1)
				}
				if tooLong(t.Title, 500) {
					return invalidParams("第 %d 条任务标题不能超过 500 字符", i+1)
				}
				if t.Description != nil && tooLong(*t.Description, 5000) {
					return invalidParams("第 %d 条任务详情不能超过 5000 字符", i+1)
				}
				if t.DueAt != nil {
					if _, err := parseRFC3339(*t.DueAt); err != nil {
						return invalidParams("第 %d 条到期时间必须是合法 RFC3339: %v", i+1, err)
					}
				}
				if t.StartAt != nil {
					if _, err := parseRFC3339(*t.StartAt); err != nil {
						return invalidParams("第 %d 条开始日期必须是合法 RFC3339: %v", i+1, err)
					}
				}
				if t.Recurrence != nil {
					if err := store.ValidateRecurrence(t.Recurrence); err != nil {
						return invalidParams("第 %d 条%v", i+1, err)
					}
				}
				if t.RunAt != nil {
					if _, err := parseRFC3339(*t.RunAt); err != nil {
						return invalidParams("第 %d 条单次执行时间必须是合法 RFC3339: %v", i+1, err)
					}
				}
			}
			return nil
		},
		func(_ context.Context, in batchCreateInput) (batchOut, error) {
			out := batchOut{Total: len(in.Tasks), Results: make([]batchItemOut, 0, len(in.Tasks))}
			for _, t := range in.Tasks {
				item := batchItemOut{OK: false}
				var dueAt, startAt, runAt *int64
				if t.DueAt != nil {
					millis, err := parseRFC3339(*t.DueAt)
					if err != nil {
						item.Error = "到期时间必须是合法 RFC3339"
						out.Results = append(out.Results, item)
						continue
					}
					dueAt = &millis
				}
				if t.StartAt != nil {
					millis, err := parseRFC3339(*t.StartAt)
					if err != nil {
						item.Error = "开始日期必须是合法 RFC3339"
						out.Results = append(out.Results, item)
						continue
					}
					startAt = &millis
				}
				if t.RunAt != nil {
					millis, err := parseRFC3339(*t.RunAt)
					if err != nil {
						item.Error = "单次执行时间必须是合法 RFC3339"
						out.Results = append(out.Results, item)
						continue
					}
					runAt = &millis
				}
				task, err := repo.Create(store.TaskInput{
					Title:       t.Title,
					Description: t.Description,
					Priority:    t.Priority,
					DueAt:       dueAt,
					StartAt:     startAt,
					Recurrence:  t.Recurrence,
					RunAt:       runAt,
					Values:      t.Values,
				})
				if err != nil {
					item.Error = businessError("创建任务失败", err).Error()
					out.Results = append(out.Results, item)
					continue
				}
				item.OK = true
				item.ID = task.ID
				o := newTaskOut(task)
				item.Task = &o
				out.Succeeded++
				out.Results = append(out.Results, item)
			}
			out.Failed = out.Total - out.Succeeded
			return out, nil
		})

	addTypedTool(reg, "batch_update", "把同一份更新应用到多个任务（1~200 个）：每条独立成败，单条失败不影响其余",
		batchUpdateSchema, batchUpdateSchema,
		func(in batchUpdateInput) error {
			if len(in.IDs) == 0 {
				return invalidParams("ids 不能为空")
			}
			if len(in.IDs) > batchUpdateMax {
				return invalidParams("ids 一次最多 %d 个", batchUpdateMax)
			}
			patch := in.Patch
			if patch.Title != nil {
				if *patch.Title == nil {
					return invalidParams("任务标题不能为 null")
				}
				if blankTitle(**patch.Title) {
					return invalidParams("任务标题不能为空白")
				}
				if tooLong(**patch.Title, 500) {
					return invalidParams("任务标题不能超过 500 字符")
				}
			}
			if patch.Description != nil && *patch.Description != nil && tooLong(**patch.Description, 5000) {
				return invalidParams("任务详情不能超过 5000 字符")
			}
			if patch.Priority != nil {
				if *patch.Priority == nil {
					return invalidParams("优先级不能为 null")
				}
				priority := **patch.Priority
				if priority < 0 || priority > 3 {
					return invalidParams("优先级必须是 0、1、2、3 之一")
				}
			}
			if patch.DueAt != nil && *patch.DueAt != nil {
				if _, err := parseRFC3339(**patch.DueAt); err != nil {
					return invalidParams("到期时间必须是合法 RFC3339: %v", err)
				}
			}
			if patch.StartAt != nil && *patch.StartAt != nil {
				if _, err := parseRFC3339(**patch.StartAt); err != nil {
					return invalidParams("开始日期必须是合法 RFC3339: %v", err)
				}
			}
			if patch.Recurrence != nil && *patch.Recurrence != nil {
				if err := store.ValidateRecurrence(*patch.Recurrence); err != nil {
					return invalidParams("%v", err)
				}
			}
			if patch.RunAt != nil && *patch.RunAt != nil {
				if _, err := parseRFC3339(**patch.RunAt); err != nil {
					return invalidParams("单次执行时间必须是合法 RFC3339: %v", err)
				}
			}
			return nil
		},
		func(_ context.Context, in batchUpdateInput) (batchOut, error) {
			out := batchOut{Total: len(in.IDs), Results: make([]batchItemOut, 0, len(in.IDs))}
			for _, id := range in.IDs {
				item := batchItemOut{}
				task, err := repo.Update(id, in.Patch)
				if err != nil {
					item.Error = businessError("更新任务失败", err).Error()
					out.Results = append(out.Results, item)
					continue
				}
				item.OK = true
				item.ID = id
				o := newTaskOut(task)
				item.Task = &o
				out.Succeeded++
				out.Results = append(out.Results, item)
			}
			out.Failed = out.Total - out.Succeeded
			return out, nil
		})

	addTypedTool(reg, "batch_complete", "把多个任务标记为已完成（1~200 个）：每条独立成败",
		batchIDsSchema, batchIDsSchema,
		nil,
		func(_ context.Context, in batchIDsInput) (batchOut, error) {
			out := batchOut{Total: len(in.IDs), Results: make([]batchItemOut, 0, len(in.IDs))}
			for _, id := range in.IDs {
				item := batchItemOut{}
				task, err := repo.Complete(id)
				if err != nil {
					item.Error = businessError("完成任务失败", err).Error()
					out.Results = append(out.Results, item)
					continue
				}
				item.OK = true
				item.ID = id
				o := newTaskOut(task)
				item.Task = &o
				out.Succeeded++
				out.Results = append(out.Results, item)
			}
			out.Failed = out.Total - out.Succeeded
			return out, nil
		})
}
