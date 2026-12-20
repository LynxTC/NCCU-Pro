<script setup>
import { ref, computed, watch, onMounted } from 'vue';

const props = defineProps({
    backendUrl: { type: String, default: '' },
    studentFile: { type: Object, default: null },
    selectedProgramIds: { type: Array, default: () => [] },
});

const emit = defineEmits(['add-program']);

const POTENTIAL_TAG_OPTIONS = [
    { id: '寫作與文學創作', icon: '✍️', label: '寫作／小說投稿' },
    { id: '程式開發與人工智慧', icon: '💻', label: '程式／Side Project' },
    { id: '資料分析與統計競賽', icon: '📊', label: '資料分析／競賽' },
    { id: '影音設計與數位內容', icon: '🎬', label: '影像／設計／剪輯' },
    { id: '創新創業與商業提案', icon: '💡', label: '商業提案／創業' },
    { id: '社會議題與地方創生', icon: '🌱', label: '社會議題／USR' },
    { id: '外語翻譯與跨文化', icon: '🌏', label: '外語／翻譯／交流' },
    { id: '策展文化與活動企劃', icon: '🏛️', label: '策展／藝文／企劃' },
    { id: '金融投資與經濟研究', icon: '📈', label: '金融／投資研究' },
];

const GUIDED_EXAMPLES = [
    '我有在外面寫小說投稿、經營個人文字創作帳號，希望找到能精進寫作與編輯的學程',
    '課外參加過黑客松並自學 Python，想把技術延伸到商管或資料分析應用',
    '平常在社團負責活動策展與影音剪輯，對文化資產或數位媒體很有興趣',
];

const selectedTags = ref([]);
const extraProfile = ref('');
const goalInput = ref('');
const isLoading = ref(false);
const errorMsg = ref('');
const mapData = ref(null);
const selectedNodeId = ref('');
const showAllEdgeLabels = ref(false);

const toggleTag = (tagId) => {
    const idx = selectedTags.value.indexOf(tagId);
    if (idx === -1) selectedTags.value.push(tagId);
    else selectedTags.value.splice(idx, 1);
};

const applyExample = (text) => {
    extraProfile.value = text;
    fetchCurriculumMap();
};

const typeLabel = (t) => {
    if (t === 'micro') return '微學程';
    if (t === 'specialty') return '院級專長';
    return '學分學程';
};

const roleLabel = (role) => {
    if (role === 'cross') return '觸類旁通';
    return '深耕延伸';
};

const roleDescription = (role) => {
    if (role === 'cross') return '跨學院或不同類型的橫向延伸，領域相近且能拓展跨界視角。';
    return '同領域／同學院脈絡的縱向加深（如微學程進階至學分學程）。';
};

const tierMeta = (tier) => {
    if ((tier ?? 1) <= 1) {
        return {
            label: '初步選擇',
            short: '初步',
            badge: 'bg-emerald-100 text-emerald-800 border border-emerald-200',
            stroke: '#059669',
            fill: '#ecfdf5',
        };
    }
    return {
        label: '後續延伸',
        short: '延伸',
        badge: 'bg-blue-100 text-blue-800 border border-blue-200',
        stroke: '#2563eb',
        fill: '#eff6ff',
    };
};

const edgeStyle = (rel) => {
    if (rel === '中心連結') return { stroke: '#78716c', dash: '4 4' };
    return { stroke: '#78716c', dash: '' };
};

const isInSelection = (id) => props.selectedProgramIds.includes(id);

const fetchCurriculumMap = async () => {
    isLoading.value = true;
    errorMsg.value = '';
    try {
        const fd = new FormData();
        if (props.studentFile) fd.append('student_json', props.studentFile);
        if (selectedTags.value.length > 0) fd.append('interest_tags', selectedTags.value.join(','));
        if (extraProfile.value.trim()) fd.append('extra_profile', extraProfile.value.trim());
        if (goalInput.value.trim()) fd.append('goal', goalInput.value.trim());

        const resp = await fetch(`${props.backendUrl}/api/curriculum-map`, {
            method: 'POST',
            body: fd,
        });
        if (!resp.ok) {
            const txt = await resp.text();
            throw new Error(txt || `HTTP ${resp.status}`);
        }
        mapData.value = await resp.json();
        selectedNodeId.value = '';
    } catch (err) {
        errorMsg.value = `無法產生課程地圖：${err.message}`;
    } finally {
        isLoading.value = false;
    }
};

