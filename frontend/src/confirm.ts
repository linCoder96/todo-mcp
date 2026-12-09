// 确认对话框的全局状态：任何组件 confirmAction("…") 得到 Promise<boolean>。
// 行内删除沿用旧 GUI 的「按钮两连击」模式，不弹这里；这里供批量删除与
// 字段删除等更大的不可逆动作使用。
import { ref } from "vue";

export interface ConfirmState {
    text: string;
    okLabel: string;
    resolve: (ok: boolean) => void;
}

export const confirmState = ref<ConfirmState | null>(null);

export function confirmAction(text: string, okLabel = "删除"): Promise<boolean> {
    return new Promise((resolve) => {
        confirmState.value = { text, okLabel, resolve };
    });
}

export function answer(ok: boolean) {
    const cur = confirmState.value;
    confirmState.value = null;
    cur?.resolve(ok);
}
