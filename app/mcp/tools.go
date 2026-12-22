// Package mcp 的工具注册与 handler。
//
// 这里只用 SDK 的低层 server.AddTool：go-sdk v1.8.0 的泛型 AddTool 会把
// input schema 校验失败打包成 CallToolResult{IsError:true}（mcp/server.go
// toolForErr 中的 applySchema 分支），而 design.md §4 要求这类参数错误是
// JSON-RPC invalid_params。故用显式 InputSchema（与 §4 逐字一致）+ 自校验，
// 参数错误返回真实 *jsonrpc.Error(-32602)；业务失败仍由 SetError 变成
// isError=true 的工具结果。
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"todo-mcp/app/store"
)

// 工具的 input schema（前五个逐字对齐 design.md §4.1~§4.5；archive/unarchive
// 为 2026-11-26 归档功能新增，与 idSchema 同构）。
const createTaskSchema = `{
  "type": "object",
  "properties": {
    "title":       { "type": "string", "minLength": 1, "maxLength": 500, "description": "任务标题（必填）" },
    "description": { "type": "string", "maxLength": 5000, "description": "任务详情（可选）" },
    "parent_id":   { "type": "string", "description": "父任务 id（可选，2026-12-11 父子任务）：挂为该任务的子任务；单层口径——父必须是顶层任务且未完成、未归档，否则报错；缺省=顶层任务" },
    "priority":    { "type": "integer", "enum": [0, 1, 2, 3], "default": 0, "description": "优先级：0=无 1=低 2=中 3=高" },
    "due_at":      { "type": "string", "format": "date-time", "description": "到期时间，RFC3339（可选）" },
    "start_at":    { "type": "string", "format": "date-time", "description": "开始日期，RFC3339（可选；日历按开始~到期区间上历）" },
    "recurrence":  { "type": "string", "description": "定时/重复规则，5 段 cron「分 时 日 月 周」（可选；如 0 9 * * 1-5 = 工作日 9:00）。日历按规则在可见窗口内展开各次发生日" },
    "run_at":      { "type": "string", "format": "date-time", "description": "单次定时执行时刻，RFC3339（可选；如 2026-12-25T09:00:00+08:00）。到点由 GUI 调起 AI 助手会话执行该任务" },
    "values":      { "type": "object", "additionalProperties": true, "description": "自定义字段值：键=字段名，值按字段类型（文本=string、数字=number、日期=RFC3339、单选=string、多选=string 数组），见 list_fields" }
  },
  "required": ["title"],
  "additionalProperties": false
}`

const listTasksSchema = `{
  "type": "object",
  "properties": {
    "status":   { "type": "integer", "enum": [0, 1, 2], "description": "筛选状态：0=待开始 1=进行中 2=已完成（缺省=不过滤）" },
    "archived": { "type": "boolean", "description": "归档筛选（2026-11-26 归档功能）：true=只看已归档；缺省/false=只看未归档（归档任务默认不出现在列表里）" },
    "parent_id": { "type": "string", "description": "父子筛选（2026-12-11 父子任务）：传任务 id=只取其直接子任务；传 \"null\"=只取顶层任务；缺省=不过滤" },
    "limit":    { "type": "integer", "minimum": 1, "maximum": 200, "default": 50, "description": "分页大小，上限 200" },
    "offset":   { "type": "integer", "minimum": 0, "default": 0, "description": "分页偏移" },
    "filter":   { "type": "array", "maxItems": 10, "items": {
                   "type": "object",
                   "properties": {
                     "field": { "type": "string", "description": "字段：内置名（title/description/priority/due_at/start_at/recurrence/status/created_at/completed_at）或自定义字段名" },
                     "op":    { "type": "string", "enum": ["eq", "contains", "gt", "lt", "is", "has", "before", "after", "not_after", "empty", "not_empty"], "description": "操作符，按字段类型限制（见 list_fields）；not_after=为空或不晚于（NULL 或 ≤，可表达「已开始」）" },
                     "value": { "description": "比较值：文本/选项=string，数字=number，日期=RFC3339；empty/not_empty 省略" }
                   },
                   "required": ["field", "op"],
                   "additionalProperties": false
                 }, "description": "字段筛选条件（AND 语义）" },
    "sort":     { "type": "array", "maxItems": 3, "items": {
                   "type": "object",
                   "properties": {
                     "field": { "type": "string", "description": "排序字段（同 filter.field 语义）" },
                     "desc":  { "type": "boolean", "default": false, "description": "true=降序" }
                   },
                   "required": ["field"],
                   "additionalProperties": false
                 }, "description": "排序键（缺省=固定排序）" },
    "group_by": { "type": "string", "description": "分组字段；设置后返回 groups（此时 limit/offset 不生效）" }
  },
  "additionalProperties": false
}`

