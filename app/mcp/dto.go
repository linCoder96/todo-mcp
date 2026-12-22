// Package mcp 的 DTO（design.md §4 / design-viva.md §6.2 / 2026-11-24 自定义字段）。
// 入参只描述协议形状；业务校验在 tools.go，SQL 只存在于 app/store。
package mcp

import (
	"encoding/json"
	"strings"
	"time"

	"todo-mcp/app/store"
)

// createInput 对应 create_task 入参；values 为自定义字段值（对象键=字段名）。
type createInput struct {
	Title       string  `json:"title"`
	Description *string `json:"description,omitempty"`
	// ParentID 是挂靠的父任务 id（2026-12-11 父子任务）；缺省 = 顶层任务。
	// 单层口径由 store 校验（父须顶层/未完成/未归档）。
	ParentID *string                    `json:"parent_id,omitempty"`
	Priority int                        `json:"priority,omitempty"`
	DueAt    *string                    `json:"due_at,omitempty"`
	StartAt  *string                    `json:"start_at,omitempty"`
	// Recurrence 是定时规则（2026-12-15）：5 段 cron；缺省 = 未定时。
	Recurrence *string `json:"recurrence,omitempty"`
	// RunAt 是单次定时执行时刻（2026-12-22）：RFC3339；到点由 GUI 调起 AI 助手会话执行。
	RunAt  *string                    `json:"run_at,omitempty"`
	Values map[string]json.RawMessage `json:"values,omitempty"`
}

// listInput 对应 list_tasks 入参；缺省 limit/offset 由 handler 填默认值。
// filter/sort/group_by 直接复用 store 的类型（协议形状一致）。
type listInput struct {
	Status   *int  `json:"status,omitempty"`
	Priority *int  `json:"priority,omitempty"`
	Archived *bool `json:"archived,omitempty"`
	// ParentID 是父子筛选（2026-12-11）：任务 id = 只取其直接子任务；
	// "null" = 只取顶层任务；缺省 = 不过滤父子。
	ParentID *string            `json:"parent_id,omitempty"`
	Limit    *int               `json:"limit,omitempty"`
	Offset   *int               `json:"offset,omitempty"`
	Filter   []store.FilterCond `json:"filter,omitempty"`
	Sort     []store.SortKey    `json:"sort,omitempty"`
	GroupBy  *string            `json:"group_by,omitempty"`
}

// updateInput 必须自定义解码：store.TaskPatch 有自己的 UnmarshalJSON，
// 直接嵌入会让外层结构也继承它而丢掉 id。这里先用 map 取 id，再把完整
// JSON 交给 TaskPatch，复用其“缺席 / 显式 null / 新值”三态语义。
type updateInput struct {
	ID    string
	Patch store.TaskPatch
}

func (in *updateInput) UnmarshalJSON(data []byte) error {
	var envelope struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return err
	}
	var patch store.TaskPatch
	if err := json.Unmarshal(data, &patch); err != nil {
		return err
	}
	in.ID = envelope.ID
	in.Patch = patch
	return nil
}

// idInput 对应 complete_task / remove_task 入参。
type idInput struct {
	ID string `json:"id"`
}

// batchCreateInput 对应 batch_create 入参：一次建多条任务（2026-12-09 批量）。
type batchCreateInput struct {
	Tasks []createInput `json:"tasks"`
}

// batchUpdateInput 对应 batch_update 入参：把同一份 patch 应用到多个 id
// （省去 AI 逐条 update_task 的往返）。patch 三态语义与 update_task 一致。
type batchUpdateInput struct {
	IDs   []string `json:"ids"`
	Patch store.TaskPatch
}

func (in *batchUpdateInput) UnmarshalJSON(data []byte) error {
	var envelope struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return err
	}
	var patch store.TaskPatch
	if err := json.Unmarshal(data, &patch); err != nil {
		return err
	}
	in.IDs = envelope.IDs
	in.Patch = patch
	return nil
}

// batchIDsInput 对应 batch_complete / batch_remove 入参：多个 id。
type batchIDsInput struct {
	IDs []string `json:"ids"`
}

