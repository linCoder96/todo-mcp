<script setup lang="ts">
// 快捷新建：输入标题回车或点按钮；空输入不动作（旧 GUI quickAddSubmit 口径）。
import { ref } from "vue";
import { quickCreate, state } from "../state";

const title = ref("");

async function submit() {
    const text = title.value.trim();
    if (!text) return;
    if (await quickCreate(text)) {
        title.value = "";
    }
}
</script>

<template>
    <div class="quickadd">
        <input
            v-model="title"
            type="text"
            :placeholder="state.search.trim() ? '搜索中——清空搜索框再新建' : '输入标题，回车新建（其余字段建好后再补）'"
            @keydown.enter.prevent="submit"
        />
        <button class="primary" @click="submit">新建</button>
    </div>
</template>

<style scoped>
.quickadd {
    display: flex;
    gap: 8px;
    padding: 8px 16px 0;
}
.quickadd input { flex: 1; }
</style>
