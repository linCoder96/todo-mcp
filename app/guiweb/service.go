// Package guiweb 是 GUI 模式的 web 前端装配（Wails v3 + 系统 WebView2），
// 替换 Viva 自绘层。app/store 与 app/mcp 是不变层，本包只做绑定与 DTO。
//
// 与旧 app/gui 同一条红线：本包没有包级 init() 副作用——窗口、WebView2、
// goroutine 一律只在 Run() 内部创建（wails 包自身唯一的 init 是
// runtime.LockOSThread，无窗口资源，--mcp 模式安全；实测见 cmd/todoweb 回归）。
package guiweb

import (
	"fmt"
	"log"
	"sync"
	"time"

	"todo-mcp/app/store"
)

// FieldDTO 自定义字段的 wire 形状。store.Field.Options 是非导出类型
// (*optionsJSON)，直接绑定会序列化成空对象，故此处展开为 Choices；
// 与 app/mcp/dto.go 同一套「每个协议面一个 DTO」的模式。
type FieldDTO struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Display  string   `json:"display"`
	Choices  []string `json:"choices,omitempty"`
	Position int      `json:"position"`
}

// MobileInfoDTO 移动端扫码访问的连接信息（设置页展示）：
// URL 已含访问令牌；QRPNG 是首选 URL 的二维码 data URI（生成失败为空串）。
// URL/QRPNG 按候选网卡一一对应（URLs[i] ↔ QRPNGs[i]），供首选 IP 不可达时切换。
type MobileInfoDTO struct {
	Addr   string   `json:"addr"`
	URL    string   `json:"url"`
	Token  string   `json:"token"`
	QRPNG  string   `json:"qr_png"`
	URLs   []string `json:"urls,omitempty"`
	QRPNGs []string `json:"qr_pngs,omitempty"`
}

// fieldDTO store.Field → wire。
func fieldDTO(f *store.Field) *FieldDTO {
	return &FieldDTO{
		ID:       f.ID,
		Name:     f.Name,
		Type:     string(f.Type),
		Display:  string(f.Display),
		Choices:  f.Choices(),
		Position: f.Position,
	}
}

// TaskService 绑定给前端的服务：清单页全功能（M1）。
//
// 语义与旧 GUI 同源：筛选/排序/分组/搜索全部下推 store.Query(ListQuery)
// （旧 GUI 的 buildQuery 只拼参数，web 前端照抄这个分工，零语义重实现）；
// Tab→基础过滤的映射（全部/进行中/已完成/归档）由前端完成。
type TaskService struct {
	repo *store.TaskRepo

	// notify 在写入后向所有窗口广播「tasks:changed」，由 gui.Run 注入
	//（服务先于 application.New 构造，事件循环启动后才可能被调用）。
	notify func()

	// quit 真正退出进程（更新安装完成后延迟调用 app.Quit；gui.Run 注入）。
	// 托盘常驻下关窗只隐藏，更新重启必须走真退出。
	quit func()

	// appVersion 构建版本（-X main.version 注入；本地构建为空串）。
	appVersion string

	// skillsDir AI 技能目录（<数据目录>/skills；gui.Run 注入）。空串 = 技能
	// 功能不可用（bindings 返回空清单、引擎不注入）。
	skillsDir string

	// 冷启动测量（M0）：第一次数据查询即首屏数据就绪。
	bootMu   sync.Mutex
	bootAt   time.Time
	bootOnce bool
}

// NewTaskService 构造服务；boot 计时起点 = 进程启动时刻。
func NewTaskService(repo *store.TaskRepo, bootAt time.Time) *TaskService {
	return &TaskService{repo: repo, bootAt: bootAt}
}

// QueryTasks 增强查询：Tab 状态筛选 + FilterCond（AND ≤10）+ 排序 + 分组 +
// 即时搜索（标题/描述 OR），全部由 store 执行，语义与旧 GUI 逐字一致。
func (s *TaskService) QueryTasks(q store.ListQuery) (*store.ListResult, error) {
	s.bootMark()
	return s.repo.Query(q)
}

// GetTask 取单条任务（行内编辑回填、M2 编辑弹窗预填）。
func (s *TaskService) GetTask(id string) (*store.Task, error) {
	return s.repo.Get(id)
}

