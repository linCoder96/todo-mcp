// 移动端右滑删除手势纯逻辑（零 DOM，vitest 覆盖）：位移计算与松手判定。
// 语义：卡片未展开时右滑露出删除区（0→96）；已展开时向右拖回原位（-96→0）。

/** SWIPE_REVEAL 删除区宽度（px），与 .m-swipe-del 宽度一致。 */
export const SWIPE_REVEAL = 96;

/** swipeMoveDragX 拖动中卡片位移：未展开右滑露出（0→96）；已展开从 -96 向右拖回。 */
export function swipeMoveDragX(wasOpen: boolean, dx: number): number {
    return wasOpen
        ? Math.max(-SWIPE_REVEAL, Math.min(0, -SWIPE_REVEAL + dx))
        : Math.max(0, Math.min(dx, SWIPE_REVEAL));
}

/** swipeEndOpen 松手判定是否保持展开。dragX 是卡片实时位移：
 *  未展开（0..96）：右滑过半（>48）露出；
 *  已展开（-96..0）：dragX 仍深（<-48，即几乎没拖）保持开，拖回过半（≥-48）关闭。 */
export function swipeEndOpen(wasOpen: boolean, dragX: number): boolean {
    return wasOpen ? dragX < -SWIPE_REVEAL / 2 : dragX > SWIPE_REVEAL / 2;
}
