<script setup lang="ts">
// 笔记编辑器：CodeMirror 6（basicSetup 行号/折叠/搜索 + Markdown + SQL 围栏高亮）。
// 受控组件：modelValue 回流（选择切换/外部刷新）与内部输入双向同步；主题用
// Compartment 动态切换浅色/oneDark。工具栏插入动作经 format 调用（defineExpose）。
import { onBeforeUnmount, onMounted, ref, watch } from "vue";
import { EditorView, basicSetup } from "codemirror";
import { Compartment, EditorState } from "@codemirror/state";
import { markdown, markdownLanguage } from "@codemirror/lang-markdown";
import { sql } from "@codemirror/lang-sql";
import { oneDark } from "@codemirror/theme-one-dark";
import { noteFormatEdit, type NoteFormatAction } from "../note-logic";

const props = defineProps<{ modelValue: string; dark: boolean }>();
const emit = defineEmits<{ (e: "update:modelValue", value: string): void }>();

const host = ref<HTMLDivElement | null>(null);
const themeCompartment = new Compartment();
let view: EditorView | null = null;
// 外部同步 modelValue 时 dispatch 也会触发 updateListener，需要抑制回声，
// 否则切笔记会被误标脏并触发自动保存。
let applyingExternal = false;

onMounted(() => {
    if (!host.value) return;
    const state = EditorState.create({
        doc: props.modelValue,
        extensions: [
            basicSetup,
            markdown({
                base: markdownLanguage,
                codeLanguages: (info: string) => (info.trim().toLowerCase() === "sql" ? sql().language : null),
            }),
            EditorView.lineWrapping,
            themeCompartment.of(props.dark ? oneDark : []),
            EditorView.updateListener.of((u) => {
                if (u.docChanged && !applyingExternal) emit("update:modelValue", u.state.doc.toString());
            }),
        ],
    });
    view = new EditorView({ parent: host.value, state });
});

watch(
    () => props.modelValue,
    (val) => {
        if (!view) return;
        if (view.state.doc.toString() === val) return;
        applyingExternal = true;
        view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: val } });
        applyingExternal = false;
    },
);

watch(
    () => props.dark,
    (isDark) => {
        if (!view) return;
        view.dispatch({ effects: themeCompartment.reconfigure(isDark ? oneDark : []) });
    },
);

function insertText(text: string) {
    if (!view) return;
    const range = view.state.selection.main;
    view.dispatch({
        changes: { from: range.from, to: range.to, insert: text },
        selection: { anchor: range.from + text.length },
    });
    view.focus();
}

function insertSqlBlock() {
    if (!view) return;
    const range = view.state.selection.main;
    const snippet = "```sql\n\n```";
    view.dispatch({
        changes: { from: range.from, to: range.to, insert: snippet },
        // 光标落在两个空行之间（```sql\n 之后）
        selection: { anchor: range.from + "```sql\n".length },
    });
    view.focus();
}

function format(action: NoteFormatAction) {
    if (!view) return;
    const range = view.state.selection.main;
    const edit = noteFormatEdit(view.state.doc.toString(), range.from, range.to, action);
    view.dispatch({ changes: edit.changes, selection: edit.selection });
    view.focus();
}

onBeforeUnmount(() => {
    view?.destroy();
    view = null;
});

defineExpose({ insertSqlBlock, insertText, format });
</script>

<template>
    <div ref="host" class="note-editor"></div>
</template>

<style scoped>
.note-editor {
    flex: 1;
    min-height: 0;
    min-width: 0;
    display: flex;
    overflow: hidden;
}
.note-editor :deep(.cm-editor) {
    flex: 1;
    height: 100%;
    outline: none;
    background: var(--card);
    color: var(--text);
}
.note-editor :deep(.cm-scroller) {
    overflow: auto;
    font-family: var(--font-mono, ui-monospace, SFMono-Regular, Consolas, monospace);
    font-size: 13px;
    line-height: 1.6;
}
.note-editor :deep(.cm-gutters) {
    background: var(--bg);
    color: var(--faint);
    border-right: 1px solid var(--border);
}
.note-editor :deep(.cm-activeLineGutter) {
    background: var(--hover);
    color: var(--muted);
}
.note-editor :deep(.cm-activeLine) {
    background: var(--primary-soft);
}
</style>
