// 通知的纯逻辑（零 IO、零 DOM、零 Vue）：通知规范化、AI 回复摘要、旧通知
// 去重、堆叠上限裁剪、重试输入推导。与 nlparse.ts / chat-logic.ts 同一套
// 纪律：入口只依赖入参，不碰 store/网络/DOM。
// 测试见 __tests__/notification-logic.test.ts。

// 通知类型：error=错误、ok=成功、info=信息、reminder=到期提醒（常驻）、
// reply=AI 回复就绪（常驻，面板关闭时）。
export type NotificationKind = "error" | "ok" | "info" | "reminder" | "reply";

// 通知操作入口：点击后执行回调并移除该通知（如「去更新」「查看回复」）。
export interface NotificationAction {
    label: string;
    run: () => void;
}

// 通知结构化模型：kind 决定配色与图标；sticky（常驻）类不自动消失，等用户
// 关闭或点操作入口。action 可空。
export interface Notification {
    id: number;
    kind: NotificationKind;
    title: string;
    text: string;
    /** 常驻：不自动消失（到期提醒 / 回复就绪） */
    sticky: boolean;
    action?: NotificationAction;
    /** 去重键（如 reply 通知用会话 id）；同键旧通知被顶替 */
    dedupeKey?: string;
    createdAt: number;
}

// 新建通知输入：kind / 文本必填，其余可选；id 与 createdAt 由 push 侧生成。
export interface NewNotification {
    kind: NotificationKind;
    title?: string;
    text: string;
    sticky?: boolean;
    action?: NotificationAction;
    dedupeKey?: string;
}

// 各类型的默认常驻口径（用户拍板：重要通知常驻到手动关闭）。
const STICKY_KINDS: ReadonlySet<NotificationKind> = new Set(["reminder", "reply"]);

// 同键去重的作用域（仅同作用域互顶，全局通知不与回复通知互删）。
const DEDUPE_SCOPES: ReadonlySet<string> = new Set(["update"]);

// 规范化后的通知：title/text/sticky 已填默认值，action/dedupeKey 可选。
export interface NormalizedNotification {
    kind: NotificationKind;
    title: string;
    text: string;
    sticky: boolean;
    action?: NotificationAction;
    dedupeKey?: string;
}

// normalize 把简写调用（toast(text, kind)）规范化为结构化通知：老 kind 沿用，
// sticky 缺省按类型默认，text 为空兜底空串。
export function normalize(n: NewNotification): NormalizedNotification {
    return {
        kind: n.kind,
        title: n.title ?? "",
        text: n.text ?? "",
        sticky: n.sticky ?? STICKY_KINDS.has(n.kind),
        ...(n.action !== undefined ? { action: n.action } : {}),
        ...(n.dedupeKey !== undefined ? { dedupeKey: n.dedupeKey } : {}),
    };
}

// summarize 生成回复摘要（reply 通知正文）：markdown 粗化标记去掉、图片/
// 链接/表格等折成占位、折成单行、截断到 max 字符（超出加 …）。
// 只做展示层降级，不追求精确还原 markdown 结构。
export function summarize(markdown: string, max = 60): string {
    const text = (markdown ?? "")
        .replace(/```[\s\S]*?```/g, " [代码] ")          // 代码块
        .replace(/`([^`]*)`/g, "$1")                      // 行内代码
        .replace(/!\[[^\]]*\]\([^)]*\)/g, " [图片] ")     // 图片
        .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")          // 链接保留文字
        .replace(/^\s{0,3}#{1,6}\s+/gm, "")               // 标题标记
        .replace(/(\*\*|__)(.*?)\1/g, "$2")               // 粗体
        .replace(/(\*|_)(.*?)\1/g, "$2")                  // 斜体
        .replace(/~~(.*?)~~/g, "$1")                      // 删除线
        .replace(/^\s{0,3}>\s?/gm, "")                    // 引用
        .replace(/^\s{0,3}[-*+]\s+/gm, "")                // 无序列表
        .replace(/^\s{0,3}\d+\.\s+/gm, "")                // 有序列表
        .replace(/\|/g, " ")                              // 表格竖线
        .replace(/\s+/g, " ")
        .trim();
    if (!text) return "（空回复）";
    if (text.length <= max) return text;
    return text.slice(0, max) + "…";
}

// dedupeBefore 推入新通知前的去重：
//   1) 新通知带 dedupeKey 且旧通知同键、同作用域 → 删旧顶新；
//   2) 无键的旧 reply 通知（回复就绪提醒只保留最新一条）→ 一并清理。
// 返回裁剪后的列表；纯函数，不改入参。
export function dedupeBefore(
    list: Notification[],
    incoming: { dedupeKey?: string; kind: NotificationKind },
): Notification[] {
    let out = list;
    const key = incoming.dedupeKey;
    if (key) {
        out = out.filter((n) => !(n.dedupeKey === key && DEDUPE_SCOPES.has(key)));
    }
    if (incoming.kind === "reply") {
        out = out.filter((n) => n.kind !== "reply");
    }
    return out;
}

// MAX_NOTIFICATIONS 堆叠上限：超出丢弃最旧（列表头部），避免刷屏压满界面。
export const MAX_NOTIFICATIONS = 4;

// capList 裁剪列表到上限，保留最新的 max 条。
export function capList(list: Notification[], max = MAX_NOTIFICATIONS): Notification[] {
    if (list.length <= max) return list;
    return list.slice(list.length - max);
}

// lastUserContent 推导「重试」要重发的内容：消息列表里最后一条用户消息的
// 正文（工具消息与助手消息都跳过）。没有则返回空串（调用方隐藏重试入口）。
export function lastUserContent(messages: { Role: string; Content: string }[]): string {
    for (let i = messages.length - 1; i >= 0; i--) {
        if (messages[i].Role === "user") return messages[i].Content ?? "";
    }
    return "";
}

// isFailedMessage 判断一条消息是否对应失败的助手回合：role=assistant 且
// 正文以「AI 回复出错」开头（与 chat.ts ai:error 落库文案同源）。
export function isFailedMessage(m: { Role: string; Content: string }): boolean {
    return m.Role === "assistant" && (m.Content ?? "").startsWith("AI 回复出错");
}
