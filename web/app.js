// 全局状态
let sessionId = '';
let currentUser = null;
let threadId = '';
let threadList = []; // { id, title, hasMessages, pinned }
let isStreaming = false;
let sidebarCollapsed = false;
let contextTargetId = null; // 右键菜单目标

const API = '/api/v1';

// ========== 认证 ==========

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
        document.getElementById('sidebar-username').textContent = currentUser.name;
        document.getElementById('sidebar-avatar').textContent = currentUser.name[0].toUpperCase();
        document.getElementById('sidebar-role').textContent = currentUser.role;
        showPage('main-page');
        newThread();
        loadPending(); loadMemory(); loadUsers();
    } catch (e) { alert(e.message); }
}

async function logout() {
    try { await fetch(`${API}/auth/logout`, { method: 'POST', headers: { 'Authorization': `Bearer ${sessionId}` } }); } catch (_) {}
    sessionId = ''; currentUser = null; threadList = [];
    showPage('login-page');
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
    const titles = { chat: '新对话', approval: '人机协同审批', memory: '记忆管理', admin: '用户与权限管理' };
    document.getElementById('topbar-title').textContent = titles[tab] || '新对话';
    if (tab === 'chat' && threadList.length > 0) {
        const cur = threadList.find(t => t.id === threadId);
        if (cur) document.getElementById('topbar-title').textContent = cur.title;
    }
    if (tab === 'approval') loadPending();
    if (tab === 'memory') loadMemory();
    if (tab === 'admin') loadUsers();
}

// ========== 侧边栏 ==========

function toggleSidebar() {
    sidebarCollapsed = !sidebarCollapsed;
    document.getElementById('sidebar').classList.toggle('collapsed', sidebarCollapsed);
}

// ========== 会话管理 ==========

function newThread() {
    const current = threadList.find(t => t.id === threadId);
    if (current && !current.hasMessages) { switchTab('chat'); return; }
    threadId = `${currentUser.id}_${Date.now()}`;
    threadList.unshift({ id: threadId, title: '新对话', hasMessages: false, pinned: false });
    renderHistory();
    switchTab('chat');
    clearChatArea();
    document.getElementById('topbar-title').textContent = '新对话';
}

function clearChatArea() {
    document.getElementById('chat-messages').innerHTML = '<div class="welcome-msg"><div class="welcome-text">有什么我能帮你的吗？</div></div>';
}

function renderHistory() {
    // 排序：置顶在前，然后按创建顺序
    const sorted = [...threadList].sort((a, b) => {
        if (a.pinned && !b.pinned) return -1;
        if (!a.pinned && b.pinned) return 1;
        return 0;
    });
    const list = document.getElementById('history-list');
    list.innerHTML = sorted.map(t => `
        <div class="history-item ${t.id === threadId ? 'active' : ''}" data-id="${t.id}">
            <span class="hi-text" onclick="selectThread('${t.id}')">${t.pinned ? '<span class="hi-pin">↑</span>' : ''}${escapeHtml(t.title)}</span>
            <span class="hi-dots" onclick="showContextMenu(event, '${t.id}')">⋯</span>
        </div>
    `).join('');
}

