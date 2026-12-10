// 剪贴板粘贴分类纯逻辑（2026-12-10 图片/文件粘贴，旧 GUI paste.go 的 web 版）：
//   - 图片（截图 / 浏览器「复制图片」）→ image 附件字节；
//   - 文件（资源管理器复制的文件）→ file 附件字节（Chromium 里 File 内容可读）。
// 分类与编码是纯函数（DataTransferLike 注入可测）；字节→base64 供 wails binding
//（service []byte 走 base64 字符串，见 taskservice.ts AddImageBytes/AddFileBytes）。

export interface PasteClassified {
    images: File[];
    files: File[];
    text: string;
}

// DataTransferLike 是 ClipboardEvent.clipboardData 的最小形状（可注入伪造）。
export interface DataTransferLike {
    files?: FileList | File[];
    items?: ArrayLike<{ kind: string; type: string; getAsFile(): File | null }>;
    getData?(type: string): string;
}

// classifyPaste 把一次粘贴事件分类成 图片 / 文件 / 纯文本。
// 文件来源以 items（能区分 image/*）为主、files 兜底；文本仅在无文件时返回，
// 让「资源管理器复制」的 File 对象优先于其文件名文本。
export function classifyPaste(dt: DataTransferLike): PasteClassified {
    const images: File[] = [];
    const files: File[] = [];
    const seen = new Set<File>();
    if (dt.items) {
        for (const item of Array.from(dt.items)) {
            if (item.kind !== "file") continue;
            const f = item.getAsFile();
            if (!f || seen.has(f)) continue;
            seen.add(f);
            if (item.type.startsWith("image/")) images.push(f);
            else files.push(f);
        }
    }
    if (images.length === 0 && files.length === 0 && dt.files) {
        for (const f of Array.from(dt.files)) {
            if (seen.has(f)) continue;
            seen.add(f);
            if (f.type.startsWith("image/")) images.push(f);
            else files.push(f);
        }
    }
    const text = images.length === 0 && files.length === 0 && dt.getData ? dt.getData("text/plain") : "";
    return { images, files, text };
}

// bytesToBase64 Uint8Array → base64（分块避免 String.fromCharCode 栈溢出）。
export function bytesToBase64(bytes: Uint8Array): string {
    let binary = "";
    const chunk = 0x8000;
    for (let i = 0; i < bytes.length; i += chunk) {
        binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
    }
    return btoa(binary);
}

// fileToBytes 读 File 内容（粘贴项统一先读字节再入库）。
export async function fileToBytes(file: File): Promise<Uint8Array> {
    return new Uint8Array(await file.arrayBuffer());
}

// MAX_PASTE_BYTES 与 store 的单文件上限对齐（50 MiB）；超限由调用方拒绝并提示。
export const MAX_PASTE_BYTES = 50 * 1024 * 1024;
