// theme 纯逻辑测试（nlparse 同款纪律）。真源 mode ref 是模块级状态，
// beforeEach 重置注入环境与 dataset，测试间互不污染。
import { beforeEach, describe, expect, it } from "vitest";
import { _injectForTest, applyMode, flipped, initFromPrefs, mode, resolvedTheme, toggleMode } from "../theme";

const root = { dataset: {} as Record<string, string | undefined> };

beforeEach(() => {
    root.dataset = {};
    _injectForTest({ root, systemDark: () => true });
});

describe("resolvedTheme", () => {
    it("跟随系统按系统解析", () => {
        expect(resolvedTheme("system", true)).toBe("dark");
        expect(resolvedTheme("system", false)).toBe("light");
    });
    it("显式值不受系统影响", () => {
        expect(resolvedTheme("dark", false)).toBe("dark");
        expect(resolvedTheme("light", true)).toBe("light");
    });
});

describe("flipped", () => {
    it("显式值直接翻转", () => {
        expect(flipped("light", true)).toBe("dark");
        expect(flipped("dark", true)).toBe("light");
    });
    it("跟随系统按系统解析值翻转并落显式值（AC2）", () => {
        expect(flipped("system", true)).toBe("light"); // 系统深 → 点出浅色
        expect(flipped("system", false)).toBe("dark"); // 系统浅 → 点出深色
    });
});

describe("applyMode / toggleMode / initFromPrefs", () => {
    it("applyMode 写 data-theme，跟随系统移除覆盖", () => {
        applyMode("dark");
        expect(root.dataset.theme).toBe("dark");
        expect(mode.value).toBe("dark");
        applyMode("system");
        expect(root.dataset.theme).toBeUndefined();
        expect(mode.value).toBe("system");
    });
    it("toggleMode 翻转生效主题并落显式值（AC1）", () => {
        applyMode("dark");
        expect(toggleMode()).toBe("light");
        expect(root.dataset.theme).toBe("light");
        expect(toggleMode()).toBe("dark");
        expect(root.dataset.theme).toBe("dark");
    });
    it("跟随系统下 toggle 按系统解析翻转（AC2 全链路）", () => {
        initFromPrefs("system");
        expect(root.dataset.theme).toBeUndefined();
        expect(toggleMode()).toBe("light");
        expect(root.dataset.theme).toBe("light");
    });
    it("initFromPrefs 损坏值按跟随系统兜底", () => {
        initFromPrefs("weird");
        expect(mode.value).toBe("system");
        expect(root.dataset.theme).toBeUndefined();
    });
});