const updateTaskSchema = `{
  "type": "object",
  "properties": {
    "id":          { "type": "string", "description": "任务 id（必填）" },
    "title":       { "type": "string", "minLength": 1, "maxLength": 500, "description": "新标题（可选）" },
    "description": { "type": ["string", "null"], "maxLength": 5000, "description": "新详情；传 null 清空（可选）" },
    "priority":    { "type": "integer", "enum": [0, 1, 2, 3], "description": "新优先级（可选）" },
    "due_at":      { "type": ["string", "null"], "format": "date-time", "description": "新到期时间；传 null 清除到期（可选）" },
    "start_at":    { "type": ["string", "null"], "format": "date-time", "description": "新开始日期；传 null 清除（可选）" },
    "recurrence":  { "type": ["string", "null"], "description": "新定时规则，5 段 cron「分 时 日 月 周」；传 null（或空串）清除定时（可选）" },
    "run_at":      { "type": ["string", "null"], "format": "date-time", "description": "新单次定时执行时刻，RFC3339；传 null 清除，改值重置已触发标记（可选）" },
    "parent_id":   { "type": ["string", "null"], "description": "换父（可选，2026-12-11 父子任务）：任务 id=挂到该父任务下；null=回到顶层；目标须是顶层任务且未完成、未归档，且本任务无子任务（否则会形成三层）" },
    "values":      { "type": ["object", "null"], "additionalProperties": true, "description": "自定义字段值：键=字段名，值按字段类型；传 null 清空某字段值（可选）" }
  },
  "required": ["id"],
  "additionalProperties": false
}`

const idSchema = `{
  "type": "object",
  "properties": { "id": { "type": "string", "description": "任务 id（必填）" } },
  "required": ["id"],
  "additionalProperties": false
}`

// maxLimit 与 design.md §4.2 的分页上限一致；store.List 也独立钳制。
const maxLimit = 200

// invalidParams 构造真正的 JSON-RPC invalid_params（-32602）协议错误。
func invalidParams(format string, args ...any) error {
	return &jsonrpc.Error{
		Code:    jsonrpc.CodeInvalidParams,
		Message: fmt.Sprintf(format, args...),
	}
}

// readOnlyHint 构造只读工具注解（2026-12-16 R1）：不修改环境的查询类工具。
func readOnlyHint() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: true}
}

// destructiveHint 构造破坏性工具注解（2026-12-16 R1）：物理删除、不可恢复，
// 支持注解的客户端可在调用前二次确认。
func destructiveHint() *mcp.ToolAnnotations {
	destructive := true
	return &mcp.ToolAnnotations{DestructiveHint: &destructive}
}

func resolveSchema(raw string) *jsonschema.Resolved {
	var schema jsonschema.Schema
	if err := json.Unmarshal([]byte(raw), &schema); err != nil {
		panic(fmt.Errorf("解析工具 schema 失败: %w", err))
	}
	resolved, err := schema.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
	if err != nil {
		panic(fmt.Errorf("构建工具 schema 失败: %w", err))
	}
	return resolved
}

// toolRegistry 是工具定义的有序集合：stdio 注册与 GUI 内 AI 引擎（app/ai）
// 消费同一份定义，保证「MCP 自洽」的语义一致。
type toolRegistry struct {
	defs []*ToolDef
}

func (r *toolRegistry) add(def *ToolDef) {
	r.defs = append(r.defs, def)
}

// ToolDef 是与传输层解耦的工具定义：对外（schema/描述）给 MCP client 看，
// 对内（invoke）供进程内直调。
type ToolDef struct {
	Name        string
	Description string
	// InputSchema 是 advertise 给 MCP client 的 JSON Schema 原文（与
	// design.md §4 逐字一致；数值边界作为给 agent 的文档提示保留）。
	InputSchema string
	// Annotations 是 2026-12-16 协作增强（R1）的 MCP 工具注解：
	// ReadOnlyHint（查询类）与 DestructiveHint（删除类）给支持注解的
	// 客户端做调用前确认/展示的提示。纯提示、零语义变更；nil = 无注解，
	// GUI 内 AI 引擎（app/ai）进程内直调不受影响。
	Annotations *mcp.ToolAnnotations
	// invoke 是擦除类型后的执行入口，内部走与 stdio 完全相同的「校验 →
	// 解码 → 业务执行 → 打包」管道。错误分两类：
	//   - *jsonrpc.Error（-32602）：参数错误，stdio 下作为协议错误返回，
	//     进程内调用方把它当作「模型传参不对」回喂给模型；
	//   - 其余 error：业务失败，stdio 下变成 isError=true 的工具结果。
	invoke func(ctx context.Context, args json.RawMessage) (json.RawMessage, error)
}

