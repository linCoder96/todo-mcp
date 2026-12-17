// Markdown 笔记的 MCP 工具（2026-12-17，6 个：create/list/get/update/remove/search）。
// 数据是真实 .md 文件目录（store.Note*），GUI 与 MCP 共用同一份；与任务无关联。
package mcp

import (
	"context"
	"strings"

	"todo-mcp/app/store"
)

const createNoteSchema = `{
  "type": "object",
  "properties": {
    "folder":  { "type": "string", "description": "所在文件夹相对路径，空=根目录" },
    "name":    { "type": "string", "description": "笔记名（不含 .md，自动补后缀）" },
    "content": { "type": "string", "description": "Markdown 正文，可空" }
  },
  "required": ["name"],
  "additionalProperties": false
}`

const listNotesSchema = `{
  "type": "object",
  "properties": {},
  "additionalProperties": false
}`

const getNoteSchema = `{
  "type": "object",
  "properties": {
    "folder": { "type": "string", "description": "所在文件夹相对路径，空=根目录" },
    "name":   { "type": "string", "description": "笔记名（不含 .md）" }
  },
  "required": ["name"],
  "additionalProperties": false
}`

const updateNoteSchema = `{
  "type": "object",
  "properties": {
    "folder":     { "type": "string", "description": "所在文件夹相对路径，空=根目录" },
    "name":       { "type": "string", "description": "笔记名（不含 .md）" },
    "content":    { "type": "string", "description": "新正文（可选；缺省=不改，给值=整篇覆盖）" },
    "new_name":   { "type": "string", "description": "新笔记名（可选，不含 .md）" },
    "new_folder": { "type": "string", "description": "新文件夹相对路径（可选；传空串=移到根目录）" }
  },
  "required": ["name"],
  "additionalProperties": false
}`

const removeNoteSchema = `{
  "type": "object",
  "properties": {
    "folder": { "type": "string", "description": "所在文件夹相对路径，空=根目录" },
    "name":   { "type": "string", "description": "笔记名（不含 .md）" }
  },
  "required": ["name"],
  "additionalProperties": false
}`

const searchNotesSchema = `{
  "type": "object",
  "properties": {
    "query": { "type": "string", "description": "检索词（匹配标题或正文，大小写不敏感）" }
  },
  "required": ["query"],
  "additionalProperties": false
}`

