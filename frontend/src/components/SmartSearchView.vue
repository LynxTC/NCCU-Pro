<script setup>
import { ref } from 'vue';

const props = defineProps({
    backendUrl: { type: String, default: '' },
    studentFile: { type: Object, default: null },
    selectedProgramIds: { type: Array, default: () => [] },
});

const emit = defineEmits(['add-program']);

const query = ref('');
const extraProfile = ref('');
const showExtraProfile = ref(false);
const isSearching = ref(false);
const errorMsg = ref('');
const result = ref(null);
const showToolTrace = ref(false);

const starterQueries = [
    '有哪些認列沒有那麼嚴格、不限學院的微學程？',
    '我想修 AI 與商業資料分析跨領域，推薦哪些學程？',
    '哪些學程學分門檻最低、沒有平均成績要求？',
    '對永續、ESG 或地方創生有興趣，有什麼學程？',
];

const typeLabel = (t) => {
    if (t === 'micro') return '微學程';
    if (t === 'specialty') return '院級專長';
    return '學分學程';
};

const flexBadgeClass = (label) => {
    if (label === '寬鬆') return 'bg-emerald-100 text-emerald-800 border-emerald-200';
    if (label === '較嚴格') return 'bg-rose-100 text-rose-800 border-rose-200';
    return 'bg-amber-100 text-amber-800 border-amber-200';
};

const isInSelection = (id) => props.selectedProgramIds.includes(id);

const runSearch = async (customQuery) => {
    const q = (customQuery ?? query.value).trim();
    if (!q) return;
    query.value = q;
    isSearching.value = true;
    errorMsg.value = '';
    try {
        const fd = new FormData();
        fd.append('query', q);
        if (props.studentFile) {
            fd.append('student_json', props.studentFile);
        }
        if (extraProfile.value.trim()) {
            fd.append('extra_profile', extraProfile.value.trim());
        }
        const resp = await fetch(`${props.backendUrl}/api/smart-search`, {
            method: 'POST',
            body: fd,
        });
        if (!resp.ok) {
            const txt = await resp.text();
            throw new Error(txt || `HTTP ${resp.status}`);
        }
        result.value = await resp.json();
    } catch (err) {
        errorMsg.value = `智慧搜尋失敗：${err.message}`;
    } finally {
        isSearching.value = false;
    }
};

// Safe lightweight Markdown-ish line renderer (no v-html)
const parseLineBlocks = (text) => {
    if (!text) return [];
    const lines = text.split('\n');
    const blocks = [];
    for (const raw of lines) {
        const line = raw.trim();
        if (!line) continue;
        if (/^-{3,}$/.test(line) || /^\*{3,}$/.test(line)) {
            blocks.push({ kind: 'hr' });
            continue;
        }
        const headingMatch = line.match(/^#{1,4}\s+(.+)$/);
        if (headingMatch) {
            blocks.push({ kind: 'heading', text: headingMatch[1] });
            continue;
        }
        const bulletMatch = line.match(/^[-*•・]\s+(.+)$/);
        if (bulletMatch) {
            blocks.push({ kind: 'bullet', text: bulletMatch[1] });
            continue;
        }
        blocks.push({ kind: 'p', text: line });
    }
    return blocks;
};

// Parse **bold** and [label](https://...) safely into token arrays
const parseInlineTokens = (text) => {
    const tokens = [];
    const regex = /(\*\*(.+?)\*\*|\[([^\]]+)\]\((https?:\/\/[^\s)]+)\))/g;
    let last = 0;
    let m;
    while ((m = regex.exec(text)) !== null) {
        if (m.index > last) tokens.push({ type: 'text', text: text.slice(last, m.index) });
        if (m[2] !== undefined) {
            tokens.push({ type: 'bold', text: m[2] });
        } else if (m[3] !== undefined && m[4] !== undefined) {
            tokens.push({ type: 'link', text: m[3], href: m[4] });
        }
        last = regex.lastIndex;
    }
    if (last < text.length) tokens.push({ type: 'text', text: text.slice(last) });
    return tokens;
};
</script>

