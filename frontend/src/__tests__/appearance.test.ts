// 外观（字体/字号）纯逻辑测试：注入假 :root，只断言 CSS 变量与合法化。
import { beforeEach, describe, expect, it } from "vitest";
import { _injectForTest, applyAppearance, fontFamily, fontScale, initAppearance, menuStyleAt, sanitizeFamily, sanitizeScale } from "../appearance";

function fakeRoot() {
    const vars = new Map<string, string>();
    return {
        vars,
        style: {
            setProperty(name: string, value: string) {
                vars.set(name, value);
            },
            removeProperty(name: string) {
                vars.delete(name);
            },
        },
    };
}

let root = fakeRoot();

beforeEach(() => {
    root = fakeRoot();
    _injectForTest(root);
    initAppearance(undefined, undefined);
});

describe("sanitize", () => {
    it("字号收敛到合法区间，非法值按标准", () => {
        expect(sanitizeScale(1.1)).toBe(1.1);
        expect(sanitizeScale(0.5)).toBe(1);
        expect(sanitizeScale(3)).toBe(1);
        expect(sanitizeScale(Number.NaN)).toBe(1);
    });
    it("字体名去掉引号/分号并限长", () => {
        expect(sanitizeFamily('  "Bad" ; font  ')).toBe("Bad  font");
        expect(sanitizeFamily("")).toBe("");
        expect(sanitizeFamily(undefined)).toBe("");
    });
});

describe("menuStyleAt", () => {
    it("标准档位直接取鼠标坐标", () => {
        expect(menuStyleAt(240, 120, 132, 72)).toEqual({ left: "240px", top: "120px" });
    });
    it("缩放档位按倍数换算，避免 fixed 浮层被二次放大", () => {
        initAppearance(undefined, 1.2);
        expect(menuStyleAt(240, 120, 132, 72)).toEqual({ left: "200px", top: "100px" });
    });
    it("贴边时按浮层尺寸收敛，且保留 8px 边距", () => {
        expect(menuStyleAt(-50, -50, 132, 72)).toEqual({ left: "8px", top: "8px" });
    });
});

describe("applyAppearance", () => {
    it("默认清空变量并回落系统字体", () => {
        applyAppearance("", 1);
        expect(root.vars.get("--app-font")).toBeUndefined();
        expect(root.vars.get("--ui-scale")).toBeUndefined();
        expect(fontFamily.value).toBe("");
        expect(fontScale.value).toBe(1);
    });
    it("自定义字体带中文/系统兜底，缩放写变量", () => {
        applyAppearance("TestFont", 1.2);
        const font = root.vars.get("--app-font") ?? "";
        expect(font.startsWith('"TestFont"')).toBe(true);
        expect(font).toContain("system-ui");
        expect(root.vars.get("--ui-scale")).toBe("1.2");
        expect(fontFamily.value).toBe("TestFont");
        expect(fontScale.value).toBe(1.2);
    });
    it("损坏的字号回标准", () => {
        applyAppearance("TestFont", 9);
        expect(root.vars.get("--ui-scale")).toBeUndefined();
        expect(fontScale.value).toBe(1);
    });
});