// ListFields 自定义字段列表（列显隐、行内编辑、筛选面板共用）。
func (s *TaskService) ListFields() ([]*FieldDTO, error) {
	fields, err := s.repo.ListFields()
	if err != nil {
		return nil, err
	}
	dtos := make([]*FieldDTO, 0, len(fields))
	for _, f := range fields {
		dtos = append(dtos, fieldDTO(f))
	}
	return dtos, nil
}

// QuickCreate 快捷新建（只填标题，其余字段走行内编辑/编辑弹窗）。
func (s *TaskService) QuickCreate(title string) (*store.Task, error) {
	task, err := s.repo.Create(store.TaskInput{Title: title})
	if err != nil {
		return nil, err
	}
	s.changed()
	return task, nil
}

// CreateTask 完整入参新建（M2 编辑弹窗用；M1 仅快捷新建走 QuickCreate）。
func (s *TaskService) CreateTask(in store.TaskInput) (*store.Task, error) {
	task, err := s.repo.Create(in)
	if err != nil {
		return nil, err
	}
	s.changed()
	return task, nil
}

// UpdateTask 部分更新（三态补丁，语义见 store.TaskPatch；行内编辑共用）。
func (s *TaskService) UpdateTask(id string, patch store.TaskPatch) (*store.Task, error) {
	task, err := s.repo.Update(id, patch)
	if err != nil {
		return nil, err
	}
	s.changed()
	return task, nil
}

// ToggleDone 完成 / 重开（行内圆钮与批量操作共用语义；幂等）。
func (s *TaskService) ToggleDone(id string, done bool) (*store.Task, error) {
	task, err := s.completeOrReopen(id, done)
	if err != nil {
		return nil, err
	}
	s.changed()
	return task, nil
}

// StartTask 把待开始任务标记为进行中（三态 status=1）；GUI 行内「开始」按钮入口。
func (s *TaskService) StartTask(id string) (*store.Task, error) {
	task, err := s.repo.StartTask(id)
	if err != nil {
		return nil, err
	}
	s.changed()
	return task, nil
}

// Archive / Unarchive 归档与取消（归档 Tab 的进出，幂等）。
func (s *TaskService) Archive(id string) (*store.Task, error) {
	task, err := s.repo.Archive(id)
	if err != nil {
		return nil, err
	}
	s.changed()
	return task, nil
}

func (s *TaskService) Unarchive(id string) (*store.Task, error) {
	task, err := s.repo.Unarchive(id)
	if err != nil {
		return nil, err
	}
	s.changed()
	return task, nil
}

// Remove 删除任务（不幂等；前端需确认，删除后行消失）。
func (s *TaskService) Remove(id string) error {
	if _, err := s.repo.Remove(id); err != nil {
		return err
	}
	s.changed()
	return nil
}

// completeOrReopen ToggleDone 的 repo 分派（批量循环复用）。
func (s *TaskService) completeOrReopen(id string, done bool) (*store.Task, error) {
	if done {
		return s.repo.Complete(id)
	}
	return s.repo.Reopen(id)
}

// 批量操作（行多选）：Go 侧逐条执行，失败即停并带序号回报；
// 与旧 GUI 的批量完成/归档/取消归档/删除同一动作集合。
func (s *TaskService) BatchComplete(ids []string) error {
	return s.batch(ids, func(id string) error { _, err := s.repo.Complete(id); return err })
}
func (s *TaskService) BatchReopen(ids []string) error {
	return s.batch(ids, func(id string) error { _, err := s.repo.Reopen(id); return err })
}
func (s *TaskService) BatchArchive(ids []string) error {
	return s.batch(ids, func(id string) error { _, err := s.repo.Archive(id); return err })
}
func (s *TaskService) BatchUnarchive(ids []string) error {
	return s.batch(ids, func(id string) error { _, err := s.repo.Unarchive(id); return err })
}
func (s *TaskService) BatchRemove(ids []string) error {
	return s.batch(ids, func(id string) error { _, err := s.repo.Remove(id); return err })
}

func (s *TaskService) batch(ids []string, op func(id string) error) error {
	for i, id := range ids {
		if err := op(id); err != nil {
			return fmt.Errorf("第 %d 项(%s…)失败: %w", i+1, id[:min(8, len(id))], err)
		}
	}
	s.changed()
	return nil
}

// CreateField 新建自定义字段（列设置面板内）。
func (s *TaskService) CreateField(in store.FieldInput) (*FieldDTO, error) {
	f, err := s.repo.CreateField(in)
	if err != nil {
		return nil, err
	}
	s.changed()
	return fieldDTO(f), nil
}