type createNoteInput struct {
	Folder  string `json:"folder"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

type getNoteInput struct {
	Folder string `json:"folder"`
	Name   string `json:"name"`
}

type updateNoteInput struct {
	Folder    string  `json:"folder"`
	Name      string  `json:"name"`
	Content   *string `json:"content"`
	NewName   *string `json:"new_name"`
	NewFolder *string `json:"new_folder"`
}

type searchNotesInput struct {
	Query string `json:"query"`
}

// noteOut 是 get_note / update_note 的出参。
type noteOut struct {
	Folder  string `json:"folder"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

// noteRemovedOut 是 remove_note 的出参（已移入 .trash/）。
type noteRemovedOut struct {
	Folder string `json:"folder"`
	Name   string `json:"name"`
}

// notesOut 是 search_notes 的出参。
type notesOut struct {
	Notes []store.NoteEntry `json:"notes"`
}

// validateNoteName 校验笔记名必填且非空白（其余字符校验由 store 权威执行）。
func validateNoteName(name string) error {
	if strings.TrimSpace(name) == "" {
		return invalidParams("笔记名不能为空")
	}
	return nil
}

// registerNoteTools 注册六个笔记工具。
func registerNoteTools(reg *toolRegistry, repo *store.TaskRepo) {
	addTypedTool(reg, "create_note",
		"新建一篇 Markdown 笔记（真实 .md 文件；已存在同名笔记报错）",
		createNoteSchema, createNoteSchema,
		func(in createNoteInput) error {
			return validateNoteName(in.Name)
		},
		func(_ context.Context, in createNoteInput) (store.NoteEntry, error) {
			entry, err := repo.CreateNote(in.Folder, in.Name, in.Content)
			if err != nil {
				return store.NoteEntry{}, businessError("创建笔记失败", err)
			}
			return *entry, nil
		})

	addTypedTool(reg, "list_notes",
		"列出全部笔记与文件夹（folders 相对路径，notes 含 folder/name/size/modTime）",
		listNotesSchema, listNotesSchema,
		nil,
		func(_ context.Context, _ struct{}) (*store.NoteTree, error) {
			tree, err := repo.ListNoteTree()
			if err != nil {
				return nil, businessError("读取笔记列表失败", err)
			}
			return tree, nil
		},
		readOnlyHint())

	addTypedTool(reg, "get_note",
		"读取一篇 Markdown 笔记正文（UTF-8 或 GBK 文本）",
		getNoteSchema, getNoteSchema,
		func(in getNoteInput) error {
			return validateNoteName(in.Name)
		},
		func(_ context.Context, in getNoteInput) (noteOut, error) {
			content, err := repo.ReadNote(in.Folder, in.Name)
			if err != nil {
				return noteOut{}, businessError("读取笔记失败", err)
			}
			// 回显规范名：store 落盘前会 TrimSpace 文件夹与笔记名，出参须与磁盘一致
			return noteOut{
				Folder:  strings.TrimSpace(in.Folder),
				Name:    strings.TrimSpace(in.Name),
				Content: content,
			}, nil
		},
		readOnlyHint())

	addTypedTool(reg, "update_note",
		"更新 Markdown 笔记：整篇覆盖正文（content 缺席=不改），可同时重命名（new_name）或移动文件夹（new_folder，空串=根目录）",
		updateNoteSchema, updateNoteSchema,
		func(in updateNoteInput) error {
			if err := validateNoteName(in.Name); err != nil {
				return err
			}
			if in.NewName != nil && strings.TrimSpace(*in.NewName) == "" {
				return invalidParams("新笔记名不能为空白")
			}
			return nil
		},
		func(_ context.Context, in updateNoteInput) (noteOut, error) {
			folder, name := strings.TrimSpace(in.Folder), strings.TrimSpace(in.Name)
			if in.NewName != nil || in.NewFolder != nil {
				newName := ""
				if in.NewName != nil {
					newName = strings.TrimSpace(*in.NewName)
				}
				newFolder := ""
				if in.NewFolder != nil {
					newFolder = strings.TrimSpace(*in.NewFolder)
					if newFolder == "" {
						newFolder = store.NoteRootFolder // 空串=移到根目录（store 的空串语义是「不改」）
					}
				}
				if err := repo.RenameNote(folder, name, newName, newFolder); err != nil {
					return noteOut{}, businessError("重命名笔记失败", err)
				}
				if newName != "" {
					name = newName
				}
				if in.NewFolder != nil {
					folder = strings.TrimSpace(*in.NewFolder)
				}
			}
			if in.Content != nil {
				if err := repo.SaveNote(folder, name, *in.Content); err != nil {
					return noteOut{}, businessError("保存笔记失败", err)
				}
			}
			content, err := repo.ReadNote(folder, name)
			if err != nil {
				return noteOut{}, businessError("读取笔记失败", err)
			}
			return noteOut{Folder: strings.TrimSpace(folder), Name: name, Content: content}, nil
		})

	addTypedTool(reg, "remove_note",
		"删除一篇 Markdown 笔记（移入笔记目录的 .trash/，可恢复）",
		removeNoteSchema, removeNoteSchema,
		func(in getNoteInput) error {
			return validateNoteName(in.Name)
		},
		func(_ context.Context, in getNoteInput) (noteRemovedOut, error) {
			if err := repo.DeleteNote(in.Folder, in.Name); err != nil {
				return noteRemovedOut{}, businessError("删除笔记失败", err)
			}
			return noteRemovedOut{Folder: in.Folder, Name: in.Name}, nil
		})

	addTypedTool(reg, "search_notes",
		"全文检索 Markdown 笔记（匹配标题或正文，大小写不敏感）",
		searchNotesSchema, searchNotesSchema,
		func(in searchNotesInput) error {
			if strings.TrimSpace(in.Query) == "" {
				return invalidParams("检索词不能为空")
			}
			return nil
		},
		func(_ context.Context, in searchNotesInput) (notesOut, error) {
			entries, err := repo.SearchNotes(in.Query)
			if err != nil {
				return notesOut{}, businessError("检索笔记失败", err)
			}
			if entries == nil {
				entries = []store.NoteEntry{}
			}
			return notesOut{Notes: entries}, nil
		},
		readOnlyHint())
}
