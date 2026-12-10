// voice.ts 纯函数单测（2026-12-10 语音输入）：特性探测与识别结果提取。
import { describe, it, expect } from "vitest";
import { pickRecognitionCtor, extractTranscript, composeDictation } from "../voice";

// 伪造识别事件：results 是稀疏下标集合，沿 webkitSpeechRecognition 事件结构。
function fakeEvent(items: Array<{ transcript: string; isFinal: boolean }>, resultIndex = 0) {
    const results = {
        length: items.length,
        ...Object.fromEntries(items.map((it, i) => [i, { isFinal: it.isFinal, length: 1, 0: { transcript: it.transcript } }])),
    };
    return { resultIndex, results };
}

describe("pickRecognitionCtor 特性探测", () => {
    it("标准名优先", () => {
        const std = function () {};
        const webkit = function () {};
        expect(pickRecognitionCtor({ SpeechRecognition: std, webkitSpeechRecognition: webkit })).toBe(std);
    });

    it("只有 webkit 前缀时退回（WebView2/Edge/Safari）", () => {
        const webkit = function () {};
        expect(pickRecognitionCtor({ webkitSpeechRecognition: webkit })).toBe(webkit);
    });

    it("都没有 → null（Linux WebKitGTK 降级隐藏按钮）", () => {
        expect(pickRecognitionCtor({})).toBeNull();
        expect(pickRecognitionCtor(undefined)).toBeNull();
    });
});

describe("extractTranscript 结果提取", () => {
    it("中间结果归 interim", () => {
        const r = extractTranscript(fakeEvent([{ transcript: "明天下午", isFinal: false }]));
        expect(r.final).toBe("");
        expect(r.interim).toBe("明天下午");
    });

    it("定稿归 final", () => {
        const r = extractTranscript(fakeEvent([{ transcript: "明天下午3点交周报。", isFinal: true }]));
        expect(r.final).toBe("明天下午3点交周报。");
        expect(r.interim).toBe("");
    });

    it("混合事件：final 与 interim 各自归位", () => {
        const r = extractTranscript(fakeEvent([
            { transcript: "交周报。", isFinal: true },
            { transcript: "顺便", isFinal: false },
        ]));
        expect(r.final).toBe("交周报。");
        expect(r.interim).toBe("顺便");
    });

    it("resultIndex 起只处理本轮新增结果", () => {
        const r = extractTranscript(fakeEvent([
            { transcript: "已定稿前文。", isFinal: true },
            { transcript: "新增中间", isFinal: false },
        ], 1));
        expect(r.final).toBe("");
        expect(r.interim).toBe("新增中间");
    });

    it("多候选取最后一项（最新假设）", () => {
        const results = {
            length: 1,
            0: {
                isFinal: false,
                length: 2,
                0: { transcript: "旧假设" },
                1: { transcript: "新假设" },
            },
        };
        const r = extractTranscript({ resultIndex: 0, results });
        expect(r.interim).toBe("新假设");
    });
});

describe("composeDictation 听写回填", () => {
    it("最新定稿 + 本轮中间（替换语义，final 不累加）", () => {
        expect(composeDictation("明天下午3点交周报。", "")).toBe("明天下午3点交周报。");
        expect(composeDictation("交周报。", "顺便")).toBe("交周报。顺便");
    });

    it("后一个 final 覆盖前一个（SR 拆分发声时以最后一份为准）", () => {
        // 模拟 E2E 实测序列：先出短 final，再出完整 final——显示取后者
        const first = composeDictation("交周报。", "");
        const second = composeDictation("明天下午3点交周报。", "");
        expect(second).toBe("明天下午3点交周报。");
        expect(second.startsWith(first)).toBe(false);
    });

    it("空态 trim", () => {
        expect(composeDictation("", "")).toBe("");
    });
});