// UpdateField 修改自定义字段（三态补丁，type 不可变）。
func (s *TaskService) UpdateField(id string, patch store.FieldPatch) (*FieldDTO, error) {
	f, err := s.repo.UpdateField(id, patch)
	if err != nil {
		return nil, err
	}
	s.changed()
	return fieldDTO(f), nil
}

// RemoveField 删除自定义字段（其字段值一并清除，store 层行为）。
func (s *TaskService) RemoveField(id string) (*FieldDTO, error) {
	f, err := s.repo.RemoveField(id)
	if err != nil {
		return nil, err
	}
	s.changed()
	return fieldDTO(f), nil
}

// LoadPrefs 读取视图偏好（Tab/筛选条件/排序/分组；损坏按无偏好处理）。
func (s *TaskService) LoadPrefs() (*store.ViewPrefs, error) {
	return s.repo.LoadViewPrefs()
}

// SavePrefs 全量覆盖写入视图偏好（UPSERT）。列显隐是前端本地态
// （localStorage），不进 prefs——与旧 GUI 一致（列显隐不持久化）。
// 不广播 tasks:changed：前端保存后自行按新偏好重查。
func (s *TaskService) SavePrefs(p *store.ViewPrefs) error {
	return s.repo.SaveViewPrefs(p)
}

// MobileInfo 返回移动端扫码访问的连接信息与二维码 PNG（设置页展示）。
// 移动端服务未启动（异常场景）时返回 nil；前端按未启用兜底。
func (s *TaskService) MobileInfo() (*MobileInfoDTO, error) {
	if mobileCache == nil {
		return nil, nil
	}
	return mobileInfoDTO(), nil
}

// MobileRegenerate 重新生成移动端访问令牌并重启服务（设置页按钮）：
// 旧 URL/二维码立即失效（同网段拿到旧地址的设备被 401 挡住），新配对
// 落库重启不丢。移动端服务未启动（异常场景）时返回错误，前端 toast 提示。
func (s *TaskService) MobileRegenerate() (*MobileInfoDTO, error) {
	if mobileSrv == nil {
		return nil, fmt.Errorf("移动端服务未启动，无法重新生成令牌")
	}
	info, err := mobileSrv.Regenerate()
	if err != nil {
		return nil, fmt.Errorf("重新生成移动端令牌失败: %w", err)
	}
	if err := s.repo.SaveMobileConfig(&store.MobileConfig{Token: info.Token, Port: info.Port}); err != nil {
		// 服务已切到新令牌，落库失败只影响下次启动（回退未配对），记日志即可。
		log.Printf("保存移动端配对失败: %v", err)
	}
	setMobileCache(info)
	log.Printf("MOBILE regenerated url=%s", info.URL)
	return mobileInfoDTO(), nil
}

// mobileInfoDTO 由当前缓存构造 wire DTO（mobileCache 非 nil 前提下调用）。
func mobileInfoDTO() *MobileInfoDTO {
	return &MobileInfoDTO{
		Addr:   mobileCache.info.Addr,
		URL:    mobileCache.info.URL,
		Token:  mobileCache.info.Token,
		QRPNG:  mobileCache.qr,
		URLs:   mobileCache.info.URLs,
		QRPNGs: mobileCache.qrs,
	}
}

// Log 前端日志通道：window.onerror / unhandledrejection 上报到 Go 侧 stderr，
// web 壳没有 devtools 时的排障手段（正式版保留）。
func (s *TaskService) Log(line string) {
	log.Printf("FE %s", line)
}

// bootMark 首次数据查询时打冷启动标记（M0 埋点保留）。
func (s *TaskService) bootMark() {
	s.bootMu.Lock()
	if !s.bootOnce {
		s.bootOnce = true
		log.Printf("BOOT first-query at %dms", time.Since(s.bootAt).Milliseconds())
	}
	s.bootMu.Unlock()
}

// changed 广播数据变化；notify 未注入时静默（仅测试场景）。
func (s *TaskService) changed() {
	if s.notify != nil {
		s.notify()
	}
}

// ---------- M2：动态评论与附件 ----------

// commentAuthorSelf 是 GUI 侧评论的作者名（MCP 侧缺省 AI，collab_tools.go 口径）。
const commentAuthorSelf = "我"

