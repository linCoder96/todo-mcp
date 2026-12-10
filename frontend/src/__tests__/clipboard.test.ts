// clipboard.ts 纯逻辑单测（2026-12-10 粘贴）：分类与 base64 编码。
import { describe, it, expect } from "vitest";
import { classifyPaste, bytesToBase64, type DataTransferLike } from "../clipboard";

const fakeFile = (name: string, type: string, content = "x"): File =>
    new File([content], name, { type });

const item = (f: File) => ({ kind: "file", type: f.type, getAsFile: () => f });

describe("classifyPaste 分类", () => {
    it("截图（image/png）→ images", () => {
        const png = fakeFile("shot.png", "image/png");
        const dt: DataTransferLike = { items: [item(png)] };
        const r = classifyPaste(dt);
        expect(r.images).toHaveLength(1);
        expect(r.files).toHaveLength(0);
        expect(r.text).toBe("");
    });

    it("资源管理器复制的文件 → files（非 image/*）", () => {
        const doc = fakeFile("报告.pdf", "application/pdf");
        const dt: DataTransferLike = { items: [item(doc)] };
        const r = classifyPaste(dt);
        expect(r.images).toHaveLength(0);
        expect(r.files).toHaveLength(1);
        expect(r.files[0].name).toBe("报告.pdf");
    });

    it("图片与文件混合 → 各归各类", () => {
        const dt: DataTransferLike = { items: [item(fakeFile("a.png", "image/png")), item(fakeFile("b.txt", "text/plain"))] };
        const r = classifyPaste(dt);
        expect(r.images).toHaveLength(1);
        expect(r.files).toHaveLength(1);
    });

    it("纯文本（无文件）→ text（供原生粘贴）", () => {
        const dt: DataTransferLike = { getData: () => "明天下午3点交周报" };
        expect(classifyPaste(dt).text).toBe("明天下午3点交周报");
    });

    it("有文件时忽略文本（资源管理器复制的文件名文本不抢路）", () => {
        const dt: DataTransferLike = { items: [item(fakeFile("x.png", "image/png"))], getData: () => "x.png" };
        expect(classifyPaste(dt).text).toBe("");
    });

    it("items 缺失时用 files 兜底", () => {
        const dt: DataTransferLike = { files: [fakeFile("c.png", "image/png"), fakeFile("d.bin", "")] };
        const r = classifyPaste(dt);
        expect(r.images).toHaveLength(1);
        expect(r.files).toHaveLength(1);
    });

    it("同一文件不在 items 与 files 里重复计数", () => {
        const f = fakeFile("e.png", "image/png");
        const dt: DataTransferLike = { items: [item(f)], files: [f] };
        expect(classifyPaste(dt).images).toHaveLength(1);
    });
});

describe("bytesToBase64", () => {
    it("编码与 atob 往返一致", () => {
        const bytes = new Uint8Array([104, 101, 108, 108, 111]); // "hello"
        expect(bytesToBase64(bytes)).toBe(btoa("hello"));
        expect(atob(bytesToBase64(bytes))).toBe("hello");
    });

    it("空字节 → 空串", () => {
        expect(bytesToBase64(new Uint8Array())).toBe("");
    });

    it("大块（>0x8000）不炸栈", () => {
        const big = new Uint8Array(0x8000 * 2 + 7).fill(65);
        const b64 = bytesToBase64(big);
        expect(b64.length).toBeGreaterThan(0);
        expect(atob(b64).length).toBe(big.length);
    });
});