// Free force-directed layout: no fixed circles; relative distance encodes semantic/course closeness
const layout = computed(() => {
    const width = 1120;
    const height = 620;
    const cx0 = width / 2;
    const cy0 = height - 88;

    if (!mapData.value || !mapData.value.nodes?.length) {
        return { nodes: [], edges: [], width, height, cx0, cy0, viewBox: `0 0 ${width} ${height}`, vbX: 0, vbY: 0, vbW: width, vbH: height };
    }

    const rawNodes = mapData.value.nodes;
    const rawEdges = mapData.value.edges || [];
    const nodeById = Object.fromEntries(rawNodes.map((n) => [n.programID, n]));
    const t1Nodes = rawNodes.filter((n) => (n.tier ?? 1) <= 1);
    const t2Nodes = rawNodes.filter((n) => (n.tier ?? 1) >= 2);

    // Deterministic initial positions fanning upward so simulation always stabilizes cleanly
    const simNodes = [];
    const simById = {};
    const spreadArc = (list, baseRadius, nodeR) => {
        const start = Math.PI + 0.3;
        const end = 2 * Math.PI - 0.3;
        const step = list.length > 1 ? (end - start) / (list.length - 1) : 0;
        list.forEach((n, idx) => {
            const ang = list.length === 1 ? Math.PI * 1.5 : start + step * idx;
            const obj = {
                id: n.programID,
                data: n,
                r: nodeR,
                tier: (n.tier ?? 1) <= 1 ? 1 : 2,
                x: cx0 + baseRadius * Math.cos(ang),
                y: cy0 + baseRadius * Math.sin(ang),
                vx: 0,
                vy: 0,
            };
            simNodes.push(obj);
            simById[obj.id] = obj;
        });
    };
    spreadArc(t1Nodes, 210, 30);
    spreadArc(t2Nodes, 355, 26);

    // Collect springs:
    //  1) Inter-program edges: rest length inversely proportional to similarity
    //  2) User -> Tier 1 anchors: gentle tether (shorter when student has higher progress)
    const springs = [];
    for (const e of rawEdges) {
        if (!simById[e.source] || !simById[e.target]) continue;
        const sim = Math.max(0.25, Math.min(1, e.similarity ?? 0.5));
        // Higher similarity -> significantly shorter distance
        const rest = Math.max(108, Math.min(285, 315 - sim * 235));
        springs.push({
            a: simById[e.source],
            b: simById[e.target],
            rest,
            k: 0.045 + sim * 0.03,
            fixedA: false,
        });
    }

    const userAnchor = { x: cx0, y: cy0, r: 44 };
    for (const n of t1Nodes) {
        const rate = Math.max(0, Math.min(1, n.completionRate || 0));
        const rest = 205 - rate * 60; // Higher completion pulls closer to "你"
        springs.push({
            a: userAnchor,
            b: simById[n.programID],
            rest,
            k: 0.018,
            fixedA: true,
        });
    }

    // Run deterministic damped force simulation (~220 iterations)
    const minX = 110;
    const maxX = width - 110;
    const minY = 66;
    const maxY = cy0 - 105;
    const repulsionStrength = 26000;
    const damping = 0.78;
    // Soft radial distance bands (still organic & NOT fixed on circles!):
    //  - 初步選擇 (tier 1) always stays closer to "你"
    //  - 後續延伸 (tier 2) is always strictly farther from "你" than every 初步選擇 node
    const t1MinR = 175;
    const t1MaxR = 255;
    const t2MinR = 340;
    const t2MaxR = 475;

    for (let iter = 0; iter < 240; iter++) {
        // Pairwise repulsion between all program nodes
        for (let i = 0; i < simNodes.length; i++) {
            for (let j = i + 1; j < simNodes.length; j++) {
                const a = simNodes[i];
                const b = simNodes[j];
                let dx = b.x - a.x;
                let dy = b.y - a.y;
                let dist = Math.hypot(dx, dy);
                if (dist < 0.01) {
                    dx = 1;
                    dy = 0.2 * ((i % 2) ? 1 : -1);
                    dist = Math.hypot(dx, dy);
                }
                const force = repulsionStrength / (dist * dist);
                const fx = (dx / dist) * force;
                const fy = (dy / dist) * force;
                a.vx -= fx;
                a.vy -= fy;
                b.vx += fx;
                b.vy += fy;

                // Hard minimum separation so circles and labels never overlap
                const minSep = a.r + b.r + 112;
                if (dist < minSep) {
                    const push = (minSep - dist) * 0.24;
                    const px = (dx / dist) * push;
                    const py = (dy / dist) * push;
                    a.x -= px;
                    a.y -= py;
                    b.x += px;
                    b.y += py;
                }
            }
        }

        // Spring forces (encodes relative closeness between programs!)
        for (const s of springs) {
            let dx = s.b.x - s.a.x;
            let dy = s.b.y - s.a.y;
            let dist = Math.hypot(dx, dy) || 1;
            const diff = dist - s.rest;
            const fx = (dx / dist) * diff * s.k;
            const fy = (dy / dist) * diff * s.k;
            if (!s.fixedA) {
                s.a.vx += fx;
                s.a.vy += fy;
            }
            s.b.vx -= fx;
            s.b.vy -= fy;
        }

        // Mild upward preference, horizontal centering, and radial tier ordering
        for (const a of simNodes) {
            const targetY = a.tier === 1 ? cy0 - 190 : cy0 - 360;
            a.vy += (targetY - a.y) * 0.008;
            a.vx += (cx0 - a.x) * 0.0015;

            a.vx *= damping;
            a.vy *= damping;
            a.x += Math.max(-18, Math.min(18, a.vx));
            a.y += Math.max(-18, Math.min(18, a.vy));

            // Keep every node in the upward half-plane and inside its organic radial zone
            a.x = Math.max(minX, Math.min(maxX, a.x));
            a.y = Math.max(minY, Math.min(maxY, a.y));

            let rx = a.x - userAnchor.x;
            let ry = a.y - userAnchor.y;
            let rDist = Math.hypot(rx, ry);
            if (rDist < 1) {
                rx = 0;
                ry = -1;
                rDist = 1;
            }
            const minR = a.tier === 1 ? t1MinR : t2MinR;
            const maxR = a.tier === 1 ? t1MaxR : t2MaxR;
            if (rDist < minR) {
                a.x = userAnchor.x + (rx / rDist) * minR;
                a.y = userAnchor.y + (ry / rDist) * minR;
            } else if (rDist > maxR) {
                a.x = userAnchor.x + (rx / rDist) * maxR;
                a.y = userAnchor.y + (ry / rDist) * maxR;
            }
            a.x = Math.max(minX, Math.min(maxX, a.x));
            a.y = Math.max(minY, Math.min(maxY, a.y));
        }
    }

    const posMap = {};
    const positionedNodes = simNodes.map((sn) => {
        const item = {
            ...sn.data,
            cx: sn.x,
            cy: sn.y,
            r: sn.r,
            depth: sn.tier,
            labelX: sn.x,
            labelY: sn.y + sn.r + 18,
            textAnchor: 'middle',
        };
        posMap[sn.id] = item;
        return item;
    });

    // Build curved edges (user spokes + inter-program links)
    const positionedEdges = [];
    for (const n of t1Nodes) {
        const target = posMap[n.programID];
        const midX = (cx0 + target.cx) / 2;
        const midY = (cy0 + target.cy) / 2;
        const cpx = midX;
        const cpy = midY + 14;
        positionedEdges.push({
            source: '__USER__',
            target: n.programID,
            relation: '中心連結',
            isUserSpoke: true,
            isTree: true,
            d: `M ${cx0} ${cy0} Q ${cpx} ${cpy} ${target.cx} ${target.cy}`,
            mx: 0.25 * cx0 + 0.5 * cpx + 0.25 * target.cx,
            my: 0.25 * cy0 + 0.5 * cpy + 0.25 * target.cy,
            similarity: 1,
        });
    }

    for (const e of rawEdges) {
        if (!posMap[e.source] || !posMap[e.target]) continue;
        const s = posMap[e.source];
        const t = posMap[e.target];
        const isTree = s.depth !== t.depth;
        const midX = (s.cx + t.cx) / 2;
        const midY = (s.cy + t.cy) / 2;
        // Subtle gentle curve perpendicular to the segment so parallel links stay legible
        const dx = t.cx - s.cx;
        const dy = t.cy - s.cy;
        const len = Math.hypot(dx, dy) || 1;
        const offset = isTree ? 0 : 18;
        const cpx = midX + (-dy / len) * offset;
        const cpy = midY + (dx / len) * offset;
        positionedEdges.push({
            ...e,
            isUserSpoke: false,
            isTree,
            d: `M ${s.cx} ${s.cy} Q ${cpx} ${cpy} ${t.cx} ${t.cy}`,
            mx: 0.25 * s.cx + 0.5 * cpx + 0.25 * t.cx,
            my: 0.25 * s.cy + 0.5 * cpy + 0.25 * t.cy,
        });
    }

    positionedEdges.sort((a, b) => Number(a.isTree) - Number(b.isTree));

    const validNodes = positionedNodes.filter((n) => nodeById[n.programID]);

    // Auto-crop SVG viewBox tightly around the actual constellation + label padding
    // so zero horizontal whitespace is wasted and every label renders large & crisp!
    let bMinX = cx0 - 70;
    let bMaxX = cx0 + 70;
    let bMinY = cy0 - 70;
    let bMaxY = cy0 + 82;
    for (const n of validNodes) {
        bMinX = Math.min(bMinX, n.cx - 92);
        bMaxX = Math.max(bMaxX, n.cx + 92);
        bMinY = Math.min(bMinY, n.cy - n.r - 24);
        bMaxY = Math.max(bMaxY, n.cy + n.r + 34);
    }
    const vbX = Math.floor(bMinX);
    const vbY = Math.floor(bMinY);
    const vbW = Math.ceil(bMaxX - bMinX);
    const vbH = Math.ceil(bMaxY - bMinY);

    return {
        nodes: validNodes,
        edges: positionedEdges,
        width,
        height,
        cx0,
        cy0,
        vbX,
        vbY,
        vbW,
        vbH,
        viewBox: `${vbX} ${vbY} ${vbW} ${vbH}`,
    };
});

