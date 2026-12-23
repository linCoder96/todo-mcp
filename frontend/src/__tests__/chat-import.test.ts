// chat-import 纯函数测试（chat-logic.test.ts 同款纪律：零 IO、确定性）。
import { describe, expect, it } from "vitest";
import {
    buildCreateInputs, dedupeAttachments, htmlToText, isBareFileName, isConfigReady, MAX_IMPORT_CANDIDATES, MAX_IMPORT_CHARS,
    normalizeCandidates, routeImportText, trimImportText, type ImportCandidate,
} from "../chat-import";

describe("isConfigReady", () => {
    it("空配置不就绪", () => {
        expect(isConfigReady(null)).toBe(false);
        expect(isConfigReady(undefined)).toBe(false);
        expect(isConfigReady({})).toBe(false);
    });
    it("openai 允许空 key（本地推理不鉴权口径）", () => {
        expect(isConfigReady({ Protocol: "openai", Model: "qwen" })).toBe(true);
    });
    it("非 openai 协议缺 key 不就绪", () => {
        expect(isConfigReady({ Protocol: "anthropic", Model: "claude" })).toBe(false);
        expect(isConfigReady({ Protocol: "anthropic", Model: "claude", APIKey: "sk" })).toBe(true);
    });
    it("缺模型不就绪", () => {
        expect(isConfigReady({ Protocol: "openai" })).toBe(false);
    });
});

describe("trimImportText", () => {
    it("限内原样返回", () => {
        expect(trimImportText("你好")).toEqual({ text: "你好", truncated: false });
    });
    it("超限截断并标记", () => {
        const long = "字".repeat(MAX_IMPORT_CHARS + 5);
        const out = trimImportText(long);
        expect(out.text.length).toBe(MAX_IMPORT_CHARS);
        expect(out.truncated).toBe(true);
    });
    it("恰好上限不标记", () => {
        expect(trimImportText("字".repeat(MAX_IMPORT_CHARS)).truncated).toBe(false);
    });
});

describe("normalizeCandidates", () => {
    it("空标题与 null 项丢弃，默认全选", () => {
        const cands = normalizeCandidates([
            null,
            { title: "  交周报 ", dueAt: 1700000000000 },
            { title: "   ", dueAt: 1 },
            { title: "采购礼品" },
            { title: "缺截止", dueAt: undefined },
        ]);
        expect(cands.map((c) => c.title)).toEqual(["交周报", "采购礼品", "缺截止"]);
        expect(cands.every((c) => c.selected)).toBe(true);
        expect(cands[0].dueAt).toBe(1700000000000);
        expect(cands[2].dueAt).toBe(null);
    });
    it("空入参返回空列表", () => {
        expect(normalizeCandidates(null)).toEqual([]);
        expect(normalizeCandidates([])).toEqual([]);
    });
    it("超量截断到上限", () => {
        const raw = Array.from({ length: MAX_IMPORT_CANDIDATES + 5 }, (_, i) => ({ title: `任务${i}` }));
        expect(normalizeCandidates(raw)).toHaveLength(MAX_IMPORT_CANDIDATES);
    });
});

describe("routeImportText", () => {
    it("多行文本路由为规范化导入文本（CRLF→LF）", () => {
        expect(routeImportText("甲\r\n乙\r\n丙")).toBe("甲\n乙\n丙");
        expect(routeImportText("甲\n乙")).toBe("甲\n乙");
    });
    it("单行返回 null（走原生快捷新建）", () => {
        expect(routeImportText("明天交周报")).toBe(null);
        expect(routeImportText("")).toBe(null);
    });
    it("单行带尾随换行仍返回 null（不误判多行）", () => {
        expect(routeImportText("明天交周报\n")).toBe(null);
        expect(routeImportText("明天交周报\r\n")).toBe(null);
    });
});

describe("dedupeAttachments", () => {
    it("同图多表现形式去重、异图保留、保序", () => {
        const a = { name: "x.png", data: new Uint8Array([1, 2, 3, 4, 5]) };
        const a2 = { name: "x.png", data: new Uint8Array([1, 2, 3, 4, 5]) };
        const b = { name: "x.png", data: new Uint8Array([9, 9, 9]) };
        const out = dedupeAttachments([a, a2, b]);
        expect(out.length).toBe(2);
        expect(out[0]).toBe(a);
        expect(out[1]).toBe(b);
    });
    it("空数组返回空", () => {
        expect(dedupeAttachments([])).toEqual([]);
    });
});

describe("htmlToText", () => {
    it("块级标签转换行、剥标签", () => {
        expect(htmlToText("<p>甲</p><p>乙</p>")).toBe("甲\n\n乙");
        expect(htmlToText("甲<br>乙<div>丙</div>")).toBe("甲\n乙\n丙");
    });
    it("解实体与 CRLF", () => {
        expect(htmlToText("a&nbsp;b&amp;c\r\n&lt;d&gt;")).toBe("a b&c\n<d>");
    });
    it("空串与纯空白", () => {
        expect(htmlToText("")).toBe("");
        expect(htmlToText("   ")).toBe("");
    });
});

describe("isBareFileName", () => {
    it("聊天文本不是文件名，应保留", () => {
        expect(isBareFileName("张三：明天交周报", ["image.png"])).toBe(false);
        expect(isBareFileName("明天 18:00 交周报", ["image.png"])).toBe(false);
    });
    it("文件名或路径本身应判为文件名，不插入文本框", () => {
        expect(isBareFileName("image.png", ["image.png"])).toBe(true);
        expect(isBareFileName("C:\\Users\\x\\image.png", ["image.png"])).toBe(true);
        expect(isBareFileName("image", ["image.png"])).toBe(true);
    });
    it("空白视为文件名（无可插文本）", () => {
        expect(isBareFileName("  ", ["image.png"])).toBe(true);
    });
});

describe("buildCreateInputs", () => {
    it("只取勾选且标题非空的候选，标题去空白", () => {
        const cands: ImportCandidate[] = [
            { localId: 1, title: "交周报 ", dueAt: 123, selected: true },
            { localId: 2, title: "不干的", dueAt: null, selected: false },
            { localId: 3, title: "   ", dueAt: 456, selected: true },
        ];
        expect(buildCreateInputs(cands)).toEqual([{ Title: "交周报", DueAt: 123 }]);
    });
    it("全部反勾返回空", () => {
        const cands: ImportCandidate[] = [{ localId: 1, title: "A", dueAt: null, selected: false }];
        expect(buildCreateInputs(cands)).toEqual([]);
    });
});