// BuildToolDefs 构建全部工具定义（顺序 = 注册顺序，即对外文档顺序）。
// GUI 内 AI 引擎与 stdio server 共享这一份，是「MCP 自洽」的唯一真源。
func BuildToolDefs(repo *store.TaskRepo) []*ToolDef {
	reg := &toolRegistry{}
	buildToolRegistry(repo, reg)
	return reg.defs
}

// InvokeTool 按名执行工具（进程内直调入口，stdio 之外的唯一执行路径）。
// 未知名按协议错误处理，与 MCP「工具不存在」口径一致。
func InvokeTool(ctx context.Context, defs []*ToolDef, name string, args json.RawMessage) (json.RawMessage, error) {
	for _, def := range defs {
		if def.Name == name {
			return def.invoke(ctx, args)
		}
	}
	return nil, invalidParams("未知工具: %s", name)
}

// addTypedTool 在本项目内复刻官方泛型 handler 的“校验 → 解码 → 调用 →
// 打包 structuredContent”流程，只把参数错误的出口换成协议错误。
// validation 与 schema 分离：design.md §4.2 要求 limit>200 由代码钳制并回显
// （不报错），因此 advertise 的 schema 保留 maximum/minimum 作为给 agent 的
// 文档提示，协议校验副本则去掉数值边界，钳制交给 handler。
func addTypedTool[In, Out any](
	reg *toolRegistry,
	name, description, schema, validation string,
	validate func(In) error,
	run func(context.Context, In) (Out, error),
	annotations ...*mcp.ToolAnnotations,
) {
	resolved := resolveSchema(validation)
	var anno *mcp.ToolAnnotations
	if len(annotations) > 0 {
		anno = annotations[0]
	}
	reg.add(&ToolDef{
		Name:        name,
		Description: description,
		InputSchema: schema,
		Annotations: anno,
		invoke: func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var decoded any = map[string]any{}
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &decoded); err != nil {
					return nil, invalidParams("参数不是合法 JSON: %v", err)
				}
			}
			if err := resolved.Validate(decoded); err != nil {
				return nil, invalidParams("参数校验失败: %v", err)
			}

			var in In
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &in); err != nil {
					return nil, invalidParams("参数解码失败: %v", err)
				}
			}
			if validate != nil {
				if err := validate(in); err != nil {
					return nil, err
				}
			}

			out, err := run(ctx, in)
			if err != nil {
				return nil, err
			}
			data, err := json.Marshal(out)
			if err != nil {
				return nil, fmt.Errorf("序列化工具出参失败: %w", err)
			}
			return data, nil
		},
	})
}

// listValidationSchema 生成 list_tasks 的协议校验副本：仅去掉 limit/offset
// 的数值边界（minimum/maximum），保留类型与其它约束；advertise 仍用原文。
func listValidationSchema() string {
	var schema map[string]any
	if err := json.Unmarshal([]byte(listTasksSchema), &schema); err != nil {
		panic(fmt.Errorf("解析 list_tasks schema 失败: %w", err))
	}
	properties := schema["properties"].(map[string]any)
	for _, name := range []string{"limit", "offset"} {
		property := properties[name].(map[string]any)
		delete(property, "minimum")
		delete(property, "maximum")
	}
	data, err := json.Marshal(schema)
	if err != nil {
		panic(fmt.Errorf("序列化 list_tasks 校验 schema 失败: %w", err))
	}
	return string(data)
}

// businessError 把 store 的错误映射为中文工具错误；找不到 id 的错误已由
// store 提供“未找到任务 {id}”，原文返回以免重复包装。
func businessError(action string, err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return err
	}
	return fmt.Errorf("%s: %w", action, err)
}