const selectedNode = computed(() => {
    if (!mapData.value || !selectedNodeId.value) return null;
    return mapData.value.nodes.find((n) => n.programID === selectedNodeId.value) || null;
});

const selectedNodeEdges = computed(() => {
    if (!mapData.value || !selectedNodeId.value) return [];
    return mapData.value.edges.filter(
        (e) => e.source === selectedNodeId.value || e.target === selectedNodeId.value
    );
});

const programNameById = (id) => {
    const n = mapData.value?.nodes?.find((x) => x.programID === id);
    return n ? n.programName : id;
};

const ringCircumference = (r) => 2 * Math.PI * (r - 2);
const ringDashOffset = (r, rate) => {
    const c = ringCircumference(r);
    const clamped = Math.max(0, Math.min(1, rate || 0));
    return c * (1 - clamped);
};

const shortLabel = (name) => {
    if (!name) return '';
    return name.length > 11 ? name.slice(0, 10) + '…' : name;
};

const visibleEdgeLabels = computed(() => {
    const edges = layout.value.edges.filter((e) => !e.isUserSpoke);
    let chosen = [];

    if (selectedNodeId.value) {
        chosen = edges.filter((e) => selectedNodeId.value === e.source || selectedNodeId.value === e.target);
    } else if (showAllEdgeLabels.value) {
        chosen = edges.filter((e) => e.isTree);
    }
    if (chosen.length === 0) return [];

    // Always use crisp compact "%" pills on the diagram so they never pile up;
    // full relation labels are clearly shown in the side panel!
    const items = chosen.map((edge) => {
        const pct = Math.round((edge.similarity || 0) * 100);
        const text = `${pct}%`;
        const w = 44;
        const h = 21;
        return {
            ...edge,
            text,
            w,
            h,
            lx: edge.mx,
            ly: edge.my,
            anchorX: edge.mx,
            anchorY: edge.my,
        };
    });

    // Collision-avoidance relaxation pass: keep pills clear of each other AND clear of node circles
    const nodes = layout.value.nodes;
    const userX = layout.value.cx0;
    const userY = layout.value.cy0;
    const padX = 6;
    const padY = 5;

    for (let iter = 0; iter < 60; iter++) {
        // 1. Pill vs Pill separation
        for (let i = 0; i < items.length; i++) {
            for (let j = i + 1; j < items.length; j++) {
                const a = items[i];
                const b = items[j];
                const ox = (a.w + b.w) / 2 + padX - Math.abs(b.lx - a.lx);
                const oy = (a.h + b.h) / 2 + padY - Math.abs(b.ly - a.ly);
                if (ox > 0 && oy > 0) {
                    if (oy <= ox) {
                        const dir = b.ly >= a.ly ? 1 : -1;
                        a.ly -= (oy / 2) * dir;
                        b.ly += (oy / 2) * dir;
                    } else {
                        const dir = b.lx >= a.lx ? 1 : -1;
                        a.lx -= (ox / 2) * dir;
                        b.lx += (ox / 2) * dir;
                    }
                }
            }
        }

        // 2. Pill vs Node circle separation (including central "你")
        for (const it of items) {
            for (const n of nodes) {
                const halfW = it.w / 2 + 6;
                const halfH = it.h / 2 + 6;
                const dx = it.lx - n.cx;
                const dy = it.ly - n.cy;
                const minDistX = halfW + n.r;
                const minDistY = halfH + n.r;
                if (Math.abs(dx) < minDistX && Math.abs(dy) < minDistY) {
                    const pushX = minDistX - Math.abs(dx);
                    const pushY = minDistY - Math.abs(dy);
                    if (pushY < pushX) {
                        it.ly += (dy >= 0 ? 1 : -1) * pushY * 0.5;
                    } else {
                        it.lx += (dx >= 0 ? 1 : -1) * pushX * 0.5;
                    }
                }
            }
            const udx = it.lx - userX;
            const udy = it.ly - userY;
            const uDist = Math.hypot(udx, udy) || 1;
            const minUDist = 62 + it.h / 2;
            if (uDist < minUDist) {
                it.lx += (udx / uDist) * (minUDist - uDist) * 0.6;
                it.ly += (udy / uDist) * (minUDist - uDist) * 0.6;
            }

            // Gentle tether back toward original edge midpoint
            it.lx += (it.anchorX - it.lx) * 0.04;
            it.ly += (it.anchorY - it.ly) * 0.04;

            // Clamp inside cropped SVG viewBox
            it.lx = Math.max(layout.value.vbX + it.w / 2 + 6, Math.min(layout.value.vbX + layout.value.vbW - it.w / 2 - 6, it.lx));
            it.ly = Math.max(layout.value.vbY + it.h / 2 + 6, Math.min(layout.value.vbY + layout.value.vbH - it.h / 2 - 6, it.ly));
        }
    }

    return items.map((it) => ({
        ...it,
        moved: Math.hypot(it.lx - it.anchorX, it.ly - it.anchorY) > 16,
    }));
});

