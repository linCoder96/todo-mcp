// mobile/voice.ts 单测（2026-12-10 移动端语音）：安全上下文探测与错误码翻译。
// 转写纯函数复用桌面 voice.ts（已由 voice.test.ts 覆盖），此处只测移动端新增层。
import { describe, it, expect } from "vitest";
import { voiceProbe, voiceErrorHint } from "../mobile/voice";

describe("voiceProbe 特性 + 安全上下文", () => {
    it("无 SpeechRecognition API → 不支持（按钮不渲染）", () => {
        expect(voiceProbe({}, true).supported).toBe(false);
        expect(voiceProbe(undefined, true).supported).toBe(false);
    });

    it("有 API + 安全上下文 → 可用且无阻断", () => {
        const g = { webkitSpeechRecognition: function () {} };
        const p = voiceProbe(g, true);
        expect(p.supported).toBe(true);
        expect(p.blockedByInsecure).toBe(false);
    });

    it("有 API + HTTP 直连（非安全上下文）→ 支持但阻断（点击先提示）", () => {
        const g = { SpeechRecognition: function () {} };
        const p = voiceProbe(g, false);
        expect(p.supported).toBe(true);
        expect(p.blockedByInsecure).toBe(true);
    });
});

describe("voiceErrorHint 错误码 → 人话", () => {
    it("not-allowed / service-not-allowed 指向非安全上下文", () => {
        expect(voiceErrorHint("not-allowed")).toContain("非安全上下文");
        expect(voiceErrorHint("service-not-allowed")).toContain("非安全上下文");
    });

    it("network 指向识别服务不可达", () => {
        expect(voiceErrorHint("network")).toContain("识别服务");
    });

    it("no-speech 提示没听到", () => {
        expect(voiceErrorHint("no-speech")).toContain("没有听到");
    });

    it("aborted 是主动停止，静默", () => {
        expect(voiceErrorHint("aborted")).toBe("");
    });

    it("未知码带原码兜底", () => {
        expect(voiceErrorHint("audio-capture")).toContain("audio-capture");
    });
});
