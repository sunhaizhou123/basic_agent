// 全局状态
let sessionId = localStorage.getItem('session_id') || '';
let currentUser = null;
try { const s = localStorage.getItem('current_user'); if (s) currentUser = JSON.parse(s); } catch (_) {}
let threadId = '';
let threadList = [];
let sidebarCollapsed = false;
let contextTargetId = null;
let taskList = [];
let pendingFiles = []; // { mimeType, data (base64), previewUrl?, name, type: 'image'|'pdf'|'docx' }
// 每个对话线程独立的审批模式（切换线程时自动恢复该线程的模式）
const APPROVAL_MODES = new Set(['plan', 'accept_edits', 'auto']);
let threadApprovalModes = {};
try {
    const storedModes = JSON.parse(localStorage.getItem('thread_approval_modes') || '{}');
    if (storedModes && typeof storedModes === 'object' && !Array.isArray(storedModes)) {
        threadApprovalModes = storedModes;
    }
} catch (_) {}
let approvalMode = 'plan'; // 当前活跃模式，随线程切换而变化

function normalizeApprovalMode(mode) {
    return APPROVAL_MODES.has(mode) ? mode : 'plan';
}

function getThreadApprovalMode(tid) {
    return normalizeApprovalMode(threadApprovalModes[tid]);
}
function saveThreadApprovalMode(tid, mode) {
    if (!tid) return;
    threadApprovalModes[tid] = normalizeApprovalMode(mode);
    localStorage.setItem('thread_approval_modes', JSON.stringify(threadApprovalModes));
}

// 每个线程独立的流状态（支持多线程并发对话）
const threadStreamState = {}; // key: threadId, value: { isStreaming, abortController }

// 每个线程独立的 DOM 容器（切换线程时不销毁，只隐藏/显示）
const threadContainers = {}; // key: threadId, value: HTMLElement

const API = '/api/v1';

// 获取/设置当前线程的流状态
function getStreamState(tid) {
    if (!threadStreamState[tid]) {
        threadStreamState[tid] = { isStreaming: false, abortController: null, stopped: false };
    }
    return threadStreamState[tid];
}
function isThreadStreaming(tid) { return getStreamState(tid).isStreaming; }
function isCurrentThreadStreaming() { return isThreadStreaming(threadId); }

// 获取指定线程的聊天消息容器（每个线程独立，切换时不销毁）
function getThreadContainer(tid) {
    if (!threadContainers[tid]) {
        const el = document.createElement('div');
        el.className = 'thread-messages';
        el.dataset.threadId = tid;
        threadContainers[tid] = el;
    }
    return threadContainers[tid];
}

// 切换到指定线程的容器（隐藏其他所有容器，显示目标容器）
function switchToThreadContainer(tid) {
    const wrapper = document.getElementById('chat-messages');
    // 隐藏所有线程容器
    wrapper.querySelectorAll('.thread-messages').forEach(el => {
        el.classList.remove('active');
    });
    // 确保目标容器在 wrapper 中
    const container = getThreadContainer(tid);
    if (!container.parentElement) {
        wrapper.appendChild(container);
    }
    container.classList.add('active');
}

// ========== Markdown 渲染 ==========

// 轻量自写 markdown 渲染器，不依赖外部库
function renderMarkdown(text) {
    if (!text) return '';
    let html = String(text);

    // 转义 HTML 特殊字符（保留 markdown 语法符号）
    html = html.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

    // 代码块 ```...```
    // 必须先处理，避免内部被后续正则误处理
    // 处理完整代码块
    html = html.replace(/```(\w*)\n([\s\S]*?)```/g, (_, lang, code) => {
        return `\x00PRE\x00${lang}\x01${code.trim()}\x02`;
    });
    // 处理未闭合的代码块（流式过程中 ``` 已开始但尚未闭合）
    html = html.replace(/```(\w*)\n([\s\S]*)$/g, (_, lang, code) => {
        return `\x00PRE\x00${lang}\x01${code.trim()}\x02`;
    });

    // 行内代码 `...`
    html = html.replace(/`([^`]+)`/g, '<code>$1</code>');

    // 标题（宽松匹配：允许 ### 后面没有空格，也允许行首有少量空格）
    // 流式过程中 ### 和内容可能逐字符到达，所以需要宽松匹配
    html = html.replace(/^ {0,3}###\s+(.+)$/gm, '<h3>$1</h3>');
    html = html.replace(/^ {0,3}##\s+(.+)$/gm, '<h2>$1</h2>');
    html = html.replace(/^ {0,3}#\s+(.+)$/gm, '<h1>$1</h1>');
    // 流式阶段：### 后面没有空格但紧跟非换行字符（如 "###页" 在流式拼接中出现）
    html = html.replace(/^ {0,3}(#{1,3})([^#\s].*)$/gm, (_, hashes, content) => {
        const level = hashes.length;
        return `<h${level}>${content}</h${level}>`;
    });

    // 粗体和斜体
    html = html.replace(/\*\*(.+?)\*\*/g, '<strong>$1</strong>');
    html = html.replace(/\*(.+?)\*/g, '<em>$1</em>');

    // 链接
    html = html.replace(/\[([^\]]+)\]\(([^)]+)\)/g, (_, label, rawTarget) => {
        const target = sanitizeMarkdownLink(rawTarget);
        if (!target) return label;
        return `<a href="${escapeAttribute(target)}" target="_blank" rel="noopener noreferrer">${label}</a>`;
    });

    // 表格
    html = html.replace(/((?:^\|.+\|$\n?)+)/gm, (block) => {
        const rows = block.trim().split('\n');
        if (rows.length < 2) return block;
        let tableHtml = '<table>';
        rows.forEach((row, i) => {
            if (/^\|[\s\-:|]+\|$/.test(row)) return;
            const cells = row.split('|').filter(c => c.trim() !== '');
            const tag = i === 0 ? 'th' : 'td';
            tableHtml += '<tr>' + cells.map(c => `<${tag}>${c.trim()}</${tag}>`).join('') + '</tr>';
        });
        tableHtml += '</table>';
        return tableHtml;
    });

    // 无序列表
    html = html.replace(/^[\-\*] (.+)$/gm, '<li>$1</li>');
    html = html.replace(/((?:<li>.*<\/li>\n?)+)/g, '<ul>$1</ul>');

    // 有序列表
    html = html.replace(/^\d+\. (.+)$/gm, '<li>$1</li>');

    // 分割线
    html = html.replace(/^---+$/gm, '<hr>');

    // 段落：将两个及以上连续换行合并为一个段落分隔（忽略多余的空行）
    html = html.replace(/\n{2,}/g, '\n\n');
    html = html.replace(/\n\n/g, '</p><p>');
    // 单换行 → 空格（标准 Markdown 行为：段落内软换行不产生硬断行）
    html = html.replace(/\n/g, ' ');

    // 包裹在段落中（避免影响已有 HTML 标签）
    html = '<p>' + html + '</p>';
    // 清理空段落和嵌套问题
    html = html.replace(/<p>\s*<(h[1-3]|ul|ol|table|pre|hr)/g, '<$1');
    html = html.replace(/<\/(h[1-3]|ul|ol|table|pre|hr)>\s*<\/p>/g, '</$1>');
    html = html.replace(/<p>\s*(<br\s*\/?>)?\s*<\/p>/g, '');

    // 还原代码块占位符为 HTML
    html = html.replace(/\x00PRE\x00(\w*)\x01([\s\S]*?)\x02/g, (_, lang, code) => {
        return `<pre><code class="lang-${lang}">${code}</code></pre>`;
    });

    return html;
}

// 流式 Markdown 渲染
// 策略：分离已完成行和正在输入的最后一行
// 已完成行用 renderMarkdown 渲染，最后一行用光标动画占位
// 这样避免未完成的 markdown 语法（如 "###" 尚未接空格）被暴露为原始文本
let _renderTimer = null;
let _renderBubble = null;
let _renderContent = '';
let _renderFirstToken = true;

function streamRenderSchedule(bubble, content) {
    _renderBubble = bubble;
    _renderContent = content;
    // 首次 token 立即渲染，避免显示空白或 thinking 动画残留
    if (_renderFirstToken) {
        _renderFirstToken = false;
        _renderBubble.innerHTML = renderStreamingContent(_renderContent);
        return;
    }
    if (!_renderTimer) {
        _renderTimer = setTimeout(() => {
            if (_renderBubble) {
                _renderBubble.innerHTML = renderStreamingContent(_renderContent);
            }
            _renderTimer = null;
        }, 50);
    }
}

// renderStreamingContent: 渲染流式内容，将最后一行（可能不完整）特殊处理
function renderStreamingContent(content) {
    if (!content) return '';
    // 找到最后一个换行符
    const lastNewline = content.lastIndexOf('\n');
    if (lastNewline === -1) {
        // 整个内容是一行，直接渲染
        return renderMarkdown(content) + '<span class="cursor-blink">▌</span>';
    }
    // 分离：已完成行 + 最后一行
    const completedPart = content.slice(0, lastNewline + 1);
    const lastLine = content.slice(lastNewline + 1);
    // 渲染已完成部分
    let html = renderMarkdown(completedPart);
    // 最后一行：如果看起来像未完成的 markdown（以 #、-、|、* 开头），用灰色光标占位
    if (/^[#\-|*]/.test(lastLine) && lastLine.length < 20) {
        // 未完成的 markdown 行：用光标占位，不显示原始语法
        html += '<span class="streaming-cursor">▌</span>';
    } else {
        // 普通文本：正常渲染
        html += renderMarkdown(lastLine);
    }
    return html;
}

// 流结束时强制渲染最终内容
function flushStreamRender() {
    if (_renderTimer) {
        clearTimeout(_renderTimer);
        _renderTimer = null;
    }
    if (_renderBubble && _renderContent) {
        // 流结束：用标准 renderMarkdown 渲染全部内容
        _renderBubble.innerHTML = renderMarkdown(_renderContent);
    }
    _renderBubble = null;
    _renderContent = '';
    _renderFirstToken = true;
}

// isMarkdown=false: 纯文本 (textContent)
// isMarkdown=true:  渲染 markdown (innerHTML)
function setBubbleContent(bubble, text, isMarkdown) {
    if (isMarkdown) {
        bubble.innerHTML = renderMarkdown(text);
    } else {
        bubble.textContent = text;
    }
}

// 注入 thinking 动画关键帧
(function injectThinkingStyle() {
    const s = document.createElement('style');
    s.textContent = `@keyframes tbounce{0%,80%,100%{opacity:.3;transform:translateY(0)}40%{opacity:1;transform:translateY(-4px)}}`;
    document.head.appendChild(s);
})();

// ========== 技能与工具定义 ==========

// 权限表从后端 Registry + ACL 的同一真实数据源加载，避免前端静态表漂移。
let TOOLS = [];

let SKILLS = [];

// ========== 登录名记忆（不保存密码或会话凭据） ==========

(function autoLogin() {
    let username = localStorage.getItem('last_username') || '';
    const legacy = localStorage.getItem('last_login');
    try {
        if (!username && legacy) username = JSON.parse(legacy).username || '';
    } catch (_) {}
    // 删除旧版本可能留下的明文密码记录。
    localStorage.removeItem('last_login');
    if (username) document.getElementById('username').value = username;
})();

// ========== 认证 ==========

// 保存/清除登录凭据到 localStorage
function saveSession() {
    localStorage.setItem('session_id', sessionId);
    if (currentUser) localStorage.setItem('current_user', JSON.stringify(currentUser));
}
function clearSession() {
    localStorage.removeItem('session_id');
    localStorage.removeItem('current_user');
    sessionId = '';
    currentUser = null;
}

async function login() {
    const username = document.getElementById('username').value.trim();
    const password = document.getElementById('password').value.trim();
    if (!username || !password) return;
    try {
        const res = await fetch(`${API}/auth/login`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username, password }) });
        const data = await res.json();
        if (!res.ok) throw new Error(data.error || '登录失败');
        sessionId = data.session_id;
        currentUser = data.user;
        localStorage.setItem('last_username', username);
        saveSession();
        document.getElementById('sidebar-username').textContent = currentUser.name;
        document.getElementById('sidebar-avatar').textContent = currentUser.name[0].toUpperCase();
        document.getElementById('sidebar-role').textContent = currentUser.role;
        showPage('main-page');
        setMode(approvalMode);
        await loadThreads();
        newThread();
        loadMemory(); loadUsers(); loadTools(); loadSkills(); loadTasks();
    } catch (e) { alert(e.message); }
}

async function register() {
    const username = document.getElementById('username').value.trim();
    const password = document.getElementById('password').value.trim();
    if (!username || !password) { alert('请输入用户名和密码'); return; }
    if (!/^[a-zA-Z0-9]+$/.test(username)) { alert('用户名只能包含英文字母和数字'); return; }
    if (!/^[a-zA-Z0-9]+$/.test(password)) { alert('密码只能包含英文字母和数字'); return; }
    try {
        const res = await fetch(`${API}/auth/register`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username, password }) });
        const data = await res.json();
        if (!res.ok) throw new Error(data.error || '注册失败');
        localStorage.setItem('last_username', username);
        sessionId = data.session_id;
        currentUser = data.user;
        saveSession();
        document.getElementById('sidebar-username').textContent = currentUser.name;
        document.getElementById('sidebar-avatar').textContent = currentUser.name[0].toUpperCase();
        document.getElementById('sidebar-role').textContent = currentUser.role;
        showPage('main-page');
        setMode(approvalMode);
        newThread();
        loadMemory(); loadUsers(); loadTools(); loadSkills(); loadTasks();
    } catch (e) { alert(e.message); }
}