// batchItemOut 是批量操作里单条的结果：每条独立成败，互不影响。
type batchItemOut struct {
	OK    bool     `json:"ok"`
	ID    string   `json:"id,omitempty"`
	Task  *taskOut `json:"task,omitempty"`
	Error string   `json:"error,omitempty"`
}

// batchOut 对应批量工具出参：succeeded/failed 计数 + 每条明细（保持入参顺序）。
type batchOut struct {
	Total     int            `json:"total"`
	Succeeded int            `json:"succeeded"`
	Failed    int            `json:"failed"`
	Results   []batchItemOut `json:"results"`
}

// addCommentInput 对应 add_comment 入参（2026-12-08 任务动态）；
// author 缺省 AI，显示在 GUI 动态时间线里。
type addCommentInput struct {
	ID     string  `json:"id"`
	Body   string  `json:"body"`
	Author *string `json:"author,omitempty"`
}

// commentOut 是任务动态对象出参（2026-12-08 任务动态）。
type commentOut struct {
	ID        string `json:"id"`
	TaskID    string `json:"task_id"`
	Author    string `json:"author"`
	Source    string `json:"source"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

// listCommentsOut 对应 list_comments 出参（按创建先后升序）。
type listCommentsOut struct {
	Comments []commentOut `json:"comments"`
}

// statsOut 对应 get_stats 出参（2026-12-08 任务统计）：未归档为总口径，
// 与 GUI 仪表盘一致；by_priority 键固定 none/low/medium/high。
type statsOut struct {
	Total      int            `json:"total"`
	Active     int            `json:"active"`
	Completed  int            `json:"completed"`
	Overdue    int            `json:"overdue"`
	DueToday   int            `json:"due_today"`
	Archived   int            `json:"archived"`
	ByPriority map[string]int `json:"by_priority"`
}

// taskOut 是任务对象出参；时间与可空字段统一为 string|null。
// Values 是自定义字段值（协议形状原样透传）；无值时空对象（非 null）。
// Images 是图片附件元数据（2026-11-26）；无图时空数组（非 null）。
// Files 是文件附件元数据（2026-11-26）；无文件时空数组（非 null）。
type taskOut struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Description *string `json:"description"`
	// ParentID 是父任务 id（2026-12-11 父子任务）：null = 顶层任务。
	ParentID    *string `json:"parent_id"`
	Priority    int     `json:"priority"`
	DueAt       *string `json:"due_at"`
	StartAt     *string `json:"start_at"`
	// Recurrence 是定时规则（2026-12-15）：5 段 cron；null = 未定时。
	Recurrence  *string `json:"recurrence"`
	// RunAt 是单次定时执行时刻（2026-12-22，RFC3339）；null = 非单次定时。
	RunAt      *string `json:"run_at"`
	// RunFiredAt 是单次定时已触发时刻（RFC3339）；null = 尚未触发。
	RunFiredAt *string `json:"run_fired_at"`
	Status     int     `json:"status"`
	ArchivedAt  *string `json:"archived_at"`
	CompletedAt *string `json:"completed_at"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
	// RemovedSubtasks 仅 remove_task 出现（2026-12-11）：级联删除的子任务数量。
	RemovedSubtasks *int                       `json:"removed_subtasks,omitempty"`
	Values          map[string]json.RawMessage `json:"values"`
	Images          []imageOut                 `json:"images"`
	Files           []fileOut                  `json:"files"`
}

// imageOut 是 taskOut.images 的一项；文件本体在数据库目录 images/<任务id>/ 下，
// 出参不暴露磁盘路径（对本机 agent 无意义，读文件经 GUI 或按 id 运维）。
type imageOut struct {
	ID        string `json:"id"`
	FileName  string `json:"file_name"`
	Mime      string `json:"mime"`
	Size      int64  `json:"size"`
	CreatedAt string `json:"created_at"`
}