// Comments 任务动态时间线（升序，详情抽屉用）。
func (s *TaskService) Comments(taskID string) ([]*store.TaskComment, error) {
	return s.repo.Comments(taskID)
}

// AddComment GUI 侧发动态（来源 gui、作者「我」；空白校验在 store 层）。
func (s *TaskService) AddComment(taskID, body string) error {
	if _, err := s.repo.AddComment(taskID, store.CommentSourceGUI, commentAuthorSelf, body); err != nil {
		return err
	}
	s.changed()
	return nil
}

// AddImageBytes 粘贴的截图等内存字节直存（png/jpg 嗅探在 store 层）。
func (s *TaskService) AddImageBytes(taskID, name string, data []byte) (*store.TaskImage, error) {
	img, err := s.repo.AddImageBytes(taskID, name, data)
	if err != nil {
		return nil, err
	}
	s.changed()
	return img, nil
}

// AddImageFile 磁盘图片文件入库（拖放/文件选择，复制进图片目录）。
func (s *TaskService) AddImageFile(taskID, path string) (*store.TaskImage, error) {
	img, err := s.repo.AddImageFile(taskID, path)
	if err != nil {
		return nil, err
	}
	s.changed()
	return img, nil
}

// RemoveImage 删除图片附件（行文件与磁盘文件一并清，store 层行为）。
func (s *TaskService) RemoveImage(taskID, imageID string) error {
	if err := s.repo.RemoveImage(taskID, imageID); err != nil {
		return err
	}
	s.changed()
	return nil
}

// AddFileCopy 文件附件（copy 模式：复制进附件目录，src 不受移动/删除影响）。
func (s *TaskService) AddFileCopy(taskID, path string) (*store.TaskFile, error) {
	f, err := s.repo.AddFileCopy(taskID, path)
	if err != nil {
		return nil, err
	}
	s.changed()
	return f, nil
}

// AddFileRef 文件附件（ref 模式：只存引用不复制，src 移走后不可读）。
func (s *TaskService) AddFileRef(taskID, path string) (*store.TaskFile, error) {
	f, err := s.repo.AddFileRef(taskID, path)
	if err != nil {
		return nil, err
	}
	s.changed()
	return f, nil
}

// AddFileBytes 文件附件（字节来源：剪贴板粘贴的资源管理器文件等，拷贝模式）。
func (s *TaskService) AddFileBytes(taskID, name string, data []byte) (*store.TaskFile, error) {
	f, err := s.repo.AddFileBytes(taskID, name, data)
	if err != nil {
		return nil, err
	}
	s.changed()
	return f, nil
}

// RemoveFile 删除文件附件（copy 模式磁盘文件一并清）。
func (s *TaskService) RemoveFile(taskID, fileID string) error {
	if err := s.repo.RemoveFile(taskID, fileID); err != nil {
		return err
	}
	s.changed()
	return nil
}

// AttachmentPath 附件磁盘路径（/attachment 路由按它读文件；不做删除/写操作）。
// kind：image / file。
func (s *TaskService) AttachmentPath(kind, taskID, storedName string) (string, error) {
	if kind == "image" {
		return s.repo.ImagePath(taskID, storedName)
	}
	if kind == "file" {
		return s.repo.FilePath(taskID, storedName)
	}
	return "", fmt.Errorf("未知附件类型 %q", kind)
}

// ---------- M3：日历与仪表盘 ----------

// CalendarRange 日历可见区间的任务（本地日期零点由前端按视图构造，UTC 毫秒入参）。
// 语义：截止日/开始日/完成日任一落区间内，或任务区间覆盖可见范围，都算命中。
func (s *TaskService) CalendarRange(fromMs, toMs int64) ([]*store.Task, error) {
	return s.repo.ListCalendarRange(fromMs, toMs)
}

// Stats 仪表盘概览（未归档统计 + 归档数 + 优先级分布）。
func (s *TaskService) Stats() (*store.TaskStats, error) {
	return s.repo.Stats(time.Now())
}

// ListAllTasks 仪表盘分维度图表用：按内置固定排序取全部未归档任务
// （与 Viva 版 refreshDashboard 的 repo.List(TaskFilter{}, RowCeiling, 0) 同源）。
func (s *TaskService) ListAllTasks() ([]*store.Task, error) {
	return s.repo.List(store.TaskFilter{}, store.RowCeiling, 0)
}