async function logout() {
    try { await fetch(`${API}/auth/logout`, { method: 'POST', headers: { 'Authorization': `Bearer ${sessionId}` } }); } catch (_) {}
    clearSession();
    threadList = []; taskList = [];
    document.getElementById('password').value = '';
    showPage('login-page');
}

// 页面加载时尝试恢复会话
async function restoreSession() {
    if (!sessionId || !currentUser) { showPage('login-page'); return; }
    try {
        const res = await fetch(`${API}/auth/me`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        if (!res.ok) { clearSession(); showPage('login-page'); return; }
        const data = await res.json();
        // 用后端最新数据更新 currentUser
        currentUser = { id: data.id, name: data.name, role: data.role };
        saveSession();
        document.getElementById('sidebar-username').textContent = currentUser.name;
        document.getElementById('sidebar-avatar').textContent = currentUser.name[0].toUpperCase();
        document.getElementById('sidebar-role').textContent = currentUser.role;
        showPage('main-page');
        setMode(approvalMode);
        await loadThreads();
        if (threadList.length === 0) {
            newThread();
        } else {
            selectThread(threadList[0].id);
        }
        loadMemory(); loadUsers(); loadTools(); loadSkills(); loadTasks();
    } catch (_) {
        clearSession();
        showPage('login-page');
    }
}

// ========== 页面切换 ==========

function showPage(id) {
    document.querySelectorAll('.page').forEach(p => p.classList.remove('active'));
    document.getElementById(id).classList.add('active');
}

function switchTab(tab) {
    document.querySelectorAll('.menu-item').forEach(m => m.classList.remove('active'));
    const el = document.querySelector(`.menu-item[data-tab="${tab}"]`);
    if (el) el.classList.add('active');
    document.querySelectorAll('.panel').forEach(p => p.classList.remove('active'));
    document.getElementById(`${tab}-panel`).classList.add('active');
    const titles = { chat: '新对话', skills: '技能列表', tasks: '任务管理', memory: '记忆管理', admin: '用户与权限管理' };
    document.getElementById('topbar-title').textContent = titles[tab] || '新对话';
    if (tab === 'chat' && threadList.length > 0) {
        const cur = threadList.find(t => t.id === threadId);
        if (cur) document.getElementById('topbar-title').textContent = cur.title;
    }
    if (tab === 'memory') loadMemory();
    if (tab === 'admin') loadUsers();
    if (tab === 'skills') loadSkills();
    if (tab === 'tasks') loadTasks();
}

// ========== 侧边栏 ==========

function toggleSidebar() {
    sidebarCollapsed = !sidebarCollapsed;
    document.getElementById('sidebar').classList.toggle('collapsed', sidebarCollapsed);
}

// ========== 搜索 ==========

document.getElementById('search-input').addEventListener('input', function () {
    renderHistory();
});

// ========== 会话管理 ==========

const threadMessagesCache = {};

async function loadThreads() {
    try {
        const res = await fetch(`${API}/chat/threads`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        if (!res.ok) { threadList = []; return; }
        const data = await res.json();
        threadList = (data || []).map(t => ({ id: t.id, title: t.title, pinned: t.pinned, updated_at: t.updated_at }));
        for (const t of threadList) {
            if (!threadMessagesCache[t.id]) {
                try {
                    const hRes = await fetch(`${API}/chat/history/${t.id}`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
                    const hData = await hRes.json();
                    threadMessagesCache[t.id] = (hData.messages || [])
                        .filter(m => m.role !== 'system')
                        .map(m => m.content || '');
                } catch (_) {
                    threadMessagesCache[t.id] = [];
                }
            }
        }
    } catch (e) {
        threadList = [];
    }
    renderHistory();
}

async function newThread() {
    const current = threadList.find(t => t.id === threadId);
    if (current && !current.updated_at) { switchTab('chat'); return; }
    try {
        const res = await fetch(`${API}/chat/threads`, { method: 'POST', headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` } });
        const data = await res.json();
        threadId = data.thread_id;
        threadList.unshift({ id: threadId, title: '新对话', pinned: false, updated_at: 0 });
        // 新对话默认 plan 模式
        approvalMode = getThreadApprovalMode(threadId);
        setMode(approvalMode);
        renderHistory();
        switchTab('chat');
        switchToThreadContainer(threadId);
        clearChatArea();
        updateContextBar(0, 200000);
        document.getElementById('topbar-title').textContent = '新对话';
    } catch (e) {
        threadId = `${currentUser.id}_${Date.now()}`;
        threadList.unshift({ id: threadId, title: '新对话', pinned: false, updated_at: 0 });
        approvalMode = getThreadApprovalMode(threadId);
        setMode(approvalMode);
        renderHistory();
        switchTab('chat');
        switchToThreadContainer(threadId);
        clearChatArea();
        updateContextBar(0, 200000);
    }
}

function clearChatArea() {
    const container = getThreadContainer(threadId);
    container.innerHTML = '<div class="welcome-msg"><div class="welcome-text">有什么我能帮你的吗？</div></div>';
}

function renderHistory() {
    const keyword = (document.getElementById('search-input').value || '').trim().toLowerCase();
    let filtered = threadList;
    if (keyword) {
        filtered = threadList.filter(t => {
            if (t.title.toLowerCase().includes(keyword)) return true;
            const msgs = threadMessagesCache[t.id];
            if (msgs) {
                return msgs.some(m => m.toLowerCase().includes(keyword));
            }
            return false;
        });
    }
    const sorted = [...filtered].sort((a, b) => {
        if (a.pinned && !b.pinned) return -1;
        if (!a.pinned && b.pinned) return 1;
        return 0;
    });
    const list = document.getElementById('history-list');
    if (sorted.length === 0) {
        list.innerHTML = keyword
            ? '<div class="empty-state">无匹配结果</div>'
            : '<div class="empty-state">暂无对话</div>';
        return;
    }
    list.innerHTML = sorted.map(t => `
        <div class="history-item ${t.id === threadId ? 'active' : ''}" data-id="${escapeAttribute(t.id)}">
            <svg class="icon-chat" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">
                <path d="M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z"/>
            </svg>
            <span class="hi-text">${t.pinned ? '<span class="hi-pin">↑</span>' : ''}${escapeHtml(t.title)}</span>
            <span class="hi-dots">⋯</span>
        </div>
    `).join('');
    list.querySelectorAll('.history-item').forEach(item => {
        const id = item.dataset.id || '';
        item.querySelector('.hi-text')?.addEventListener('click', () => selectThread(id));
        item.querySelector('.hi-dots')?.addEventListener('click', event => showContextMenu(event, id));
    });
}

async function selectThread(id) {
    // 已经是当前线程且非 streaming，跳过重复加载
    if (id === threadId && !isThreadStreaming(id)) return;
    threadId = id;
    const t = threadList.find(t => t.id === id);
    if (t) document.getElementById('topbar-title').textContent = t.title;

    // 切换线程时恢复该线程的审批模式
    approvalMode = getThreadApprovalMode(id);
    setMode(approvalMode);

    switchTab('chat');

    // 切换到目标线程的容器
    switchToThreadContainer(id);

    // 如果线程正在 streaming，不重新加载历史（后台 SSE 流会继续更新 DOM）
    if (isThreadStreaming(id)) {
        // 更新发送/停止按钮
        const btnSend = document.getElementById('btn-send');
        const btnStop = document.getElementById('btn-stop');
        const inputRow = document.getElementById('input-row');
        inputRow.classList.add('streaming');
        btnSend.classList.add('hidden');
        btnStop.classList.remove('hidden');
        // 加载上下文用量
        try {
            const ctxRes = await fetch(`${API}/chat/context/${id}`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
            if (ctxRes.ok) {
                const ctxData = await ctxRes.json();
                updateContextBar(ctxData.tokens || 0, ctxData.max_tokens || 200000, ctxData.source, ctxData.completion_tokens, ctxData.total_tokens);
            }
        } catch (_) {}
        renderHistory();
        return;
    }

    // 非.streaming：从服务器加载历史到线程容器（仅当容器为空时）
    const container = getThreadContainer(id);
    const alreadyLoaded = container.querySelector('.msg') || container.querySelector('.welcome-msg');

    // 加载上下文用量
    try {
        const ctxRes = await fetch(`${API}/chat/context/${id}`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        if (ctxRes.ok) {
            const ctxData = await ctxRes.json();
            updateContextBar(ctxData.tokens || 0, ctxData.max_tokens || 200000);
        }
    } catch (_) {}

    // 容器已有内容，不需要重新加载
    if (alreadyLoaded) {
        const btnSend = document.getElementById('btn-send');
        const btnStop = document.getElementById('btn-stop');
        const inputRow = document.getElementById('input-row');
        inputRow.classList.remove('streaming');
        btnSend.classList.remove('hidden');
        btnStop.classList.add('hidden');
        renderHistory();
        return;
    }

    try {
        const res = await fetch(`${API}/chat/history/${id}`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        const data = await res.json();
        // 清空并重建当前线程的容器内容
        container.innerHTML = '';
        if (data.messages && data.messages.length > 0) {
            threadMessagesCache[id] = data.messages
                .filter(m => m.role !== 'system')
                .map(m => m.content || '');
            data.messages.forEach(m => {
                if (m.role === 'system') return;
                const div = document.createElement('div');
                const role = m.role === 'user' ? 'user' : 'assistant';
                div.className = `msg ${role}`;
                const bubble = document.createElement('div');
                bubble.className = 'msg-bubble';
                let displayContent = m.content || '';
                if (m.has_images) {
                    const count = m.image_count || 1;
                    displayContent += (displayContent ? '\n' : '') + `[图片${count > 1 ? '×' + count : ''}]`;
                }
                if (m.has_documents) {
                    displayContent += (displayContent ? '\n' : '') + '[文档]';
                }
                setBubbleContent(bubble, displayContent, role === 'assistant');
                div.appendChild(bubble);
                container.appendChild(div);
            });
        } else {
            container.innerHTML = '<div class="welcome-msg"><div class="welcome-text">有什么我能帮你的吗？</div></div>';
            threadMessagesCache[id] = [];
        }
    } catch (e) {
        container.innerHTML = '<div class="welcome-msg"><div class="welcome-text">有什么我能帮你的吗？</div></div>';
    }

    // 更新发送/停止按钮
    const btnSend = document.getElementById('btn-send');
    const btnStop = document.getElementById('btn-stop');
    const inputRow = document.getElementById('input-row');
    inputRow.classList.remove('streaming');
    btnSend.classList.remove('hidden');
    btnStop.classList.add('hidden');

    renderHistory();
}

// ========== 右键菜单 ==========

function showContextMenu(e, id) {
    e.stopPropagation();
    contextTargetId = id;
    const t = threadList.find(t => t.id === id);
    const menu = document.getElementById('context-menu');
    menu.children[0].textContent = (t && t.pinned) ? '取消置顶' : '置顶';
    menu.style.left = e.clientX + 'px';
    menu.style.top = e.clientY + 'px';
    menu.classList.remove('hidden');
}

document.addEventListener('click', () => {
    document.getElementById('context-menu').classList.add('hidden');
});

async function pinThread() {
    const t = threadList.find(t => t.id === contextTargetId);
    if (!t) return;
    t.pinned = !t.pinned;
    try {
        await fetch(`${API}/chat/threads/${contextTargetId}`, {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
            body: JSON.stringify({ pinned: t.pinned })
        });
    } catch (_) {}
    renderHistory();
    document.getElementById('context-menu').classList.add('hidden');
}

function renameThread() {
    document.getElementById('context-menu').classList.add('hidden');
    const t = threadList.find(t => t.id === contextTargetId);
    if (!t) return;
    document.getElementById('rename-input').value = t.title;
    document.getElementById('rename-modal').classList.remove('hidden');
    document.getElementById('rename-input').focus();
}

function cancelRename() {
    document.getElementById('rename-modal').classList.add('hidden');
}

async function confirmRename() {
    const name = document.getElementById('rename-input').value.trim();
    if (!name) return;
    const t = threadList.find(t => t.id === contextTargetId);
    if (t) {
        t.title = name;
        if (t.id === threadId) document.getElementById('topbar-title').textContent = name;
        try {
            await fetch(`${API}/chat/threads/${contextTargetId}`, {
                method: 'PUT',
                headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
                body: JSON.stringify({ title: name })
            });
        } catch (_) {}
        renderHistory();
    }
    document.getElementById('rename-modal').classList.add('hidden');
}

async function deleteThread() {
    document.getElementById('context-menu').classList.add('hidden');
    const idx = threadList.findIndex(t => t.id === contextTargetId);
    if (idx === -1) return;
    try {
        await fetch(`${API}/chat/threads/${contextTargetId}`, {
            method: 'DELETE',
            headers: { 'Authorization': `Bearer ${sessionId}` }
        });
    } catch (_) {}
    threadList.splice(idx, 1);
    if (contextTargetId === threadId) {
        if (threadList.length > 0) {
            selectThread(threadList[0].id);
        } else {
            newThread();
        }
    } else {
        renderHistory();
    }
}

// ========== 文件上传 ==========

const MAX_FILE_SIZE = 10 * 1024 * 1024; // 10MB（文档可能较大）
const MAX_IMAGE_SIZE = 5 * 1024 * 1024;  // 图片 5MB
const MAX_FILE_COUNT = 5;

const DOC_MIMES = [
    'application/pdf',
    'application/vnd.openxmlformats-officedocument.wordprocessingml.document'
];
const IMAGE_MIMES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp'];

function classifyFile(mimeType) {
    if (IMAGE_MIMES.includes(mimeType)) return 'image';
    if (mimeType === 'application/pdf') return 'pdf';
    if (mimeType === 'application/vnd.openxmlformats-officedocument.wordprocessingml.document') return 'docx';
    return '';
}

function handleImageSelect(event) {
    const files = event.target.files;
    if (!files || files.length === 0) return;

    for (const file of files) {
        if (pendingFiles.length >= MAX_FILE_COUNT) {
            alert(`最多上传 ${MAX_FILE_COUNT} 个文件`);
            break;
        }
        const fileType = classifyFile(file.type);
        if (!fileType) {
            alert(`不支持的文件格式: ${file.name}`);
            continue;
        }
        const sizeLimit = fileType === 'image' ? MAX_IMAGE_SIZE : MAX_FILE_SIZE;
        if (file.size > sizeLimit) {
            alert(`文件 ${file.name} 超过 ${sizeLimit / 1024 / 1024}MB 限制`);
            continue;
        }
        const reader = new FileReader();
        reader.onload = (e) => {
            const dataUrl = e.target.result;
            const base64 = dataUrl.split(',')[1];
            const entry = {
                mimeType: file.type,
                data: base64,
                name: file.name,
                type: fileType
            };
            if (fileType === 'image') {
                entry.previewUrl = dataUrl;
            }
            pendingFiles.push(entry);
            renderImagePreview();
        };
        reader.readAsDataURL(file);
    }
    event.target.value = '';
}

function removePendingImage(index) {
    pendingFiles.splice(index, 1);
    renderImagePreview();
}

function renderImagePreview() {
    const container = document.getElementById('image-preview');
    if (pendingFiles.length === 0) {
        container.innerHTML = '';
        container.classList.remove('active');
        return;
    }
    container.classList.add('active');
    container.innerHTML = pendingFiles.map((f, i) => {
        if (f.type === 'image') {
            return `<div class="preview-thumb" style="background-image:url('${f.previewUrl}')">
                <div class="preview-remove" onclick="removePendingImage(${i})">×</div>
            </div>`;
        } else {
            const icon = f.type === 'pdf' ? '📄' : '📝';
            const label = f.name.length > 12 ? f.name.slice(0, 10) + '…' : f.name;
            return `<div class="preview-file">
                <span class="preview-file-icon">${icon}</span>
                <span class="preview-file-name">${escapeHtml(label)}</span>
                <div class="preview-remove" onclick="removePendingImage(${i})">×</div>
            </div>`;
        }
    }).join('');
}

// ========== 聊天 ==========

function quickSend(text) { document.getElementById('chat-input').value = text; sendMessage(); }

function setMode(mode) {
    // 三种模式互斥，始终有且仅有一种选中（不允许关闭回到空状态）
    approvalMode = normalizeApprovalMode(mode);
    saveThreadApprovalMode(threadId, approvalMode);
    // 清理旧的全局存储键，避免与新的按线程存储冲突
    localStorage.removeItem('approval_mode');
    document.querySelectorAll('.mode-btn').forEach(b => {
        b.classList.toggle('active', b.dataset.mode === approvalMode);
    });
    // 更新 input-row 边框颜色提示当前模式
    const inputRow = document.getElementById('input-row');
    inputRow.classList.toggle('mode-plan', approvalMode === 'plan');
    inputRow.classList.toggle('mode-accept-edits', approvalMode === 'accept_edits');
    inputRow.classList.toggle('mode-auto', approvalMode === 'auto');
}

// Shift+Tab 切换审批模式：plan → accept_edits → auto → plan
const MODE_CYCLE = ['plan', 'accept_edits', 'auto'];
const MODE_LABELS = { plan: 'PLAN', accept_edits: 'APPROVAL', auto: 'AUTO' };

function setRequestModeBadge(messageEl, mode) {
    if (!messageEl) return;
    const effectiveMode = normalizeApprovalMode(mode);
    messageEl.classList.add('request-mode');
    let badge = messageEl.querySelector('.request-mode-badge');
    if (!badge) {
        badge = document.createElement('span');
        badge.className = 'agent-mode-badge request-mode-badge';
        messageEl.insertBefore(badge, messageEl.firstChild);
    }
    badge.classList.remove('mode-plan', 'mode-accept_edits', 'mode-auto');
    badge.classList.add(`mode-${effectiveMode}`);
    badge.textContent = MODE_LABELS[effectiveMode];
    badge.title = `本次请求使用 ${effectiveMode} 模式`;
}

function cycleMode() {
    const idx = MODE_CYCLE.indexOf(approvalMode);
    const next = MODE_CYCLE[(idx + 1) % MODE_CYCLE.length];
    setMode(next);
    showModeToast(MODE_LABELS[next]);
}

// 短暂的模式切换提示（不使用 alert）
let modeToastTimer = null;
function showModeToast(label) {
    let toast = document.getElementById('mode-toast');
    if (!toast) {
        toast = document.createElement('div');
        toast.id = 'mode-toast';
        toast.className = 'mode-toast';
        document.body.appendChild(toast);
    }
    toast.textContent = '模式切换: ' + label;
    toast.classList.add('visible');
    if (modeToastTimer) clearTimeout(modeToastTimer);
    modeToastTimer = setTimeout(() => {
        toast.classList.remove('visible');
    }, 1200);
}

function setStreamingUI(streaming) {
    const inputRow = document.getElementById('input-row');
    const chatInput = document.getElementById('chat-input');
    const btnSend = document.getElementById('btn-send');
    const btnStop = document.getElementById('btn-stop');
    const state = getStreamState(threadId);
    state.isStreaming = streaming;
    if (streaming) {
        inputRow.classList.add('streaming');
        btnSend.classList.add('hidden');
        btnStop.classList.remove('hidden');
    } else {
        inputRow.classList.remove('streaming');
        btnSend.classList.remove('hidden');
        btnStop.classList.add('hidden');
        chatInput.disabled = false;
    }
}

function stopStreaming() {
    const state = getStreamState(threadId);
    state.stopped = true;
    if (state.abortController) {
        state.abortController.abort();
        state.abortController = null;
    }
}

async function sendMessage() {
    const input = document.getElementById('chat-input');
    const text = input.value.trim();
    if (!text || isCurrentThreadStreaming()) return;
    input.value = '';

    // 重置停止标记，新消息开始
    getStreamState(threadId).stopped = false;

    // 在任何 await 之前捕获本次请求的不可变线程和模式快照。
    // 后续切换线程或模式只影响下一次请求，不能改写已经发出的请求。
    const currentThreadId = threadId;
    const requestApprovalMode = normalizeApprovalMode(approvalMode);
    saveThreadApprovalMode(currentThreadId, requestApprovalMode);
    const currentThreadContainer = getThreadContainer(currentThreadId);

    // 收集待发送文件并清空预览
    const files = pendingFiles.map(f => ({ mime_type: f.mimeType, data: f.data, name: f.name }));
    const imagePreviewUrls = pendingFiles.filter(f => f.type === 'image').map(f => f.previewUrl);
    const docNames = pendingFiles.filter(f => f.type !== 'image').map(f => f.name);
    pendingFiles = [];
    renderImagePreview();

    const welcome = currentThreadContainer.querySelector('.welcome-msg');
    if (welcome) welcome.remove();
    const userMessageEl = appendMessage('user', text, imagePreviewUrls, docNames, currentThreadContainer);
    setRequestModeBadge(userMessageEl, requestApprovalMode);
    setStreamingUI(true);
    const chatBox = document.getElementById('chat-messages');
    let userScrolledUp = false;
    const onUserScroll = () => {
        userScrolledUp = chatBox.scrollHeight - chatBox.scrollTop - chatBox.clientHeight > 80;
    };
    chatBox.addEventListener('scroll', onUserScroll);

    // 请求发出后立即显示活动状态。回复文本与状态卡分开渲染，
    // 避免首个 token 覆盖掉仍在运行的 Agent 状态。
    const thinkingEl = document.createElement('div');
    thinkingEl.className = 'msg assistant agent-activity';
    thinkingEl.setAttribute('role', 'status');
    thinkingEl.setAttribute('aria-live', 'polite');
    thinkingEl.innerHTML = `<div class="agent-status-container" aria-label="Agent 正在运行">
        <div class="agent-status-header">
            <span class="mini-spinner" aria-hidden="true"></span>
            <span class="agent-status-text">正在思考…</span>
            ${modeBadgeHTML(requestApprovalMode)}
        </div>
    </div>`;
    currentThreadContainer.appendChild(thinkingEl);
    smartScroll();
    const cur = threadList.find(t => t.id === currentThreadId);
    if (cur) {
        if (cur.title === '新对话') {
            cur.title = text.slice(0, 20) + (text.length > 20 ? '...' : '');
            try {
                await fetch(`${API}/chat/threads/${currentThreadId}`, {
                    method: 'PUT',
                    headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
                    body: JSON.stringify({ title: cur.title })
                });
            } catch (_) {}
            renderHistory();
            if (threadId === currentThreadId) {
                document.getElementById('topbar-title').textContent = cur.title;
            }
        }
    }
    let fullContent = '';
    let interrupted = false; // 标记是否收到 HITL 中断（正常流程，不是错误）
    try {
        const state = getStreamState(currentThreadId);
        state.abortController = new AbortController();
        const res = await fetch(`${API}/chat/send`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
            body: JSON.stringify({
                message: text,
                thread_id: currentThreadId,
                files: files.length > 0 ? files : undefined,
                approval_mode: requestApprovalMode
            }),
            signal: state.abortController.signal
        });
        const acceptedMode = res.headers.get('X-Approval-Mode');
        if (acceptedMode) {
            setRequestModeBadge(userMessageEl, acceptedMode);
        }
        if (!res.ok) {
            thinkingEl.remove();
            const err = await res.json(); appendMessage('assistant', err.error || '请求失败', null, null, currentThreadContainer);
            state.isStreaming = false; state.abortController = null; setStreamingUI(false); return;
        }

        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let assistantEl = null, buffer = '';

        while (true) {
            const { done, value } = await reader.read();
            if (done) break;
            buffer += decoder.decode(value, { stream: true });

            const blocks = buffer.split('\n\n');
            buffer = blocks.pop() || '';

            for (const block of blocks) {
                const lines = block.split('\n');
                let eventType = '', eventData = '';
                for (const line of lines) {
                    if (line.startsWith('event:')) {
                        eventType = line.slice(6).trim();
                    } else if (line.startsWith('data:')) {
                        eventData = line.slice(5).trim();
                    }
                }

                if (!eventData) continue;

                if (eventType === 'token') {
                    try {
                        const d = JSON.parse(eventData);
                        if (d.content) {
                            fullContent += d.content;
                            if (!assistantEl) {
                                // 首次 token：新增回复气泡，保留下面仍在更新的 Agent 状态。
                                assistantEl = document.createElement('div');
                                assistantEl.className = 'msg assistant';
                                assistantEl.innerHTML = '<div class="msg-bubble"></div>';
                                currentThreadContainer.insertBefore(assistantEl, thinkingEl);
                            }
                            const bubble = assistantEl.querySelector('.msg-bubble');
                            // 流式期间用 rAF 节流渲染 markdown
                            streamRenderSchedule(bubble, fullContent);
                            smartScroll();
                        }
                    } catch (_) {}
                } else if (eventType === 'agent_status') {
                    try {
                        const d = JSON.parse(eventData);
                        handleAgentStatus(d, thinkingEl);
                    } catch (_) {}
                } else if (eventType === 'tool_call') {
                    try {
                        const d = JSON.parse(eventData);
                        handleToolCall(d, thinkingEl);
                        smartScroll();
                    } catch (_) {}
                } else if (eventType === 'tool_result') {
                    try {
                        const d = JSON.parse(eventData);
                        handleToolResult(d, thinkingEl);
                        smartScroll();
                    } catch (_) {}
                } else if (eventType === 'plan_step_started' || eventType === 'plan_step_completed' ||
                           eventType === 'plan_level_started' || eventType === 'plan_level_completed') {
                    try {
                        const d = JSON.parse(eventData);
                        handlePlanEvent(eventType, d, thinkingEl);
                        smartScroll();
                    } catch (_) {}
                } else if (eventType === 'interrupted') {
                    interrupted = true;
                    try {
                        const d = JSON.parse(eventData);
                        thinkingEl.remove();
                        showApprovalCard(d.run_id, d.description || '未知操作', currentThreadId, d.presentation);
                    } catch (_) {
                        thinkingEl.remove();
                        appendMessage('system', 'Agent 请求审批', null, null, currentThreadContainer);
                    }
                } else if (eventType === 'done') {
                    if (!interrupted) {
                        finalizeAgentActivity(thinkingEl, 'done');
                    }
                } else if (eventType === 'error') {
                    // 用户主动停止后忽略残留的错误事件
                    if (getStreamState(currentThreadId).stopped) continue;
                    finalizeAgentActivity(thinkingEl, 'error');
                    if (!assistantEl) thinkingEl.remove();
                    try { const e = JSON.parse(eventData); appendMessage('assistant', e.error || eventData, null, null, currentThreadContainer); } catch (_) { appendMessage('assistant', eventData, null, null, currentThreadContainer); }
                } else if (eventType === 'context_info') {
                    try {
                        const d = JSON.parse(eventData);
                        updateContextBar(d.tokens || 0, d.maxTokens || 200000, d.source, d.completionTokens, d.totalTokens);
                    } catch (_) {}
                } else if (eventType === 'memory_updated') {
                    // 偏好变化时自动刷新面板
                    loadMemory();
                }
            }
        }
        if (fullContent && !interrupted) {
            // 某些代理只关闭流而不发送 done；流结束也必须清除“正在运行”状态。
            finalizeAgentActivity(thinkingEl, 'done');
        }
        if (!fullContent && !interrupted) {
            thinkingEl.remove();
            appendMessage('assistant', '抱歉，未能获取到回复，请重试。', null, null, currentThreadContainer);
        }
        if (cur) { cur.updated_at = Date.now(); }
        chatBox.removeEventListener('scroll', onUserScroll);
        // 流结束：强制渲染最终内容（timer 可能还没触发）
        flushStreamRender();
    } catch (e) {
        if (e.name === 'AbortError') {
            if (fullContent) {
                // 有已输出内容：保留在对话中，渲染最终状态
                flushStreamRender();
                finalizeAgentActivity(thinkingEl, 'done');
            } else {
                // 无内容：移除 thinking 动画，显示停止提示
                if (thinkingEl && thinkingEl.parentNode) thinkingEl.remove();
                appendMessage('assistant', '（已停止生成）', null, null, currentThreadContainer);
            }
        } else {
            finalizeAgentActivity(thinkingEl, 'error');
            appendMessage('assistant', '网络错误: ' + e.message, null, null, currentThreadContainer);
        }
    }
    const st = getStreamState(currentThreadId);
    st.isStreaming = false;
    st.abortController = null;
    setStreamingUI(false);
}

// ========== Agent 状态卡片（Claude Code 横向紧凑风格） ==========

// 工具名中文映射（简短名称，横向排列更紧凑）
const toolCnNames = {
    read: '读取', write: '写入', batch_write: '批量写入', batch_execute: '操作批次', plan_execute: '并行计划', edit: '编辑', glob: '文件搜索',
    grep: '搜索', bash: '命令', web_fetch: '获取', web_search: '搜索',
    get_weather: '天气', calculator: '计算', notebook_edit: 'Notebook',
    task_create: '创建任务', task_get: '获取任务', task_list: '任务列表', task_update: '更新任务',
    cron_create: '创建定时', cron_delete: '删除定时', cron_list: '定时列表',
    save_preference: '记录偏好', list_preference: '偏好列表',
    mcp_dingtalk: '钉钉文档', mcp_wps: 'WPS文档', delete_user: '删除用户',
    task_output: '后台输出', task_stop: '停止', ask_user_question: '询问', agent: '子Agent',
    file_agent: '文件Agent', shell_agent: '命令Agent', web_agent: '网络Agent',
    task_agent: '任务Agent', code_agent: '开发Agent', mcp_agent: '文档Agent',
};

function getToolCn(name) { return toolCnNames[name] || name; }

// 从参数 JSON 提取关键预览（极简：只显示核心参数值）
function extractArgsPreview(argsStr) {
    try {
        const obj = JSON.parse(argsStr);
        if (Array.isArray(obj.operations)) return `${obj.operations.length} 项操作`;
        if (Array.isArray(obj.files)) return `${obj.files.length} 个文件`;
        const keys = ['file_path', 'command', 'query', 'pattern', 'city', 'url', 'message'];
        for (const k of keys) {
            if (obj[k]) return String(obj[k]).slice(0, 50);
        }
        const v = Object.values(obj)[0];
        if (v) return String(v).slice(0, 50);
    } catch (_) {}
    return argsStr ? argsStr.slice(0, 30) : '';
}

// 处理 agent_status SSE 事件

// 审批模式徽章 HTML（plan=蓝, accept_edits=黄, auto=绿）
function modeBadgeHTML(mode) {
    const labels = { plan: 'PLAN', accept_edits: 'APPROVAL', auto: 'AUTO' };
    const label = labels[mode] || mode.toUpperCase();
    return '<span class="agent-mode-badge mode-' + escHtml(mode) + '">' + label + '</span>';
}

function finishAgentCard(card, status, description, mode) {
    if (!card) return;
    const finalStatus = status === 'error' ? 'error' : 'done';
    const existingName = card.querySelector('.agent-line-name');
    const displayName = description || (existingName ? existingName.textContent : '') || card.dataset.agent || '';
    const existingBadge = card.querySelector('.agent-mode-badge');
    const modeBadge = mode ? modeBadgeHTML(mode) : (existingBadge ? existingBadge.outerHTML : '');

    card.classList.remove('running');
    card.classList.add(finalStatus);
    card.setAttribute('aria-busy', 'false');
    const icon = card.querySelector('.agent-line-icon');
    if (icon) {
        icon.textContent = finalStatus === 'done' ? '✓' : '✗';
        icon.className = 'agent-line-icon ' + finalStatus;
    }
    const nameEl = card.querySelector('.agent-line-name');
    if (nameEl && displayName) nameEl.textContent = displayName;
    const stateEl = card.querySelector('.agent-line-state');
    if (stateEl) stateEl.textContent = finalStatus === 'done' ? '已完成' : '执行失败';

    const pending = card.querySelectorAll('.tool-call-status.pending');
    pending.forEach(el => {
        el.className = 'tool-call-status done';
        el.textContent = '\u2713';
    });
}

function finalizeAgentActivity(root, status) {
    if (!root || typeof root.querySelector !== 'function') return;
    finishRunningAgentCards(root, status);

    const container = root.querySelector('.agent-status-container');
    if (!container) return;
    container.querySelectorAll('.plan-card.running').forEach(card => {
        card.classList.remove('running');
        card.classList.add(status === 'error' ? 'error' : 'done');
        card.querySelector('.mini-spinner')?.remove();
    });

    const hasActivityDetails = Boolean(container.querySelector('.agent-card, .plan-card'));
    if (!hasActivityDetails) {
        root.remove();
        return;
    }
    const header = container.querySelector('.agent-status-header');
    if (header) header.style.display = 'none';
    root.classList.add('activity-complete');
}

function finishRunningAgentCards(root, status) {
    if (!root || typeof root.querySelectorAll !== 'function') return;
    root.querySelectorAll('.agent-card.running').forEach(card => {
        finishAgentCard(card, status);
    });
}

function findLatestResumeAgentStatus(root, agentName, runningOnly) {
    if (!root) return null;
    let matches = findAllByDataset(root, '.agent-status-inline', 'agentResume', agentName);
    if (runningOnly) {
        matches = matches.filter(el => el.querySelector('.agent-card.running'));
    }
    return matches.length > 0 ? matches[matches.length - 1] : null;
}

function handleAgentStatus(data, thinkingEl) {
    const container = thinkingEl.querySelector('.agent-status-container');
    if (!container) return;
    const name = data.agent_name;
    const status = data.status;
    const desc = data.description || name;
    const modeBadge = data.approval_mode ? modeBadgeHTML(data.approval_mode) : '';

    if (status === 'running') {
        const header = container.querySelector('.agent-status-header');
        if (header) header.style.display = 'none';
        let card = findByDataset(container, '.agent-card', 'agent', name);
        if (!card) {
            card = document.createElement('div');
            card.className = 'agent-card running';
            card.dataset.agent = name;
            card.setAttribute('aria-busy', 'true');
            card.innerHTML = `<span class="agent-line-icon running"></span>
                <span class="mini-spinner" aria-hidden="true"></span>
                <span class="agent-line-name">${escHtml(desc)}</span>${modeBadge}
                <span class="agent-line-state">正在处理…</span>
                <span class="agent-line-tools"></span>`;
            container.appendChild(card);
        } else {
            card.classList.add('running');
            card.setAttribute('aria-busy', 'true');
            const stateEl = card.querySelector('.agent-line-state');
            if (stateEl) stateEl.textContent = '正在处理…';
        }
    } else if (status === 'done' || status === 'error') {
        const card = findByDataset(container, '.agent-card', 'agent', name);
        if (card) {
            // Don't overwrite a terminal state (done/error) with another terminal state
            if (card.classList.contains('done') || card.classList.contains('error')) return;
            finishAgentCard(card, status, data.description, data.approval_mode);
        }
    }
}

// 处理 tool_call SSE 事件
function handleToolCall(data, thinkingEl) {
    const container = thinkingEl.querySelector('.agent-status-container');
    if (!container) return;
    const agentName = data.agent_name || 'supervisor';
    const toolName = data.tool_name;
    const toolArgs = data.tool_args || '';

    let card = findByDataset(container, '.agent-card', 'agent', agentName);
    if (!card) {
        card = document.createElement('div');
        card.className = 'agent-card running supervisor-direct';
        card.dataset.agent = agentName;
        card.setAttribute('aria-busy', 'true');
        const displayName = agentName === 'supervisor' ? '直接执行' : (data.description || agentName);
        card.innerHTML = `<span class="agent-line-icon running"></span>
            <span class="mini-spinner" aria-hidden="true"></span>
            <span class="agent-line-name">${escHtml(displayName)}</span>
            <span class="agent-line-state">正在处理…</span>
            <span class="agent-line-tools"></span>`;
        const header = container.querySelector('.agent-status-header');
        if (header) header.style.display = 'none';
        container.appendChild(card);
    }

    const toolsSpan = card.querySelector('.agent-line-tools');
    if (!toolsSpan) return;

    const cnName = getToolCn(toolName);
    const argsPreview = extractArgsPreview(toolArgs);
    const stateEl = card.querySelector('.agent-line-state');
    if (stateEl) stateEl.textContent = `正在执行${cnName}…`;

    const entry = document.createElement('span');
    entry.className = 'tool-call-entry';
    entry.dataset.tool = toolName;
    entry.innerHTML = `${escHtml(cnName)}${argsPreview ? `<span class="tool-call-args">${escHtml(argsPreview)}</span>` : ''}<span class="tool-call-status pending">⏳</span>`;
    toolsSpan.appendChild(entry);
}

// 处理 tool_result SSE 事件
function handleToolResult(data, thinkingEl) {
    const container = thinkingEl.querySelector('.agent-status-container');
    if (!container) return;
    const agentName = data.agent_name || 'supervisor';
    const toolName = data.tool_name;

    const card = findByDataset(container, '.agent-card', 'agent', agentName);
    if (!card) return;

    const toolsDiv = card.querySelector('.agent-line-tools');
    if (!toolsDiv) return;

    const entries = findAllByDataset(toolsDiv, '.tool-call-entry', 'tool', toolName);
    const entry = entries.length > 0 ? entries[entries.length - 1] : null;
    if (entry) {
        const statusEl = entry.querySelector('.tool-call-status');
        if (statusEl) {
            statusEl.className = 'tool-call-status done';
            statusEl.textContent = '✓';
        }
    }
    const stateEl = card.querySelector('.agent-line-state');
    if (stateEl && card.classList.contains('running')) stateEl.textContent = '正在处理…';
}

// 简单 HTML 转义
function escHtml(s) { return escapeHtml(s); }

// ========== 计划执行进度卡片 ==========

function handlePlanEvent(eventType, data, thinkingEl) {
    const container = thinkingEl.querySelector('.agent-status-container');
    if (!container) return;

    if (eventType === 'plan_level_started' || eventType === 'plan_level_completed') {
        handlePlanLevelEvent(eventType, data, container);
    } else if (eventType === 'plan_step_started' || eventType === 'plan_step_completed') {
        handlePlanStepEvent(eventType, data, container);
    }
}

function handlePlanLevelEvent(eventType, data, container) {
    // Level events are informational; we don't need a separate UI element
}

function handlePlanStepEvent(eventType, data, container) {
    let planCard = container.querySelector('.plan-card');
    if (!planCard) {
        planCard = document.createElement('div');
        planCard.className = 'plan-card running';
        planCard.innerHTML = '<div class="plan-card-header"><span class="mini-spinner" aria-hidden="true"></span><span class="plan-card-title">正在执行并行计划…</span></div><div class="plan-card-levels"></div>';
        container.appendChild(planCard);
    }

    const stepId = data.step_id;
    const level = data.level;
    let levelDiv = planCard.querySelector(`.plan-level[data-level="${level}"]`);
    if (!levelDiv) {
        levelDiv = document.createElement('div');
        levelDiv.className = 'plan-level';
        levelDiv.dataset.level = level;
        levelDiv.innerHTML = `<div class="plan-level-label">Level ${level + 1}</div><div class="plan-level-steps"></div>`;
        planCard.querySelector('.plan-card-levels').appendChild(levelDiv);
    }

    const stepsDiv = levelDiv.querySelector('.plan-level-steps');
    let stepEl = stepsDiv.querySelector(`.plan-step[data-step-id="${stepId}"]`);

    if (eventType === 'plan_step_completed') {
        if (!stepEl) {
            stepEl = createPlanStepElement(data);
            stepsDiv.appendChild(stepEl);
        }
        const icon = data.status === 'completed' ? '✓' : data.status === 'failed' ? '✗' : '⏭';
        const statusEl = stepEl.querySelector('.plan-step-status');
        if (statusEl) {
            statusEl.textContent = icon;
        }
        stepEl.classList.remove('running');
        stepEl.classList.add(data.status || 'completed');
    } else {
        // plan_step_started
        if (!stepEl) {
            stepEl = createPlanStepElement(data);
            stepsDiv.appendChild(stepEl);
        }
        stepEl.classList.add('running');
    }

    // If all levels are done, mark the plan card as done
    const runningSteps = planCard.querySelectorAll('.plan-step.running');
    if (runningSteps.length === 0 && eventType === 'plan_step_completed') {
        planCard.classList.remove('running');
        planCard.classList.add('done');
        const headerSpinner = planCard.querySelector('.mini-spinner');
        if (headerSpinner) headerSpinner.remove();
    }
}

function createPlanStepElement(data) {
    const cnName = getToolCn(data.tool_name || '');
    const desc = data.description || '';
    const el = document.createElement('div');
    el.className = 'plan-step';
    el.dataset.stepId = data.step_id || '';
    el.innerHTML = `<span class="plan-step-name">${escHtml(cnName)}</span>${desc ? `<span class="plan-step-desc">${escHtml(desc)}</span>` : ''}<span class="plan-step-status">⏳</span>`;
    return el;
}

// ========== 审批卡片（内联在对话中） ==========

function diffLinesHTML(diff) {
    if (!Array.isArray(diff) || diff.length === 0) return '';
    const lines = diff.map(line => {
        const cls = line.type === 'added' ? 'added' : line.type === 'removed' ? 'removed' : 'context';
        const lineNum = line.type === 'added' ? (line.new_line || '') : line.type === 'removed' ? (line.old_line || '') : '';
        const prefix = line.type === 'added' ? '+' : line.type === 'removed' ? '−' : ' ';
        return `<div class="approval-diff-line ${cls}"><span class="approval-diff-line-num">${lineNum}</span><span class="approval-diff-prefix">${prefix}</span>${escapeHtml(line.content)}</div>`;
    }).join('');
    return lines;
}

function approvalPresentationHTML(description, presentation) {
    if (!presentation || typeof presentation !== 'object' || !presentation.title) {
        return `<div class="approval-row"><span class="approval-value">${escapeHtml(description)}</span></div>`;
    }

    const items = Array.isArray(presentation.items) ? presentation.items : [];
    const itemsHTML = items.map((item, index) => {
        const diffHTML = diffLinesHTML(item.diff);
        const diffToggle = diffHTML ? `<span class="approval-diff-toggle" data-expanded="false">▶ 查看变更内容</span>` : '';
        const diffSection = diffHTML ? `<div class="approval-diff-section">${diffHTML}</div>` : '';
        return `
        <li class="approval-item">
            <span class="approval-item-index">${index + 1}</span>
            <div class="approval-item-content">
                <div class="approval-item-action">${escapeHtml(item.action || '执行操作')}</div>
                ${item.target ? `<div class="approval-item-target">${escapeHtml(item.target)}</div>` : ''}
                ${item.detail ? `<div class="approval-item-detail">${escapeHtml(item.detail)}</div>` : ''}
                ${diffToggle}
                ${diffSection}
            </div>
        </li>
        `;
    }).join('');

    return `
        ${presentation.summary ? `<div class="approval-summary">${escapeHtml(presentation.summary)}</div>` : ''}
        ${itemsHTML ? `<ol class="approval-items">${itemsHTML}</ol>` : ''}
        ${presentation.risk ? `<div class="approval-risk"><span>风险提示</span>${escapeHtml(presentation.risk)}</div>` : ''}
        <div class="approval-scope">本次批准只适用于上方列出的准确操作，不会授权后续新增操作。</div>
    `;
}

function showApprovalCard(runId, description, targetThreadId, presentation) {
    const approvalThreadId = targetThreadId || threadId;
    const msgs = getThreadContainer(approvalThreadId);
    const card = document.createElement('div');
    card.className = 'msg assistant';
    card.id = `approval-${runId}`;

    card.innerHTML = `
        <div class="approval-card">
            <div class="approval-header">${escapeHtml(presentation?.title || '审批确认')}</div>
            <div class="approval-body">
                ${approvalPresentationHTML(description, presentation)}
            </div>
            <div class="approval-actions">
                <button class="btn-approve">批准并执行</button>
                <button class="btn-reject">拒绝</button>
                <button class="btn-suggest">其他建议</button>
            </div>
            <div class="approval-suggest-area" style="display:none">
                <textarea class="suggest-input" placeholder="请输入您的建议或修改意见…" rows="3"></textarea>
                <div class="suggest-actions">
                    <button class="btn-suggest-submit">提交建议</button>
                    <button class="btn-suggest-cancel">取消</button>
                </div>
            </div>
        </div>
    `;
    card.querySelector('.btn-approve')?.addEventListener('click', () => handleApproval(runId, true));
    card.querySelector('.btn-reject')?.addEventListener('click', () => handleApproval(runId, false));
    card.querySelector('.btn-suggest')?.addEventListener('click', () => {
        const area = card.querySelector('.approval-suggest-area');
        const actions = card.querySelector('.approval-actions');
        if (area) area.style.display = 'block';
        if (actions) actions.style.display = 'none';
    });
    card.querySelector('.btn-suggest-cancel')?.addEventListener('click', () => {
        const area = card.querySelector('.approval-suggest-area');
        const actions = card.querySelector('.approval-actions');
        if (area) area.style.display = 'none';
        if (actions) actions.style.display = 'flex';
    });
    card.querySelector('.btn-suggest-submit')?.addEventListener('click', () => {
        const textarea = card.querySelector('.suggest-input');
        const feedback = textarea ? textarea.value.trim() : '';
        if (!feedback) return;
        handleSuggestion(runId, feedback);
    });
    // Diff toggle
    card.querySelectorAll('.approval-diff-toggle').forEach(toggle => {
        toggle.addEventListener('click', () => {
            const section = toggle.nextElementSibling;
            if (!section) return;
            const expanded = toggle.dataset.expanded === 'true';
            toggle.dataset.expanded = expanded ? 'false' : 'true';
            toggle.textContent = expanded ? '▶ 查看变更内容' : '▼ 收起变更内容';
            section.classList.toggle('expanded', !expanded);
        });
    });
    msgs.appendChild(card);
    // 审批卡片必须无条件滚动到可见位置
    const scrollParent = document.getElementById('chat-messages');
    const container = getThreadContainer(approvalThreadId);
    if (container && container.classList.contains('active')) {
        card.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }
}

async function handleApproval(runId, approved) {
    const card = document.getElementById(`approval-${runId}`);
    if (!card) return;
    const approvalThreadContainer = card.closest('.thread-messages') || getThreadContainer(threadId);
    const approvalThreadId = approvalThreadContainer.dataset.threadId || threadId;

    // 禁用按钮防止重复点击
    const buttons = card.querySelectorAll('button');
    buttons.forEach(b => { b.disabled = true; b.style.opacity = '0.5'; });

    // 更新卡片为结果状态
    const inner = card.querySelector('.approval-card');
    const header = inner.querySelector('.approval-header');
    const actions = inner.querySelector('.approval-actions');
    if (approved) {
        if (header) {
            header.textContent = '已接受';
            header.style.color = 'var(--success)';
        }
        if (actions) actions.innerHTML = '<span class="approval-decision accepted"><span class="mini-spinner" aria-hidden="true"></span>操作已批准，正在按上方清单执行…</span>';
    } else {
        if (header) {
            header.textContent = '已拒绝';
            header.style.color = 'var(--danger)';
        }
        if (actions) actions.innerHTML = '<span class="approval-decision rejected">上方操作均未执行</span>';
    }

    try {
        const url = approved
            ? `${API}/hitl/approve/${runId}`
            : `${API}/hitl/reject/${runId}`;
        const res = await fetch(url, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
            body: JSON.stringify({ reason: approved ? '批准执行' : '拒绝执行' })
        });

        if (!res.ok) {
            const data = await res.json();
            inner.innerHTML = `
                <div class="approval-header" style="color:var(--danger)">操作失败</div>
                <div class="approval-body"><div class="approval-row"><span class="approval-value">${escapeHtml(data.error || '未知错误')}</span></div></div>
            `;
            return;
        }

        // 读取 SSE 流——恢复后的 Agent 输出
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let fullContent = '';
        let buffer = '';
        let assistantEl = null;
        let interrupted = false;
        let streamFailed = false;

        while (true) {
            const { done, value } = await reader.read();
            if (done) break;
            buffer += decoder.decode(value, { stream: true });

            const blocks = buffer.split('\n\n');
            buffer = blocks.pop() || '';

            for (const block of blocks) {
                const lines = block.split('\n');
                let eventType = '', eventData = '';
                for (const line of lines) {
                    if (line.startsWith('event:')) eventType = line.slice(6).trim();
                    else if (line.startsWith('data:')) eventData = line.slice(5).trim();
                }
                if (!eventData) continue;

                if (eventType === 'token') {
                    try {
                        const d = JSON.parse(eventData);
                        if (d.content) {
                            fullContent += d.content;
                            if (!assistantEl) {
                                assistantEl = appendMessage('assistant', '', null, null, approvalThreadContainer);
                            }
                            const bubble = assistantEl.querySelector('.msg-bubble');
                            // 流式期间用 rAF 节流渲染 markdown
                            streamRenderSchedule(bubble, fullContent);
                            smartScroll();
                        }
                    } catch (_) {}
                } else if (eventType === 'agent_status') {
                    // HITL 恢复时的 Agent 状态（在审批卡片后追加状态信息）
                    try {
                        const d = JSON.parse(eventData);
                        const agentName = String(d.agent_name || '');
                        if (d.status === 'running') {
                            let statusDiv = findLatestResumeAgentStatus(approvalThreadContainer, agentName, true);
                            if (!statusDiv) {
                                statusDiv = document.createElement('div');
                                statusDiv.className = 'msg assistant agent-status-inline';
                                statusDiv.dataset.agentResume = agentName;
                                const modeBadge = d.approval_mode ? modeBadgeHTML(d.approval_mode) : '';
                                statusDiv.innerHTML = `<div class="agent-status-container">
                                    <div class="agent-card running" data-agent="${escHtml(agentName)}" aria-busy="true">
                                        <span class="agent-line-icon running"></span>
                                        <span class="mini-spinner" aria-hidden="true"></span>
                                        <span class="agent-line-name">${escHtml(d.description || agentName)}</span>${modeBadge}
                                        <span class="agent-line-state">正在处理…</span>
                                        <span class="agent-line-tools"></span>
                                    </div>
                                </div>`;
                                statusDiv.querySelector('.agent-card').dataset.agent = agentName;
                                approvalThreadContainer.appendChild(statusDiv);
                            }
                            smartScroll();
                        } else if (d.status === 'done' || d.status === 'error') {
                            const el = findLatestResumeAgentStatus(approvalThreadContainer, agentName, true)
                                || findLatestResumeAgentStatus(approvalThreadContainer, agentName, false);
                            if (el) {
                                finishAgentCard(el.querySelector('.agent-card'), d.status, d.description, d.approval_mode);
                            }
                        }
                    } catch (_) {}
                } else if (eventType === 'tool_call') {
                    try {
                        const d = JSON.parse(eventData);
                        const agentName = d.agent_name || 'supervisor';
                        const el = findLatestResumeAgentStatus(approvalThreadContainer, agentName, true)
                            || findLatestResumeAgentStatus(approvalThreadContainer, agentName, false);
                        if (el) {
                            const cardEl = el.querySelector('.agent-card');
                            const toolsDiv = cardEl?.querySelector('.agent-line-tools');
                            if (toolsDiv) {
                                const stateEl = cardEl.querySelector('.agent-line-state');
                                const cnName = getToolCn(d.tool_name);
                                if (stateEl) stateEl.textContent = `正在执行${cnName}…`;
                                const entry = document.createElement('span');
                                entry.className = 'tool-call-entry';
                                entry.dataset.tool = d.tool_name;
                                const argsPreview = extractArgsPreview(d.tool_args || '');
                                entry.innerHTML = `${escHtml(cnName)}
                                    ${argsPreview ? `<span class="tool-call-args">${escHtml(argsPreview)}</span>` : ''}
                                    <span class="tool-call-status pending">⏳</span>`;
                                toolsDiv.appendChild(entry);
                            }
                        }
                        smartScroll();
                    } catch (_) {}
                } else if (eventType === 'tool_result') {
                    try {
                        const d = JSON.parse(eventData);
                        const agentName = d.agent_name || 'supervisor';
                        const el = findLatestResumeAgentStatus(approvalThreadContainer, agentName, true)
                            || findLatestResumeAgentStatus(approvalThreadContainer, agentName, false);
                        const cardEl = el?.querySelector('.agent-card');
                        const entries = cardEl
                            ? findAllByDataset(cardEl, '.tool-call-entry', 'tool', d.tool_name)
                            : [];
                        const entry = entries.length > 0 ? entries[entries.length - 1] : null;
                        const statusEl = entry?.querySelector('.tool-call-status');
                        if (statusEl) {
                            statusEl.className = 'tool-call-status done';
                            statusEl.textContent = '✓';
                        }
                        const stateEl = cardEl?.querySelector('.agent-line-state');
                        if (stateEl && cardEl.classList.contains('running')) {
                            stateEl.textContent = '正在处理…';
                        }
                        smartScroll();
                    } catch (_) {}
                } else if (eventType === 'interrupted') {
                    interrupted = true;
                    if (approved && actions) {
                        actions.innerHTML = '<span class="approval-decision accepted">执行已暂停，等待下一步审批</span>';
                    }
                    try {
                        const d = JSON.parse(eventData);
                        showApprovalCard(d.run_id, d.description || '未知操作', approvalThreadId, d.presentation);
                    } catch (_) {}
                } else if (eventType === 'done') {
                    if (!interrupted) {
                        finishRunningAgentCards(approvalThreadContainer, 'done');
                    }
                } else if (eventType === 'error') {
                    if (getStreamState(approvalThreadId).stopped) continue;
                    streamFailed = true;
                    finishRunningAgentCards(approvalThreadContainer, 'error');
                    if (approved && actions) {
                        actions.innerHTML = '<span class="approval-decision rejected">执行失败</span>';
                    }
                    try {
                        const e = JSON.parse(eventData);
                        appendMessage('assistant', e.error || e.message || eventData, null, null, approvalThreadContainer);
                    } catch (_) {
                        appendMessage('assistant', eventData, null, null, approvalThreadContainer);
                    }
                } else if (eventType === 'memory_updated') {
                    loadMemory();
                }
            }
        }
        if (!interrupted) {
            finishRunningAgentCards(approvalThreadContainer, streamFailed ? 'error' : 'done');
            if (approved && actions) {
                actions.innerHTML = streamFailed
                    ? '<span class="approval-decision rejected">执行失败</span>'
                    : '<span class="approval-decision accepted">操作已执行完成</span>';
            }
        }
        // 审批恢复流结束，强制渲染最终内容
        flushStreamRender();
    } catch (e) {
        finishRunningAgentCards(approvalThreadContainer, 'error');
        inner.innerHTML = `
            <div class="approval-header" style="color:var(--danger)">操作失败</div>
            <div class="approval-body"><div class="approval-row"><span class="approval-value">${escapeHtml(e.message)}</span></div></div>
        `;
    }
}

async function handleSuggestion(runId, feedback) {
    const card = document.getElementById(`approval-${runId}`);
    if (!card) return;
    const approvalThreadContainer = card.closest('.thread-messages') || getThreadContainer(threadId);
    const approvalThreadId = approvalThreadContainer.dataset.threadId || threadId;

    // 禁用所有按钮
    const buttons = card.querySelectorAll('button');
    buttons.forEach(b => { b.disabled = true; b.style.opacity = '0.5'; });

    const inner = card.querySelector('.approval-card');
    const header = inner.querySelector('.approval-header');
    const suggestArea = inner.querySelector('.approval-suggest-area');

    if (header) {
        header.textContent = '已建议';
        header.style.color = 'var(--primary)';
    }
    if (suggestArea) {
        suggestArea.innerHTML = '<span class="approval-decision suggested"><span class="mini-spinner" aria-hidden="true"></span>已发送建议，等待 Agent 调整…</span>';
    }

    try {
        const res = await fetch(`${API}/hitl/suggest/${runId}`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
            body: JSON.stringify({ reason: feedback })
        });

        if (!res.ok) {
            const data = await res.json();
            inner.innerHTML = `
                <div class="approval-header" style="color:var(--danger)">操作失败</div>
                <div class="approval-body"><div class="approval-row"><span class="approval-value">${escapeHtml(data.error || '未知错误')}</span></div></div>
            `;
            return;
        }

        // 读取 SSE 流——恢复后的 Agent 输出（与 handleApproval 相同的 SSE 处理逻辑）
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let fullContent = '';
        let buffer = '';
        let assistantEl = null;
        let interrupted = false;
        let streamFailed = false;

        while (true) {
            const { done, value } = await reader.read();
            if (done) break;
            buffer += decoder.decode(value, { stream: true });

            const blocks = buffer.split('\n\n');
            buffer = blocks.pop() || '';

            for (const block of blocks) {
                const lines = block.split('\n');
                let eventType = '', eventData = '';
                for (const line of lines) {
                    if (line.startsWith('event:')) eventType = line.slice(6).trim();
                    else if (line.startsWith('data:')) eventData = line.slice(5).trim();
                }
                if (!eventData) continue;

                if (eventType === 'token') {
                    try {
                        const d = JSON.parse(eventData);
                        if (d.content) {
                            fullContent += d.content;
                            if (!assistantEl) {
                                assistantEl = appendMessage('assistant', '', null, null, approvalThreadContainer);
                            }
                            const bubble = assistantEl.querySelector('.msg-bubble');
                            streamRenderSchedule(bubble, fullContent);
                            smartScroll();
                        }
                    } catch (_) {}
                } else if (eventType === 'agent_status') {
                    try {
                        const d = JSON.parse(eventData);
                        const agentName = String(d.agent_name || '');
                        if (d.status === 'running') {
                            let statusDiv = findLatestResumeAgentStatus(approvalThreadContainer, agentName, true);
                            if (!statusDiv) {
                                statusDiv = document.createElement('div');
                                statusDiv.className = 'msg assistant agent-status-inline';
                                statusDiv.dataset.agentResume = agentName;
                                const modeBadge = d.approval_mode ? modeBadgeHTML(d.approval_mode) : '';
                                statusDiv.innerHTML = `<div class="agent-status-container">
                                    <div class="agent-card running" data-agent="${escHtml(agentName)}" aria-busy="true">
                                        <span class="agent-line-icon running"></span>
                                        <span class="mini-spinner" aria-hidden="true"></span>
                                        <span class="agent-line-name">${escHtml(d.description || agentName)}</span>${modeBadge}
                                        <span class="agent-line-state">正在处理…</span>
                                        <span class="agent-line-tools"></span>
                                    </div>
                                </div>`;
                                statusDiv.querySelector('.agent-card').dataset.agent = agentName;
                                approvalThreadContainer.appendChild(statusDiv);
                            }
                            smartScroll();
                        } else if (d.status === 'done' || d.status === 'error') {
                            const el = findLatestResumeAgentStatus(approvalThreadContainer, agentName, true)
                                || findLatestResumeAgentStatus(approvalThreadContainer, agentName, false);
                            if (el) {
                                finishAgentCard(el.querySelector('.agent-card'), d.status, d.description, d.approval_mode);
                            }
                        }
                    } catch (_) {}
                } else if (eventType === 'tool_call') {
                    try {
                        const d = JSON.parse(eventData);
                        const agentName = d.agent_name || 'supervisor';
                        const el = findLatestResumeAgentStatus(approvalThreadContainer, agentName, true)
                            || findLatestResumeAgentStatus(approvalThreadContainer, agentName, false);
                        if (el) {
                            const toolsDiv = el.querySelector('.agent-card-tools');
                            if (toolsDiv) {
                                const entry = document.createElement('div');
                                entry.className = 'tool-call-entry';
                                entry.dataset.tool = d.tool_name;
                                const cnName = getToolCn(d.tool_name);
                                const argsPreview = extractArgsPreview(d.tool_args || '');
                                entry.innerHTML = `<span class="tool-call-icon">🔧</span>
                                    <span class="tool-call-name">${escHtml(cnName)}</span>
                                    ${argsPreview ? `<span class="tool-call-args">${escHtml(argsPreview)}</span>` : ''}
                                    <span class="tool-call-status done">✓</span>`;
                                toolsDiv.appendChild(entry);
                            }
                        }
                        smartScroll();
                    } catch (_) {}
                } else if (eventType === 'interrupted') {
                    interrupted = true;
                    try {
                        const d = JSON.parse(eventData);
                        showApprovalCard(d.run_id, d.description || '未知操作', approvalThreadId, d.presentation);
                    } catch (_) {
                        appendMessage('system', 'Agent 请求审批', null, null, approvalThreadContainer);
                    }
                } else if (eventType === 'error') {
                    streamFailed = true;
                    try {
                        const d = JSON.parse(eventData);
                        appendMessage('system', d.message || '执行出错', null, null, approvalThreadContainer);
                    } catch (_) {}
                } else if (eventType === 'done') {
                    break;
                } else if (eventType === 'memory_updated') {
                    loadMemory();
                } else if (eventType === 'context_info') {
                    try {
                        const d = JSON.parse(eventData);
                        updateContextBar(d);
                    } catch (_) {}
                }
            }
        }
        if (!interrupted) {
            finishRunningAgentCards(approvalThreadContainer, streamFailed ? 'error' : 'done');
            if (suggestArea) {
                suggestArea.innerHTML = streamFailed
                    ? '<span class="approval-decision rejected">调整失败</span>'
                    : '<span class="approval-decision suggested">Agent 已根据建议调整</span>';
            }
        }
        flushStreamRender();
    } catch (e) {
        finishRunningAgentCards(approvalThreadContainer, 'error');
        inner.innerHTML = `
            <div class="approval-header" style="color:var(--danger)">操作失败</div>
            <div class="approval-body"><div class="approval-row"><span class="approval-value">${escapeHtml(e.message)}</span></div></div>
        `;
    }
}

// ========== 通用 ==========

function smartScroll() {
    const container = getThreadContainer(threadId);
    // 只在当前线程容器可见时自动滚动
    if (!container.classList.contains('active')) return;
    const scrollParent = document.getElementById('chat-messages');
    if (scrollParent.scrollHeight - scrollParent.scrollTop - scrollParent.clientHeight <= 80) {
        scrollParent.scrollTop = scrollParent.scrollHeight;
    }
}

function updateContextBar(tokens, maxTokens, source, completionTokens, totalTokens) {
    const pct = Math.min(100, (tokens / maxTokens) * 100);
    const fill = document.getElementById('context-bar-fill');
    const info = document.getElementById('context-info');
    if (!fill || !info) return;
    fill.style.width = pct + '%';
    fill.classList.remove('warn', 'danger');
    if (pct > 80) fill.classList.add('danger');
    else if (pct > 50) fill.classList.add('warn');
    const used = tokens >= 1000 ? (tokens / 1000).toFixed(1) + 'K' : tokens;
    const max = maxTokens >= 1000 ? (maxTokens / 1000).toFixed(0) + 'K' : maxTokens;
    // 显示数据来源标识：API真实用量 vs 本地估算
    const sourceTag = source === 'api' ? ' 🔬' : ' 📐';
    let detail = `上下文: ${used} / ${max}${sourceTag}`;
    if (completionTokens) {
        detail += ` | 回复: ${completionTokens} tokens`;
    }
    info.textContent = detail;
}

function appendMessage(role, content, imageUrls, docNames, targetContainer) {
    const msgs = targetContainer || getThreadContainer(threadId);
    const div = document.createElement('div');
    div.className = `msg ${role}`;
    const bubble = document.createElement('div');
    bubble.className = 'msg-bubble';
    setBubbleContent(bubble, content, role === 'assistant');
    // 用户消息中的图片
    if (imageUrls && imageUrls.length > 0) {
        const imgWrap = document.createElement('div');
        imgWrap.className = 'msg-images';
        imageUrls.forEach(url => {
            const img = document.createElement('img');
            img.src = url;
            img.className = 'msg-image';
            img.onclick = () => window.open(url, '_blank');
            imgWrap.appendChild(img);
        });
        bubble.appendChild(imgWrap);
    }
    // 用户消息中的文档标记
    if (docNames && docNames.length > 0) {
        const docWrap = document.createElement('div');
        docWrap.className = 'msg-docs';
        docNames.forEach(name => {
            const tag = document.createElement('span');
            tag.className = 'msg-doc-tag';
            const ext = name.endsWith('.pdf') ? '📄' : '📝';
            tag.textContent = `${ext} ${name}`;
            docWrap.appendChild(tag);
        });
        bubble.appendChild(docWrap);
    }
    div.appendChild(bubble);
    msgs.appendChild(div);
    smartScroll();
    return div;
}

function escapeHtml(text) {
    const d = document.createElement('div');
    d.textContent = text == null ? '' : String(text);
    return d.innerHTML;
}

function escapeAttribute(value) {
    return String(value == null ? '' : value)
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;')
        .replace(/'/g, '&#39;');
}

function sanitizeMarkdownLink(rawTarget) {
    const target = String(rawTarget || '').trim();
    if (!target) return '';
    const compact = target.replace(/[\u0000-\u0020\u007f]+/g, '');
    const scheme = compact.match(/^([a-zA-Z][a-zA-Z0-9+.-]*):/);
    if (scheme && !['http', 'https', 'mailto'].includes(scheme[1].toLowerCase())) return '';
    return target;
}

function findAllByDataset(root, selector, key, value) {
    const expected = String(value == null ? '' : value);
    return Array.from(root.querySelectorAll(selector)).filter(el => el.dataset[key] === expected);
}

function findByDataset(root, selector, key, value) {
    return findAllByDataset(root, selector, key, value)[0] || null;
}

// ========== 技能 ==========

async function loadSkills() {
    const list = document.getElementById('skills-list');
    try {
        const res = await fetch(`${API}/skills`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        if (res.ok) {
            const data = await res.json();
            SKILLS = (data.skills || []).map(s => ({
                name: s.name, label: s.description, desc: s.description
            }));
        }
    } catch (_) {}
    if (SKILLS.length === 0) {
        list.innerHTML = '<div class="empty-state">暂无技能</div>';
        return;
    }
    list.innerHTML = SKILLS.map(s => `
        <div class="skill-card" onclick="invokeSkill('${s.name}')">
            <div class="skill-header">
                <span class="skill-name">${escapeHtml(s.label)}</span>
                <span class="skill-cmd">/${s.name}</span>
            </div>
            <div class="skill-desc">${escapeHtml(s.desc)}</div>
        </div>
    `).join('');
}

function invokeSkill(name) {
    const input = document.getElementById('chat-input');
    input.value = `/${name} `;
    switchTab('chat');
    input.focus();
}

// ========== 任务 ==========

async function loadTasks() {
    const list = document.getElementById('task-list');
    try {
        const res = await fetch(`${API}/tasks`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        if (res.ok) {
            const data = await res.json();
            taskList = data || [];
        }
    } catch (_) {}
    renderTasks();
}

function renderTasks() {
    const list = document.getElementById('task-list');
    if (!taskList || taskList.length === 0) {
        list.innerHTML = '<div class="empty-state">暂无任务</div>';
        return;
    }
    list.innerHTML = taskList.map(t => {
        const safeStatus = ['pending', 'in_progress', 'completed', 'deleted'].includes(t.status) ? t.status : 'unknown';
        return `
        <div class="task-item" data-id="${escapeAttribute(t.id)}">
            <div class="task-header">
                <span class="task-subject">${escapeHtml(t.subject)}</span>
                <span class="status-badge ${safeStatus}">${escapeHtml(statusLabel(t.status))}</span>
            </div>
            <div class="task-detail hidden">
                <div class="task-desc">${escapeHtml(t.description || '无描述')}</div>
                <div class="task-actions">
                    ${t.status === 'pending' ? '<button class="btn-task-action btn-start" data-action="in_progress">开始</button>' : ''}
                    ${t.status === 'in_progress' ? '<button class="btn-task-action btn-complete" data-action="completed">完成</button>' : ''}
                    ${t.status !== 'deleted' ? '<button class="btn-task-action btn-delete-task" data-action="deleted">删除</button>' : ''}
                </div>
            </div>
        </div>
    `;}).join('');
    list.querySelectorAll('.task-item').forEach(item => {
        const id = item.dataset.id || '';
        item.querySelector('.task-header')?.addEventListener('click', () => toggleTaskDetail(id));
        item.querySelectorAll('[data-action]').forEach(button => {
            button.addEventListener('click', () => updateTaskStatus(id, button.dataset.action));
        });
    });
}

function statusLabel(status) {
    const map = { pending: '待处理', in_progress: '进行中', completed: '已完成', deleted: '已删除' };
    return map[status] || status;
}

function toggleTaskDetail(id) {
    const item = findByDataset(document.getElementById('task-list'), '.task-item', 'id', id);
    const el = item?.querySelector('.task-detail');
    if (el) el.classList.toggle('hidden');
}

async function createTask() {
    const subject = document.getElementById('task-subject').value.trim();
    const description = document.getElementById('task-desc').value.trim();
    if (!subject) { alert('请输入任务标题'); return; }
    try {
        const res = await fetch(`${API}/tasks`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
            body: JSON.stringify({ subject, description })
        });
        if (res.ok) {
            const data = await res.json();
            taskList.unshift(data);
        } else {
            taskList.unshift({ id: `local_${Date.now()}`, subject, description, status: 'pending' });
        }
    } catch (_) {
        taskList.unshift({ id: `local_${Date.now()}`, subject, description, status: 'pending' });
    }
    document.getElementById('task-subject').value = '';
    document.getElementById('task-desc').value = '';
    renderTasks();
}

async function updateTaskStatus(id, newStatus) {
    try {
        const res = await fetch(`${API}/tasks/${id}`, {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
            body: JSON.stringify({ status: newStatus })
        });
        if (res.ok) {
            const t = taskList.find(t => t.id === id);
            if (t) t.status = newStatus;
        }
    } catch (_) {
        const t = taskList.find(t => t.id === id);
        if (t) t.status = newStatus;
    }
    renderTasks();
}

// ========== 偏好与记忆 ==========

async function loadMemory() {
    if (!currentUser) return;
    try {
        const res = await fetch(`${API}/memories?status=active&limit=500`, {
            headers: { 'Authorization': `Bearer ${sessionId}` }
        });
        if (!res.ok) throw new Error('长期记忆加载失败');
        const data = await res.json();
        const memories = Array.isArray(data.memories) ? data.memories : [];
        const preferences = memories.filter(item => item.type === 'user_preference');
        const otherMemories = memories.filter(item => item.type !== 'user_preference');
        renderPreferences(preferences);
        renderOtherMemories(otherMemories);
    } catch (e) {
        console.error('加载记忆失败:', e);
    }
}

function memoryKeyParts(item) {
    const raw = String(item?.key || '');
    const separator = raw.indexOf(':');
    if (separator < 0) return { category: '', key: raw };
    return { category: raw.slice(0, separator), key: raw.slice(separator + 1) };
}

function renderOtherMemories(memories) {
    const otherSection = document.getElementById('other-mem-section');
    const otherList = document.getElementById('memory-list-other');
    if (!otherSection || !otherList) return;
    otherSection.style.display = '';
    if (!Array.isArray(memories) || memories.length === 0) {
        otherList.innerHTML = '<div class="empty-state">暂无其他记忆</div>';
        return;
    }
    const categoryLabels = { fact: '事实', history: '历史', workflow: '习惯' };
    otherList.innerHTML = memories.map(item => {
        const parts = memoryKeyParts(item);
        const category = parts.category || item.type || 'memory';
        const label = categoryLabels[category] || category;
        const key = parts.key || item.summary || item.id;
        return `<div class="mem-item" data-memory-id="${escapeAttribute(item.id || '')}">
            <div class="mem-key">${escapeHtml(label)} · ${escapeHtml(key)}</div>
            <div class="mem-val">${escapeHtml(item.content || '')}</div>
            <button class="pref-delete-btn memory-delete-btn" title="删除">🗑️</button>
        </div>`;
    }).join('');
    otherList.querySelectorAll('.mem-item').forEach(item => {
        item.querySelector('.memory-delete-btn')?.addEventListener('click', () => {
            deleteManagedMemory(item.dataset.memoryId || '');
        });
    });
}

function renderPreferences(memories) {
    const list = document.getElementById('pref-list');
    if (!Array.isArray(memories) || memories.length === 0) {
        list.innerHTML = '<div class="empty-state">暂无偏好记录</div>';
        return;
    }
    const categoryLabels = {
        preferred_language: '编程语言', preferred_style: '回答风格', preferred_framework: '框架偏好',
        dietary_preference: '饮食偏好', communication_style: '沟通风格', preferred_output_format: '输出格式',
        preferred_editor: '编辑器', preferred_os: '操作系统'
    };
    list.innerHTML = memories.map(item => {
        const parts = memoryKeyParts(item);
        const key = parts.key || item.summary || '自动偏好';
        const prefix = parts.category === 'habit' ? '习惯 · ' : '';
        const label = prefix + (categoryLabels[key] || key);
        return `<div class="pref-item" data-memory-id="${escapeAttribute(item.id || '')}">
            <div class="pref-category">${escapeHtml(label)}</div>
            <div class="pref-value">${escapeHtml(item.content || '')}</div>
            <div class="pref-actions">
                <button class="pref-edit-btn" title="编辑">✏️</button>
                <button class="pref-delete-btn" title="删除">🗑️</button>
            </div>
        </div>`;
    }).join('');
    list.querySelectorAll('.pref-item').forEach(item => {
        const memoryId = item.dataset.memoryId || '';
        item.querySelector('.pref-edit-btn')?.addEventListener('click', () => {
            editPreference(memoryId, item.querySelector('.pref-value'));
        });
        item.querySelector('.pref-delete-btn')?.addEventListener('click', () => {
            deleteManagedMemory(memoryId);
        });
    });
}

async function parseAndSavePreference() {
    const text = document.getElementById('pref-text').value.trim();
    if (!text) return alert('请输入偏好描述');
    try {
        const res = await fetch(`${API}/memories/preferences/parse`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
            body: JSON.stringify({ text })
        });
        const data = await res.json();
        if (!res.ok) throw new Error(data.error || '解析失败');
        if (data.preferences && Object.keys(data.preferences).length > 0) {
            alert(data.message || '偏好已记录');
            document.getElementById('pref-text').value = '';
            loadMemory();
        } else {
            alert('未识别到偏好信息，请尝试更具体的描述');
        }
    } catch (e) { alert('解析失败: ' + e.message); }
}

async function editPreference(memoryId, valEl) {
    if (!valEl || !memoryId) return;
    const currentVal = valEl.textContent;
    const input = document.createElement('input');
    input.type = 'text';
    input.value = currentVal;
    input.className = 'pref-edit-input';
    input.onblur = async () => {
        const newVal = input.value.trim();
        if (newVal && newVal !== currentVal) {
            try {
                const res = await fetch(`${API}/memories/${encodeURIComponent(memoryId)}`, {
                    method: 'PATCH',
                    headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
                    body: JSON.stringify({ content: newVal })
                });
                if (!res.ok) {
                    const data = await res.json();
                    throw new Error(data.error || '编辑失败');
                }
                loadMemory();
            } catch (e) {
                console.error('编辑偏好失败:', e);
                valEl.textContent = currentVal;
            }
        } else {
            valEl.textContent = currentVal;
        }
    };
    input.onkeydown = event => {
        if (event.key === 'Enter') input.blur();
        if (event.key === 'Escape') valEl.textContent = currentVal;
    };
    valEl.textContent = '';
    valEl.appendChild(input);
    input.focus();
}

async function deleteManagedMemory(memoryId) {
    if (!memoryId || !confirm('确定删除这条长期记忆吗？')) return;
    try {
        const res = await fetch(`${API}/memories/${encodeURIComponent(memoryId)}`, {
            method: 'DELETE',
            headers: { 'Authorization': `Bearer ${sessionId}` }
        });
        if (!res.ok) {
            const data = await res.json();
            throw new Error(data.error || '删除失败');
        }
        loadMemory();
    } catch (e) {
        alert('删除失败: ' + e.message);
    }
}

async function saveMemory() {
    const category = document.getElementById('mem-category')?.value || 'fact';
    const key = document.getElementById('mem-key').value.trim();
    const content = document.getElementById('mem-value').value.trim();
    if (!key || !content) return alert('请输入键和值');
    try {
        const res = await fetch(`${API}/memories`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
            body: JSON.stringify({ category, key, content })
        });
        const data = await res.json();
        if (!res.ok) throw new Error(data.error || '保存失败');
        alert('保存成功');
        document.getElementById('mem-key').value = '';
        document.getElementById('mem-value').value = '';
        loadMemory();
    } catch (e) {
        alert('保存失败: ' + e.message);
    }
}

// ========== 管理 ==========

async function loadUsers() {
    try {
        const res = await fetch(`${API}/users`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        const data = await res.json();
        const list = document.getElementById('user-list');
        list.innerHTML = (data || []).map(u => {
            const safeRole = ['admin', 'visitor'].includes(u.role) ? u.role : 'unknown';
            return `
            <div class="user-item">
                <div style="display:flex;align-items:center;gap:8px"><span class="user-name">${escapeHtml(u.name)}</span><span class="role-badge ${safeRole}">${escapeHtml(u.role)}</span></div>
                ${currentUser && currentUser.role === 'admin' ? `<select data-user-id="${escapeAttribute(u.id)}" class="role-select"><option value="admin" ${u.role === 'admin' ? 'selected' : ''}>admin</option><option value="visitor" ${u.role === 'visitor' ? 'selected' : ''}>visitor</option></select>` : ''}
            </div>`;
        }).join('');
        list.querySelectorAll('.role-select').forEach(select => {
            select.addEventListener('change', () => changeRole(select.dataset.userId || '', select.value));
        });
    } catch (e) { console.error('加载用户失败:', e); }
    renderPermTable();
}

async function loadTools() {
    try {
        const res = await fetch(`${API}/tools`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        if (!res.ok) throw new Error('工具策略加载失败');
        const data = await res.json();
        TOOLS = Array.isArray(data.tools) ? data.tools : [];
    } catch (e) {
        TOOLS = [];
        console.error('加载工具策略失败:', e);
    }
    renderPermTable();
}

function renderPermTable() {
    const tbody = document.getElementById('perm-table-body');
    if (!tbody) return;
    if (TOOLS.length === 0) {
        tbody.innerHTML = '<tr><td colspan="5" class="empty-state">工具策略尚未加载</td></tr>';
        return;
    }
    tbody.innerHTML = TOOLS.map(t => {
        const allowed = new Set(Array.isArray(t.allowed_roles) ? t.allowed_roles : []);
        const roleCell = role => allowed.has(role) ? '<td class="yes">&#x2705;</td>' : '<td class="no">&#x274C;</td>';
        const adminCell = roleCell('admin');
        const visitorCell = roleCell('visitor');
        let hitlLabel = '&#x2014;';
        if (t.hitl_required || (t.destructive && !t.hitl_admin_skip)) hitlLabel = '&#x5168;&#x90E8;';
        else if (t.hitl_admin_skip) hitlLabel = '&#x975E; admin';
        const hitlCell = hitlLabel === '&#x2014;' ? `<td>${hitlLabel}</td>` : `<td class="hitl">${hitlLabel}</td>`;
        const typeLabel = t.read_only ? '&#x53EA;&#x8BFB;' : t.safe_write ? '&#x4F4E;&#x98CE;&#x9669;&#x5199;' : t.destructive ? '&#x5371;&#x9669;' : '&#x53D7;&#x9650;&#x5199;';
        const typeClass = t.read_only ? 'readonly' : t.destructive ? 'destructive' : '';
        const typeCell = `<td class="${typeClass}">${typeLabel}</td>`;
        return `<tr><td>${escapeHtml(t.description || t.name)} <span class="tool-id">${escapeHtml(t.name)}</span></td>${adminCell}${visitorCell}${hitlCell}${typeCell}</tr>`;
    }).join('');
}

async function changeRole(userId, newRole) {
    try { const res = await fetch(`${API}/users/${userId}/role`, { method: 'PUT', headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` }, body: JSON.stringify({ role: newRole }) }); const data = await res.json(); alert(data.message || '已更新'); loadUsers(); } catch (e) { alert('更新失败: ' + e.message); }
}

// 页面加载时自动恢复会话和模式选择
// 清理旧版本遗留的全局审批模式键
localStorage.removeItem('approval_mode');
restoreSession();
setMode(approvalMode);

// 聊天输入栏键盘事件处理
function handleChatInputKey(e) {
    if (e.key === 'Enter' && !e.shiftKey) {
        sendMessage();
    } else if (e.key === 'Tab' && e.shiftKey) {
        e.preventDefault();
        cycleMode();
    }
}
