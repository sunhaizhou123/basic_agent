// 全局状态
let sessionId = '';
let currentUser = null;
let threadId = '';
let isStreaming = false;

const API = '/api/v1';

// ========== 认证 ==========

async function login() {
    const username = document.getElementById('username').value.trim();
    const password = document.getElementById('password').value.trim();
    if (!username || !password) return alert('请输入用户名和密码');

    try {
        const res = await fetch(`${API}/auth/login`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ username, password })
        });
        const data = await res.json();
        if (!res.ok) throw new Error(data.error || '登录失败');

        sessionId = data.session_id;
        currentUser = data.user;
        document.getElementById('current-user').textContent = currentUser.name;
        showPage('main-page');
        updateRoleDisplay();
        loadTools();
        loadUsers();
        loadPending();
        loadMemory();
        newThread();
    } catch (e) {
        alert(e.message);
    }
}

async function logout() {
    try {
        await fetch(`${API}/auth/logout`, {
            method: 'POST',
            headers: { 'Authorization': `Bearer ${sessionId}` }
        });
    } catch (_) {}
    sessionId = '';
    currentUser = null;
    showPage('login-page');
}

// ========== 页面切换 ==========

function showPage(id) {
    document.querySelectorAll('.page').forEach(p => p.classList.remove('active'));
    document.getElementById(id).classList.add('active');
}

function switchTab(tab) {
    document.querySelectorAll('.tab').forEach(t => t.classList.remove('active'));
    document.querySelector(`.tab[data-tab="${tab}"]`).classList.add('active');
    document.querySelectorAll('.panel').forEach(p => p.classList.remove('active'));
    document.getElementById(`${tab}-panel`).classList.add('active');
}

// ========== 角色显示 ==========

function updateRoleDisplay() {
    if (!currentUser) return;
    const roleInfo = document.getElementById('role-info');
    const isAdmin = currentUser.role === 'admin';
    roleInfo.innerHTML = `
        <div class="role-name">${currentUser.name}</div>
        <div class="role-perm">${isAdmin ? '全部工具可用' : '仅部分工具可用'}</div>
    `;
}

function loadTools() {
    const list = document.getElementById('tool-list');
    const tools = ['get_weather', 'calculator', 'grep_file', 'delete_user'];
    const visitorTools = ['get_weather', 'calculator', 'grep_file'];
    const isVisitor = currentUser && currentUser.role === 'visitor';

    list.innerHTML = tools.map(t => {
        const allowed = isVisitor ? visitorTools.includes(t) : true;
        return `<li>${allowed ? '✅' : '❌'} ${t}</li>`;
    }).join('');
}

// ========== 聊天 ==========

function newThread() {
    threadId = `${currentUser.id}_${Date.now()}`;
    document.getElementById('thread-id').textContent = threadId;
    document.getElementById('chat-messages').innerHTML = '';
}

async function sendMessage() {
    const input = document.getElementById('chat-input');
    const text = input.value.trim();
    if (!text || isStreaming) return;

    input.value = '';
    appendMessage('user', text);
    appendMessage('system', '思考中...');
    isStreaming = true;

    try {
        const res = await fetch(`${API}/chat/send`, {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
                'Authorization': `Bearer ${sessionId}`
            },
            body: JSON.stringify({ message: text, thread_id: threadId })
        });

        // 移除"思考中"
        const msgs = document.getElementById('chat-messages');
        if (msgs.lastChild && msgs.lastChild.classList.contains('system')) {
            msgs.removeChild(msgs.lastChild);
        }

        if (!res.ok) {
            const err = await res.json();
            appendMessage('error', err.error || '请求失败');
            isStreaming = false;
            return;
        }

        // SSE 流式读取
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let assistantEl = null;
        let fullContent = '';
        let buffer = '';

        while (true) {
            const { done, value } = await reader.read();
            if (done) break;

            buffer += decoder.decode(value, { stream: true });
            const lines = buffer.split('\n');
            buffer = lines.pop() || '';

            for (const line of lines) {
                if (line.startsWith('event: token')) {
                    // 下一行 data 是内容
                } else if (line.startsWith('data: ') && fullContent === '' && !line.includes('{}')) {
                    try {
                        const d = JSON.parse(line.slice(6));
                        if (d.content) {
                            fullContent += d.content;
                            if (!assistantEl) {
                                assistantEl = appendMessage('assistant', fullContent);
                            } else {
                                assistantEl.querySelector('.msg-bubble').textContent = fullContent;
                            }
                            // 滚动到底部
                            const msgs2 = document.getElementById('chat-messages');
                            msgs2.scrollTop = msgs2.scrollHeight;
                        }
                    } catch (_) {}
                } else if (line.startsWith('event: interrupted')) {
                    appendMessage('system', '⚠️ Agent 请求审批，请前往"审批"页面处理');
                } else if (line.startsWith('event: error')) {
                    const errData = line.slice(6);
                    appendMessage('error', errData);
                } else if (line.startsWith('data: ') && fullContent !== '') {
                    try {
                        const d = JSON.parse(line.slice(6));
                        if (d.content) {
                            fullContent += d.content;
                            assistantEl.querySelector('.msg-bubble').textContent = fullContent;
                        }
                    } catch (_) {}
                }
            }
        }

        if (!fullContent && !assistantEl) {
            appendMessage('assistant', '（无响应）');
        }
    } catch (e) {
        appendMessage('error', '网络错误: ' + e.message);
    }

    isStreaming = false;
}

