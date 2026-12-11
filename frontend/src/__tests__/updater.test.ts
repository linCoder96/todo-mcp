// updater 纯逻辑测试：每日节流（AC8）、进度百分比、字节格式化、版本展示。
import { describe, expect, it } from "vitest";
import { displayVersion, formatBytes, progressPercent, shouldCheckToday } from "../updater";

describe("shouldCheckToday（启动静默检查每日节流）", () => {
    const now = new Date(2026, 11, 11, 10, 0, 0); // 2026-12-11 10:00 本地时间

    it("从未检查过 → 检查", () => {
        expect(shouldCheckToday(null, now)).toBe(true);
        expect(shouldCheckToday("", now)).toBe(true);
    });

    it("今天已检查 → 不检查（同日不同时刻）", () => {
        expect(shouldCheckToday(new Date(2026, 11, 11, 1, 2, 3).toISOString(), now)).toBe(false);
        expect(shouldCheckToday(new Date(2026, 11, 11, 23, 59).toISOString(), now)).toBe(false);
    });

    it("昨天/更早检查过 → 检查（跨日、跨月、跨年）", () => {
        expect(shouldCheckToday(new Date(2026, 11, 10, 23, 59).toISOString(), now)).toBe(true);
        expect(shouldCheckToday(new Date(2026, 10, 30, 8, 0).toISOString(), now)).toBe(true);
        expect(shouldCheckToday(new Date(2025, 11, 11, 10, 0).toISOString(), now)).toBe(true);
    });

    it("非法时间串按从未检查处理（不崩）", () => {
        expect(shouldCheckToday("not-a-date", now)).toBe(true);
    });
});

describe("progressPercent", () => {
    it("正常比例取整并夹在 0-100", () => {
        expect(progressPercent(0, 200)).toBe(0);
        expect(progressPercent(100, 200)).toBe(50);
        expect(progressPercent(200, 200)).toBe(100);
        expect(progressPercent(300, 200)).toBe(100);
    });

    it("total 未知（无 Content-Length）返回 -1", () => {
        expect(progressPercent(123, 0)).toBe(-1);
        expect(progressPercent(123, -5)).toBe(-1);
    });
});

describe("formatBytes", () => {
    it("各量级文案", () => {
        expect(formatBytes(512)).toBe("512 B");
        expect(formatBytes(2048)).toBe("2 KB");
        expect(formatBytes(1536)).toBe("1.5 KB");
        expect(formatBytes(15 * 1024 * 1024)).toBe("15 MB");
        expect(formatBytes(1.2 * 1024 * 1024)).toBe("1.2 MB");
    });

    it("非正数返回空串", () => {
        expect(formatBytes(0)).toBe("");
        expect(formatBytes(-1)).toBe("");
    });
});

describe("displayVersion", () => {
    it("有版本显示原样，本地构建显示开发构建", () => {
        expect(displayVersion("v0.6.0")).toBe("v0.6.0");
        expect(displayVersion("")).toBe("开发构建");
    });
});
