package store

// 任务状态三态（2026-12-10 从两态 0=进行中/1=已完成 扩展）。
// 状态机：新建 → 待开始(0) →[点开始/agent 更新]→ 进行中(1) →[完成]→ 已完成(2)；
// 已完成 →[重开]→ 待开始(0)。完成记 completed_at，归档只接受已完成。
const (
	StatusPending    int = 0 // 待开始（新建默认）
	StatusInProgress int = 1 // 进行中
	StatusDone       int = 2 // 已完成
)