function appendMessage(role, content) {
    const msgs = document.getElementById('chat-messages');
    const div = document.createElement('div');
    div.className = `msg ${role}`;
    div.innerHTML = `<div class="msg-bubble">${escapeHtml(content)}</div>`;
    msgs.appendChild(div);
    msgs.scrollTop = msgs.scrollHeight;
    return div;
}

function escapeHtml(text) {
    const div = document.createElement('div');
    div.textContent = text;
    return div.innerHTML;
}

// ========== 审批 ==========

async function loadPending() {
    try {
        const res = await fetch(`${API}/hitl/pending`, {
            headers: { 'Authorization': `Bearer ${sessionId}` }
        });
        const data = await res.json();
        const list = document.getElementById('pending-list');

        if (!data || data.length === 0) {
            list.innerHTML = '<p class="empty-msg">暂无待审批项</p>';
            return;
        }

        list.innerHTML = data.map(item => `
            <div class="approval-item">
                <h4>🛑 ${item.tool_name || '危险操作'}</h4>
                <div class="meta">
                    <p>问题: ${item.question || '-'}</p>
                    <p>参数: ${item.tool_args || '-'}</p>
                    <p>状态: ${item.status}</p>
                    <p>时间: ${new Date(item.created_at * 1000).toLocaleString()}</p>
                </div>
                ${item.status === 'pending' ? `
                    <div class="actions">
                        <button class="btn-success" onclick="approveItem('${item.run_id}')">✅ 批准</button>
                        <button class="btn-danger" onclick="rejectItem('${item.run_id}')">❌ 拒绝</button>
                    </div>
                ` : `<div class="meta">已${item.status === 'approved' ? '批准' : '拒绝'}${item.reason ? ': ' + item.reason : ''}</div>`}
            </div>
        `).join('');
    } catch (e) {
        console.error('加载审批列表失败:', e);
    }
}

async function approveItem(runId) {
    try {
        const res = await fetch(`${API}/hitl/approve/${runId}`, {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
                'Authorization': `Bearer ${sessionId}`
            },
            body: JSON.stringify({ reason: '批准执行' })
        });
        const data = await res.json();
        alert(data.message || '已批准');
        loadPending();
    } catch (e) {
        alert('操作失败: ' + e.message);
    }
}

async function rejectItem(runId) {
    try {
        const res = await fetch(`${API}/hitl/reject/${runId}`, {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
                'Authorization': `Bearer ${sessionId}`
            },
            body: JSON.stringify({ reason: '拒绝执行' })
        });
        const data = await res.json();
        alert(data.message || '已拒绝');
        loadPending();
    } catch (e) {
        alert('操作失败: ' + e.message);
    }
}

// ========== 记忆 ==========

async function loadMemory() {
    if (!currentUser) return;
    try {
        const res = await fetch(`${API}/memory/${currentUser.id}`, {
            headers: { 'Authorization': `Bearer ${sessionId}` }
        });
        const data = await res.json();
        const list = document.getElementById('memory-list');

        if (!data || Object.keys(data).length === 0) {
            list.innerHTML = '<p class="empty-msg">暂无记忆</p>';
            return;
        }

        list.innerHTML = Object.entries(data).map(([k, v]) => `
            <div class="mem-item">
                <div class="mem-key">${escapeHtml(k)}</div>
                <div class="mem-val">${escapeHtml(v)}</div>
            </div>
        `).join('');
    } catch (e) {
        console.error('加载记忆失败:', e);
    }
}

async function saveMemory() {
    const key = document.getElementById('mem-key').value.trim();
    const value = document.getElementById('mem-value').value.trim();
    if (!key || !value) return alert('请输入键和值');

    try {
        const res = await fetch(`${API}/memory/${currentUser.id}`, {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
                'Authorization': `Bearer ${sessionId}`
            },
            body: JSON.stringify({ key, value })
        });
        const data = await res.json();
        alert(data.message || '保存成功');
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
        const res = await fetch(`${API}/users`, {
            headers: { 'Authorization': `Bearer ${sessionId}` }
        });
        const data = await res.json();
        const list = document.getElementById('user-list');

        list.innerHTML = (data || []).map(u => `
            <div class="user-item">
                <div class="user-info">
                    <span class="user-name">${u.name}</span>
                    <span class="user-role ${u.role}">${u.role}</span>
                </div>
                ${currentUser && currentUser.role === 'admin' ? `
                    <select onchange="changeRole('${u.id}', this.value)" class="btn-sm">
                        <option value="admin" ${u.role === 'admin' ? 'selected' : ''}>admin</option>
                        <option value="visitor" ${u.role === 'visitor' ? 'selected' : ''}>visitor</option>
                    </select>
                ` : ''}
            </div>
        `).join('');
    } catch (e) {
        console.error('加载用户列表失败:', e);
    }
}

async function changeRole(userId, newRole) {
    try {
        const res = await fetch(`${API}/users/${userId}/role`, {
            method: 'PUT',
            headers: {
                'Content-Type': 'application/json',
                'Authorization': `Bearer ${sessionId}`
            },
            body: JSON.stringify({ role: newRole })
        });
        const data = await res.json();
        alert(data.message || '已更新');
        loadUsers();
    } catch (e) {
        alert('更新失败: ' + e.message);
    }
}
