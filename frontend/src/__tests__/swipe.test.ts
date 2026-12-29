// 移动端右滑删除手势纯逻辑单测（F2 拖回关闭 / F3 跟手 / F1 阈值）。
import { describe, expect, it } from "vitest";
import { swipeEndOpen, swipeMoveDragX } from "../mobile/swipe";

describe("swipeMoveDragX 跟手位移", () => {
    it("未展开：右滑露出（dx 正 → 0..96），夹到删除区宽度", () => {
        expect(swipeMoveDragX(false, 0)).toBe(0);
        expect(swipeMoveDragX(false, 50)).toBe(50);
        expect(swipeMoveDragX(false, 96)).toBe(96);
        expect(swipeMoveDragX(false, 200)).toBe(96); // 超宽夹住
        expect(swipeMoveDragX(false, -30)).toBe(0); // 左滑不露出
    });

    it("已展开：从 -96 起点向右拖回（dx 正 → -96..0）", () => {
        expect(swipeMoveDragX(true, 0)).toBe(-96);
        expect(swipeMoveDragX(true, 48)).toBe(-48);
        expect(swipeMoveDragX(true, 96)).toBe(0); // 拖满复位
        expect(swipeMoveDragX(true, 200)).toBe(0);
        expect(swipeMoveDragX(true, -20)).toBe(-96); // 继续左滑不超出
    });
});

describe("swipeEndOpen 松手判定", () => {
    it("未展开：右滑过半（>48）露出，否则回原位", () => {
        expect(swipeEndOpen(false, 49)).toBe(true);
        expect(swipeEndOpen(false, 48)).toBe(false);
        expect(swipeEndOpen(false, 0)).toBe(false);
    });

    it("已展开：几乎没拖（dragX 仍深 <-48）保持开，拖回过半（≥-48）关闭", () => {
        expect(swipeEndOpen(true, -96)).toBe(true); // 没拖、全开
        expect(swipeEndOpen(true, -48)).toBe(false); // 拖过半关
        expect(swipeEndOpen(true, -47)).toBe(false); // 拖过半关
        expect(swipeEndOpen(true, 0)).toBe(false); // 全拖回关
    });
});