const toggleSelectNode = (id) => {
    selectedNodeId.value = selectedNodeId.value === id ? '' : id;
};

const userCenterSubtitle = computed(() => {
    const parts = [];
    if (props.studentFile) parts.push('修課紀錄');
    if (selectedTags.value.length > 0 || extraProfile.value.trim() || goalInput.value.trim()) {
        parts.push('課外潛能');
    }
    return parts.length > 0 ? parts.join(' + ') : '探索模式';
});

watch(() => props.studentFile, () => {
    fetchCurriculumMap();
});

onMounted(() => {
    fetchCurriculumMap();
});
</script>

<template>
    <div class="mb-8 animate-entry delay-300">
        <div class="bg-white/65 backdrop-blur-md p-6 sm:p-8 rounded-3xl border border-white/60 shadow-xl shadow-stone-200/40">
            <div class="mb-5">
                <h2 class="text-2xl sm:text-3xl font-bold text-emerald-900 font-serif tracking-wide flex flex-wrap items-center gap-2">
                    <span>🗺️</span> 個人化課程地圖
                    <span class="text-xs font-sans font-bold px-2.5 py-0.5 rounded-full bg-amber-100 text-amber-800 border border-amber-200">實驗功能</span>
                </h2>
                <p class="text-stone-600 text-sm sm:text-base mt-1.5 leading-relaxed">
                    以<strong>「你」</strong>為中心向外發散——除了校內全人修課紀錄，也可以補充你在課外的作品、創作、競賽與興趣，發掘成績單看不見的潛能！
                </p>
            </div>

            <!-- Guided Extra-curricular Potential Discovery Panel -->
            <div class="bg-gradient-to-br from-fuchsia-50/50 via-stone-50/90 to-emerald-50/50 border border-stone-200/90 rounded-2xl p-5 mb-6 space-y-4">
                <div>
                    <div class="flex flex-wrap items-center justify-between gap-2 mb-2">
                        <label class="text-xs font-bold text-stone-700 tracking-wide">
                            Step 1｜勾選你的課外興趣或擅長領域（可複選，沒有在修課紀錄裡也沒關係）
                        </label>
                        <button v-if="selectedTags.length" @click="selectedTags = []"
                            class="text-[11px] font-bold text-stone-400 hover:text-stone-600">
                            清除標籤
                        </button>
                    </div>
                    <div class="flex flex-wrap gap-2">
                        <button v-for="tag in POTENTIAL_TAG_OPTIONS" :key="tag.id"
                            @click="toggleTag(tag.id)"
                            type="button"
                            class="px-3 py-1.5 rounded-full text-xs font-bold border transition-all duration-200 flex items-center gap-1.5"
                            :class="selectedTags.includes(tag.id)
                                ? 'bg-fuchsia-600 text-white border-fuchsia-600 shadow-sm scale-[1.02]'
                                : 'bg-white text-stone-600 border-stone-200 hover:border-fuchsia-300 hover:text-fuchsia-800'">
                            <span>{{ tag.icon }}</span>
                            <span>{{ tag.label }}</span>
                        </button>
                    </div>
                </div>

                <div class="grid grid-cols-1 md:grid-cols-12 gap-3 items-start">
                    <div class="md:col-span-6">
                        <label class="block text-xs font-bold text-stone-700 mb-1.5">
                            Step 2｜說說全人紀錄看不到的課外表現或作品（選填）
                        </label>
                        <textarea v-model="extraProfile" rows="2"
                            placeholder="例如：平常在外面寫小說投稿、接案剪輯、經營自媒體、参加黑客松或社團策展…"
                            class="w-full px-3.5 py-2 bg-white border border-stone-300 rounded-xl text-sm focus:outline-none focus:ring-2 focus:ring-fuchsia-400 focus:border-fuchsia-400 resize-none"></textarea>
                    </div>
                    <div class="md:col-span-4">
                        <label class="block text-xs font-bold text-stone-700 mb-1.5">
                            未來想往哪個方向探索？（選填）
                        </label>
                        <input v-model="goalInput" type="text"
                            placeholder="例如：把寫作專長結合數位內容或編輯"
                            @keyup.enter="fetchCurriculumMap"
                            class="w-full px-3.5 py-2.5 bg-white border border-stone-300 rounded-xl text-sm focus:outline-none focus:ring-2 focus:ring-emerald-400 focus:border-emerald-400" />
                    </div>
                    <div class="md:col-span-2 md:pt-6">
                        <button @click="fetchCurriculumMap" :disabled="isLoading"
                            class="w-full py-2.5 px-4 bg-stone-900 text-emerald-400 hover:bg-stone-800 rounded-xl text-sm font-bold transition-all shadow-sm disabled:opacity-50 flex items-center justify-center gap-2 whitespace-nowrap">
                            <span v-if="isLoading" class="inline-block w-4 h-4 border-2 border-emerald-400 border-t-transparent rounded-full animate-spin"></span>
                            <span>{{ isLoading ? '編製中' : '繪製地圖' }}</span>
                        </button>
                    </div>
                </div>

                <!-- Quick inspiring example pills -->
                <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
                    <span class="text-stone-400 font-bold">沒靈感？試試範例：</span>
                    <button v-for="(ex, idx) in GUIDED_EXAMPLES" :key="idx"
                        @click="applyExample(ex)"
                        type="button"
                        class="px-2.5 py-1 rounded-lg bg-white/90 hover:bg-fuchsia-50 text-stone-500 hover:text-fuchsia-800 border border-stone-200 hover:border-fuchsia-200 transition-colors truncate max-w-[260px]"
                        :title="ex">
                        {{ ex.slice(0, 18) }}…
                    </button>
                </div>
            </div>

            <div v-if="!studentFile" class="mb-5 px-4 py-3 rounded-xl bg-amber-50/80 border border-amber-200/80 text-amber-800 text-xs sm:text-sm flex items-center gap-2">
                <span>💡</span>
                <span>還沒上傳全人 JSON 也可以先體驗！只要填寫上方的課外潛能或標籤，系統就能以「你」為中心推薦潛力學程；上傳 JSON 後會再同步標註校內修課進度。</span>
            </div>

            <div v-if="errorMsg" class="mb-5 px-4 py-3 rounded-xl bg-rose-50 border border-rose-200 text-rose-700 text-sm">
                {{ errorMsg }}
            </div>

            <div v-if="mapData" class="space-y-6">
                <!-- Summary Banner -->
                <div class="p-4 sm:p-5 rounded-2xl bg-gradient-to-r from-emerald-50 to-teal-50/60 border border-emerald-200/70">
                    <div class="flex flex-wrap items-center justify-between gap-2 mb-2">
                        <span class="text-xs font-bold text-emerald-800 tracking-wider uppercase">AI 路徑總結</span>
                        <span class="text-[11px] font-bold px-2.5 py-0.5 rounded-full"
                            :class="mapData.mode === 'hybrid+llm' ? 'bg-emerald-600 text-white' : (mapData.mode === 'hybrid+groq' ? 'bg-amber-500 text-white' : 'bg-stone-200 text-stone-700')">
                            {{ mapData.mode === 'hybrid+llm' ? 'Gemini 推理 + 語意圖譜' : (mapData.mode === 'hybrid+groq' ? 'Groq 備援 + 語意圖譜' : '離線向量/重疊圖譜') }}
                        </span>
                    </div>
                    <p class="text-stone-700 text-sm sm:text-base leading-relaxed">{{ mapData.summary }}</p>
                </div>

                <!-- Semicircle Radial Tree + Side Detail Panel -->
                <div class="grid grid-cols-1 lg:grid-cols-12 gap-5 items-start">
                    <div :class="selectedNode ? 'lg:col-span-8' : 'lg:col-span-12'"
                        class="bg-white rounded-2xl border border-stone-200 p-3 sm:p-5 shadow-inner overflow-hidden transition-all duration-300">
                        <!-- Legend + Explanation -->
                        <div class="mb-3 px-1 space-y-2">
                            <div class="flex flex-wrap items-center justify-between gap-2">
                                <div class="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-[11px] font-bold text-stone-500">
                                    <span class="flex items-center gap-1.5"><span class="w-3 h-3 rounded-full bg-stone-900 border-2 border-emerald-400"></span>你（中心）</span>
                                    <span class="flex items-center gap-1.5 cursor-help" title="優先切入的主要學程">
                                        <span class="w-3 h-3 rounded-full bg-emerald-100 border-2 border-emerald-600"></span>初步選擇
                                    </span>
                                    <span class="flex items-center gap-1.5 cursor-help" title="從初步選擇向外深耕或跨域延伸的學程">
                                        <span class="w-3 h-3 rounded-full bg-blue-100 border-2 border-blue-600"></span>後續延伸
                                    </span>
                                    <span class="flex items-center gap-1.5 text-stone-400 font-medium">
                                        ↔ 距離越近 ＝ 領域與課程越相近
                                    </span>
                                </div>
                                <div class="flex items-center gap-2">
                                    <button type="button" @click="showAllEdgeLabels = !showAllEdgeLabels"
                                        class="px-2.5 py-1 rounded-full text-[11px] font-bold border transition-colors"
                                        :class="showAllEdgeLabels ? 'bg-emerald-600 text-white border-emerald-600' : 'bg-white text-stone-500 border-stone-200 hover:border-emerald-300 hover:text-emerald-700'">
                                        {{ showAllEdgeLabels ? '✓ 已顯示連線數值' : '顯示連線數值' }}
                                    </button>
                                    <span class="text-[11px] font-bold text-stone-400">
                                        {{ selectedNode ? '再次點擊節點或 × 收合' : '👆 點擊學程看細節' }}
                                    </span>
                                </div>
                            </div>
                            <div class="flex flex-wrap gap-x-4 gap-y-1 text-[11px] text-stone-500 bg-stone-50/90 border border-stone-100 rounded-xl px-3 py-2">
                                <span><b class="text-emerald-700">顏色</b>：區分「初步選擇」（綠）與「後續延伸」（藍），與下方路徑階段一一對應</span>
                                <span><b class="text-stone-700">距離</b>：節點彼此越靠近，代表語意相似度與課程重疊度越高</span>
                            </div>
                        </div>

                        <div class="w-full">
                            <svg :viewBox="layout.viewBox"
                                class="w-full max-w-[980px] mx-auto h-auto select-none block"
                                @click.self="selectedNodeId = ''">
                                <!-- Radial Spokes & Inter-program Curves (drawn behind nodes) -->
                                <g v-for="(edge, idx) in layout.edges" :key="`${edge.source}-${edge.target}-${idx}`" pointer-events="none">
                                    <path :d="edge.d"
                                        fill="none"
                                        :stroke="edgeStyle(edge.relation).stroke"
                                        :stroke-dasharray="edge.isTree ? edgeStyle(edge.relation).dash : '3 5'"
                                        :stroke-width="(selectedNodeId === edge.source || selectedNodeId === edge.target) ? 3.4 : (edge.isUserSpoke ? 2.4 : (edge.isTree ? 2.0 : 1))"
                                        :opacity="selectedNodeId
                                            ? ((selectedNodeId === edge.source || selectedNodeId === edge.target) ? 0.95 : 0.14)
                                            : (edge.isTree ? 0.78 : 0.2)"
                                        class="transition-all duration-300" />
                                </g>

                                <!-- Central "你" User Node -->
                                <g class="pointer-events-none">
                                    <circle :cx="layout.cx0" :cy="layout.cy0" r="54"
                                        fill="#ecfdf5" stroke="#10b981" stroke-width="1.2" opacity="0.65" />
                                    <circle :cx="layout.cx0" :cy="layout.cy0" r="42"
                                        fill="#1c1917" stroke="#34d399" stroke-width="3.5" />
                                    <text :x="layout.cx0" :y="layout.cy0 + 2" text-anchor="middle"
                                        class="text-[20px] font-bold fill-emerald-300 font-serif">
                                        你
                                    </text>
                                    <text :x="layout.cx0" :y="layout.cy0 + 19" text-anchor="middle"
                                        class="text-[9px] font-bold fill-stone-300">
                                        起點中心
                                    </text>
                                    <text :x="layout.cx0" :y="layout.cy0 + 68" text-anchor="middle"
                                        class="text-[12px] font-bold fill-stone-600">
                                        {{ userCenterSubtitle }}
                                    </text>
                                </g>

                                <!-- Program Nodes (colored strictly by Tier) -->
                                <g v-for="node in layout.nodes" :key="node.programID"
                                    @click.stop="toggleSelectNode(node.programID)"
                                    class="cursor-pointer group">
                                    <circle v-if="selectedNodeId === node.programID"
                                        :cx="node.cx" :cy="node.cy" :r="node.r + 8"
                                        fill="none" :stroke="tierMeta(node.tier).stroke" stroke-width="2.5" stroke-dasharray="4 3" />

                                    <circle :cx="node.cx" :cy="node.cy" :r="node.r"
                                        :fill="tierMeta(node.tier).fill"
                                        :stroke="tierMeta(node.tier).stroke"
                                        :stroke-width="selectedNodeId === node.programID ? 3.2 : 2.2"
                                        :opacity="selectedNodeId && selectedNodeId !== node.programID ? 0.85 : 1"
                                        class="transition-all duration-200" />

                                    <circle v-if="mapData.hasStudent && (node.completionRate || 0) > 0"
                                        :cx="node.cx" :cy="node.cy" :r="node.r - 2"
                                        fill="none"
                                        :stroke="tierMeta(node.tier).stroke"
                                        stroke-width="4"
                                        stroke-linecap="round"
                                        :stroke-dasharray="ringCircumference(node.r)"
                                        :stroke-dashoffset="ringDashOffset(node.r, node.completionRate)"
                                        :transform="`rotate(-90 ${node.cx} ${node.cy})`" />

                                    <text :x="node.cx" :y="node.cy + 1" text-anchor="middle"
                                        class="text-[11px] font-bold fill-stone-800 pointer-events-none">
                                        {{ mapData.hasStudent ? `${Math.round((node.completionRate || 0) * 100)}%` : `${node.minCredits}學` }}
                                    </text>
                                    <text :x="node.cx" :y="node.cy + 13" text-anchor="middle"
                                        class="text-[8.5px] font-bold pointer-events-none"
                                        :fill="tierMeta(node.tier).stroke">
                                        {{ tierMeta(node.tier).short }}
                                    </text>

                                    <text :x="node.labelX" :y="node.labelY"
                                        :text-anchor="node.textAnchor"
                                        paint-order="stroke" stroke="white" stroke-width="5" stroke-linejoin="round"
                                        class="font-serif font-bold pointer-events-none transition-all duration-200"
                                        :class="selectedNodeId === node.programID ? 'text-[13px] fill-stone-950' : 'text-[12px] fill-stone-700'">
                                        {{ shortLabel(node.programName) }}
                                    </text>
                                    <title>{{ node.programName }}（{{ tierMeta(node.tier).label }}・{{ node.minCredits }} 學分）</title>
                                </g>

                                <!-- Top-most Edge Pill Labels Layer (collision-free & never occluded) -->
                                <g v-for="(edge, idx) in visibleEdgeLabels" :key="`lbl-${edge.source}-${edge.target}-${idx}`" pointer-events="none">
                                    <line v-if="edge.moved"
                                        :x1="edge.anchorX" :y1="edge.anchorY"
                                        :x2="edge.lx" :y2="edge.ly"
                                        :stroke="edgeStyle(edge.relation).stroke"
                                        stroke-width="1"
                                        stroke-dasharray="2 2"
                                        opacity="0.55" />
                                    <rect
                                        :x="edge.lx - edge.w / 2"
                                        :y="edge.ly - edge.h / 2"
                                        :width="edge.w"
                                        :height="edge.h"
                                        :rx="edge.h / 2"
                                        fill="rgba(255,255,255,0.97)"
                                        :stroke="edgeStyle(edge.relation).stroke"
                                        stroke-width="1.6" />
                                    <text
                                        :x="edge.lx"
                                        :y="edge.ly + 4"
                                        text-anchor="middle"
                                        :class="edge.w <= 50 ? 'text-[10.5px] font-bold' : 'text-[11.5px] font-bold'"
                                        :fill="edgeStyle(edge.relation).stroke">
                                        {{ edge.text }}
                                    </text>
                                </g>
                            </svg>
                        </div>
                    </div>

                    <!-- Side Detail Panel -->
                    <aside v-if="selectedNode"
                        class="lg:col-span-4 bg-white rounded-2xl border border-stone-200 p-5 shadow-sm lg:sticky lg:top-6 max-h-[680px] overflow-y-auto relative">
                        <button @click="selectedNodeId = ''"
                            aria-label="關閉學程細節"
                            class="absolute top-3.5 right-3.5 w-8 h-8 rounded-full bg-stone-100 hover:bg-stone-200 text-stone-500 flex items-center justify-center font-bold transition-colors">
                            ×
                        </button>

                        <div class="pr-8 mb-3">
                            <div class="flex flex-wrap items-center gap-1.5 mb-2">
                                <span class="text-[11px] font-bold px-2.5 py-0.5 rounded-full" :class="tierMeta(selectedNode.tier).badge">
                                    {{ tierMeta(selectedNode.tier).label }}
                                </span>
                                <span class="text-[11px] font-bold px-2.5 py-0.5 rounded-full bg-stone-100 text-stone-600">
                                    {{ roleLabel(selectedNode.role) }}
                                </span>
                                <span class="text-[11px] font-bold px-2.5 py-0.5 rounded-full bg-stone-100 text-stone-600">
                                    {{ typeLabel(selectedNode.type) }}
                                </span>
                            </div>
                            <h3 class="text-lg font-bold text-stone-800 font-serif leading-snug">
                                {{ selectedNode.programName }}
                            </h3>
                            <p class="text-xs text-stone-400 mt-1">{{ (selectedNode.colleges || []).join('、') }}</p>
                            <p class="text-[11px] text-stone-500 mt-2 bg-stone-50 border border-stone-100 rounded-lg px-2.5 py-1.5 leading-relaxed">
                                {{ roleDescription(selectedNode.role) }}
                            </p>
                        </div>

                        <div class="grid grid-cols-2 gap-2.5 mb-4 text-center">
                            <div class="p-2.5 rounded-xl bg-stone-50 border border-stone-100">
                                <div class="text-[11px] text-stone-400 font-bold">學分門檻</div>
                                <div class="text-xl font-bold text-stone-800 font-serif">{{ selectedNode.minCredits }}</div>
                            </div>
                            <div class="p-2.5 rounded-xl bg-stone-50 border border-stone-100">
                                <div class="text-[11px] text-stone-400 font-bold">認列彈性</div>
                                <div class="text-sm font-bold text-emerald-700 mt-1">
                                    {{ selectedNode.flexibilityLabel }} ({{ selectedNode.flexibilityScore }})
                                </div>
                            </div>
                        </div>

                        <div v-if="mapData.hasStudent" class="mb-4 p-3 rounded-xl bg-emerald-50/80 border border-emerald-100 text-xs text-emerald-900">
                            目前進度：已修 <b>{{ selectedNode.passedCredits }}</b> / {{ selectedNode.minCredits }} 學分
                            （剩餘 <b>{{ selectedNode.remainingCredits }}</b> 學分・{{ Math.round((selectedNode.completionRate || 0) * 100) }}%）
                        </div>

                        <div class="mb-4">
                            <div class="text-xs font-bold text-stone-500 mb-1">推薦原因</div>
                            <p class="text-sm text-stone-700 leading-relaxed">{{ selectedNode.reason }}</p>
                        </div>

                        <div v-if="selectedNode.suggestedCourses?.length" class="mb-4">
                            <div class="text-xs font-bold text-stone-500 mb-1.5">建議優先修習課程</div>
                            <div class="flex flex-wrap gap-1.5">
                                <span v-for="c in selectedNode.suggestedCourses" :key="c"
                                    class="px-2.5 py-1 rounded-lg bg-stone-100 text-stone-700 text-xs font-medium">
                                    {{ c }}
                                </span>
                            </div>
                        </div>

                        <div v-if="selectedNodeEdges.length" class="mb-5">
                            <div class="text-xs font-bold text-stone-500 mb-1.5">關聯學程（點擊跳轉）</div>
                            <div class="space-y-2">
                                <button v-for="(edge, idx) in selectedNodeEdges" :key="idx"
                                    @click="selectedNodeId = (edge.source === selectedNode.programID ? edge.target : edge.source)"
                                    class="w-full text-left p-2.5 rounded-xl bg-stone-50 hover:bg-emerald-50 border border-stone-100 hover:border-emerald-200 text-xs transition-colors">
                                    <div class="font-bold text-stone-700 flex items-center justify-between gap-2">
                                        <span>
                                            {{ edge.source === selectedNode.programID ? '→ ' + programNameById(edge.target) : '← ' + programNameById(edge.source) }}
                                        </span>
                                        <span class="text-emerald-700 whitespace-nowrap">{{ edge.relation }} {{ (edge.similarity * 100).toFixed(0) }}%</span>
                                    </div>
                                    <p v-if="edge.sharedCourses?.length" class="text-stone-500 mt-1">
                                        共用：{{ edge.sharedCourses.slice(0, 4).join('、') }}
                                    </p>
                                </button>
                            </div>
                        </div>

                        <div class="flex gap-2">
                            <button @click="emit('add-program', selectedNode.programID, selectedNode.programName)"
                                :disabled="isInSelection(selectedNode.programID)"
                                class="flex-1 py-2.5 px-3 rounded-xl text-xs font-bold transition-all"
                                :class="isInSelection(selectedNode.programID) ? 'bg-stone-100 text-stone-400 cursor-default' : 'bg-emerald-600 text-white hover:bg-emerald-700 shadow-sm'">
                                {{ isInSelection(selectedNode.programID) ? '已在檢核清單' : '+ 加入檢核清單' }}
                            </button>
                            <a v-if="selectedNode.url" :href="selectedNode.url" target="_blank" rel="noopener noreferrer"
                                class="py-2.5 px-3 rounded-xl text-xs font-bold border border-stone-200 text-stone-600 hover:bg-stone-50">
                                官網 ↗
                            </a>
                        </div>
                    </aside>
                </div>

                <!-- Roadmap Steps Timeline -->
                <div v-if="mapData.roadmapSteps?.length">
                    <h3 class="text-lg font-bold text-emerald-900 font-serif mb-3">建議修習路徑階段</h3>
                    <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
                        <div v-for="step in mapData.roadmapSteps" :key="step.phase"
                            class="bg-white rounded-2xl border border-stone-200 p-5 shadow-sm flex flex-col">
                            <div class="flex items-center justify-between mb-2">
                                <span class="px-2.5 py-0.5 rounded-full text-xs font-bold border"
                                    :class="step.phase === 1 ? 'bg-emerald-100 text-emerald-800 border-emerald-200' : 'bg-blue-100 text-blue-800 border-blue-200'">
                                    {{ step.phase === 1 ? '初步選擇' : '後續延伸' }}
                                </span>
                                <span class="text-xs font-bold text-stone-400">預估 {{ step.estimatedCredits }} 學分</span>
                            </div>
                            <h4 class="font-bold text-stone-800 font-serif text-base mb-2">{{ step.title }}</h4>
                            <p class="text-xs text-stone-600 leading-relaxed mb-3 flex-grow">{{ step.advice }}</p>
                            <div v-if="step.programIDs?.length" class="mb-2 flex flex-wrap gap-1">
                                <button v-for="pid in step.programIDs" :key="pid" @click="selectedNodeId = pid"
                                    class="px-2 py-0.5 rounded-md text-[11px] font-bold transition-colors"
                                    :class="step.phase === 1 ? 'bg-emerald-50 hover:bg-emerald-100 text-emerald-800' : 'bg-blue-50 hover:bg-blue-100 text-blue-800'">
                                    {{ programNameById(pid) }}
                                </button>
                            </div>
                            <div v-if="step.courses?.length" class="pt-2 border-t border-stone-100 text-[11px] text-stone-500">
                                優先建議：{{ step.courses.slice(0, 4).join('、') }}
                            </div>
                        </div>
                    </div>
                </div>
            </div>
        </div>
    </div>
</template>
