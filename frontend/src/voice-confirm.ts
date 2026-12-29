// 语音识别的二次确认纯逻辑（2026-12-28-voice-input-confirm）：候选归一化、
// AI 提取失败/为空时降级本地规则解析、确认创建入参组装。交互编排收口在
// components/VoiceConfirmDialog.vue（桌面与移动端共用），语义在这里，便于
// vitest 离线覆盖。
import { parseNLBatch } from "./nlparse";

// VoiceCandidate 是一张候选行的可变状态（勾选/编辑标题/改清截止都直接改它）。
// priority：AI 路径恒为 0（候选 DTO 不携带优先级，决策见需求基线）；规则
// 解析降级路径保留口语「!!」优先级（1 低 / 2 中 / 3 高）。
export interface VoiceCandidate {
    localId: number;
    title: string;
    dueAt: number | null; // UTC epoch 毫秒；null = 无截止
    priority: number;
    selected: boolean;
}

// RawVoiceCandidate 是 AI 提取返回的单个元素（宽松形状，容忍 null 项）。
export type RawVoiceCandidate = { title?: string | null; dueAt?: number | null } | null;

// VoiceCreateInput 是确认后逐条创建的入参（优先级 0 表示无）。
export interface VoiceCreateInput {
    title: string;
    dueAt: number | null;
    priority: number;
}

// MAX_VOICE_CANDIDATES 与 Go 侧 ai.VoiceMaxCandidates 对齐，前端先截断。
export const MAX_VOICE_CANDIDATES = 10;

let voiceCandidateSeq = 0;

// normalizeVoiceCandidates AI 返回 → 候选行：null/空标题丢弃、超量截断、
// 默认全选、优先级固定 0。
export function normalizeVoiceCandidates(raw: RawVoiceCandidate[] | null | undefined): VoiceCandidate[] {
    const out: VoiceCandidate[] = [];
    for (const item of raw ?? []) {
        if (!item) continue;
        const title = (item.title ?? "").trim();
        if (!title) continue;
        if (out.length >= MAX_VOICE_CANDIDATES) break;
        out.push({ localId: ++voiceCandidateSeq, title, dueAt: item.dueAt ?? null, priority: 0, selected: true });
    }
    return out;
}

// ruleVoiceCandidates 本地规则解析降级：口径与 QuickAdd 手输一致
// （parseNLBatch：时间 + 优先级 + 标题清理），保留解析出的优先级。
export function ruleVoiceCandidates(text: string, now: number = Date.now()): VoiceCandidate[] {
    const out: VoiceCandidate[] = [];
    for (const d of parseNLBatch(text, now)) {
        const title = d.title.trim();
        if (!title) continue;
        if (out.length >= MAX_VOICE_CANDIDATES) break;
        out.push({
            localId: ++voiceCandidateSeq,
            title,
            dueAt: d.dueAt,
            priority: d.priority ?? 0,
            selected: true,
        });
    }
    return out;
}

// VoiceExtractResolution 是提取结果：候选列表 + 来源 + 给用户看的说明。
export interface VoiceExtractResolution {
    candidates: VoiceCandidate[];
    source: "ai" | "rule";
    note: string;
}

// resolveVoiceCandidates 先走 AI 提取；AI 返回空、未配置或调用/解析失败时
// 降级本地规则解析，保证转写文本不丢、确认弹窗始终有可用候选（或明确说明）。
export async function resolveVoiceCandidates(
    text: string,
    aiExtract: (text: string) => Promise<RawVoiceCandidate[]>,
    now: number = Date.now(),
): Promise<VoiceExtractResolution> {
    const trimmed = text.trim();
    if (!trimmed) return { candidates: [], source: "rule", note: "" };
    try {
        const aiCands = normalizeVoiceCandidates(await aiExtract(trimmed));
        if (aiCands.length > 0) {
            return { candidates: aiCands, source: "ai", note: "AI 已提取候选，请确认后创建" };
        }
        return {
            candidates: ruleVoiceCandidates(trimmed, now),
            source: "rule",
            note: "AI 未识别到待办，已用本地规则解析",
        };
    } catch (err) {
        const msg = (err instanceof Error ? err.message : String(err)).trim();
        return {
            candidates: ruleVoiceCandidates(trimmed, now),
            source: "rule",
            note: `AI 不可用（${shortError(msg)}），已用本地规则解析`,
        };
    }
}

// VOICE_NOTE_ERR_MAX 降级说明里错误文案的展示上限：原始错误可能带协议细节
// 或长堆栈，截断避免挤满弹窗状态行。
const VOICE_NOTE_ERR_MAX = 40;

function shortError(msg: string): string {
    if (!msg) return "调用失败";
    return msg.length > VOICE_NOTE_ERR_MAX ? `${msg.slice(0, VOICE_NOTE_ERR_MAX)}…` : msg;
}

// buildVoiceInputs 勾选中的候选 → 创建入参；再次过滤空标题（用户可能在
// 弹窗里把标题清空）。
export function buildVoiceInputs(cands: VoiceCandidate[]): VoiceCreateInput[] {
    return cands
        .filter((c) => c.selected && c.title.trim().length > 0)
        .map((c) => ({ title: c.title.trim(), dueAt: c.dueAt, priority: c.priority }));
}