// registerTools 把全部工具定义挂到 stdio server：定义构建（buildToolRegistry）
// 与协议外壳（registerDef）分离，GUI 内 AI 引擎复用同一份定义。
func registerTools(server *mcp.Server, repo *store.TaskRepo) {
	for _, def := range BuildToolDefs(repo) {
		registerDef(server, def)
	}
}

// registerDef 把一个定义挂到 server 上：-32602 协议错误与业务错误
// （isError=true）在此分流，成功结果以 Content + StructuredContent 双载。
func registerDef(server *mcp.Server, def *ToolDef) {
	server.AddTool(&mcp.Tool{
		Name:        def.Name,
		Description: def.Description,
		InputSchema: json.RawMessage(def.InputSchema),
		Annotations: def.Annotations,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var raw json.RawMessage
		if req.Params != nil {
			raw = req.Params.Arguments
		}
		data, err := def.invoke(ctx, raw)
		if err != nil {
			var protoErr *jsonrpc.Error
			if errors.As(err, &protoErr) {
				return nil, protoErr
			}
			result := &mcp.CallToolResult{}
			result.SetError(err)
			return result, nil
		}
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: string(data)}},
			StructuredContent: json.RawMessage(data),
		}, nil
	})
}

// buildToolRegistry 构建注册表：design.md §4 的五个 + 2026-11-26 归档两个
// （archive_task / unarchive_task），其后是字段/文件/图片/动态/批量工具。
func buildToolRegistry(repo *store.TaskRepo, reg *toolRegistry) {
	addTypedTool(reg, "create_task", "创建一条待办任务", createTaskSchema, createTaskSchema,
		func(in createInput) error {
			if blankTitle(in.Title) {
				return invalidParams("任务标题不能为空白")
			}
			if tooLong(in.Title, 500) {
				return invalidParams("任务标题不能超过 500 字符")
			}
			if in.Description != nil && tooLong(*in.Description, 5000) {
				return invalidParams("任务详情不能超过 5000 字符")
			}
			if in.DueAt != nil {
				if _, err := parseRFC3339(*in.DueAt); err != nil {
					return invalidParams("到期时间必须是合法 RFC3339: %v", err)
				}
			}
			if in.StartAt != nil {
				if _, err := parseRFC3339(*in.StartAt); err != nil {
					return invalidParams("开始日期必须是合法 RFC3339: %v", err)
				}
			}
			if in.Recurrence != nil {
				if err := store.ValidateRecurrence(in.Recurrence); err != nil {
					return invalidParams("%v", err)
				}
			}
			if in.RunAt != nil {
				if _, err := parseRFC3339(*in.RunAt); err != nil {
					return invalidParams("单次执行时间必须是合法 RFC3339: %v", err)
				}
			}
			return nil
		},
		func(_ context.Context, in createInput) (taskOut, error) {
			var dueAt, startAt *int64
			if in.DueAt != nil {
				millis, err := parseRFC3339(*in.DueAt)
				if err != nil {
					return taskOut{}, invalidParams("到期时间必须是合法 RFC3339: %v", err)
				}
				dueAt = &millis
			}
			if in.StartAt != nil {
				millis, err := parseRFC3339(*in.StartAt)
				if err != nil {
					return taskOut{}, invalidParams("开始日期必须是合法 RFC3339: %v", err)
				}
				startAt = &millis
			}
			var runAt *int64
			if in.RunAt != nil {
				millis, err := parseRFC3339(*in.RunAt)
				if err != nil {
					return taskOut{}, invalidParams("单次执行时间必须是合法 RFC3339: %v", err)
				}
				runAt = &millis
			}
			task, err := repo.Create(store.TaskInput{
				Title:       in.Title,
				Description: in.Description,
				ParentID:    in.ParentID,
				Priority:    in.Priority,
				DueAt:       dueAt,
				StartAt:     startAt,
				Recurrence:  in.Recurrence,
				RunAt:       runAt,
				Values:      in.Values,
			})
			if err != nil {
				return taskOut{}, businessError("创建任务失败", err)
			}
			return newTaskOut(task), nil
		})

	addTypedTool(reg, "list_tasks",
		"查询任务列表：支持状态/优先级筛选、任意字段筛选（filter）、按字段排序（sort）、按字段分组（group_by）。无 filter/sort/group_by 时行为与固定排序一致（未完成在前、到期升序无到期排后、优先级降序）",
		listTasksSchema,
		listValidationSchema(),
		nil,
		func(_ context.Context, in listInput) (listOut, error) {
			query := toListQuery(in)
			result, err := repo.Query(query)
			if err != nil {
				return listOut{}, businessError("查询任务失败", err)
			}
			return resultToOut(result, query), nil
		},
		readOnlyHint())
	addTypedTool(reg, "update_task", "部分更新任务：只修改出现的字段，未出现的字段保持原值", updateTaskSchema, updateTaskSchema,
		func(in updateInput) error {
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
		func(_ context.Context, in updateInput) (taskOut, error) {
			task, err := repo.Update(in.ID, in.Patch)
			if err != nil {
				return taskOut{}, businessError("更新任务失败", err)
			}
			return newTaskOut(task), nil
		})

	addTypedTool(reg, "complete_task", "将任务标记为已完成（status=2，记录 completed_at）。父任务存在未完成子任务时拒绝并列出（2026-12-11 父子任务）",
		idSchema,
		idSchema,
		nil,
		func(_ context.Context, in idInput) (taskOut, error) {
			task, err := repo.Complete(in.ID)
			if err != nil {
				return taskOut{}, businessError("完成任务失败", err)
			}
			return newTaskOut(task), nil
		})

	addTypedTool(reg, "start_task",
		"将待开始任务标记为进行中（status=1）。新建任务默认待开始(0)，点开始或 agent 认领后进入进行中；已完成的任务不能直接开始",
		idSchema,
		idSchema,
		nil,
		func(_ context.Context, in idInput) (taskOut, error) {
			task, err := repo.StartTask(in.ID)
			if err != nil {
				return taskOut{}, businessError("开始任务失败", err)
			}
			return newTaskOut(task), nil
		})

	addTypedTool(reg, "reopen_task",
		"撤销完成：任务回到待开始(status=0)，completed_at 置空；已归档任务一并退出归档（幂等）",
		idSchema,
		idSchema,
		nil,
		func(_ context.Context, in idInput) (taskOut, error) {
			task, err := repo.Reopen(in.ID)
			if err != nil {
				return taskOut{}, businessError("撤销完成失败", err)
			}
			return newTaskOut(task), nil
		})

	addTypedTool(reg, "archive_task",
		"归档一条已完成的任务（归档后从常规列表隐去，进入已归档视图；幂等，重复调用不重写时间戳）",
		idSchema,
		idSchema,
		nil,
		func(_ context.Context, in idInput) (taskOut, error) {
			task, err := repo.Archive(in.ID)
			if err != nil {
				return taskOut{}, businessError("归档任务失败", err)
			}
			if _, err := repo.GenerateArchiveDoc(); err != nil {
				return taskOut{}, businessError("生成归档知识文档失败", err)
			}
			return newTaskOut(task), nil
		})

	addTypedTool(reg, "unarchive_task",
		"取消归档：任务回到已完成列表（幂等）",
		idSchema,
		idSchema,
		nil,
		func(_ context.Context, in idInput) (taskOut, error) {
			task, err := repo.Unarchive(in.ID)
			if err != nil {
				return taskOut{}, businessError("取消归档失败", err)
			}
			if _, err := repo.GenerateArchiveDoc(); err != nil {
				return taskOut{}, businessError("生成归档知识文档失败", err)
			}
			return newTaskOut(task), nil
		})

	addTypedTool(reg, "remove_task", "删除任务（物理删除，不可恢复）。删除父任务时级联删除其全部子任务（含各子附件与动态），出参 removed_subtasks 报告级联数量（2026-12-11 父子任务）",
		idSchema,
		idSchema,
		nil,
		func(_ context.Context, in idInput) (taskOut, error) {
			// 级联数量在删除前取（单用户桌面应用，无并发窗口）；0 = 无子任务，
			// 出参省略 removed_subtasks 字段。
			_, subtaskCount, err := repo.SubtaskProgress(in.ID)
			if err != nil {
				return taskOut{}, businessError("查询子任务失败", err)
			}
			task, err := repo.Remove(in.ID)
			if err != nil {
				return taskOut{}, businessError("删除任务失败", err)
			}
			out := newTaskOut(task)
			if subtaskCount > 0 {
				out.RemovedSubtasks = &subtaskCount
			}
			return out, nil
		},
		destructiveHint(),
	)

	registerFieldTools(reg, repo)
	registerFileTools(reg, repo)
	registerImageTools(reg, repo)
	registerCollabTools(reg, repo)
	registerBatchTools(reg, repo)
	registerNoteTools(reg, repo)
}