// fileOut 是 taskOut.files 的一项。copy 模式文件本体在数据库目录
// files/<任务id>/ 下；ref 模式 Kind="ref"、SrcPath 为源文件绝对路径（引用），
// 不暴露 StoredName（指应用数据目录内部文件名，跨进程无意义）。
type fileOut struct {
	ID        string `json:"id"`
	FileName  string `json:"file_name"`
	Kind      string `json:"kind"` // copy=已拷贝，ref=引用地址
	SrcPath   string `json:"src_path,omitempty"`
	Size      int64  `json:"size"`
	CreatedAt string `json:"created_at"`
}

// listOut 对应 list_tasks 出参；total 是当前筛选条件下的总数。
// 分组模式 Tasks 为空、Groups 有值；平铺反之。
type listOut struct {
	Total  int        `json:"total"`
	Limit  int        `json:"limit"`
	Offset int        `json:"offset"`
	Tasks  []taskOut  `json:"tasks"`
	Groups []groupOut `json:"groups,omitempty"`
}

// groupOut 是分组模式下的一个组。
type groupOut struct {
	Key   string    `json:"key"`
	Label string    `json:"label"`
	Total int       `json:"total"`
	Tasks []taskOut `json:"tasks"`
}

// newTaskOut 把 store 层的 epoch 毫秒时间转成 UTC RFC3339Nano 字符串。
func newTaskOut(task *store.Task) taskOut {
	values := task.Values
	if values == nil {
		values = map[string]json.RawMessage{}
	}
	return taskOut{
		ID:          task.ID,
		Title:       task.Title,
		Description: task.Description,
		ParentID:    task.ParentID,
		Priority:    task.Priority,
		DueAt:       millisToRFC3339(task.DueAt),
		StartAt:     millisToRFC3339(task.StartAt),
		Recurrence:  task.Recurrence,
		RunAt:       millisToRFC3339(task.RunAt),
		RunFiredAt:  millisToRFC3339(task.RunFiredAt),
		Status:      task.Status,
		ArchivedAt:  millisToRFC3339(task.ArchivedAt),
		CompletedAt: millisToRFC3339(task.CompletedAt),
		CreatedAt:   formatMillis(task.CreatedAt),
		UpdatedAt:   formatMillis(task.UpdatedAt),
		Values:      values,
		Images:      newImageOuts(task.Images),
		Files:       newFileOuts(task.Files),
	}
}

// newImageOuts 把存储层图片元数据转为出参形状；无图时空数组（非 null）。
func newImageOuts(images []store.TaskImage) []imageOut {
	out := make([]imageOut, 0, len(images))
	for _, img := range images {
		out = append(out, imageOut{
			ID:        img.ID,
			FileName:  img.FileName,
			Mime:      img.Mime,
			Size:      img.Size,
			CreatedAt: formatMillis(img.CreatedAt),
		})
	}
	return out
}

// newFileOuts 把存储层文件元数据转为出参形状；无文件时空数组（非 null）。
func newFileOuts(files []store.TaskFile) []fileOut {
	out := make([]fileOut, 0, len(files))
	for _, file := range files {
		out = append(out, fileOut{
			ID:        file.ID,
			FileName:  file.FileName,
			Kind:      string(file.Kind),
			SrcPath:   file.SrcPath,
			Size:      file.Size,
			CreatedAt: formatMillis(file.CreatedAt),
		})
	}
	return out
}

func newTaskOuts(tasks []*store.Task) []taskOut {
	out := make([]taskOut, 0, len(tasks))
	for _, task := range tasks {
		out = append(out, newTaskOut(task))
	}
	return out
}

// newCommentOut 把存储层动态映射为协议出参。
func newCommentOut(comment *store.TaskComment) commentOut {
	return commentOut{
		ID:        comment.ID,
		TaskID:    comment.TaskID,
		Author:    comment.Author,
		Source:    comment.Source,
		Body:      comment.Body,
		CreatedAt: formatMillis(comment.CreatedAt),
	}
}

func newCommentOuts(comments []*store.TaskComment) []commentOut {
	out := make([]commentOut, 0, len(comments))
	for _, comment := range comments {
		out = append(out, newCommentOut(comment))
	}
	return out
}