async function selectThread(id) {
    threadId = id;
    const t = threadList.find(t => t.id === id);
    if (t) document.getElementById('topbar-title').textContent = t.title;
    switchTab('chat');
    try {
        const res = await fetch(`${API}/chat/history/${id}`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        const data = await res.json();
        const msgs = document.getElementById('chat-messages');
        msgs.innerHTML = '';
        if (data.messages && data.messages.length > 0) {
            data.messages.forEach(m => {
                if (m.role === 'system') return;
                const div = document.createElement('div');
                const role = m.role === 'user' ? 'user' : 'assistant';
                div.className = `msg ${role}`;
                div.innerHTML = `<div class="msg-bubble">${escapeHtml(m.content)}</div>`;
                msgs.appendChild(div);
            });
        } else { clearChatArea(); }
    } catch (e) { clearChatArea(); }
    renderHistory();
}

// ========== 右键菜单 ==========

function showContextMenu(e, id) {
    e.stopPropagation();
    contextTargetId = id;
    const t = threadList.find(t => t.id === id);
    const menu = document.getElementById('context-menu');
    // 更新置顶文字
    menu.children[0].textContent = (t && t.pinned) ? '取消置顶' : '置顶';
    menu.style.left = e.clientX + 'px';
    menu.style.top = e.clientY + 'px';
    menu.classList.remove('hidden');
}

document.addEventListener('click', () => {
    document.getElementById('context-menu').classList.add('hidden');
});

function pinThread() {
    const t = threadList.find(t => t.id === contextTargetId);
    if (t) { t.pinned = !t.pinned; renderHistory(); }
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

function confirmRename() {
    const name = document.getElementById('rename-input').value.trim();
    if (!name) return;
    const t = threadList.find(t => t.id === contextTargetId);
    if (t) {
        t.title = name;
        if (t.id === threadId) document.getElementById('topbar-title').textContent = name;
        renderHistory();
    }
    document.getElementById('rename-modal').classList.add('hidden');
}

function deleteThread() {
    document.getElementById('context-menu').classList.add('hidden');
    const idx = threadList.findIndex(t => t.id === contextTargetId);
    if (idx === -1) return;
    threadList.splice(idx, 1);
    // 如果删除的是当前对话，切到第一个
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

// ========== 聊天 ==========

function quickSend(text) { document.getElementById('chat-input').value = text; sendMessage(); }

async function sendMessage() {
    const input = document.getElementById('chat-input');
    const text = input.value.trim();
    if (!text || isStreaming) return;
    input.value = '';
    const welcome = document.querySelector('.welcome-msg');
    if (welcome) welcome.remove();
    appendMessage('user', text);
    isStreaming = true;
    const cur = threadList.find(t => t.id === threadId);
    if (cur) {
        cur.hasMessages = true;
        if (cur.title === '新对话') { cur.title = text.slice(0, 20) + (text.length > 20 ? '...' : ''); renderHistory(); }
        document.getElementById('topbar-title').textContent = cur.title;
    }
    try {
        const res = await fetch(`${API}/chat/send`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` },
            body: JSON.stringify({ message: text, thread_id: threadId })
        });
        if (!res.ok) { const err = await res.json(); appendMessage('error', err.error || '请求失败'); isStreaming = false; return; }
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let fullContent = '', assistantEl = null, buffer = '';
        while (true) {
            const { done, value } = await reader.read();
            if (done) break;
            buffer += decoder.decode(value, { stream: true });
            const lines = buffer.split('\n');
            buffer = lines.pop() || '';
            for (const line of lines) {
                if (line.startsWith('data: ')) {
                    try {
                        const d = JSON.parse(line.slice(6));
                        if (d.content) { fullContent += d.content; if (!assistantEl) { assistantEl = appendMessage('assistant', fullContent); } else { assistantEl.querySelector('.msg-bubble').textContent = fullContent; } document.getElementById('chat-messages').scrollTop = 999999; }
                    } catch (_) {}
                } else if (line.startsWith('event: interrupted')) { appendMessage('system', '⚠️ Agent 请求审批，请前往"审批"页面处理'); }
            }
        }
        if (!fullContent && !assistantEl) appendMessage('assistant', '（无响应）');
    } catch (e) { appendMessage('error', '网络错误: ' + e.message); }
    isStreaming = false;
}

function appendMessage(role, content) {
    const msgs = document.getElementById('chat-messages');
    const div = document.createElement('div');
    div.className = `msg ${role}`;
    div.innerHTML = `<div class="msg-bubble">${escapeHtml(content)}</div>`;
    msgs.appendChild(div);
    msgs.scrollTop = 999999;
    return div;
}

function escapeHtml(text) { const d = document.createElement('div'); d.textContent = text; return d.innerHTML; }

// ========== 审批 ==========

async function loadPending() {
    try {
        const res = await fetch(`${API}/hitl/pending`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        const data = await res.json();
        const list = document.getElementById('pending-list');
        if (!data || data.length === 0) { list.innerHTML = '<div class="empty-state">暂无待审批项</div>'; return; }
        list.innerHTML = data.map(item => `
            <div class="approval-item">
                <h4>${item.tool_name || '危险操作'}</h4>
                <div class="approval-meta"><p>问题: ${item.question || '-'}</p><p>参数: ${item.tool_args || '-'}</p><p>状态: ${item.status}</p></div>
                ${item.status === 'pending' ? `<div class="approval-actions"><button class="btn-approve" onclick="approveItem('${item.run_id}')">✅ 批准</button><button class="btn-reject" onclick="rejectItem('${item.run_id}')">❌ 拒绝</button></div>` : `<div class="approval-meta">已${item.status === 'approved' ? '批准' : '拒绝'}${item.reason ? ': ' + item.reason : ''}</div>`}
            </div>`).join('');
    } catch (e) { console.error('加载审批失败:', e); }
}

async function approveItem(runId) { try { const res = await fetch(`${API}/hitl/approve/${runId}`, { method: 'POST', headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` }, body: JSON.stringify({ reason: '批准执行' }) }); const data = await res.json(); alert(data.message || '已批准'); loadPending(); } catch (e) { alert('操作失败: ' + e.message); } }
async function rejectItem(runId) { try { const res = await fetch(`${API}/hitl/reject/${runId}`, { method: 'POST', headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` }, body: JSON.stringify({ reason: '拒绝执行' }) }); const data = await res.json(); alert(data.message || '已拒绝'); loadPending(); } catch (e) { alert('操作失败: ' + e.message); } }

// ========== 记忆 ==========

async function loadMemory() {
    if (!currentUser) return;
    try {
        const res = await fetch(`${API}/memory/${currentUser.id}`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        const data = await res.json();
        const list = document.getElementById('memory-list');
        if (!data || Object.keys(data).length === 0) { list.innerHTML = '<div class="empty-state">暂无记忆</div>'; return; }
        list.innerHTML = Object.entries(data).map(([k, v]) => `<div class="mem-item"><div class="mem-key">${escapeHtml(k)}</div><div class="mem-val">${escapeHtml(v)}</div></div>`).join('');
    } catch (e) { console.error('加载记忆失败:', e); }
}

async function saveMemory() {
    const key = document.getElementById('mem-key').value.trim();
    const value = document.getElementById('mem-value').value.trim();
    if (!key || !value) return alert('请输入键和值');
    try {
        const res = await fetch(`${API}/memory/${currentUser.id}`, { method: 'POST', headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` }, body: JSON.stringify({ key, value }) });
        const data = await res.json(); alert(data.message || '保存成功');
        document.getElementById('mem-key').value = ''; document.getElementById('mem-value').value = ''; loadMemory();
    } catch (e) { alert('保存失败: ' + e.message); }
}

// ========== 管理 ==========

async function loadUsers() {
    try {
        const res = await fetch(`${API}/users`, { headers: { 'Authorization': `Bearer ${sessionId}` } });
        const data = await res.json();
        const list = document.getElementById('user-list');
        list.innerHTML = (data || []).map(u => `
            <div class="user-item">
                <div style="display:flex;align-items:center;gap:8px"><span class="user-name">${u.name}</span><span class="role-badge ${u.role}">${u.role}</span></div>
                ${currentUser && currentUser.role === 'admin' ? `<select onchange="changeRole('${u.id}', this.value)" class="role-select"><option value="admin" ${u.role === 'admin' ? 'selected' : ''}>admin</option><option value="visitor" ${u.role === 'visitor' ? 'selected' : ''}>visitor</option></select>` : ''}
            </div>`).join('');
    } catch (e) { console.error('加载用户失败:', e); }
}

async function changeRole(userId, newRole) {
    try { const res = await fetch(`${API}/users/${userId}/role`, { method: 'PUT', headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${sessionId}` }, body: JSON.stringify({ role: newRole }) }); const data = await res.json(); alert(data.message || '已更新'); loadUsers(); } catch (e) { alert('更新失败: ' + e.message); }
}
