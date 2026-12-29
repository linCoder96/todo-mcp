// 移动端 API 客户端（2026-12-10）：纯 fetch，不依赖 @wailsio/runtime。
//
// 访问令牌从 URL hash 读取（#t=<token>，二维码 URL 已携带），此后所有请求
// 经 Authorization: Bearer 头携带。令牌缺失时所有写请求返回 401，页面提示
// 「未授权，请从桌面设置页重新扫码」。
//
// 说明：store.Task 的 wire 形状 = Go 字段名（无 json tag），与桌面 format.ts
// 的 Task 接口一致，故直接复用，不另立类型。
import type { Field, Task } from "../format";
import type { RawVoiceCandidate } from "../voice-confirm";

interface ListResponse {
    tasks: Task[];
}

interface DetailResponse {
    task: Task;
    comments: { ID: string; Author: string; Body: string; CreatedAt: number }[];
}

export class ApiError extends Error {
    status: number;
    constructor(status: number, message: string) {
        super(message);
        this.status = status;
    }
}

// readToken 从 hash 提取访问令牌。
export function readToken(): string {
    const m = /[#&]t=([0-9a-fA-F]+)/.exec(location.hash);
    return m ? m[1] : "";
}

let token = "";

export function setToken(t: string) {
    token = t;
}

// base 相对当前 origin（移动端页面与 API 同源）。
const base = "";

// request 统一 fetch：拼 path、带 Bearer、JSON 解析、错误上抛。
async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = {};
    if (token) headers["Authorization"] = `Bearer ${token}`;
    if (body !== undefined) headers["Content-Type"] = "application/json";

    const resp = await fetch(`${base}${path}`, {
        method,
        headers,
        body: body !== undefined ? JSON.stringify(body) : undefined,
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
        const msg = (data as { error?: string })?.error || `请求失败（${resp.status}）`;
        throw new ApiError(resp.status, msg);
    }
    return data as T;
}

// listTasks 未归档全量清单。
export async function listTasks(): Promise<Task[]> {
    const data = await request<ListResponse>("GET", "/api/tasks");
    return data.tasks ?? [];
}

// getTask 单条详情。
export async function getTask(id: string): Promise<DetailResponse> {
    return request<DetailResponse>("GET", `/api/tasks/${encodeURIComponent(id)}`);
}

// createTask 新建（基础字段）。键名走 Go 字段名口径：TaskInput 无 json tag，
// Go 解码大小写不敏感但下划线键匹配不到（ParentID/DueAt/Recurrence 同理，
// 2026-12-29 修正：due_at 曾被静默丢弃导致移动端建任务丢截止时间），与本文件
// 头注释的 wire 形状口径一致。
export async function createTask(input: {
    title: string;
    description?: string;
    ParentID?: string;
    priority?: number;
    DueAt?: number;
    StartAt?: number;
    Recurrence?: string;
}): Promise<Task> {
    return request<Task>("POST", "/api/tasks", input);
}

// updateTask 三态补丁（Title/Description/DueAt 等）。
export async function updateTask(id: string, patch: Record<string, unknown>): Promise<Task> {
    return request<Task>("PATCH", `/api/tasks/${encodeURIComponent(id)}`, patch);
}

// taskAction 状态切换（start/complete/reopen/archive/unarchive）。
export async function taskAction(id: string, action: string): Promise<Task> {
    return request<Task>("POST", `/api/tasks/${encodeURIComponent(id)}/${action}`);
}

// addComment 写动态。
export async function addComment(id: string, body: string): Promise<void> {
    await request("POST", `/api/tasks/${encodeURIComponent(id)}/comments`, { body });
}

// listFields 自定义字段列表。
export async function listFields(): Promise<Field[]> {
    const data = await request<{ fields: Field[] }>("GET", "/api/fields");
    return data.fields ?? [];
}

// aiExtractVoice 语音转写文本 → AI 候选任务（与桌面共用 app/ai 提取核心；
// 未配置/调用失败抛 ApiError，由确认弹窗降级本地规则解析）。
export async function aiExtractVoice(text: string): Promise<RawVoiceCandidate[]> {
    const data = await request<{ candidates?: RawVoiceCandidate[] }>("POST", "/api/ai-extract", { text });
    return data.candidates ?? [];
}

// stats 概览统计。
export async function stats(): Promise<{ Total: number; Active: number; Completed: number }> {
    return request("GET", "/api/stats");
}

// attachmentURL 附件回放 URL（已含 token，可直接 <img src>）。
export function attachmentURL(kind: string, taskID: string, storedName: string): string {
    return `/attachment/${kind}/${encodeURIComponent(taskID)}/${encodeURIComponent(storedName)}?token=${encodeURIComponent(token)}`;
}