// fieldOut 是字段对象出参（内置 + 自定义统一形状）。
type fieldOut struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Display  string   `json:"display"`
	Options  []string `json:"options,omitempty"`
	Position int      `json:"position"`
	Builtin  bool     `json:"builtin"`
}

// listFieldsOut 对应 list_fields 出参。
type listFieldsOut struct {
	Fields []fieldOut `json:"fields"`
}

// createFieldInput 对应 create_field 入参。
type createFieldInput struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Display  *string  `json:"display,omitempty"`
	Options  []string `json:"options,omitempty"`
	Position *int     `json:"position,omitempty"`
}

// updateFieldInput 对应 update_field 入参。
type updateFieldInput struct {
	ID       string   `json:"id"`
	Name     *string  `json:"name,omitempty"`
	Display  *string  `json:"display,omitempty"`
	Options  []string `json:"options,omitempty"` // nil=不改；传空对象数组不可能（[]string(nil)），需显式三态
	Position *int     `json:"position,omitempty"`
}

// newFieldOut 映射 store.Field 为协议出参。
func newFieldOut(field *store.Field, builtin bool) fieldOut {
	out := fieldOut{
		ID:       field.ID,
		Name:     field.Name,
		Type:     string(field.Type),
		Display:  string(field.Display),
		Position: field.Position,
		Builtin:  builtin,
	}
	if field.Type == store.FieldTypeSingleSelect || field.Type == store.FieldTypeMultiSelect {
		out.Options = field.Choices()
	}
	return out
}

// newFieldOuts 映射全部（含内置）。
func newFieldOuts(fields []*store.Field) []fieldOut {
	builtins := make([]fieldOut, 0, len(builtinFieldMeta))
	for _, meta := range builtinFieldMeta {
		builtins = append(builtins, newFieldOut(meta, true))
	}
	out := make([]fieldOut, 0, len(fields)+len(builtins))
	out = append(out, builtins...)
	for _, field := range fields {
		out = append(out, newFieldOut(field, false))
	}
	return out
}

// builtinFieldMeta 是内置字段的元数据（list_fields 出参用；store 的 builtinFields
// 不导出字段细节，这里声明协议侧副本，Type 用 store.FieldType 保证一致）。
var builtinFieldMeta = []*store.Field{
	{ID: "title", Name: "标题", Type: store.FieldTypeText, Display: store.DisplayPlain},
	{ID: "description", Name: "描述", Type: store.FieldTypeText, Display: store.DisplayPlain},
	{ID: "priority", Name: "优先级", Type: store.FieldTypeNumber, Display: store.DisplayPlain},
	{ID: "due_at", Name: "到期时间", Type: store.FieldTypeDate, Display: store.DisplayPlain},
	{ID: "start_at", Name: "开始日期", Type: store.FieldTypeDate, Display: store.DisplayPlain},
	{ID: "recurrence", Name: "定时", Type: store.FieldTypeText, Display: store.DisplayPlain},
	{ID: "status", Name: "状态", Type: store.FieldTypeNumber, Display: store.DisplayPlain},
	{ID: "archived_at", Name: "归档时间", Type: store.FieldTypeDate, Display: store.DisplayPlain},
	{ID: "completed_at", Name: "完成时间", Type: store.FieldTypeDate, Display: store.DisplayPlain},
}

func millisToRFC3339(millis *int64) *string {
	if millis == nil {
		return nil
	}
	return new(time.UnixMilli(*millis).UTC().Format(time.RFC3339Nano))
}

func formatMillis(millis int64) string {
	return time.UnixMilli(millis).UTC().Format(time.RFC3339Nano)
}

// parseRFC3339 接受任意合法 RFC3339（含偏移），归一化为 UTC epoch 毫秒。
func parseRFC3339(value string) (int64, error) {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return 0, err
	}
	return parsed.UnixMilli(), nil
}

// blankTitle / tooLong 是 schema minLength/maxLength 之外的权威应用校验：
// minLength=1 不拒绝纯空白，且 handler 不能假设客户端按 schema 计数字符。
func blankTitle(title string) bool {
	return strings.TrimSpace(title) == ""
}

func tooLong(value string, limit int) bool {
	return len([]rune(value)) > limit
}