<template>
    <div class="mb-8 animate-entry delay-300">
        <div class="bg-white/65 backdrop-blur-md p-6 sm:p-8 rounded-3xl border border-white/60 shadow-xl shadow-stone-200/40">
            <div class="mb-6 text-center">
                <h2 class="text-2xl sm:text-3xl font-bold text-emerald-900 font-serif tracking-wide flex items-center justify-center gap-2">
                    <span>✨</span> AI 智慧學程搜尋
                    <span class="text-xs font-sans font-bold px-2.5 py-0.5 rounded-full bg-amber-100 text-amber-800 border border-amber-200">實驗功能</span>
                </h2>
                <p class="text-stone-600 text-sm sm:text-base mt-2 max-w-2xl mx-auto">
                    直接用自然語言描述你想修的領域或認列條件，系統結合混合檢索（向量 + BM25）、工具呼叫與規則引擎為你綜合整理
                </p>
            </div>

            <!-- Search Input -->
            <form @submit.prevent="runSearch()" class="max-w-3xl mx-auto mb-4">
                <div class="flex flex-col sm:flex-row gap-2.5 bg-white p-2 rounded-2xl border border-stone-300 shadow-sm focus-within:ring-2 focus-within:ring-emerald-400 focus-within:border-emerald-400">
                    <input v-model="query" type="text"
                        placeholder="輸入需求，例如：認列比較寬鬆、不限院別、跟我已修課程重疊度高的學程..."
                        class="flex-1 px-4 py-2.5 text-sm sm:text-base bg-transparent focus:outline-none text-stone-800" />
                    <button type="submit" :disabled="isSearching || !query.trim()"
                        class="px-6 py-2.5 rounded-xl bg-stone-900 text-emerald-400 hover:bg-stone-800 text-sm font-bold transition-all disabled:opacity-50 flex items-center justify-center gap-2 whitespace-nowrap">
                        <span v-if="isSearching" class="inline-block w-4 h-4 border-2 border-emerald-400 border-t-transparent rounded-full animate-spin"></span>
                        <span>{{ isSearching ? 'AI 檢索中...' : '開始智慧搜尋' }}</span>
                    </button>
                </div>

                <!-- Optional Extra-curricular Potential Drawer -->
                <div class="mt-2.5">
                    <button type="button" @click="showExtraProfile = !showExtraProfile"
                        class="text-xs font-bold text-fuchsia-700 hover:text-fuchsia-900 flex items-center gap-1 mx-auto">
                        <span>{{ showExtraProfile ? '▼' : '＋' }}</span>
                        <span>補充全人紀錄看不到的課外表現／作品潛能（選填）</span>
                    </button>
                    <div v-if="showExtraProfile" class="mt-2 p-3 rounded-xl bg-fuchsia-50/60 border border-fuchsia-200/70">
                        <textarea v-model="extraProfile" rows="2"
                            placeholder="例如：平常有在寫小說投稿、參加黑客松、社團策展或接案剪輯，希望能納入推薦考量…"
                            class="w-full px-3 py-2 bg-white border border-fuchsia-200 rounded-lg text-xs sm:text-sm focus:outline-none focus:ring-2 focus:ring-fuchsia-400 resize-none"></textarea>
                    </div>
                </div>
            </form>

            <!-- Starter Chips -->
            <div class="flex flex-wrap justify-center gap-2 max-w-3xl mx-auto mb-5">
                <button v-for="sample in starterQueries" :key="sample"
                    @click="runSearch(sample)"
                    :disabled="isSearching"
                    class="px-3 py-1.5 rounded-full text-xs font-medium bg-stone-100 hover:bg-emerald-50 text-stone-600 hover:text-emerald-800 border border-stone-200 hover:border-emerald-200 transition-colors">
                    {{ sample }}
                </button>
            </div>

            <!-- Privacy Notice -->
            <div class="max-w-3xl mx-auto mb-6 px-4 py-2.5 rounded-xl bg-stone-100/80 border border-stone-200/80 text-stone-500 text-xs flex items-start gap-2">
                <span class="mt-0.5">🔒</span>
                <span>
                    隱私提醒：啟用即時 AI 搜尋時，後端僅會將<b>去識別化</b>的課程名稱、學分與修習狀態（不含姓名或學號）提供給 Gemini 進行綜合比對；若未上傳檔案，則僅搜尋公開學程資料。
                </span>
            </div>

            <div v-if="errorMsg" class="max-w-3xl mx-auto mb-5 px-4 py-3 rounded-xl bg-rose-50 border border-rose-200 text-rose-700 text-sm">
                {{ errorMsg }}
            </div>

            <!-- Search Result -->
            <div v-if="result" class="space-y-6">
                <!-- AI Answer Box -->
                <div class="bg-gradient-to-br from-emerald-50/90 to-white border border-emerald-200/80 rounded-2xl p-5 sm:p-6 shadow-sm">
                    <div class="flex flex-wrap items-center justify-between gap-2 mb-3">
                        <div class="text-xs font-bold text-emerald-800 tracking-wider uppercase flex items-center gap-1.5">
                            <span>🤖</span> AI 綜合整理回答
                        </div>
                        <div class="flex items-center gap-2">
                            <span v-if="result.hasStudent" class="text-[11px] font-bold px-2 py-0.5 rounded-full bg-teal-100 text-teal-800">
                                已比對修課紀錄
                            </span>
                            <span class="text-[11px] font-bold px-2.5 py-0.5 rounded-full"
                                :class="result.searchMode === 'hybrid+llm' ? 'bg-emerald-600 text-white' : (result.searchMode === 'hybrid+groq' ? 'bg-amber-500 text-white' : 'bg-stone-200 text-stone-700')">
                                {{ result.searchMode === 'hybrid+llm' ? 'Hybrid RAG + Function Calling' : (result.searchMode === 'hybrid+groq' ? 'Hybrid RAG + Groq 備援' : '離線 Hybrid 檢索') }}
                            </span>
                        </div>
                    </div>

                    <div class="text-sm sm:text-base text-stone-700 leading-relaxed space-y-2">
                        <template v-for="(block, bi) in parseLineBlocks(result.answer)" :key="bi">
                            <hr v-if="block.kind === 'hr'" class="border-emerald-200/70 my-3" />
                            <h4 v-else-if="block.kind === 'heading'" class="font-bold text-emerald-950 font-serif text-base pt-1">
                                <template v-for="(seg, si) in parseInlineTokens(block.text)" :key="si">
                                    <a v-if="seg.type === 'link'" :href="seg.href" target="_blank" rel="noopener noreferrer" class="underline text-emerald-700 hover:text-emerald-900">{{ seg.text }}</a>
                                    <strong v-else-if="seg.type === 'bold'" class="font-bold">{{ seg.text }}</strong>
                                    <span v-else>{{ seg.text }}</span>
                                </template>
                            </h4>
                            <div v-else-if="block.kind === 'bullet'" class="flex items-start gap-2 pl-2">
                                <span class="text-emerald-600 font-bold mt-0.5">•</span>
                                <p class="flex-1">
                                    <template v-for="(seg, si) in parseInlineTokens(block.text)" :key="si">
                                        <a v-if="seg.type === 'link'" :href="seg.href" target="_blank" rel="noopener noreferrer" class="underline text-emerald-700 hover:text-emerald-900">{{ seg.text }}</a>
                                        <strong v-else-if="seg.type === 'bold'" class="font-bold text-stone-900">{{ seg.text }}</strong>
                                        <span v-else>{{ seg.text }}</span>
                                    </template>
                                </p>
                            </div>
                            <p v-else>
                                <template v-for="(seg, si) in parseInlineTokens(block.text)" :key="si">
                                    <a v-if="seg.type === 'link'" :href="seg.href" target="_blank" rel="noopener noreferrer" class="underline text-emerald-700 hover:text-emerald-900">{{ seg.text }}</a>
                                    <strong v-else-if="seg.type === 'bold'" class="font-bold text-stone-900">{{ seg.text }}</strong>
                                    <span v-else>{{ seg.text }}</span>
                                </template>
                            </p>
                        </template>
                    </div>

                    <!-- Tool Trace Accordion -->
                    <div v-if="result.toolCalls?.length" class="mt-4 pt-3 border-t border-emerald-200/60">
                        <button @click="showToolTrace = !showToolTrace"
                            class="text-xs font-bold text-emerald-700 hover:text-emerald-900 flex items-center gap-1.5">
                            <span>{{ showToolTrace ? '▼' : '▶' }}</span>
                            <span>檢視 AI 檢索與工具呼叫紀錄（共 {{ result.toolCalls.length }} 步）</span>
                        </button>
                        <div v-if="showToolTrace" class="mt-2.5 space-y-2">
                            <div v-for="(tc, idx) in result.toolCalls" :key="idx"
                                class="p-2.5 rounded-xl bg-white/80 border border-emerald-100 text-xs font-mono">
                                <div class="flex flex-wrap items-center justify-between gap-2 mb-1">
                                    <span class="font-bold text-emerald-800">{{ idx + 1 }}. {{ tc.name }}</span>
                                    <span class="font-sans text-stone-500">{{ tc.summary }}</span>
                                </div>
                                <div class="text-[11px] text-stone-400 break-all">{{ tc.args }}</div>
                            </div>
                        </div>
                    </div>
                </div>

                <!-- Matched Programs Cards -->
                <div v-if="result.matchedPrograms?.length">
                    <h3 class="text-lg font-bold text-emerald-900 font-serif mb-3">
                        相關學程推薦（{{ result.matchedPrograms.length }}）
                    </h3>
                    <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
                        <div v-for="prog in result.matchedPrograms" :key="prog.programID"
                            class="bg-white rounded-2xl border border-stone-200 p-5 shadow-sm flex flex-col justify-between gap-4 hover:border-emerald-300 transition-colors">
                            <div>
                                <div class="flex items-start justify-between gap-3 mb-2">
                                    <div>
                                        <div class="flex flex-wrap items-center gap-1.5 mb-1">
                                            <span class="text-[11px] font-bold px-2 py-0.5 rounded-md bg-stone-100 text-stone-600">
                                                {{ typeLabel(prog.type) }}
                                            </span>
                                            <span class="text-[11px] font-bold px-2 py-0.5 rounded-md border" :class="flexBadgeClass(prog.flexibilityLabel)">
                                                認列{{ prog.flexibilityLabel }} {{ prog.flexibilityScore }}/100
                                            </span>
                                            <span v-if="prog.isRestricted" class="text-[11px] font-bold px-2 py-0.5 rounded-md bg-stone-200 text-stone-700">
                                                院別限制
                                            </span>
                                        </div>
                                        <h4 class="text-lg font-bold text-stone-800 font-serif">{{ prog.programName }}</h4>
                                        <p class="text-xs text-stone-400">
                                            {{ (prog.colleges || []).join('、') }}・最低 {{ prog.minCredits }} 學分
                                        </p>
                                    </div>
                                </div>

                                <p v-if="prog.whyMatch" class="text-sm text-stone-700 leading-relaxed mb-3">
                                    {{ prog.whyMatch }}
                                </p>

                                <div v-if="prog.hasStudentData" class="mb-3 p-2.5 rounded-xl bg-emerald-50/70 border border-emerald-100 text-xs text-emerald-900 flex items-center justify-between">
                                    <span>已修 <b>{{ prog.passedCredits }}</b> / {{ prog.minCredits }} 學分</span>
                                    <span class="font-bold">剩餘 {{ prog.remainingCredits }} 學分（{{ Math.round((prog.completionRate || 0) * 100) }}%）</span>
                                </div>

                                <div v-if="prog.flexibilityNotes?.length || prog.strictNotes?.length" class="space-y-1 mb-3 text-xs">
                                    <div v-if="prog.flexibilityNotes?.length" class="text-emerald-700">
                                        ✓ {{ prog.flexibilityNotes.slice(0, 3).join('・') }}
                                    </div>
                                    <div v-if="prog.strictNotes?.length" class="text-rose-700">
                                        ! {{ prog.strictNotes.slice(0, 2).join('・') }}
                                    </div>
                                </div>

                                <div v-if="prog.matchedCourses?.length" class="flex flex-wrap gap-1">
                                    <span v-for="c in prog.matchedCourses.slice(0, 5)" :key="c"
                                        class="px-2 py-0.5 rounded-md bg-stone-100 text-stone-600 text-[11px]">
                                        {{ c }}
                                    </span>
                                </div>
                            </div>

                            <div class="flex gap-2 pt-3 border-t border-stone-100">
                                <button @click="emit('add-program', prog.programID, prog.programName)"
                                    :disabled="isInSelection(prog.programID)"
                                    class="flex-1 py-2 px-3 rounded-xl text-xs font-bold transition-all"
                                    :class="isInSelection(prog.programID) ? 'bg-stone-100 text-stone-400 cursor-default' : 'bg-emerald-600 text-white hover:bg-emerald-700'">
                                    {{ isInSelection(prog.programID) ? '已在檢核清單' : '+ 加入檢核清單' }}
                                </button>
                                <a v-if="prog.url" :href="prog.url" target="_blank" rel="noopener noreferrer"
                                    class="py-2 px-3 rounded-xl text-xs font-bold border border-stone-200 text-stone-600 hover:bg-stone-50">
                                    官網 ↗
                                </a>
                            </div>
                        </div>
                    </div>
                </div>

                <!-- Follow-up Suggestions -->
                <div v-if="result.followUpSuggestions?.length" class="pt-2">
                    <div class="text-xs font-bold text-stone-400 mb-2">你也可以接著問：</div>
                    <div class="flex flex-wrap gap-2">
                        <button v-for="fu in result.followUpSuggestions" :key="fu"
                            @click="runSearch(fu)"
                            class="px-3 py-1.5 rounded-full text-xs font-medium bg-white hover:bg-emerald-50 text-stone-600 hover:text-emerald-800 border border-stone-200 hover:border-emerald-300 transition-colors">
                            {{ fu }} →
                        </button>
                    </div>
                </div>
            </div>
        </div>
    </div>
</template>
