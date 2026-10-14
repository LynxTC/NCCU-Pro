<script setup>
defineProps({
    currentPage: { type: Number, required: true },
    totalPages:  { type: Number, required: true },
});
defineEmits(['change']);
</script>

<template>
    <div class="flex flex-col sm:flex-row justify-center items-center gap-4">
        <button @click="$emit('change', currentPage - 1)" :disabled="currentPage === 1"
            class="px-6 py-2 bg-white border border-stone-200 text-stone-600 font-bold rounded-xl shadow-sm transition-all hover:bg-stone-50 disabled:opacity-50 disabled:cursor-not-allowed flex items-center">
            ← 上一頁
        </button>
        <span class="text-stone-600 font-bold font-serif text-lg">
            第 {{ currentPage }} 頁 / 共 {{ totalPages }} 頁
        </span>
        <button @click="$emit('change', currentPage + 1)" :disabled="currentPage === totalPages"
            class="px-6 py-2 bg-white border border-stone-200 text-stone-600 font-bold rounded-xl shadow-sm transition-all hover:bg-stone-50 disabled:opacity-50 disabled:cursor-not-allowed flex items-center">
            下一頁 →
        </button>
    </div>
</template>

