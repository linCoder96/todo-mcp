<script setup lang="ts">
// 右下角通知栈（2026-12-15 通知系统重做）。
// 结构化通知卡片：分类图标 + 可选标题 + 正文 + 关闭按钮 + 可选操作入口。
// 自动消失计时器收口在 state（pauseNotification/resumeNotification），本组件
// 只负责悬停暂停/恢复与渲染；进出动画尊重 prefers-reduced-motion。
// 图标统一 20 viewBox 线性 SVG（currentColor），禁 emoji/字形。
import { toasts, dismissNotification, pauseNotification, resumeNotification } from "../state";
import type { Notification } from "../state";

// 各类型图标 path（20 viewBox 线性，stroke 继承 currentColor）。
const ICONS: Record<Notification["kind"], string[]> = {
    error: ["M10 3.5 17 16.5H3L10 3.5Z", "M10 8.5v3.5", "M10 14.2v.1"],
    ok: ["M4.5 10.5l3.5 3.5 7.5-8"],
    info: ["M10 9v5", "M10 6.4v.1"],
    reminder: ["M10 3a7 7 0 1 0 .01 0Z", "M10 6.5V10l2.8 1.8"],
    reply: ["M16.5 4.5h-13v9h6l3.5 3v-3h3.5v-9Z"],
};

// 图标圈是否带描边圆底（error/info/reply 更醒目，ok/reminder 裸图标）。
function hasRing(kind: Notification["kind"]): boolean {
    return kind === "error" || kind === "info" || kind === "reply";
}

// 悬停暂停表：id → 暂停时记录的剩余毫秒。
const paused = new Map<number, number>();

function onEnter(n: Notification) {
    if (n.sticky) return; // 常驻通知本就不自动消失
    paused.set(n.id, pauseNotification(n.id));
}

function onLeave(n: Notification) {
    if (!paused.has(n.id)) return;
    const remain = paused.get(n.id)!;
    paused.delete(n.id);
    resumeNotification(n.id, remain);
}

function onClose(n: Notification) {
    paused.delete(n.id);
    dismissNotification(n.id);
}

function onAction(n: Notification) {
    paused.delete(n.id);
    dismissNotification(n.id);
    n.action?.run();
}
</script>

<template>
    <div class="toasts" role="status" aria-live="polite">
        <div
            v-for="t in toasts"
            :key="t.id"
            class="toast"
            :class="t.kind"
            @mouseenter="onEnter(t)"
            @mouseleave="onLeave(t)"
        >
            <span class="toast-icon" :class="{ ring: hasRing(t.kind) }" aria-hidden="true">
                <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">
                    <path v-for="(d, i) in ICONS[t.kind]" :key="i" :d="d" />
                </svg>
            </span>
            <div class="toast-main">
                <p v-if="t.title" class="toast-title">{{ t.title }}</p>
                <p class="toast-text">{{ t.text }}</p>
                <button v-if="t.action" class="toast-action" @click="onAction(t)">{{ t.action.label }}</button>
            </div>
            <button class="toast-close" title="关闭" aria-label="关闭通知" @click="onClose(t)">
                <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"><path d="M6 6l8 8M14 6l-8 8" /></svg>
            </button>
        </div>
    </div>
</template>

<style scoped>
.toasts {
    position: fixed;
    right: 16px;
    bottom: 40px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    z-index: 140; /* 高于 AI 面板（drawer/fullscreen z=125），低于编辑弹窗(150)与确认(200) */
    max-width: 420px;
}
.toast {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 10px 12px;
    border-radius: var(--radius);
    font-size: 13px;
    background: var(--card);
    border: 1px solid var(--border);
    box-shadow: 0 4px 16px rgba(0, 0, 0, 0.18);
    animation: toast-in .18s ease-out;
}
@keyframes toast-in {
    from { opacity: 0; transform: translateY(8px); }
}
@media (prefers-reduced-motion: reduce) {
    .toast { animation: none; }
}

/* 图标圈：20 viewBox 线性图标，类型着色 */
.toast-icon {
    display: grid; place-items: center; flex-shrink: 0;
    width: 20px; height: 20px; margin-top: 1px;
    color: var(--muted);
}
.toast-icon.ring {
    width: 22px; height: 22px; border-radius: 999px;
    border: 1px solid currentColor;
    background: color-mix(in srgb, currentColor 10%, transparent);
}
.toast.error .toast-icon { color: var(--danger); }
.toast.ok .toast-icon { color: var(--ok); }
.toast.info .toast-icon { color: var(--primary); }
.toast.reminder .toast-icon { color: var(--warn-text); }
.toast.reply .toast-icon { color: var(--primary); }

.toast-main { flex: 1; min-width: 0; }
.toast-title {
    margin: 0 0 2px; font-size: 13px; font-weight: 650; color: var(--text);
}
.toast-text {
    margin: 0; line-height: 1.5; color: var(--muted);
    word-break: break-word;
}
.toast-action {
    display: inline-block;
    margin-top: 6px;
    border: 1px solid color-mix(in srgb, var(--primary) 40%, transparent);
    background: var(--primary-soft);
    color: var(--primary);
    border-radius: 999px;
    padding: 3px 12px;
    font-size: 12px; font-weight: 600;
    cursor: pointer;
    transition: background .15s, border-color .15s;
}
.toast-action:hover {
    background: var(--primary);
    border-color: var(--primary);
    color: var(--primary-text);
}

.toast-close {
    flex-shrink: 0;
    display: grid; place-items: center;
    width: 22px; height: 22px; padding: 0; margin: -2px -4px 0 0;
    border: none; background: none; cursor: pointer;
    color: var(--faint);
    border-radius: 6px;
    transition: color .15s, background .15s;
}
.toast-close:hover { color: var(--text); background: var(--hover); }
.toast-close svg { display: block; }

/* 左缘色条：错误/到期/回复等分类一眼可辨 */
.toast.error { border-left: 3px solid var(--danger); }
.toast.ok { border-left: 3px solid var(--ok); }
.toast.reminder { border-left: 3px solid var(--warn-text); }
.toast.reply { border-left: 3px solid var(--primary); }
</style>