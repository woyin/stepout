(function () {
  'use strict';

  var API_BASE = '/api/v1';
  var TARGETS = ['clash', 'mihomo', 'surge', 'loon', 'egern', 'shadowrocket', 'uri'];
  var TARGET_LABELS = {
    clash: 'Clash',
    mihomo: 'Mihomo',
    surge: 'Surge',
    loon: 'Loon',
    egern: 'Egern',
    shadowrocket: 'Shadowrocket',
    uri: 'URI 列表',
    text: '原始文本'
  };
  var SCRIPT_SAMPLE = 'function operator(proxies) {\n  return proxies;\n}';
  var TEMPLATE_SAMPLE = 'rules:\n  - MATCH,DIRECT';
  var VIEW_META = {
    subscriptions: { title: '订阅管理', subtitle: '管理本地与远程订阅、节点处理、定时刷新、脚本、模板、流量与多目标导出。' },
    collections: { title: '组合订阅', subtitle: '将多个订阅按顺序组合，统一处理节点、脚本与多目标导出。' },
    files: { title: '文件管理', subtitle: '管理本地文本与远程文件，支持预览、导出与基础分享。' },
    convert: { title: '规则与重写转换', subtitle: '在线将 Quantumult X、Surge、Loon、Stash 规则集或重写模块转换为目标客户端格式。' },
    tokens: { title: '分享与令牌', subtitle: '签发 sub / col / file 限次或限时令牌，查看授权列表并撤销令牌。' },
    system: { title: '我的与系统', subtitle: '查看运行状态、备份与恢复、Gist 同步，以及管理兼容后端地址和 Sub-Store 独立空间密钥。' }
  };
  var VIEW_SECTIONS = {
    subscriptions: 'viewSubscriptions',
    collections: 'viewCollections',
    files: 'viewFiles',
    convert: 'viewConvert',
    tokens: 'viewTokens',
    system: 'viewSystem'
  };

  var state = {
    key: '',
    space: 'main',
    spaces: { available: false, key: '', raw: null, mainPath: '', subPath: '', error: '' },
    view: 'subscriptions',
    items: { subscriptions: [], collections: [], files: [], tokens: [] },
    loading: { subscriptions: false, collections: false, files: false, tokens: false },
    seq: { subscriptions: 0, collections: 0, files: 0, tokens: 0 },
    filters: { subscriptions: '', files: '' },
    editing: null,
    collectionEditing: null,
    preview: null,
    previewSeq: 0,
    share: null,
    flowSeq: 0,
    confirm: null,
    issuedToken: '',
    convertResult: '',
    toastTimer: 0
  };

  function ApiError(status, message) {
    this.name = 'ApiError';
    this.status = status;
    this.message = message;
  }
  ApiError.prototype = Object.create(Error.prototype);
  ApiError.prototype.constructor = ApiError;

  function el(id) {
    return document.getElementById(id);
  }

  function make(tag, className, text) {
    var node = document.createElement(tag);
    if (className) {
      node.className = className;
    }
    if (text !== undefined && text !== null) {
      node.textContent = String(text);
    }
    return node;
  }

  function clearNode(node) {
    if (!node) {
      return;
    }
    while (node.firstChild) {
      node.removeChild(node.firstChild);
    }
  }

  function button(label, className, handler) {
    var node = document.createElement('button');
    node.type = 'button';
    node.className = 'btn ' + className;
    node.textContent = label;
    node.addEventListener('click', handler);
    return node;
  }

  function showDialog(id) {
    var dialog = el(id);
    if (dialog && !dialog.open) {
      dialog.showModal();
    }
  }

  function closeDialog(id) {
    var dialog = el(id);
    if (dialog && dialog.open) {
      dialog.close();
    }
  }

  function closeAllDialogs() {
    var dialogs = document.querySelectorAll('dialog[open]');
    for (var i = 0; i < dialogs.length; i += 1) {
      dialogs[i].close();
    }
  }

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
        if (data && data.error && typeof data.error.message === 'string') {
          return data.error.message;
        }
        if (data && typeof data.message === 'string') {
          return data.message;
        }
      } catch (ignored) {
        return raw.slice(0, 160);
      }
      return raw.slice(0, 160);
    } catch (ignored) {
      return '';
    }
  }

  function mapStatus(status, detail) {
    switch (status) {
      case 400:
        return detail ? '请求内容无效：' + detail : '请求内容无效';
      case 401:
        return '管理密钥无效或已失效，请重新输入';
      case 403:
        return detail ? '请求被拒绝：' + detail : '请求被拒绝';
      case 404:
        return '资源或接口不存在';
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
      case 502:
        return detail ? '上游请求失败：' + detail : '上游请求失败';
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

  function unwrap(data) {
    if (data && typeof data === 'object' && data.status === 'success' && Object.prototype.hasOwnProperty.call(data, 'data')) {
      return data.data;
    }
    if (data && typeof data === 'object' && data.status === 'failed') {
      var message = '请求失败';
      if (data.error && typeof data.error.message === 'string') {
        message = data.error.message;
      }
      throw new ApiError(400, message);
    }
    return data;
  }

  async function requestURL(url, options) {
    var opts = options || {};
    var method = opts.method || 'GET';
    var headers = { Accept: 'application/json' };
    if (opts.headers) {
      Object.keys(opts.headers).forEach(function (name) {
        headers[name] = opts.headers[name];
      });
    }
    if (state.key) {
      headers.Authorization = 'Bearer ' + state.key;
    }
    if (state.space === 'substore' && !opts.skipSpace) {
      headers['X-Stepout-Space'] = 'substore';
    }
    var init = {
      method: method,
      headers: headers,
      cache: 'no-store',
      credentials: 'same-origin'
    };
    if (opts.rawBody !== undefined) {
      headers['Content-Type'] = opts.contentType || 'application/octet-stream';
      init.body = opts.rawBody;
    } else if (opts.body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = typeof opts.body === 'string' ? opts.body : JSON.stringify(opts.body);
    }
    var response;
    try {
      response = await fetch(url, init);
    } catch (networkError) {
      throw new ApiError(0, '无法连接服务，请检查网络后重试');
    }
    if (!response.ok) {
      var detail = await readErrorDetail(response);
      throw new ApiError(response.status, mapStatus(response.status, detail));
    }
    if (opts.blob) {
      return response.blob();
    }
    if (opts.text) {
      return { text: await response.text(), headers: response.headers };
    }
    if (response.status === 204) {
      return null;
    }
    var raw = await response.text();
    if (!raw) {
      return null;
    }
    try {
      return unwrap(JSON.parse(raw));
    } catch (parseError) {
      if (parseError instanceof ApiError) {
        throw parseError;
      }
      throw new ApiError(response.status, '服务端返回了无法解析的数据');
    }
  }

  function request(path, options) {
    return requestURL(API_BASE + path, options);
  }

  function describeError(error) {
    if (error && typeof error.message === 'string' && error.message) {
      return error.message;
    }
    return '操作失败，请稍后重试';
  }

  function handleError(error, target) {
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
    showToast(message, 'error');
  }

  function showToast(message, tone) {
    var toast = el('toast');
    if (!toast) {
      return;
    }
    toast.textContent = message;
    toast.className = 'toast' + (tone ? ' ' + tone : '');
    toast.hidden = false;
    window.clearTimeout(state.toastTimer);
    state.toastTimer = window.setTimeout(function () {
      toast.hidden = true;
    }, 3400);
  }

  function showBanner(message) {
    var banner = el('banner');
    banner.textContent = message;
    banner.hidden = false;
  }

  function hideBanner() {
    var banner = el('banner');
    banner.textContent = '';
    banner.hidden = true;
  }

  function showAuthError(message) {
    var target = el('authError');
    target.textContent = message;
    target.hidden = false;
  }

  function clearAuthError() {
    var target = el('authError');
    target.textContent = '';
    target.hidden = true;
  }

  async function copyText(text) {
    if (!text) {
      showToast('没有可复制的内容', 'error');
      return false;
    }
    if (navigator.clipboard && window.isSecureContext) {
      try {
        await navigator.clipboard.writeText(text);
        showToast('已复制', 'success');
        return true;
      } catch (ignored) {
        // 回退到选择复制
      }
    }
    var proxy = document.createElement('textarea');
    proxy.value = text;
    proxy.setAttribute('readonly', '');
    proxy.className = 'clipboard-proxy';
    document.body.appendChild(proxy);
    proxy.select();
    var ok = false;
    try {
      ok = document.execCommand('copy');
    } catch (ignored) {
      ok = false;
    }
    document.body.removeChild(proxy);
    if (ok) {
      showToast('已复制', 'success');
      return true;
    }
    showToast('复制失败，请手动选择文本复制', 'error');
    return false;
  }

  function formatTime(value) {
    if (!value) {
      return '未知时间';
    }
    var date = value instanceof Date ? value : new Date(value);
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

  function formatUnix(seconds) {
    if (!seconds) {
      return '永不过期';
    }
    var num = Number(seconds);
    if (!Number.isFinite(num) || num <= 0) {
      return '永不过期';
    }
    return formatTime(num * 1000);
  }

  function formatBytes(value) {
    var num = Number(value);
    if (!Number.isFinite(num) || num < 0) {
      return '—';
    }
    var units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
    var index = 0;
    while (num >= 1024 && index < units.length - 1) {
      num /= 1024;
      index += 1;
    }
    return (index === 0 ? num.toFixed(0) : num.toFixed(2)) + ' ' + units[index];
  }

  function normalizeList(data) {
    if (!Array.isArray(data)) {
      return [];
    }
    return data.filter(function (item) {
      return item && typeof item === 'object' && typeof item.id === 'string';
    });
  }

  function normalizeGroups(data) {
    if (!Array.isArray(data)) {
      return [];
    }
    return data.filter(function (item) {
      return item && typeof item === 'object' && typeof item.name === 'string';
    });
  }

  function normalizeTokens(data) {
    if (!Array.isArray(data)) {
      return [];
    }
    return data.filter(function (item) {
      return item && typeof item === 'object' && typeof item.name === 'string';
    });
  }

  function firstString() {
    for (var i = 0; i < arguments.length; i += 1) {
      if (typeof arguments[i] === 'string' && arguments[i]) {
        return arguments[i];
      }
    }
    return '';
  }

  function normalizeSpaces(data) {
    var raw = data && typeof data === 'object' ? data : {};
    var sub = raw.substore && typeof raw.substore === 'object' ? raw.substore : null;
    var info = sub || raw;
    var available = true;
    if (raw.available === false || raw.enabled === false || raw.substore === false) {
      available = false;
    }
    if (info && info.enabled === false) {
      available = false;
    }
    if (Array.isArray(raw.spaces)) {
      var found = false;
      for (var i = 0; i < raw.spaces.length; i += 1) {
        var item = raw.spaces[i];
        if (item === 'substore' || item === 'sub-store' || (item && item.id === 'substore') || (item && item.name === 'substore')) {
          found = true;
          if (item && typeof item === 'object') {
            if (item.enabled === false || item.available === false) {
              available = false;
            }
            if (!info || info === raw) {
              info = item;
            }
          }
        }
      }
      if (!found && raw.main !== true) {
        available = false;
      }
    }
    var main = raw.main && typeof raw.main === 'object' ? raw.main : {};
    var key = firstString(info && info.key, info && info.substoreKey, info && info.secret, raw.substoreKey, raw.key);
    var mainPath = firstString(main.backendUrlPath, raw.mainBackendUrlPath);
    var subPath = firstString(sub && sub.backendUrlPath, raw.substoreBackendUrlPath, info && info !== raw ? info.backendUrlPath : '');
    return { available: available, key: key, raw: raw, mainPath: mainPath, subPath: subPath, error: '' };
  }

  function buildBackendURL(path) {
    var rawPath = typeof path === 'string' ? path.trim() : '';
    if (!rawPath) {
      return '';
    }
    var cleaned = rawPath.replace(/\/+$/, '');
    if (cleaned.slice(-4) === '/api') {
      cleaned = cleaned.slice(0, -4);
    }
    cleaned = cleaned.replace(/\/+$/, '');
    if (!cleaned) {
      return location.origin + '/';
    }
    if (cleaned.charAt(0) !== '/') {
      cleaned = '/' + cleaned;
    }
    return location.origin + cleaned;
  }

  function updateSpaceUI() {
    var select = el('spaceSelect');
    if (!select) {
      return;
    }
    var option = select.querySelector('option[value="substore"]');
    if (option) {
      option.disabled = !state.spaces.available;
      option.textContent = state.spaces.available ? 'Sub-Store 独立空间' : 'Sub-Store 独立空间（不可用）';
    }
    if (state.space === 'substore' && !state.spaces.available) {
      state.space = 'main';
    }
    select.value = state.space;
    var status = el('spaceStatus');
    if (status) {
      status.textContent = state.space === 'substore' ? '当前：Sub-Store 独立空间' : '当前：主空间';
    }
    var info = el('spaceInfo');
    if (info) {
      if (state.spaces.available) {
        info.textContent = 'Sub-Store 独立空间已启用，可直接修改或一键轮换密钥。';
      } else if (state.spaces.error) {
        info.textContent = 'Sub-Store 独立空间不可用：' + state.spaces.error;
      } else {
        info.textContent = 'Sub-Store 独立空间不可用或未配置独立密钥。';
      }
    }
    var keyInput = el('substoreKeyInput');
    if (keyInput && document.activeElement !== keyInput) {
      keyInput.value = state.spaces.key || '';
    }
    var backendInput = el('backendUrlInput');
    if (backendInput) {
      var rawPath = state.space === 'substore' ? state.spaces.subPath : state.spaces.mainPath;
      backendInput.value = buildBackendURL(rawPath) || (location.origin + '/');
    }
  }

  async function loadSpaces() {
    try {
      var data = await request('/spaces', { skipSpace: true });
      state.spaces = normalizeSpaces(data);
    } catch (error) {
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      state.spaces = { available: false, key: '', raw: null, mainPath: '', subPath: '', error: describeError(error) };
    }
    updateSpaceUI();
  }

  function resetData() {
    state.items = { subscriptions: [], collections: [], files: [], tokens: [] };
    state.loading = { subscriptions: false, collections: false, files: false, tokens: false };
    state.seq = { subscriptions: 0, collections: 0, files: 0, tokens: 0 };
    state.filters = { subscriptions: '', files: '' };
    state.editing = null;
    state.collectionEditing = null;
    state.preview = null;
    state.previewSeq += 1;
    state.share = null;
    state.flowSeq += 1;
    state.issuedToken = '';
    state.convertResult = '';
    renderCounts();
    var ids = ['subList', 'colList', 'fileList', 'tokenList'];
    for (var i = 0; i < ids.length; i += 1) {
      clearNode(el(ids[i]));
    }
    var pre = el('convertOutput');
    if (pre) {
      pre.textContent = '';
    }
    var gistResult = el('gistResult');
    if (gistResult) {
      gistResult.textContent = '';
    }
  }

  async function logoutSession() {
    try {
      await request('/auth/logout', { method: 'POST', skipSpace: true });
    } catch (ignored) {
      // 退出时即使会话已失效也继续清理本地界面状态
    }
  }

  async function lockSession(message) {
    await logoutSession();
    state.key = '';
    state.space = 'main';
    state.spaces = { available: false, key: '', raw: null, mainPath: '', subPath: '', error: '' };
    resetData();
    closeAllDialogs();
    state.confirm = null;
    el('apiKeyInput').value = '';
    el('subSearchInput').value = '';
    el('fileSearchInput').value = '';
    el('authView').hidden = false;
    el('appView').hidden = true;
    hideBanner();
    updateSpaceUI();
    if (message) {
      showAuthError(message);
    } else {
      clearAuthError();
    }
    el('apiKeyInput').focus();
  }

  function renderCounts() {
    el('subscriptionsCount').textContent = String(state.items.subscriptions.length);
    el('collectionsCount').textContent = String(state.items.collections.length);
    el('filesCount').textContent = String(state.items.files.length);
    el('tokensCount').textContent = String(state.items.tokens.length);
  }

  function syncNavUI() {
    var tabs = document.querySelectorAll('.kind-tab');
    for (var i = 0; i < tabs.length; i += 1) {
      var active = tabs[i].getAttribute('data-view') === state.view;
      tabs[i].classList.toggle('active', active);
      tabs[i].setAttribute('aria-pressed', active ? 'true' : 'false');
    }
  }

  function switchView(view, force) {
    if (!VIEW_META[view]) {
      return;
    }
    if (!force && state.view === view && el(VIEW_SECTIONS[view]) && !el(VIEW_SECTIONS[view]).hidden) {
      return;
    }
    state.view = view;
    syncNavUI();
    hideBanner();
    Object.keys(VIEW_SECTIONS).forEach(function (key) {
      var section = el(VIEW_SECTIONS[key]);
      if (section) {
        section.hidden = key !== view;
      }
    });
    loadView(view);
  }

  function loadView(view) {
    switch (view) {
      case 'subscriptions':
        loadSubscriptions(false);
        break;
      case 'collections':
        loadCollections(false);
        break;
      case 'files':
        loadFiles(false);
        break;
      case 'tokens':
        loadTokens(false);
        break;
      case 'system':
        loadSystem();
        break;
      default:
        break;
    }
  }

  function setListState(stateId, message, visible) {
    var box = el(stateId);
    box.textContent = message;
    box.hidden = !visible;
  }

  function sourceBadge(item) {
    var badge = make('span', 'badge ' + (item.source === 'remote' ? 'remote' : 'local'), item.source === 'remote' ? '远程' : '本地');
    return badge;
  }

  function metaRow(label, value, title) {
    var row = make('div');
    row.appendChild(make('dt', '', label));
    var dd = make('dd', '', value);
    if (title) {
      dd.title = title;
    }
    row.appendChild(dd);
    return row;
  }

  function filteredItems(kind, items) {
    var query = String(state.filters[kind] || '').trim().toLowerCase();
    if (!query) {
      return items;
    }
    return items.filter(function (item) {
      var name = String(item.name || '').toLowerCase();
      var id = String(item.id || '').toLowerCase();
      return name.indexOf(query) !== -1 || id.indexOf(query) !== -1;
    });
  }

  function renderSubscriptions() {
    var list = el('subList');
    var empty = el('subEmpty');
    clearNode(list);
    if (state.loading.subscriptions) {
      setListState('subListState', '正在加载订阅…', true);
      empty.hidden = true;
      return;
    }
    var items = state.items.subscriptions;
    if (items.length === 0) {
      setListState('subListState', '', false);
      empty.hidden = false;
      return;
    }
    var rows = filteredItems('subscriptions', items);
    if (rows.length === 0) {
      setListState('subListState', '没有匹配的订阅，请调整搜索关键词。', true);
      empty.hidden = true;
      return;
    }
    setListState('subListState', '', false);
    empty.hidden = true;
    rows.forEach(function (item) {
      list.appendChild(createSubscriptionCard(item));
    });
  }

  function createSubscriptionCard(item) {
    var card = make('article', 'resource-card');
    var head = make('div', 'card-head');
    var titleWrap = make('div');
    titleWrap.appendChild(make('h2', 'card-title', item.name || '未命名订阅'));
    var badges = make('div', 'card-badges');
    badges.appendChild(sourceBadge(item));
    if (item.shared) {
      badges.appendChild(make('span', 'badge shared', '已分享'));
    }
    if (item.spec && item.spec.refresh && item.spec.refresh.enabled) {
      badges.appendChild(make('span', 'badge', '定时刷新'));
    }
    titleWrap.appendChild(badges);
    head.appendChild(titleWrap);
    card.appendChild(head);

    var meta = make('dl', 'card-meta');
    meta.appendChild(metaRow('ID', item.id, item.id));
    meta.appendChild(metaRow('更新', formatTime(item.updatedAt)));
    if (item.spec && item.spec.source === 'remote' && Array.isArray(item.spec.urls)) {
      meta.appendChild(metaRow('链接', item.spec.urls.length + ' 个'));
    }
    card.appendChild(meta);

    var actions = make('div', 'card-actions');
    actions.appendChild(button('编辑', 'ghost', function () { openEditor('subscriptions', item); }));
    actions.appendChild(button('预览', 'primary', function () { openPreview({ kind: 'subscriptions', id: item.id, name: item.name || item.id }); }));
    actions.appendChild(button('流量', 'ghost', function () { openFlow(item); }));
    actions.appendChild(button('刷新', 'ghost', function () { refreshResource('subscriptions', item); }));
    actions.appendChild(button('分享', 'ghost', function () { openShare({ kind: 'subscriptions', id: item.id, name: item.name || item.id }); }));
    actions.appendChild(button('删除', 'danger', function () { confirmDeleteResource('subscriptions', item); }));
    card.appendChild(actions);
    return card;
  }

  function renderFiles() {
    var list = el('fileList');
    var empty = el('fileEmpty');
    clearNode(list);
    if (state.loading.files) {
      setListState('fileListState', '正在加载文件…', true);
      empty.hidden = true;
      return;
    }
    var items = state.items.files;
    if (items.length === 0) {
      setListState('fileListState', '', false);
      empty.hidden = false;
      return;
    }
    var rows = filteredItems('files', items);
    if (rows.length === 0) {
      setListState('fileListState', '没有匹配的文件，请调整搜索关键词。', true);
      empty.hidden = true;
      return;
    }
    setListState('fileListState', '', false);
    empty.hidden = true;
    rows.forEach(function (item) {
      list.appendChild(createFileCard(item));
    });
  }

  function createFileCard(item) {
    var card = make('article', 'resource-card');
    var head = make('div', 'card-head');
    var titleWrap = make('div');
    titleWrap.appendChild(make('h2', 'card-title', item.name || '未命名文件'));
    var badges = make('div', 'card-badges');
    badges.appendChild(sourceBadge(item));
    if (item.shared) {
      badges.appendChild(make('span', 'badge shared', '已分享'));
    }
    titleWrap.appendChild(badges);
    head.appendChild(titleWrap);
    card.appendChild(head);

    var meta = make('dl', 'card-meta');
    meta.appendChild(metaRow('ID', item.id, item.id));
    meta.appendChild(metaRow('更新', formatTime(item.updatedAt)));
    card.appendChild(meta);

    var actions = make('div', 'card-actions');
    actions.appendChild(button('编辑', 'ghost', function () { openEditor('files', item); }));
    actions.appendChild(button('预览', 'primary', function () { openPreview({ kind: 'files', id: item.id, name: item.name || item.id }); }));
    actions.appendChild(button('分享', 'ghost', function () { openShare({ kind: 'files', id: item.id, name: item.name || item.id }); }));
    actions.appendChild(button('删除', 'danger', function () { confirmDeleteResource('files', item); }));
    card.appendChild(actions);
    return card;
  }

  async function loadSubscriptions(silent) {
    state.seq.subscriptions += 1;
    var seq = state.seq.subscriptions;
    state.loading.subscriptions = true;
    if (state.view === 'subscriptions') {
      renderSubscriptions();
    }
    try {
      var data = await request('/subscriptions');
      if (seq !== state.seq.subscriptions) {
        return;
      }
      state.items.subscriptions = normalizeList(data);
      state.loading.subscriptions = false;
      renderCounts();
      if (state.view === 'subscriptions') {
        hideBanner();
        renderSubscriptions();
      }
    } catch (error) {
      if (seq !== state.seq.subscriptions) {
        return;
      }
      state.loading.subscriptions = false;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      if (state.view === 'subscriptions') {
        showBanner(describeError(error));
        setListState('subListState', '', false);
        el('subEmpty').hidden = true;
        clearNode(el('subList'));
      } else if (!silent) {
        showToast(describeError(error), 'error');
      }
    }
  }

  async function loadFiles(silent) {
    state.seq.files += 1;
    var seq = state.seq.files;
    state.loading.files = true;
    if (state.view === 'files') {
      renderFiles();
    }
    try {
      var data = await request('/files');
      if (seq !== state.seq.files) {
        return;
      }
      state.items.files = normalizeList(data);
      state.loading.files = false;
      renderCounts();
      if (state.view === 'files') {
        hideBanner();
        renderFiles();
      }
    } catch (error) {
      if (seq !== state.seq.files) {
        return;
      }
      state.loading.files = false;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      if (state.view === 'files') {
        showBanner(describeError(error));
        setListState('fileListState', '', false);
        el('fileEmpty').hidden = true;
        clearNode(el('fileList'));
      } else if (!silent) {
        showToast(describeError(error), 'error');
      }
    }
  }

  async function loadCollections(silent) {
    state.seq.collections += 1;
    var seq = state.seq.collections;
    state.loading.collections = true;
    if (state.view === 'collections') {
      renderCollections();
    }
    try {
      var data = await request('/collections');
      if (seq !== state.seq.collections) {
        return;
      }
      state.items.collections = normalizeGroups(data);
      state.loading.collections = false;
      renderCounts();
      if (state.view === 'collections') {
        hideBanner();
        renderCollections();
      }
    } catch (error) {
      if (seq !== state.seq.collections) {
        return;
      }
      state.loading.collections = false;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      if (state.view === 'collections') {
        showBanner(describeError(error));
        setListState('colListState', '', false);
        el('colEmpty').hidden = true;
        clearNode(el('colList'));
      } else if (!silent) {
        showToast(describeError(error), 'error');
      }
    }
  }

  function renderCollections() {
    var list = el('colList');
    var empty = el('colEmpty');
    clearNode(list);
    if (state.loading.collections) {
      setListState('colListState', '正在加载组合订阅…', true);
      empty.hidden = true;
      return;
    }
    var items = state.items.collections;
    if (items.length === 0) {
      setListState('colListState', '', false);
      empty.hidden = false;
      return;
    }
    setListState('colListState', '', false);
    empty.hidden = true;
    items.forEach(function (item) {
      list.appendChild(createCollectionCard(item));
    });
  }

  function createCollectionCard(item) {
    var card = make('article', 'resource-card');
    var head = make('div', 'card-head');
    var titleWrap = make('div');
    titleWrap.appendChild(make('h2', 'card-title', item.name || '未命名组合'));
    var badges = make('div', 'card-badges');
    var subs = Array.isArray(item.subscriptions) ? item.subscriptions : [];
    badges.appendChild(make('span', 'badge local', subs.length + ' 个订阅'));
    var processing = item.processing && typeof item.processing === 'object' ? item.processing : {};
    if (processing.include) {
      badges.appendChild(make('span', 'badge', 'include'));
    }
    if (processing.exclude) {
      badges.appendChild(make('span', 'badge', 'exclude'));
    }
    if (Array.isArray(processing.rename) && processing.rename.length) {
      badges.appendChild(make('span', 'badge', 'rename'));
    }
    if (processing.deduplicate) {
      badges.appendChild(make('span', 'badge', 'deduplicate'));
    }
    if (processing.sort) {
      badges.appendChild(make('span', 'badge', 'sort'));
    }
    if (item.script) {
      badges.appendChild(make('span', 'badge shared', '脚本'));
    }
    titleWrap.appendChild(badges);
    head.appendChild(titleWrap);
    card.appendChild(head);

    var meta = make('dl', 'card-meta');
    meta.appendChild(metaRow('名称', item.name, item.name));
    meta.appendChild(metaRow('来源订阅', subs.length ? subs.join('、') : '未选择'));
    card.appendChild(meta);

    var actions = make('div', 'card-actions');
    actions.appendChild(button('编辑', 'ghost', function () { openCollectionEditor(item); }));
    actions.appendChild(button('多目标预览', 'primary', function () { openPreview({ kind: 'collection', name: item.name, title: item.name }); }));
    actions.appendChild(button('删除', 'danger', function () { confirmDeleteCollection(item); }));
    card.appendChild(actions);
    return card;
  }

  async function loadTokens(silent) {
    state.seq.tokens += 1;
    var seq = state.seq.tokens;
    state.loading.tokens = true;
    if (state.view === 'tokens') {
      renderTokens();
    }
    try {
      var data = await request('/tokens');
      if (seq !== state.seq.tokens) {
        return;
      }
      state.items.tokens = normalizeTokens(data);
      state.loading.tokens = false;
      renderCounts();
      if (state.view === 'tokens') {
        hideBanner();
        renderTokens();
      }
    } catch (error) {
      if (seq !== state.seq.tokens) {
        return;
      }
      state.loading.tokens = false;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      if (state.view === 'tokens') {
        setListState('tokenListState', '加载令牌失败：' + describeError(error), true);
        clearNode(el('tokenList'));
      } else if (!silent) {
        showToast(describeError(error), 'error');
      }
    }
  }

  function tokenKindLabel(kind) {
    if (kind === 'sub') {
      return '单条订阅';
    }
    if (kind === 'col') {
      return '组合订阅';
    }
    if (kind === 'file') {
      return '文件';
    }
    return kind || '未知';
  }

  function renderTokens() {
    var list = el('tokenList');
    clearNode(list);
    if (state.loading.tokens) {
      setListState('tokenListState', '正在加载令牌…', true);
      return;
    }
    var items = state.items.tokens;
    if (items.length === 0) {
      setListState('tokenListState', '暂无已签发令牌。', true);
      return;
    }
    setListState('tokenListState', '', false);
    items.forEach(function (item) {
      var card = make('article', 'resource-card');
      var head = make('div', 'card-head');
      var titleWrap = make('div');
      titleWrap.appendChild(make('h2', 'card-title', item.name || '未命名授权'));
      var badges = make('div', 'card-badges');
      badges.appendChild(make('span', 'badge local', item.kind || 'token'));
      titleWrap.appendChild(badges);
      head.appendChild(titleWrap);
      card.appendChild(head);

      var meta = make('dl', 'card-meta');
      meta.appendChild(metaRow('类型', tokenKindLabel(item.kind)));
      var countText = Number(item.count) > 0 ? String(item.used || 0) + ' / ' + String(item.count) + ' 次' : '不限次数';
      meta.appendChild(metaRow('已用/上限', countText));
      meta.appendChild(metaRow('到期', formatUnix(item.expires)));
      card.appendChild(meta);

      var actions = make('div', 'card-actions');
      actions.appendChild(button('撤销', 'danger', function () { revokeToken(item.token || '', true); }));
      card.appendChild(actions);
      list.appendChild(card);
    });
  }

  function syncTokenFields() {
    var mode = el('tokenMode').value;
    el('tokenDurationField').hidden = mode !== 'duration';
    el('tokenCountField').hidden = mode !== 'count';
    el('tokenDatetimeField').hidden = mode !== 'datetime';
  }

  async function submitToken(event) {
    event.preventDefault();
    var err = el('tokenError');
    err.hidden = true;
    var type = el('tokenType').value;
    var name = el('tokenName').value.trim();
    if (!name) {
      err.textContent = '请填写资源名称';
      err.hidden = false;
      return;
    }
    var mode = el('tokenMode').value;
    var options = { mode: mode };
    var payload = { type: type, name: name, options: options };
    var custom = el('tokenCustom').value.trim();
    if (custom) {
      payload.token = custom;
      options.token = custom;
    }
    if (mode === 'duration') {
      var value = Number(el('tokenDurationValue').value);
      if (!Number.isFinite(value) || value <= 0) {
        err.textContent = '有效时长必须大于 0';
        err.hidden = false;
        return;
      }
      options.expiresUnit = el('tokenDurationUnit').value;
      options.expiresValue = value;
    } else if (mode === 'count') {
      var count = Number(el('tokenCount').value);
      if (!Number.isInteger(count) || count <= 0) {
        err.textContent = '最多访问次数必须为正整数';
        err.hidden = false;
        return;
      }
      payload.count = count;
      options.count = count;
    } else if (mode === 'datetime') {
      var raw = el('tokenDatetime').value;
      var ms = raw ? new Date(raw).getTime() : NaN;
      if (!Number.isFinite(ms) || ms <= Date.now()) {
        err.textContent = '请选择未来的到期时间';
        err.hidden = false;
        return;
      }
      payload.exp = ms;
      options.exp = ms;
    }
    var submit = el('tokenSubmitBtn');
    submit.disabled = true;
    try {
      var data = await request('/token', { method: 'POST', body: payload });
      var token = data && typeof data.token === 'string' ? data.token : '';
      state.issuedToken = token;
      if (token) {
        el('tokenResultValue').value = token;
        el('tokenResultWrap').hidden = false;
      }
      showToast('令牌已签发', 'success');
      el('tokenCustom').value = '';
      loadTokens(true);
    } catch (error) {
      handleError(error, err);
    } finally {
      submit.disabled = false;
    }
  }

  async function revokeToken(token, fromCard) {
    if (!token) {
      if (fromCard) {
        showToast('列表中不保存令牌明文，请在“撤销令牌”输入框粘贴明文', 'error');
        el('revokeTokenInput').focus();
        return;
      }
      showToast('请输入要撤销的令牌明文', 'error');
      return;
    }
    var ok = await askConfirm('确定撤销该令牌？撤销后所有使用该令牌的链接将立即失效。', '确认撤销');
    if (!ok) {
      return;
    }
    try {
      await request('/token/' + encodeURIComponent(token), { method: 'DELETE' });
      showToast('令牌已撤销', 'success');
      if (state.issuedToken === token) {
        state.issuedToken = '';
        el('tokenResultWrap').hidden = true;
        el('tokenResultValue').value = '';
      }
      el('revokeTokenInput').value = '';
      loadTokens(true);
    } catch (error) {
      handleError(error);
    }
  }

  function previewURL(context, target, force) {
    var query = '?target=' + encodeURIComponent(target);
    if (force) {
      query += '&refresh=true';
    }
    if (context.kind === 'subscriptions') {
      return '/subscriptions/' + encodeURIComponent(context.id) + '/export' + query;
    }
    if (context.kind === 'files') {
      return '/files/' + encodeURIComponent(context.id) + '/export?target=text' + (force ? '&refresh=true' : '');
    }
    return '/download/collection/' + encodeURIComponent(context.name) + query;
  }

  function openPreview(context, target) {
    state.preview = {
      context: context,
      target: target || (context.kind === 'files' ? 'text' : 'clash')
    };
    el('previewTitle').textContent = context.kind === 'collection' ? '组合订阅多目标预览' : '多目标导出预览';
    el('previewSubtitle').textContent = context.name || '';
    el('previewTargetWrap').hidden = context.kind === 'files';
    el('previewTarget').value = state.preview.target;
    el('previewError').hidden = true;
    el('previewError').textContent = '';
    el('previewText').textContent = '';
    showDialog('previewDialog');
    loadPreview(false);
  }

  async function loadPreview(force) {
    if (!state.preview) {
      return;
    }
    var context = state.preview.context;
    var target = state.preview.target;
    state.previewSeq += 1;
    var seq = state.previewSeq;
    var loading = el('previewLoading');
    var errorBox = el('previewError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    loading.hidden = false;
    el('previewText').textContent = '';
    try {
      var result = await request(previewURL(context, target, force), { text: true });
      if (seq !== state.previewSeq) {
        return;
      }
      loading.hidden = true;
      el('previewText').textContent = result.text || '';
      var cache = result.headers.get('X-ScriptHub-Cache') || 'OK';
      var stale = result.headers.get('X-ScriptHub-Stale') === 'true';
      el('previewSubtitle').textContent = (stale ? '刷新失败，正在使用过期结果' : '导出完成') + ' · ' + cache;
    } catch (error) {
      if (seq !== state.previewSeq) {
        return;
      }
      loading.hidden = true;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      errorBox.textContent = describeError(error);
      errorBox.hidden = false;
    }
  }

  function openShare(context) {
    state.share = { context: context, path: '' };
    el('shareTitle').textContent = '分享链接';
    el('shareSubtitle').textContent = context.name || '';
    el('shareError').hidden = true;
    el('shareError').textContent = '';
    el('shareResult').hidden = true;
    el('sharePath').value = '';
    el('sharePending').hidden = true;
    showDialog('shareDialog');
    generateShare();
  }

  async function generateShare() {
    if (!state.share) {
      return;
    }
    var context = state.share.context;
    var errorBox = el('shareError');
    errorBox.hidden = true;
    el('sharePending').hidden = false;
    el('shareResult').hidden = true;
    try {
      var data = await request('/' + context.kind + '/' + encodeURIComponent(context.id) + '/share', { method: 'POST', body: {} });
      if (!state.share || state.share.context !== context) {
        return;
      }
      el('sharePending').hidden = true;
      state.share.path = data && typeof data.path === 'string' ? data.path : '';
      el('sharePath').value = state.share.path ? location.origin + state.share.path : '';
      el('shareResult').hidden = false;
      showToast('分享链接已生成', 'success');
      loadView(state.view);
    } catch (error) {
      el('sharePending').hidden = true;
      handleError(error, errorBox);
    }
  }

  async function revokeShare() {
    if (!state.share) {
      return;
    }
    var context = state.share.context;
    var ok = await askConfirm('确定撤销该资源的分享？已分发的链接将立即失效。', '确认撤销');
    if (!ok) {
      return;
    }
    var errorBox = el('shareError');
    errorBox.hidden = true;
    try {
      await request('/' + context.kind + '/' + encodeURIComponent(context.id) + '/share', { method: 'DELETE' });
      if (state.share && state.share.context === context) {
        state.share.path = '';
      }
      el('sharePath').value = '';
      el('shareResult').hidden = true;
      showToast('分享已撤销', 'success');
      loadView(state.view);
    } catch (error) {
      handleError(error, errorBox);
    }
  }

  function openFlow(item) {
    state.flowSeq += 1;
    var seq = state.flowSeq;
    var name = item.name || item.id;
    el('flowTitle').textContent = '流量查询';
    el('flowSubtitle').textContent = name;
    el('flowError').hidden = true;
    el('flowError').textContent = '';
    clearNode(el('flowBody'));
    el('flowPending').hidden = false;
    showDialog('flowDialog');
    request('/sub/flow/' + encodeURIComponent(name)).then(function (data) {
      if (seq !== state.flowSeq) {
        return;
      }
      el('flowPending').hidden = true;
      var fields = data && typeof data === 'object' ? data : {};
      var rows = [
        ['上传', formatBytes(fields.upload)],
        ['下载', formatBytes(fields.download)],
        ['已用', formatBytes(Number(fields.upload || 0) + Number(fields.download || 0))],
        ['总量', formatBytes(fields.total)],
        ['剩余', fields.total ? formatBytes(Math.max(0, Number(fields.total) - Number(fields.upload || 0) - Number(fields.download || 0))) : '—'],
        ['到期', fields.expire ? formatTime(Number(fields.expire) * 1000) : '未知或永不过期']
      ];
      rows.forEach(function (pair) {
        var row = make('div');
        row.appendChild(make('dt', '', pair[0]));
        row.appendChild(make('dd', '', pair[1]));
        el('flowBody').appendChild(row);
      });
    }).catch(function (error) {
      if (seq !== state.flowSeq) {
        return;
      }
      el('flowPending').hidden = true;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      el('flowError').textContent = '流量查询失败：' + describeError(error);
      el('flowError').hidden = false;
    });
  }

  function addRenameRow(containerId, value) {
    var container = el(containerId);
    if (!container) {
      return;
    }
    var row = make('div', 'rename-row');
    var pattern = make('input', 'input code');
    pattern.type = 'text';
    pattern.placeholder = '匹配表达式';
    pattern.setAttribute('aria-label', '匹配表达式');
    pattern.value = value && typeof value.pattern === 'string' ? value.pattern : '';
    var replacement = make('input', 'input code');
    replacement.type = 'text';
    replacement.placeholder = '替换为';
    replacement.setAttribute('aria-label', '替换为');
    replacement.value = value && typeof value.replacement === 'string' ? value.replacement : '';
    var remove = button('删除', 'danger', function () {
      row.remove();
    });
    row.appendChild(pattern);
    row.appendChild(replacement);
    row.appendChild(remove);
    container.appendChild(row);
  }

  function collectRenames(containerId) {
    var rows = el(containerId).querySelectorAll('.rename-row');
    var out = [];
    for (var i = 0; i < rows.length; i += 1) {
      var inputs = rows[i].querySelectorAll('input');
      var pattern = inputs[0] ? inputs[0].value : '';
      var replacement = inputs[1] ? inputs[1].value : '';
      if (pattern === '' && replacement === '') {
        continue;
      }
      out.push({ pattern: pattern, replacement: replacement });
    }
    return out;
  }

  function syncEditorFields() {
    var remote = el('specSource').value === 'remote';
    var kind = state.editing ? state.editing.kind : 'subscriptions';
    var isSubscription = kind === 'subscriptions';
    el('contentField').hidden = remote;
    el('urlsField').hidden = !remote;
    el('headersField').hidden = !remote;
    el('subscriptionFields').hidden = !isSubscription;
    el('fileNote').hidden = isSubscription;
    el('specUrls').placeholder = isSubscription ? '每行一个链接，最多 16 个' : '填写一个链接';
  }

  function fillEditor(kind, spec, item) {
    var isSubscription = kind === 'subscriptions';
    el('editorTitle').textContent = item ? '编辑' + (isSubscription ? '订阅' : '文件') : '新建' + (isSubscription ? '订阅' : '文件');
    el('editorSubtitle').textContent = item ? '资源 ID：' + item.id : '填写资源信息，保存后即可预览与分享。';
    var data = spec || {};
    el('specName').value = typeof data.name === 'string' ? data.name : '';
    el('specSource').value = data.source === 'remote' ? 'remote' : 'local';
    el('specContent').value = typeof data.content === 'string' ? data.content : '';
    el('specUrls').value = Array.isArray(data.urls) ? data.urls.join('\n') : '';
    var headers = data.headers && typeof data.headers === 'object' ? data.headers : {};
    el('specHeaders').value = Object.keys(headers).length ? JSON.stringify(headers, null, 2) : '';
    var processing = data.processing && typeof data.processing === 'object' ? data.processing : {};
    el('specInclude').value = typeof processing.include === 'string' ? processing.include : '';
    el('specExclude').value = typeof processing.exclude === 'string' ? processing.exclude : '';
    el('specDeduplicate').checked = !!processing.deduplicate;
    el('specSort').checked = !!processing.sort;
    clearNode(el('specRenameList'));
    if (Array.isArray(processing.rename)) {
      processing.rename.forEach(function (rename) {
        addRenameRow('specRenameList', rename);
      });
    }
    var refresh = data.refresh && typeof data.refresh === 'object' ? data.refresh : {};
    el('specRefreshEnabled').checked = !!refresh.enabled;
    var interval = Number(refresh.intervalSeconds);
    el('specRefreshInterval').value = Number.isFinite(interval) && interval > 0 ? String(interval) : '21600';
    var chosen = Array.isArray(refresh.targets) && refresh.targets.length ? refresh.targets : ['shadowrocket', 'loon', 'egern'];
    var checks = el('specRefreshTargets').querySelectorAll('input[type="checkbox"]');
    for (var i = 0; i < checks.length; i += 1) {
      checks[i].checked = chosen.indexOf(checks[i].value) !== -1;
    }
    el('specScript').value = isSubscription && typeof data.script === 'string' ? data.script : '';
    el('specTemplate').value = isSubscription && typeof data.template === 'string' ? data.template : '';
    el('editorError').hidden = true;
    el('editorError').textContent = '';
    syncEditorFields();
  }

  async function openEditor(kind, item) {
    var record = { id: null, kind: kind, spec: { name: '', source: 'local', processing: {}, refresh: {} } };
    if (item && item.id) {
      try {
        var data = await request('/' + kind + '/' + encodeURIComponent(item.id));
        if (data && typeof data === 'object') {
          record = data;
        }
      } catch (error) {
        handleError(error);
        return;
      }
    }
    state.editing = { kind: kind, id: item && item.id ? item.id : null, version: record.version || '', record: record };
    fillEditor(kind, record.spec || {}, item && item.id ? { id: item.id } : null);
    showDialog('editorDialog');
    el('specName').focus();
  }

  function buildResourceSpec(kind) {
    var source = el('specSource').value === 'remote' ? 'remote' : 'local';
    var name = el('specName').value.trim();
    if (!name) {
      throw new Error('请填写名称');
    }
    var spec = { name: name, source: source };
    if (source === 'local') {
      spec.content = el('specContent').value;
    } else {
      var urls = el('specUrls').value.split('\n').map(function (line) { return line.trim(); }).filter(Boolean);
      if (urls.length === 0) {
        throw new Error('请至少填写一个远程链接');
      }
      spec.urls = urls;
      var rawHeaders = el('specHeaders').value.trim();
      if (rawHeaders) {
        var parsed;
        try {
          parsed = JSON.parse(rawHeaders);
        } catch (ignored) {
          throw new Error('自定义 Headers 必须是合法 JSON 对象');
        }
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
          throw new Error('自定义 Headers 必须是 JSON 对象');
        }
        var headers = {};
        var keys = Object.keys(parsed);
        for (var i = 0; i < keys.length; i += 1) {
          if (typeof parsed[keys[i]] !== 'string') {
            throw new Error('Headers 的值必须是字符串');
          }
          headers[keys[i]] = parsed[keys[i]];
        }
        if (keys.length) {
          spec.headers = headers;
        }
      }
    }
    if (kind === 'subscriptions') {
      spec.processing = {
        include: el('specInclude').value,
        exclude: el('specExclude').value,
        deduplicate: el('specDeduplicate').checked,
        sort: el('specSort').checked,
        rename: collectRenames('specRenameList')
      };
      var targets = [];
      var checks = el('specRefreshTargets').querySelectorAll('input[type="checkbox"]');
      for (var j = 0; j < checks.length; j += 1) {
        if (checks[j].checked) {
          targets.push(checks[j].value);
        }
      }
      var interval = Number(el('specRefreshInterval').value);
      if (!Number.isInteger(interval) || interval < 60 || interval > 2592000) {
        throw new Error('刷新间隔需为 60–2592000 秒的整数');
      }
      var enabled = el('specRefreshEnabled').checked;
      if (enabled && targets.length === 0) {
        throw new Error('启用定时刷新时请至少选择一个刷新目标');
      }
      spec.refresh = {
        enabled: enabled,
        intervalSeconds: interval,
        targets: targets
      };
      spec.script = el('specScript').value;
      spec.template = el('specTemplate').value;
    }
    return spec;
  }

  async function saveEditor(event) {
    event.preventDefault();
    if (!state.editing) {
      return;
    }
    var err = el('editorError');
    err.hidden = true;
    err.textContent = '';
    var kind = state.editing.kind;
    var spec;
    try {
      spec = buildResourceSpec(kind);
    } catch (error) {
      err.textContent = describeError(error);
      err.hidden = false;
      return;
    }
    var save = el('saveBtn');
    save.disabled = true;
    try {
      if (state.editing.id) {
        var headers = {};
        if (state.editing.version) {
          headers['If-Match'] = state.editing.version;
        }
        await request('/' + kind + '/' + encodeURIComponent(state.editing.id), { method: 'PUT', body: spec, headers: headers });
      } else {
        await request('/' + kind, { method: 'POST', body: spec });
      }
      closeDialog('editorDialog');
      showToast('保存成功', 'success');
      state.editing = null;
      loadView(state.view);
    } catch (error) {
      handleError(error, err);
    } finally {
      save.disabled = false;
    }
  }

  async function refreshResource(kind, item) {
    try {
      await request('/' + kind + '/' + encodeURIComponent(item.id) + '/refresh', { method: 'POST', body: {} });
      showToast('刷新完成', 'success');
      loadView(state.view);
    } catch (error) {
      handleError(error);
    }
  }

  async function confirmDeleteResource(kind, item) {
    var ok = await askConfirm('确定删除“' + (item.name || item.id) + '”？其分享链接也将失效，无法恢复。', '确认删除');
    if (!ok) {
      return;
    }
    try {
      await request('/' + kind + '/' + encodeURIComponent(item.id), { method: 'DELETE', body: {} });
      showToast('已删除', 'success');
      loadView(state.view);
    } catch (error) {
      handleError(error);
    }
  }

  function renderCollectionSubscriptionOptions(selected) {
    var container = el('colSubscriptions');
    clearNode(container);
    var names = state.items.subscriptions.map(function (item) { return item.name; }).filter(Boolean);
    if (names.length === 0) {
      container.appendChild(make('p', 'muted', '当前工作空间暂无订阅，请先创建订阅。'));
      return;
    }
    var chosen = Array.isArray(selected) ? selected : [];
    names.forEach(function (name) {
      var label = make('label', 'check-label');
      var input = document.createElement('input');
      input.type = 'checkbox';
      input.value = name;
      input.checked = chosen.indexOf(name) !== -1;
      label.appendChild(input);
      label.appendChild(document.createTextNode(name));
      container.appendChild(label);
    });
  }

  async function openCollectionEditor(item) {
    if (!state.items.subscriptions.length) {
      try {
        var subs = await request('/subscriptions');
        state.items.subscriptions = normalizeList(subs);
        renderCounts();
      } catch (error) {
        handleError(error);
        return;
      }
    }
    var group = item || { name: '', subscriptions: [], processing: {}, script: '' };
    if (item && item.name) {
      try {
        var data = await request('/collection/' + encodeURIComponent(item.name));
        if (data && typeof data === 'object') {
          group = data;
        }
      } catch (error) {
        handleError(error);
        return;
      }
    }
    state.collectionEditing = { originalName: item && item.name ? item.name : null };
    el('collectionTitle').textContent = item ? '编辑组合订阅' : '新建组合订阅';
    el('collectionSubtitle').textContent = item ? '组合名称：' + item.name : '选择来源订阅并配置节点处理与脚本。';
    el('colName').value = group.name || '';
    renderCollectionSubscriptionOptions(group.subscriptions);
    var processing = group.processing && typeof group.processing === 'object' ? group.processing : {};
    el('colInclude').value = typeof processing.include === 'string' ? processing.include : '';
    el('colExclude').value = typeof processing.exclude === 'string' ? processing.exclude : '';
    el('colDeduplicate').checked = !!processing.deduplicate;
    el('colSort').checked = !!processing.sort;
    clearNode(el('colRenameList'));
    if (Array.isArray(processing.rename)) {
      processing.rename.forEach(function (rename) {
        addRenameRow('colRenameList', rename);
      });
    }
    el('colScript').value = typeof group.script === 'string' ? group.script : '';
    el('collectionError').hidden = true;
    el('collectionError').textContent = '';
    showDialog('collectionDialog');
    el('colName').focus();
  }

  function buildCollectionGroup() {
    var name = el('colName').value.trim();
    if (!name) {
      throw new Error('请填写组合名称');
    }
    var subscriptions = [];
    var checks = el('colSubscriptions').querySelectorAll('input[type="checkbox"]');
    for (var i = 0; i < checks.length; i += 1) {
      if (checks[i].checked) {
        subscriptions.push(checks[i].value);
      }
    }
    if (subscriptions.length === 0) {
      throw new Error('请至少选择一个来源订阅');
    }
    return {
      name: name,
      subscriptions: subscriptions,
      processing: {
        include: el('colInclude').value,
        exclude: el('colExclude').value,
        deduplicate: el('colDeduplicate').checked,
        sort: el('colSort').checked,
        rename: collectRenames('colRenameList')
      },
      script: el('colScript').value
    };
  }

  async function saveCollection(event) {
    event.preventDefault();
    var err = el('collectionError');
    err.hidden = true;
    err.textContent = '';
    var group;
    try {
      group = buildCollectionGroup();
    } catch (error) {
      err.textContent = describeError(error);
      err.hidden = false;
      return;
    }
    var save = el('collectionSaveBtn');
    save.disabled = true;
    try {
      var original = state.collectionEditing ? state.collectionEditing.originalName : null;
      if (original && original !== group.name) {
        await request('/collection/' + encodeURIComponent(original), { method: 'DELETE' });
        await request('/collections', { method: 'POST', body: group });
      } else if (original) {
        await request('/collection/' + encodeURIComponent(original), { method: 'PATCH', body: group });
      } else {
        await request('/collections', { method: 'POST', body: group });
      }
      closeDialog('collectionDialog');
      showToast('组合订阅已保存', 'success');
      state.collectionEditing = null;
      loadCollections(false);
    } catch (error) {
      handleError(error, err);
    } finally {
      save.disabled = false;
    }
  }

  async function confirmDeleteCollection(item) {
    var ok = await askConfirm('确定删除组合订阅“' + item.name + '”？', '确认删除');
    if (!ok) {
      return;
    }
    try {
      await request('/collection/' + encodeURIComponent(item.name), { method: 'DELETE' });
      showToast('组合订阅已删除', 'success');
      loadCollections(false);
    } catch (error) {
      handleError(error);
    }
  }

  async function saveAllCollections() {
    try {
      var current = state.items.collections;
      await request('/collections', { method: 'PUT', body: current });
      showToast('组合订阅已全量保存', 'success');
      loadCollections(true);
    } catch (error) {
      handleError(error);
    }
  }

  function buildCompatLink() {
    var type = el('convertType').value;
    var target = el('convertTarget').value;
    var urls = el('convertUrls').value.split('\n').map(function (line) { return line.trim(); }).filter(Boolean);
    var localtext = el('convertLocalText').value;
    var policy = el('convertPolicy').value.trim();
    var query = 'type=' + encodeURIComponent(type) + '&target=' + encodeURIComponent(target);
    if (policy) {
      query += '&policy=' + encodeURIComponent(policy);
    }
    var input;
    if (urls.length) {
      input = urls[0];
    } else {
      input = 'http' + '://' + 'local.text';
      query += '&localtext=' + encodeURIComponent(localtext);
    }
    return location.origin + '/file/_start_' + '/' + encodeURIComponent(input) + '/_end_/?' + query;
  }

  async function submitConvert(event) {
    event.preventDefault();
    var err = el('convertError');
    err.hidden = true;
    err.textContent = '';
    var type = el('convertType').value;
    var target = el('convertTarget').value;
    var urls = el('convertUrls').value.split('\n').map(function (line) { return line.trim(); }).filter(Boolean);
    var localtext = el('convertLocalText').value;
    if (urls.length === 0 && !localtext.trim()) {
      err.textContent = '请填写远程链接或本地文本';
      err.hidden = false;
      return;
    }
    var args = {};
    if (localtext) {
      args.localtext = localtext;
    }
    var policy = el('convertPolicy').value.trim();
    if (policy) {
      args.policy = policy;
    }
    var payload = { type: type, target: target, urls: urls, args: args };
    var submit = el('convertSubmitBtn');
    submit.disabled = true;
    el('convertStatus').textContent = '正在转换…';
    try {
      var result = await requestURL('/api/convert', { method: 'POST', body: payload, text: true });
      state.convertResult = result.text || '';
      el('convertOutput').textContent = state.convertResult;
      el('convertStatus').textContent = '转换完成 · ' + state.convertResult.length + ' 字符';
      showToast('转换完成', 'success');
    } catch (error) {
      el('convertStatus').textContent = '转换失败';
      handleError(error, err);
    } finally {
      submit.disabled = false;
    }
  }

  function metricRow(label, value) {
    var row = make('div', 'metric-row');
    row.appendChild(make('span', '', label));
    row.appendChild(make('strong', '', value));
    return row;
  }

  function renderMetrics(metrics) {
    var container = el('metricsList');
    clearNode(container);
    if (!metrics || typeof metrics !== 'object') {
      container.appendChild(make('p', 'muted', '暂无指标数据'));
      return;
    }
    var labels = {
      sourceHits: '源缓存命中',
      sourceCooldownHits: '上游失败冷却命中',
      sourceMisses: '上游请求',
      notModified: '上游未变化（304）',
      fetchErrors: '下载失败',
      outputHits: '导出缓存命中',
      outputMisses: '导出生成',
      staleResponses: '过期结果回退',
      exportErrors: '导出失败'
    };
    Object.keys(labels).forEach(function (key) {
      container.appendChild(metricRow(labels[key], String(Number(metrics[key]) || 0)));
    });
    if (metrics.stages && typeof metrics.stages === 'object') {
      Object.keys(metrics.stages).forEach(function (key) {
        var stage = metrics.stages[key] || {};
        var stageLabel = { fetch: '源文件读取', parse_process: '解析与处理', export: '导出' }[key] || key;
        container.appendChild(metricRow(stageLabel + ' 次数', String(Number(stage.count) || 0)));
        container.appendChild(metricRow(stageLabel + ' 累计秒', Number(stage.seconds || 0).toFixed(3)));
      });
    }
  }

  function renderBackupList(rows) {
    var container = el('backupList');
    clearNode(container);
    if (!Array.isArray(rows) || rows.length === 0) {
      container.appendChild(make('p', 'muted', '暂无备份快照'));
      return;
    }
    var sorted = rows.slice().sort(function (a, b) {
      return String(b.createdAt || '').localeCompare(String(a.createdAt || ''));
    });
    sorted.forEach(function (row) {
      if (!row || typeof row.name !== 'string') {
        return;
      }
      var item = make('div', 'backup-item');
      var meta = make('span', 'backup-meta', row.name + ' · ' + formatBytes(row.bytes) + ' · ' + formatTime(row.createdAt));
      item.appendChild(meta);
      item.appendChild(button('下载', 'ghost', function () { downloadBackup(row.name); }));
      container.appendChild(item);
    });
  }

  async function downloadBackup(name) {
    if (!name) {
      return;
    }
    try {
      var blob = await request('/backups/' + encodeURIComponent(name), { blob: true });
      var url = URL.createObjectURL(blob);
      var anchor = document.createElement('a');
      anchor.href = url;
      anchor.download = name;
      anchor.referrerPolicy = 'no-referrer';
      document.body.appendChild(anchor);
      anchor.click();
      document.body.removeChild(anchor);
      window.setTimeout(function () { URL.revokeObjectURL(url); }, 1500);
      showToast('备份已开始下载', 'success');
    } catch (error) {
      handleError(error);
    }
  }

  function safeRequest(path) {
    return request(path).then(function (data) {
      return { ok: true, data: data };
    }).catch(function (error) {
      return { ok: false, error: error };
    });
  }

  async function loadSystem() {
    var errorBox = el('systemError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    var results = await Promise.all([
      safeRequest('/status'),
      safeRequest('/metrics'),
      safeRequest('/backup-status'),
      safeRequest('/backups')
    ]);
    for (var i = 0; i < results.length; i += 1) {
      if (!results[i].ok && results[i].error && results[i].error.status === 401) {
        lockSession(describeError(results[i].error));
        return;
      }
    }
    var errors = [];
    if (results[0].ok) {
      el('systemStatus').textContent = JSON.stringify(results[0].data === null ? [] : results[0].data, null, 2);
    } else {
      el('systemStatus').textContent = '读取失败';
      errors.push('系统状态：' + describeError(results[0].error));
    }
    if (results[1].ok) {
      renderMetrics(results[1].data);
    } else {
      clearNode(el('metricsList'));
      el('metricsList').appendChild(make('p', 'muted', '读取失败'));
      errors.push('运行指标：' + describeError(results[1].error));
    }
    if (results[2].ok) {
      var status = results[2].data && typeof results[2].data === 'object' ? results[2].data : {};
      el('backupStatusText').textContent = '最近检查：' + formatTime(status.checkedAt) + '；最近快照：' + formatTime(status.lastSnapshotAt);
    } else {
      el('backupStatusText').textContent = '备份状态读取失败';
      errors.push('备份状态：' + describeError(results[2].error));
    }
    if (results[3].ok) {
      renderBackupList(results[3].data);
    } else {
      clearNode(el('backupList'));
      el('backupList').appendChild(make('p', 'muted', '备份列表读取失败'));
      errors.push('备份列表：' + describeError(results[3].error));
    }
    if (errors.length) {
      errorBox.textContent = errors.join('；');
      errorBox.hidden = false;
    }
    updateSpaceUI();
  }

  async function createBackup() {
    var btn = el('createBackupBtn');
    btn.disabled = true;
    try {
      var info = await request('/backups', { method: 'POST', body: {} });
      showToast('快照已创建' + (info && info.name ? '：' + info.name : ''), 'success');
      await loadSystem();
    } catch (error) {
      handleError(error, el('systemError'));
    } finally {
      btn.disabled = false;
    }
  }

  async function restoreBackup(file) {
    if (!file) {
      return;
    }
    if (file.size > 64 * 1024 * 1024) {
      showToast('备份文件超过 64 MiB', 'error');
      return;
    }
    var ok = await askConfirm('恢复将替换当前命名空间的全部订阅和文件，系统会先创建安全快照。是否继续？', '确认恢复');
    if (!ok) {
      el('restoreFile').value = '';
      return;
    }
    try {
      var data = await request('/restore', { method: 'POST', rawBody: file, contentType: 'application/gzip' });
      showToast('已恢复 ' + (data && data.restored !== undefined ? data.restored : 0) + ' 个资源', 'success');
      el('restoreFile').value = '';
      await loadSystem();
      loadView(state.view === 'system' ? 'system' : state.view);
    } catch (error) {
      handleError(error, el('systemError'));
    }
  }

  function gistPayload() {
    var payload = {};
    var token = el('gistToken').value.trim();
    var id = el('gistId').value.trim();
    var name = el('gistName').value.trim();
    if (token) {
      payload.token = token;
    }
    if (id) {
      payload.id = id;
    }
    if (name) {
      payload.name = name;
    }
    return payload;
  }

  async function gistAction(action) {
    var resultBox = el('gistResult');
    resultBox.textContent = '';
    var payload = gistPayload();
    if (action === 'publish') {
      payload.kind = el('gistKind').value;
      payload.resourceId = el('gistResourceId').value.trim();
      payload.target = el('gistTarget').value;
      if (!payload.resourceId) {
        showToast('请填写发布资源 ID', 'error');
        return;
      }
    }
    try {
      var data = await request('/gist/' + action, { method: 'POST', body: payload });
      resultBox.textContent = JSON.stringify(data, null, 2);
      showToast('Gist ' + (action === 'backup' ? '备份' : action === 'restore' ? '恢复' : '发布') + '完成', 'success');
      if (action === 'restore') {
        await loadSystem();
      }
    } catch (error) {
      resultBox.textContent = '操作失败：' + describeError(error);
      handleError(error, el('systemError'));
    }
  }

  function randomSpaceKey() {
    var chars = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-';
    var bytes = new Uint8Array(48);
    if (window.crypto && window.crypto.getRandomValues) {
      window.crypto.getRandomValues(bytes);
    } else {
      for (var i = 0; i < bytes.length; i += 1) {
        bytes[i] = Math.floor(Math.random() * 256);
      }
    }
    var out = '';
    for (var j = 0; j < bytes.length; j += 1) {
      out += chars.charAt(bytes[j] % chars.length);
    }
    return out;
  }

  function validSpaceKey(key) {
    return /^[A-Za-z0-9_-]{32,128}$/.test(key);
  }

  async function putSubstoreKey(key, successMessage) {
    var errorBox = el('systemError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    try {
      await request('/spaces/substore', { method: 'PUT', body: { key: key }, skipSpace: true });
      state.spaces.available = true;
      state.spaces.key = key;
      state.spaces.error = '';
      updateSpaceUI();
      el('substoreKeyInput').value = key;
      showToast(successMessage || 'Sub-Store 密钥已保存', 'success');
      await loadSpaces();
    } catch (error) {
      handleError(error, errorBox);
    }
  }

  async function saveSubstoreKey() {
    var key = el('substoreKeyInput').value.trim();
    if (!validSpaceKey(key)) {
      showToast('密钥需为 32–128 位字母、数字、下划线或连字符', 'error');
      return;
    }
    await putSubstoreKey(key, 'Sub-Store 密钥已保存');
  }

  async function rotateSubstoreKey() {
    var ok = await askConfirm('确定一键轮换 Sub-Store 独立命名空间密钥？旧密钥将立即失效。', '确认轮换');
    if (!ok) {
      return;
    }
    var key = randomSpaceKey();
    await putSubstoreKey(key, 'Sub-Store 密钥已轮换');
  }

  function askConfirm(message, okLabel) {
    if (state.confirm) {
      var previous = state.confirm;
      state.confirm = null;
      previous(false);
    }
    el('confirmText').textContent = message;
    el('confirmOkBtn').textContent = okLabel || '确认';
    showDialog('confirmDialog');
    return new Promise(function (resolve) {
      state.confirm = resolve;
    });
  }

  function finishConfirm(ok) {
    closeDialog('confirmDialog');
    var resolve = state.confirm;
    state.confirm = null;
    if (resolve) {
      resolve(ok);
    }
  }

  function showWorkbench() {
    el('authView').hidden = true;
    el('appView').hidden = false;
    clearAuthError();
    updateSpaceUI();
    renderCounts();
    switchView('subscriptions', true);
    el('main').focus();
  }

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
    var remember = !!(el('rememberLogin') && el('rememberLogin').checked);
    state.key = '';
    state.space = 'main';
    try {
      await request('/auth/login', {
        method: 'POST',
        body: { key: raw, remember: remember },
        skipSpace: true
      });
      el('apiKeyInput').value = '';
      await loadSpaces();
      showWorkbench();
    } catch (error) {
      if (error && error.status === 401) {
        showAuthError(describeError(error));
      } else {
        handleError(error, el('authError'));
      }
    } finally {
      submit.disabled = false;
      submit.textContent = '进入工作台';
    }
  }

  async function restoreSession() {
    try {
      var data = await request('/spaces', { skipSpace: true });
      state.key = '';
      state.space = 'main';
      state.spaces = normalizeSpaces(data);
      showWorkbench();
    } catch (ignored) {
      // 无有效会话时停留在登录页
    }
  }

  function toggleKeyVisibility() {
    var input = el('apiKeyInput');
    var btn = el('toggleKeyBtn');
    var showing = input.type === 'text';
    input.type = showing ? 'password' : 'text';
    btn.textContent = showing ? '显示' : '隐藏';
    btn.setAttribute('aria-label', showing ? '显示管理密钥' : '隐藏管理密钥');
  }

  async function switchSpace() {
    var select = el('spaceSelect');
    var next = select.value === 'substore' ? 'substore' : 'main';
    if (next === 'substore' && !state.spaces.available) {
      select.value = 'main';
      showToast('Sub-Store 独立空间不可用', 'error');
      return;
    }
    if (next === state.space) {
      return;
    }
    state.space = next;
    resetData();
    updateSpaceUI();
    switchView(state.view, true);
    showToast(next === 'substore' ? '已切换到 Sub-Store 独立空间' : '已切换到主空间', 'success');
  }

  function bindEvents() {
    el('authForm').addEventListener('submit', submitAuth);
    el('toggleKeyBtn').addEventListener('click', toggleKeyVisibility);
    el('lockBtn').addEventListener('click', function () { lockSession(''); });

    var tabs = document.querySelectorAll('.kind-tab');
    for (var i = 0; i < tabs.length; i += 1) {
      (function (tab) {
        tab.addEventListener('click', function () {
          switchView(tab.getAttribute('data-view'), false);
        });
      })(tabs[i]);
    }

    var closeButtons = document.querySelectorAll('[data-close]');
    for (var j = 0; j < closeButtons.length; j += 1) {
      (function (btn) {
        btn.addEventListener('click', function () {
          var id = btn.getAttribute('data-close');
          if (id === 'confirmDialog') {
            finishConfirm(false);
          } else {
            closeDialog(id);
          }
        });
      })(closeButtons[j]);
    }

    el('spaceSelect').addEventListener('change', switchSpace);

    el('subSearchInput').addEventListener('input', function (event) {
      state.filters.subscriptions = event.target.value;
      renderSubscriptions();
    });
    el('fileSearchInput').addEventListener('input', function (event) {
      state.filters.files = event.target.value;
      renderFiles();
    });
    el('subRefreshBtn').addEventListener('click', function () { loadSubscriptions(false); });
    el('subNewBtn').addEventListener('click', function () { openEditor('subscriptions', null); });
    el('subEmptyNewBtn').addEventListener('click', function () { openEditor('subscriptions', null); });
    el('fileRefreshBtn').addEventListener('click', function () { loadFiles(false); });
    el('fileNewBtn').addEventListener('click', function () { openEditor('files', null); });
    el('fileEmptyNewBtn').addEventListener('click', function () { openEditor('files', null); });
    el('colRefreshBtn').addEventListener('click', function () { loadCollections(false); });
    el('colNewBtn').addEventListener('click', function () { openCollectionEditor(null); });
    el('colEmptyNewBtn').addEventListener('click', function () { openCollectionEditor(null); });
    el('colSaveAllBtn').addEventListener('click', saveAllCollections);

    el('editorForm').addEventListener('submit', saveEditor);
    el('specSource').addEventListener('change', syncEditorFields);
    el('addRenameBtn').addEventListener('click', function () { addRenameRow('specRenameList', null); });
    el('scriptSampleBtn').addEventListener('click', function () { el('specScript').value = SCRIPT_SAMPLE; });
    el('templateSampleBtn').addEventListener('click', function () { el('specTemplate').value = TEMPLATE_SAMPLE; });

    el('collectionForm').addEventListener('submit', saveCollection);
    el('colAddRenameBtn').addEventListener('click', function () { addRenameRow('colRenameList', null); });

    el('previewTarget').addEventListener('change', function () {
      if (state.preview) {
        state.preview.target = el('previewTarget').value;
        loadPreview(false);
      }
    });
    el('reloadPreviewBtn').addEventListener('click', function () { loadPreview(true); });
    el('copyPreviewBtn').addEventListener('click', function () { copyText(el('previewText').textContent); });
    el('copyShareBtn').addEventListener('click', function () { copyText(el('sharePath').value); });
    el('regenerateShareBtn').addEventListener('click', generateShare);
    el('revokeShareBtn').addEventListener('click', revokeShare);

    el('tokenForm').addEventListener('submit', submitToken);
    el('tokenMode').addEventListener('change', syncTokenFields);
    el('tokenRefreshBtn').addEventListener('click', function () { loadTokens(false); });
    el('tokenCopyResultBtn').addEventListener('click', function () { copyText(el('tokenResultValue').value); });
    el('tokenRevokeResultBtn').addEventListener('click', function () { revokeToken(el('tokenResultValue').value, false); });
    el('revokeTokenBtn').addEventListener('click', function () { revokeToken(el('revokeTokenInput').value.trim(), false); });

    el('convertForm').addEventListener('submit', submitConvert);
    el('convertCopyBtn').addEventListener('click', function () { copyText(state.convertResult); });
    el('convertCompatBtn').addEventListener('click', function () { copyText(buildCompatLink()); });
    el('convertClearBtn').addEventListener('click', function () {
      el('convertUrls').value = '';
      el('convertLocalText').value = '';
      el('convertPolicy').value = '';
      el('convertOutput').textContent = '';
      el('convertStatus').textContent = '尚未转换';
      el('convertError').hidden = true;
      state.convertResult = '';
    });

    el('systemRefreshBtn').addEventListener('click', loadSystem);
    el('createBackupBtn').addEventListener('click', createBackup);
    el('downloadBackupBtn').addEventListener('click', function () {
      var rows = el('backupList').querySelectorAll('.backup-item');
      if (!rows.length) {
        showToast('暂无备份可下载', 'error');
        return;
      }
      var first = rows[0];
      var meta = first.querySelector('.backup-meta');
      var name = meta ? String(meta.textContent || '').split(' · ')[0] : '';
      downloadBackup(name);
    });
    el('chooseRestoreBtn').addEventListener('click', function () { el('restoreFile').click(); });
    el('restoreFile').addEventListener('change', function (event) {
      var file = event.target.files && event.target.files[0];
      restoreBackup(file);
    });
    el('gistBackupBtn').addEventListener('click', function () { gistAction('backup'); });
    el('gistRestoreBtn').addEventListener('click', function () { gistAction('restore'); });
    el('gistPublishBtn').addEventListener('click', function () { gistAction('publish'); });
    el('copyBackendUrlBtn').addEventListener('click', function () { copyText(el('backendUrlInput').value); });
    el('saveSubstoreKeyBtn').addEventListener('click', saveSubstoreKey);
    el('rotateSubstoreKeyBtn').addEventListener('click', rotateSubstoreKey);
    el('copySubstoreKeyBtn').addEventListener('click', function () { copyText(el('substoreKeyInput').value); });

    el('confirmOkBtn').addEventListener('click', function () { finishConfirm(true); });
    el('confirmCancelBtn').addEventListener('click', function () { finishConfirm(false); });
    el('confirmDialog').addEventListener('cancel', function (event) {
      event.preventDefault();
      finishConfirm(false);
    });
    el('confirmDialog').addEventListener('close', function () {
      if (state.confirm) {
        var resolve = state.confirm;
        state.confirm = null;
        resolve(false);
      }
    });
  }

  bindEvents();
  syncTokenFields();
  updateSpaceUI();
  restoreSession();
})();
