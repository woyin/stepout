(function () {
  'use strict';

  var API_BASE = '/api/v1';
  var TARGETS = ['clash', 'mihomo', 'surge', 'loon', 'egern', 'shadowrocket', 'uri'];
  var SCRIPT_SAMPLE = 'function operator(proxies) {\n  return proxies;\n}';
  var TEMPLATE_SAMPLE = 'rules:\n  - MATCH,DIRECT';

  var state = {
    key: '',
    kind: 'subscriptions',
    items: { subscriptions: [], files: [] },
    loading: { subscriptions: false, files: false },
    seq: { subscriptions: 0, files: 0 },
    filter: '',
    editing: null,
    preview: null,
    previewSeq: 0,
    share: null,
    confirm: null,
    toastTimer: 0
  };

  // 记录接口错误状态码与中文提示。
  function ApiError(status, message) {
    this.name = 'ApiError';
    this.status = status;
    this.message = message;
  }
  ApiError.prototype = Object.create(Error.prototype);
  ApiError.prototype.constructor = ApiError;

  // 按 id 获取页面元素。
  function el(id) {
    return document.getElementById(id);
  }

  // 将服务端错误正文解析为简短说明，避免直接渲染未知格式内容。
  async function readErrorDetail(response) {
    try {
      var raw = await response.text();
      if (!raw) {
        return '';
      }
      try {
        var data = JSON.parse(raw);
        if (data && typeof data.error === 'string') {
          return data.error;
        }
      } catch (ignored) {
        return raw.slice(0, 160);
      }
      return raw.slice(0, 160);
    } catch (ignored) {
      return '';
    }
  }

  // 将状态码与服务端细节映射为面向用户的中文错误信息。
  function mapStatus(status, detail) {
    switch (status) {
      case 400:
        return detail ? '请求内容无效：' + detail : '请求内容无效';
      case 401:
        return '管理密钥无效或已失效，请重新输入';
      case 403:
        return detail ? '请求被拒绝：' + detail : '请求被拒绝';
      case 404:
        return '资源不存在或已被删除';
      case 409:
        return '保存冲突：资源已被其他人修改，请重新打开编辑';
      case 412:
        return '资源版本已过期，请重新打开编辑';
      case 413:
        return '内容过大，超出服务端限制';
      case 415:
        return '请求格式不受支持';
      case 422:
        return detail ? '导出或处理失败：' + detail : '导出或处理失败';
      case 428:
        return '缺少资源版本信息，请重新打开编辑';
      case 503:
        return '服务暂时繁忙，请稍后重试';
      case 504:
        return '操作超时，请稍后重试';
      case 507:
        return '管理数据容量已达上限';
      default:
        return detail ? '请求失败（' + status + '）：' + detail : '请求失败（HTTP ' + status + '）';
    }
  }

  // 发起带授权头的同源接口请求，并按预期格式解析响应。
  async function request(path, options) {
    var opts = options || {};
    var method = opts.method || 'GET';
    var headers = { Accept: 'application/json' };
    if (opts.headers) {
      Object.keys(opts.headers).forEach(function (name) {
        headers[name] = opts.headers[name];
      });
    }
    var init = {
      method: method,
      headers: headers,
      cache: 'no-store',
      credentials: 'same-origin'
    };
    if (opts.body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = typeof opts.body === 'string' ? opts.body : JSON.stringify(opts.body);
    }
    if (state.key) {
      headers.Authorization = 'Bearer ' + state.key;
    }
    var response;
    try {
      response = await fetch(API_BASE + path, init);
    } catch (networkError) {
      throw new ApiError(0, '无法连接服务，请检查网络后重试');
    }
    if (!response.ok) {
      var detail = await readErrorDetail(response);
      throw new ApiError(response.status, mapStatus(response.status, detail));
    }
    if (response.status === 204) {
      return null;
    }
    if (opts.text) {
      return response.text();
    }
    var raw = await response.text();
    if (!raw) {
      return null;
    }
    try {
      return JSON.parse(raw);
    } catch (parseError) {
      throw new ApiError(response.status, '服务端返回了无法解析的数据');
    }
  }

  // 提取可展示的错误文本。
  function describeError(error) {
    if (error && typeof error.message === 'string' && error.message) {
      return error.message;
    }
    return '操作失败，请稍后重试';
  }

  // 将错误展示到指定内联区域；遇到 401 时自动锁定并回到密钥输入页。
  function handleError(error, target, showToastOnPage) {
    var message = describeError(error);
    if (error && error.status === 401) {
      lockSession(message);
      return;
    }
    if (target) {
      target.textContent = message;
      target.hidden = false;
      return;
    }
    showToast(message, 'error', showToastOnPage);
  }

  // 显示轻提示，支持成功与错误两种色调。
  function showToast(message, tone, force) {
    var toast = el('toast');
    if (!toast) {
      return;
    }
    if (force === false) {
      return;
    }
    toast.textContent = message;
    toast.className = 'toast' + (tone ? ' ' + tone : '');
    toast.hidden = false;
    window.clearTimeout(state.toastTimer);
    state.toastTimer = window.setTimeout(function () {
      toast.hidden = true;
    }, 3200);
  }

  // 显示列表顶部错误横幅。
  function showBanner(message) {
    var banner = el('banner');
    banner.textContent = message;
    banner.hidden = false;
  }

  // 隐藏列表顶部错误横幅。
  function hideBanner() {
    var banner = el('banner');
    banner.textContent = '';
    banner.hidden = true;
  }

  // 显示登录页错误信息。
  function showAuthError(message) {
    var target = el('authError');
    target.textContent = message;
    target.hidden = false;
  }

  // 清空登录页错误信息。
  function clearAuthError() {
    var target = el('authError');
    target.textContent = '';
    target.hidden = true;
  }

  // 清除所有已打开的原生对话框。
  function closeAllDialogs() {
    var dialogs = document.querySelectorAll('dialog[open]');
    for (var i = 0; i < dialogs.length; i += 1) {
      dialogs[i].close();
    }
  }

  // 锁定工作台并清除内存中的密钥与页面数据。
  function lockSession(message) {
    state.key = '';
    state.items = { subscriptions: [], files: [] };
    state.loading = { subscriptions: false, files: false };
    state.seq = { subscriptions: 0, files: 0 };
    state.filter = '';
    state.editing = null;
    state.preview = null;
    state.previewSeq += 1;
    state.share = null;
    state.confirm = null;
    closeAllDialogs();
    el('apiKeyInput').value = '';
    el('searchInput').value = '';
    el('resourceList').replaceChildren();
    el('listState').hidden = true;
    el('emptyState').hidden = true;
    hideBanner();
    el('subscriptionsCount').textContent = '0';
    el('filesCount').textContent = '0';
    el('authView').hidden = false;
    el('appView').hidden = true;
    if (message) {
      showAuthError(message);
    } else {
      clearAuthError();
    }
    el('apiKeyInput').focus();
  }

  // 根据数组响应标准化资源列表，过滤异常条目。
  function normalizeList(data) {
    if (!Array.isArray(data)) {
      return [];
    }
    return data.filter(function (item) {
      return item && typeof item === 'object' && typeof item.id === 'string';
    });
  }

  // 返回当前分类的中文名称。
  function kindLabel(kind) {
    return kind === 'files' ? '文件' : '订阅';
  }

  // 格式化更新时间，解析失败时保留原始文本。
  function formatTime(value) {
    if (!value) {
      return '未知时间';
    }
    var date = new Date(value);
    if (Number.isNaN(date.getTime())) {
      return String(value);
    }
    try {
      return new Intl.DateTimeFormat('zh-CN', {
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false
      }).format(date);
    } catch (ignored) {
      return date.toLocaleString();
    }
  }

  // 更新分类计数徽标。
  function renderCounts() {
    el('subscriptionsCount').textContent = String(state.items.subscriptions.length);
    el('filesCount').textContent = String(state.items.files.length);
  }

  // 同步分类导航、标题与新建按钮文案。
  function syncKindUI() {
    var kind = state.kind;
    var tabs = document.querySelectorAll('.kind-tab');
    for (var i = 0; i < tabs.length; i += 1) {
      var active = tabs[i].getAttribute('data-kind') === kind;
      tabs[i].classList.toggle('active', active);
      tabs[i].setAttribute('aria-pressed', active ? 'true' : 'false');
    }
    el('listTitle').textContent = kindLabel(kind);
    el('listSubtitle').textContent = kind === 'subscriptions'
      ? '管理订阅源、处理脚本与多目标导出。'
      : '管理本地文本与远程文件，导出时返回原始内容。';
    el('newBtn').textContent = '新建' + kindLabel(kind);
    el('emptyNewBtn').textContent = '新建' + kindLabel(kind);
    el('emptyTitle').textContent = '暂无' + kindLabel(kind);
    el('emptyText').textContent = '点击“新建' + kindLabel(kind) + '”开始创建第一个资源。';
  }

  // 创建一个操作按钮并绑定点击处理。
  function actionButton(label, className, handler) {
    var button = document.createElement('button');
    button.type = 'button';
    button.className = 'btn ' + className;
    button.textContent = label;
    button.addEventListener('click', handler);
    return button;
  }

  // 构造单个资源卡片，所有不可信文本均通过 textContent 写入。
  function createCard(item) {
    var card = document.createElement('article');
    card.className = 'resource-card';

    var head = document.createElement('div');
    head.className = 'card-head';
    var titleWrap = document.createElement('div');
    var title = document.createElement('h2');
    title.className = 'card-title';
    title.textContent = item.name || '未命名资源';
    titleWrap.appendChild(title);
    var badges = document.createElement('div');
    badges.className = 'card-badges';
    if (item.source === 'local' || item.source === 'remote') {
      var sourceBadge = document.createElement('span');
      sourceBadge.className = 'badge ' + item.source;
      sourceBadge.textContent = item.source === 'local' ? '本地' : '远程';
      badges.appendChild(sourceBadge);
    }
    if (item.shared) {
      var sharedBadge = document.createElement('span');
      sharedBadge.className = 'badge shared';
      sharedBadge.textContent = '已分享';
      badges.appendChild(sharedBadge);
    }
    if (badges.childNodes.length > 0) {
      titleWrap.appendChild(badges);
    }
    head.appendChild(titleWrap);
    card.appendChild(head);

    var meta = document.createElement('dl');
    meta.className = 'card-meta';
    var idRow = document.createElement('div');
    var idLabel = document.createElement('dt');
    idLabel.textContent = 'ID';
    var idValue = document.createElement('dd');
    idValue.textContent = item.id;
    idValue.title = item.id;
    idRow.appendChild(idLabel);
    idRow.appendChild(idValue);
    var timeRow = document.createElement('div');
    var timeLabel = document.createElement('dt');
    timeLabel.textContent = '更新';
    var timeValue = document.createElement('dd');
    timeValue.textContent = formatTime(item.updatedAt);
    timeRow.appendChild(timeLabel);
    timeRow.appendChild(timeValue);
    meta.appendChild(idRow);
    meta.appendChild(timeRow);
    card.appendChild(meta);

    var actions = document.createElement('div');
    actions.className = 'card-actions';
    actions.appendChild(actionButton('编辑', 'ghost', function () { openEditor(item); }));
    actions.appendChild(actionButton('预览', 'primary', function () { openPreview(item); }));
    actions.appendChild(actionButton('分享', 'ghost', function () { openShare(item); }));
    actions.appendChild(actionButton('删除', 'danger', function () { confirmDelete(item); }));
    card.appendChild(actions);
    return card;
  }

  // 根据加载状态、搜索词与资源列表渲染主区域。
  function renderList() {
    var kind = state.kind;
    var list = el('resourceList');
    var stateBox = el('listState');
    var empty = el('emptyState');
    list.replaceChildren();
    if (state.loading[kind]) {
      stateBox.textContent = '正在加载' + kindLabel(kind) + '…';
      stateBox.hidden = false;
      empty.hidden = true;
      return;
    }
    var items = state.items[kind];
    if (items.length === 0) {
      stateBox.hidden = true;
      empty.hidden = false;
      return;
    }
    var query = state.filter.trim().toLowerCase();
    var filtered = items.filter(function (item) {
      if (!query) {
        return true;
      }
      var name = String(item.name || '').toLowerCase();
      return name.indexOf(query) !== -1 || item.id.toLowerCase().indexOf(query) !== -1;
    });
    if (filtered.length === 0) {
      stateBox.textContent = '没有匹配的资源，请调整搜索关键词。';
      stateBox.hidden = false;
      empty.hidden = true;
      return;
    }
    stateBox.hidden = true;
    empty.hidden = true;
    for (var i = 0; i < filtered.length; i += 1) {
      list.appendChild(createCard(filtered[i]));
    }
  }

  // 加载指定分类的资源列表，并防止旧响应覆盖新结果。
  async function loadList(kind, options) {
    var opts = options || {};
    state.seq[kind] += 1;
    var seq = state.seq[kind];
    state.loading[kind] = true;
    if (kind === state.kind) {
      renderList();
    }
    try {
      var data = await request('/' + kind);
      if (seq !== state.seq[kind]) {
        return;
      }
      state.items[kind] = normalizeList(data);
      state.loading[kind] = false;
      renderCounts();
      if (kind === state.kind) {
        hideBanner();
        renderList();
      }
    } catch (error) {
      if (seq !== state.seq[kind]) {
        return;
      }
      state.loading[kind] = false;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      if (kind === state.kind) {
        showBanner(describeError(error));
        el('listState').hidden = true;
        el('emptyState').hidden = true;
        el('resourceList').replaceChildren();
      } else if (!opts.silent) {
        showToast(describeError(error), 'error');
      }
    }
  }

  // 切换订阅或文件分类。
  function switchKind(kind) {
    if (kind !== 'subscriptions' && kind !== 'files') {
      return;
    }
    if (state.kind === kind) {
      return;
    }
    state.kind = kind;
    state.filter = '';
    el('searchInput').value = '';
    hideBanner();
    syncKindUI();
    renderList();
    loadList(kind, { silent: false });
  }

  // 提交管理密钥并验证其有效性，密钥仅保存在内存变量中。
  async function submitAuth(event) {
    event.preventDefault();
    var raw = el('apiKeyInput').value.trim();
    if (!raw) {
      showAuthError('请输入管理密钥');
      return;
    }
    clearAuthError();
    var submit = el('authSubmit');
    submit.disabled = true;
    submit.textContent = '正在验证…';
    state.key = raw;
    try {
      var rows = await request('/subscriptions');
      state.items.subscriptions = normalizeList(rows);
      state.items.files = [];
      state.loading.subscriptions = false;
      state.loading.files = false;
      state.kind = 'subscriptions';
      el('apiKeyInput').value = '';
      el('authView').hidden = true;
      el('appView').hidden = false;
      syncKindUI();
      renderCounts();
      renderList();
      loadList('files', { silent: true });
      el('main').focus();
    } catch (error) {
      state.key = '';
      if (error && error.status === 401) {
        lockSession(describeError(error));
      } else {
        handleError(error, el('authError'));
      }
    } finally {
      submit.disabled = false;
      submit.textContent = '进入工作台';
    }
  }

  // 切换密钥输入框的明文显示状态。
  function toggleKeyVisibility() {
    var input = el('apiKeyInput');
    var button = el('toggleKeyBtn');
    var showing = input.type === 'text';
    input.type = showing ? 'password' : 'text';
    button.textContent = showing ? '显示' : '隐藏';
    button.setAttribute('aria-label', showing ? '显示管理密钥' : '隐藏管理密钥');
  }

  // 同步编辑表单中来源与资源类型相关的字段显隐。
  function syncEditorFields() {
    var remote = el('specSource').value === 'remote';
    var editingKind = state.editing ? state.editing.kind : state.kind;
    var isSubscription = editingKind === 'subscriptions';
    el('contentField').hidden = remote;
    el('urlsField').hidden = !remote;
    el('subscriptionFields').hidden = !isSubscription;
    el('fileNote').hidden = isSubscription;
    el('specUrls').placeholder = isSubscription
      ? '每行一个 HTTP(S) 链接，最多 16 个'
      : '填写一个 HTTP(S) 链接';
  }

  // 将已加载的资源数据填入编辑表单。
  function fillEditor(kind, spec, item) {
    var label = kindLabel(kind);
    el('editorTitle').textContent = item ? '编辑' + label : '新建' + label;
    el('editorSubtitle').textContent = item ? '资源 ID：' + item.id : '填写资源信息，保存后即可预览与分享。';
    el('specName').value = spec && typeof spec.name === 'string' ? spec.name : '';
    el('specSource').value = spec && spec.source === 'remote' ? 'remote' : 'local';
    el('specContent').value = spec && typeof spec.content === 'string' ? spec.content : '';
    el('specUrls').value = spec && Array.isArray(spec.urls) ? spec.urls.join('\n') : '';
    el('specScript').value = kind === 'subscriptions' && spec && typeof spec.script === 'string' ? spec.script : '';
    el('specTemplate').value = kind === 'subscriptions' && spec && typeof spec.template === 'string' ? spec.template : '';
    el('editorError').textContent = '';
    el('editorError').hidden = true;
    syncEditorFields();
  }

  // 打开新建或编辑弹窗；编辑前先获取最新内容与版本号。
  async function openEditor(item) {
    var kind = state.kind;
    var record = null;
    if (item) {
      try {
        record = await request('/' + kind + '/' + encodeURIComponent(item.id));
      } catch (error) {
        handleError(error, null);
        return;
      }
      if (!record || typeof record !== 'object') {
        showToast('资源数据格式异常', 'error');
        return;
      }
    }
    state.editing = {
      kind: kind,
      id: item ? item.id : '',
      version: record && record.version ? String(record.version) : '',
      spec: record && record.spec ? record.spec : null
    };
    fillEditor(kind, state.editing.spec, item);
    el('editorDialog').showModal();
    el('specName').focus();
  }

  // 解析远程链接输入框，每行一个并过滤空白。
  function parseUrls(text) {
    return text.split('\n').map(function (line) {
      return line.trim();
    }).filter(function (line) {
      return line.length > 0;
    });
  }

  // 校验远程链接数量、协议与安全限制。
  function validateUrls(urls, kind) {
    if (urls.length === 0) {
      throw new Error('请至少填写一个远程链接');
    }
    if (kind === 'files' && urls.length !== 1) {
      throw new Error('远程文件仅支持一个链接');
    }
    if (kind === 'subscriptions' && urls.length > 16) {
      throw new Error('订阅最多支持 16 个远程链接');
    }
    for (var i = 0; i < urls.length; i += 1) {
      var parsed;
      try {
        parsed = new URL(urls[i]);
      } catch (ignored) {
        throw new Error('远程链接格式无效：' + urls[i].slice(0, 80));
      }
      if ((parsed.protocol !== 'http:' && parsed.protocol !== 'https:') || !parsed.hostname) {
        throw new Error('远程链接必须为 HTTP(S) 地址：' + urls[i].slice(0, 80));
      }
      if (parsed.username || parsed.password || parsed.hash) {
        throw new Error('远程链接不能包含账号信息或片段：' + urls[i].slice(0, 80));
      }
    }
  }

  // 统计字符串的 UTF-8 字节长度，用于与服务端限制保持一致。
  function byteLength(text) {
    if (typeof TextEncoder === 'function') {
      return new TextEncoder().encode(text).length;
    }
    return unescape(encodeURIComponent(text)).length;
  }

  // 读取并校验编辑表单，生成提交给接口的 spec 对象。
  function readEditorSpec() {
    var editing = state.editing;
    if (!editing) {
      throw new Error('编辑状态已失效，请重新打开');
    }
    var kind = editing.kind;
    var name = el('specName').value.trim();
    if (!name) {
      throw new Error('请输入资源名称');
    }
    if (name.length > 256) {
      throw new Error('名称不能超过 256 个字符');
    }
    var source = el('specSource').value === 'remote' ? 'remote' : 'local';
    var content = '';
    var urls = [];
    if (source === 'remote') {
      urls = parseUrls(el('specUrls').value);
      validateUrls(urls, kind);
    } else {
      content = el('specContent').value;
    }
    var script = '';
    var template = '';
    if (kind === 'subscriptions') {
      script = el('specScript').value;
      template = el('specTemplate').value;
      if (byteLength(script) > 131072) {
        throw new Error('脚本超过 128 KiB 限制');
      }
      if (byteLength(template) > 1048576) {
        throw new Error('模板超过 1 MiB 限制');
      }
    }
    return {
      name: name,
      source: source,
      content: content,
      urls: urls,
      script: script,
      template: template
    };
  }

  // 保存新建或编辑的资源，遇到冲突时保留弹窗并提示。
  async function submitEditor(event) {
    event.preventDefault();
    var editing = state.editing;
    if (!editing) {
      return;
    }
    var errorBox = el('editorError');
    errorBox.hidden = true;
    var spec;
    try {
      spec = readEditorSpec();
    } catch (validationError) {
      handleError(validationError, errorBox);
      return;
    }
    var saveButton = el('saveBtn');
    saveButton.disabled = true;
    saveButton.textContent = '保存中…';
    try {
      if (editing.id) {
        var headers = {};
        if (editing.version) {
          headers['If-Match'] = editing.version;
        }
        await request('/' + editing.kind + '/' + encodeURIComponent(editing.id), {
          method: 'PUT',
          body: spec,
          headers: headers
        });
      } else {
        await request('/' + editing.kind, { method: 'POST', body: spec });
      }
      el('editorDialog').close();
      state.editing = null;
      showToast(editing.id ? '修改已保存' : '资源已创建', 'success');
      await loadList(editing.kind);
    } catch (error) {
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      handleError(error, errorBox);
    } finally {
      saveButton.disabled = false;
      saveButton.textContent = '保存';
    }
  }

  // 将示例脚本写入脚本编辑框。
  function insertScriptSample() {
    el('specScript').value = SCRIPT_SAMPLE;
    el('specScript').focus();
  }

  // 将示例模板写入模板编辑框。
  function insertTemplateSample() {
    el('specTemplate').value = TEMPLATE_SAMPLE;
    el('specTemplate').focus();
  }

  // 构造导出请求的查询参数；文件资源只导出原始文本。
  function buildExportQuery(current, force) {
    if (current.kind === 'files') {
      return force ? '?refresh=true' : '';
    }
    var selected = el('previewTarget').value;
    var target = TARGETS.indexOf(selected) === -1 ? 'clash' : selected;
    var params = new URLSearchParams();
    params.set('target', target);
    if (force) {
      params.set('refresh', 'true');
    }
    return '?' + params.toString();
  }

  // 加载当前资源的导出纯文本预览，并丢弃过期请求的结果。
  async function loadPreview(force) {
    var current = state.preview;
    if (!current) {
      return;
    }
    state.previewSeq += 1;
    var seq = state.previewSeq;
    var errorBox = el('previewError');
    var loading = el('previewLoading');
    var copyButton = el('copyPreviewBtn');
    errorBox.hidden = true;
    loading.hidden = false;
    copyButton.disabled = true;
    var query = buildExportQuery(current, force === true);
    try {
      var text = await request('/' + current.kind + '/' + encodeURIComponent(current.id) + '/export' + query, { text: true });
      if (seq !== state.previewSeq) {
        return;
      }
      el('previewText').textContent = text || '';
    } catch (error) {
      if (seq !== state.previewSeq) {
        return;
      }
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      el('previewText').textContent = '';
      handleError(error, errorBox);
    } finally {
      if (seq === state.previewSeq) {
        loading.hidden = true;
        copyButton.disabled = false;
      }
    }
  }

  // 打开导出预览弹窗并立即加载默认目标内容。
  function openPreview(item) {
    var kind = state.kind;
    state.preview = { kind: kind, id: item.id, name: item.name || '未命名资源' };
    state.previewSeq += 1;
    el('previewTitle').textContent = '导出预览';
    el('previewSubtitle').textContent = state.preview.name + ' · ' + (kind === 'files' ? '文件原始文本' : '导出为所选目标');
    el('previewTargetWrap').hidden = kind === 'files';
    el('previewText').textContent = '';
    el('previewError').hidden = true;
    el('previewDialog').showModal();
    loadPreview(false);
  }

  // 复制文本到剪贴板，不支持 Clipboard API 时退回选区复制。
  async function copyText(text) {
    if (!text) {
      throw new Error('没有可复制的内容');
    }
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      try {
        await navigator.clipboard.writeText(text);
        return;
      } catch (ignored) {
        // 继续尝试兼容方案。
      }
    }
    var area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.className = 'sr-only';
    document.body.appendChild(area);
    area.select();
    var copied = false;
    try {
      copied = document.execCommand('copy');
    } catch (ignored) {
      copied = false;
    }
    area.remove();
    if (!copied) {
      throw new Error('浏览器拒绝访问剪贴板，请手动复制');
    }
  }

  // 复制预览区文本并显示结果提示。
  async function copyPreview() {
    try {
      await copyText(el('previewText').textContent || '');
      showToast('预览文本已复制', 'success');
    } catch (error) {
      showToast(describeError(error), 'error');
    }
  }

  // 将服务端返回的分享路径转换为完整可访问链接。
  function absoluteShareURL(path) {
    try {
      return new URL(path, window.location.origin).href;
    } catch (ignored) {
      return path;
    }
  }

  // 同步分享弹窗按钮的忙碌状态与文案。
  function setShareBusy(busy) {
    el('regenerateShareBtn').disabled = busy;
    el('revokeShareBtn').disabled = busy;
    el('copyShareBtn').disabled = busy;
    var hasPath = state.share && state.share.path;
    el('regenerateShareBtn').textContent = busy ? '处理中…' : (hasPath ? '重新生成' : '生成分享');
  }

  // 调用分享接口生成新链接并展示结果。
  async function generateShare() {
    var share = state.share;
    if (!share) {
      return;
    }
    var errorBox = el('shareError');
    errorBox.hidden = true;
    el('shareResult').hidden = true;
    el('sharePending').hidden = false;
    setShareBusy(true);
    try {
      var data = await request('/' + share.kind + '/' + encodeURIComponent(share.id) + '/share', {
        method: 'POST',
        body: '{}'
      });
      if (state.share !== share) {
        return;
      }
      if (!data || typeof data.path !== 'string' || !data.path) {
        throw new Error('服务端未返回分享路径');
      }
      share.path = data.path;
      el('sharePath').value = absoluteShareURL(data.path);
      el('shareResult').hidden = false;
      showToast('分享链接已生成', 'success');
      loadList(share.kind, { silent: true });
    } catch (error) {
      if (state.share !== share) {
        return;
      }
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      handleError(error, errorBox);
    } finally {
      if (state.share === share) {
        el('sharePending').hidden = true;
        setShareBusy(false);
      }
    }
  }

  // 打开分享弹窗并立即请求生成分享链接。
  function openShare(item) {
    var kind = state.kind;
    state.share = { kind: kind, id: item.id, name: item.name || '未命名资源', path: '' };
    el('shareSubtitle').textContent = '分享「' + state.share.name + '」的导出内容，任何拿到链接的人都可以访问。';
    el('shareError').hidden = true;
    el('shareResult').hidden = true;
    el('sharePending').hidden = true;
    setShareBusy(false);
    el('shareDialog').showModal();
    generateShare();
  }

  // 撤销当前资源的分享链接并更新列表状态。
  async function revokeShare() {
    var share = state.share;
    if (!share) {
      return;
    }
    var errorBox = el('shareError');
    errorBox.hidden = true;
    setShareBusy(true);
    try {
      await request('/' + share.kind + '/' + encodeURIComponent(share.id) + '/share', {
        method: 'DELETE',
        body: ''
      });
      if (state.share !== share) {
        return;
      }
      share.path = '';
      el('sharePath').value = '';
      el('shareResult').hidden = true;
      showToast('已撤销分享', 'success');
      loadList(share.kind, { silent: true });
    } catch (error) {
      if (state.share !== share) {
        return;
      }
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      handleError(error, errorBox);
    } finally {
      if (state.share === share) {
        setShareBusy(false);
      }
    }
  }

  // 复制分享弹窗中的完整链接。
  async function copyShare() {
    try {
      await copyText(el('sharePath').value);
      showToast('分享链接已复制', 'success');
    } catch (error) {
      showToast(describeError(error), 'error');
    }
  }

  // 删除指定资源并在成功后刷新列表。
  async function deleteResource(kind, item) {
    try {
      await request('/' + kind + '/' + encodeURIComponent(item.id), { method: 'DELETE', body: '' });
      showToast('已删除「' + (item.name || '未命名资源') + '」', 'success');
      await loadList(kind);
    } catch (error) {
      if (error && error.status === 404) {
        showToast('资源已不存在，列表已刷新', 'error');
        await loadList(kind, { silent: true });
        return;
      }
      handleError(error, null);
    }
  }

  // 打开删除确认弹窗，记录待执行操作。
  function confirmDelete(item) {
    var kind = state.kind;
    el('confirmTitle').textContent = '删除' + kindLabel(kind);
    el('confirmText').textContent = '确定要删除「' + (item.name || '未命名资源') + '」吗？删除后无法恢复，相关分享链接也会失效。';
    el('confirmOkBtn').textContent = '确认删除';
    state.confirm = function () {
      return deleteResource(kind, item);
    };
    el('confirmDialog').showModal();
  }

  // 确认并执行待处理操作。
  async function acceptConfirm() {
    var action = state.confirm;
    state.confirm = null;
    el('confirmDialog').close();
    if (!action) {
      return;
    }
    el('confirmOkBtn').disabled = true;
    try {
      await action();
    } finally {
      el('confirmOkBtn').disabled = false;
    }
  }

  // 取消当前确认操作。
  function cancelConfirm() {
    state.confirm = null;
    el('confirmDialog').close();
  }

  // 绑定弹窗关闭按钮、遮罩点击与关闭后的状态清理。
  function bindDialogEvents() {
    var closeButtons = document.querySelectorAll('[data-close]');
    for (var i = 0; i < closeButtons.length; i += 1) {
      var button = closeButtons[i];
      button.addEventListener('click', function (event) {
        var dialog = el(event.currentTarget.getAttribute('data-close'));
        if (dialog && dialog.open) {
          dialog.close();
        }
      });
    }
    var dialogs = document.querySelectorAll('dialog');
    for (var j = 0; j < dialogs.length; j += 1) {
      dialogs[j].addEventListener('click', function (event) {
        if (event.target === event.currentTarget && event.currentTarget.id !== 'editorDialog') {
          event.currentTarget.close();
        }
      });
    }
    el('editorDialog').addEventListener('close', function () {
      state.editing = null;
    });
    el('previewDialog').addEventListener('close', function () {
      state.preview = null;
      state.previewSeq += 1;
    });
    el('shareDialog').addEventListener('close', function () {
      state.share = null;
    });
    el('confirmDialog').addEventListener('close', function () {
      state.confirm = null;
    });
  }

  // 绑定所有页面交互事件。
  function bindEvents() {
    el('authForm').addEventListener('submit', submitAuth);
    el('toggleKeyBtn').addEventListener('click', toggleKeyVisibility);
    el('lockBtn').addEventListener('click', function () {
      lockSession('');
      showToast('已锁定并清除内存中的管理密钥', 'success');
    });
    var tabs = document.querySelectorAll('.kind-tab');
    for (var i = 0; i < tabs.length; i += 1) {
      tabs[i].addEventListener('click', function (event) {
        switchKind(event.currentTarget.getAttribute('data-kind'));
      });
    }
    el('refreshBtn').addEventListener('click', function () {
      loadList(state.kind, { silent: false });
    });
    el('newBtn').addEventListener('click', function () { openEditor(null); });
    el('emptyNewBtn').addEventListener('click', function () { openEditor(null); });
    el('searchInput').addEventListener('input', function (event) {
      state.filter = event.currentTarget.value;
      renderList();
    });
    el('editorForm').addEventListener('submit', submitEditor);
    el('specSource').addEventListener('change', syncEditorFields);
    el('scriptSampleBtn').addEventListener('click', insertScriptSample);
    el('templateSampleBtn').addEventListener('click', insertTemplateSample);
    el('previewTarget').addEventListener('change', function () { loadPreview(false); });
    el('reloadPreviewBtn').addEventListener('click', function () { loadPreview(true); });
    el('copyPreviewBtn').addEventListener('click', copyPreview);
    el('regenerateShareBtn').addEventListener('click', generateShare);
    el('copyShareBtn').addEventListener('click', copyShare);
    el('revokeShareBtn').addEventListener('click', revokeShare);
    el('confirmOkBtn').addEventListener('click', acceptConfirm);
    el('confirmCancelBtn').addEventListener('click', cancelConfirm);
    bindDialogEvents();
  }

  // 初始化工作台事件与默认视图。
  function init() {
    syncKindUI();
    renderCounts();
    bindEvents();
    el('apiKeyInput').focus();
  }

  init();
})();
