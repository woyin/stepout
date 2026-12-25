(function () {
  'use strict';

  var API_BASE = '/api/v1';
  var TARGETS = ['clash', 'mihomo', 'surge', 'loon', 'egern', 'shadowrocket', 'uri'];
  var TARGET_LABELS = {
    auto: '自动识别',
    clash: 'Clash',
    mihomo: 'Mihomo',
    stash: 'Stash',
    surge: 'Surge',
    loon: 'Loon',
    egern: 'Egern',
    shadowrocket: 'Shadowrocket',
    surfboard: 'Surfboard',
    surgemac: 'Surge Mac',
    quantumultx: 'Quantumult X',
    singbox: 'sing-box',
    v2ray: 'V2Ray',
    json: 'JSON',
    uri: 'URI 列表',
    base64: 'Base64 列表',
    text: '原始文本'
  };
  var EXPORT_TARGET_LABELS = {
    auto: '自动识别',
    uri: '通用 URI 明文',
    base64: '通用 Base64',
    clash: 'Clash',
    mihomo: 'Mihomo',
    stash: 'Stash',
    egern: 'Egern',
    surfboard: 'Surfboard',
    surge: 'Surge',
    surgemac: 'Surge Mac',
    loon: 'Loon',
    shadowrocket: 'Shadowrocket',
    quantumultx: 'Quantumult X',
    singbox: 'sing-box',
    v2ray: 'V2Ray',
    json: 'JSON'
  };
  var EXPORT_FORMAT_LABELS = { nodes: '节点列表', profile: '完整配置' };
  var EXPORT_EXTENSIONS = {
    auto: 'txt',
    uri: 'txt',
    base64: 'txt',
    clash: 'yaml',
    mihomo: 'yaml',
    stash: 'yaml',
    egern: 'yaml',
    surfboard: 'conf',
    surge: 'conf',
    surgemac: 'conf',
    loon: 'conf',
    shadowrocket: 'conf',
    quantumultx: 'conf',
    singbox: 'json',
    v2ray: 'txt',
    json: 'json'
  };
  var EXPORT_PROFILE_TARGETS = { surge: true, clash: true, mihomo: true, stash: true };
  // clientCatalog 返回客户端列表固定顺序与规范小写 target，订阅与组合统一使用。
  function clientCatalog() {
    return [
      { name: '通用订阅', target: 'auto', hint: '按设备 UA 自动识别' },
      { name: 'Stash', target: 'stash', hint: 'Stash YAML' },
      { name: 'Mihomo', target: 'mihomo', hint: 'Mihomo YAML' },
      { name: 'Clash', target: 'clash', hint: 'Clash YAML' },
      { name: 'Egern', target: 'egern', hint: 'Egern YAML' },
      { name: 'Surfboard', target: 'surfboard', hint: 'Surfboard 配置' },
      { name: 'Surge', target: 'surge', hint: 'Surge 代理' },
      { name: 'Surge Mac', target: 'surgemac', hint: 'Surge Mac 配置' },
      { name: 'Loon', target: 'loon', hint: 'Loon 代理' },
      { name: 'Shadowrocket', target: 'shadowrocket', hint: 'Shadowrocket 订阅' },
      { name: 'Quantumult X', target: 'quantumultx', hint: 'Quantumult X 配置' },
      { name: 'sing-box', target: 'singbox', hint: 'sing-box JSON' },
      { name: 'V2Ray', target: 'v2ray', hint: 'V2Ray 订阅' },
      { name: 'URI', target: 'uri', hint: 'URI 明文列表' },
      { name: 'Base64', target: 'base64', hint: 'Base64 列表' },
      { name: 'JSON', target: 'json', hint: 'JSON 节点' }
    ];
  }
  var SCRIPT_SAMPLE = 'function operator(proxies) {\n  return proxies;\n}';
  var TEMPLATE_SAMPLE = 'rules:\n  - MATCH,DIRECT';
  var MASK_TEXT = '••••••••';
  var SECRET_REVEAL_MS = 30000;
  var VIEW_META = {
    overview: { title: '首页概览', subtitle: '汇总资源数量、最近刷新、异常与待处理任务。' },
    subscriptions: { title: '订阅管理', subtitle: '管理本地与远程订阅、节点处理、定时刷新、脚本、模板、流量与多目标导出。' },
    collections: { title: '组合订阅', subtitle: '将多个订阅按顺序组合，统一处理节点、脚本与多目标导出。' },
    files: { title: '文件管理', subtitle: '管理本地文本与远程文件，支持预览、导出与基础分享。' },
    tokens: { title: '分享与令牌', subtitle: '签发 sub / col / file 限次或限时令牌，查看授权列表并撤销令牌。' },
    system: { title: '我的与系统', subtitle: '查看运行状态，管理备份、同步、后端凭据与公开分享源。' }
  };
  var VIEW_SECTIONS = {
    overview: 'viewOverview',
    subscriptions: 'viewSubscriptions',
    collections: 'viewCollections',
    files: 'viewFiles',
    tokens: 'viewTokens',
    system: 'viewSystem'
  };

  var state = {
    key: '',
    sessionEpoch: 0,
    backend: { host: '', key: '', enabled: false, publicOrigin: '', loaded: false },
    view: 'overview',
    items: { subscriptions: [], collections: [], files: [], tokens: [] },
    sessions: [],
    apiTokens: [],
    accessLog: [],
    notifications: { enabled: false, webhookConfigured: false, telegramConfigured: false, threshold: 3 },
    deviceHealth: [],
    deviceHealthIssued: null,
    passkeys: [],
    loading: { subscriptions: false, collections: false, files: false, tokens: false, sessions: false, apiTokens: false, accessLog: false, deviceHealth: false, passkeys: false },
    seq: { subscriptions: 0, collections: 0, files: 0, tokens: 0, sessions: 0, overview: 0, apiTokenSeq: 0, accessLogSeq: 0, notifySeq: 0, deviceHealthSeq: 0, passkeySeq: 0 },
    filters: { subscriptions: '', files: '' },
    editing: null,
    collectionEditing: null,
    preview: null,
    previewSeq: 0,
    share: null,
    shareSeq: 0,
    client: null,
    clientSeq: 0,
    personalCopySeq: 0,
    flowSeq: 0,
    versions: null,
    versionsSeq: 0,
    confirm: null,
    issuedToken: '',
    issuedShort: '',
    issuedPath: '',
    export: null,
    exportCheckSeq: 0,
    exportPreviewSeq: 0,
    exportGrantSeq: 0,
    exportDownloadSeq: 0,
    restore: null,
    restoreSeq: 0,
    audit: { items: [], loading: false, loaded: false, seq: 0, error: '' },
    toastTimer: 0,
    maskTimers: { backend: 0, tokenShort: 0, exportGrant: 0, tokenPath: 0, clientQr: 0, clientLink: 0, sharePersonal: 0, sharePersonalQr: 0 },
    editorSecrets: { urls: { masked: false, value: '' }, headers: { masked: false, value: '' } },
    nodes: { open: false, resourceId: '', resourceName: '', page: 1, pageSize: 50, q: '', protocol: '', source: '', stage: '', steps: [], data: null },
    pendingExclude: null,
    nodesSeq: 0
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

  function normalizeSessions(data) {
    var list = data && Array.isArray(data.sessions) ? data.sessions : [];
    return list.filter(function (item) {
      return item && typeof item === 'object' && typeof item.id === 'string' && item.id;
    });
  }

  function normalizeApiTokens(data) {
    if (!Array.isArray(data)) {
      return [];
    }
    return data.filter(function (item) {
      return item && typeof item === 'object' && typeof item.id === 'string' && item.id;
    });
  }

  function normalizeAccessLog(data) {
    if (!Array.isArray(data)) {
      return [];
    }
    return data.filter(function (item) {
      return item && typeof item === 'object';
    });
  }

  // validBackendKey 校验独立 Backend Key 为 32–128 位 URL 安全字符。
  function validBackendKey(key) {
    return /^[A-Za-z0-9_-]{32,128}$/.test(key);
  }

  // buildCompatURL 由独立 API 域与 Backend Key 构造旧兼容 API 地址，缺失或非法时返回空串。
  function buildCompatURL(host, key) {
    var rawHost = typeof host === 'string' ? host.trim() : '';
    var rawKey = typeof key === 'string' ? key.trim() : '';
    if (!rawHost || !validBackendKey(rawKey)) {
      return '';
    }
    var cleaned = rawHost.replace(/^[A-Za-z][A-Za-z0-9+.-]*:\/\//, '').replace(/\/+$/, '');
    if (!cleaned || /[\s/?#@]/.test(cleaned)) {
      return '';
    }
    var loopback = /^(localhost|127\.0\.0\.1|\[::1\])(:|$)/.test(cleaned);
    return (loopback ? 'http:' : 'https:') + '//' + cleaned + '/' + rawKey + '/api';
  }

  function setSecretButton(buttonId, visible, showLabel, hideLabel) {
    var btn = el(buttonId);
    if (!btn) {
      return;
    }
    btn.textContent = visible ? hideLabel : showLabel;
    btn.setAttribute('aria-label', visible ? hideLabel : showLabel);
    btn.setAttribute('aria-pressed', visible ? 'true' : 'false');
  }

  // setBackendVisible 同步掩码独立 Backend Key 与兼容 API 地址，显示 30 秒后自动隐藏。
  function setBackendVisible(visible) {
    var keyInput = el('backendKeyInput');
    var urlInput = el('backendUrlInput');
    if (keyInput) {
      keyInput.type = visible ? 'text' : 'password';
    }
    if (urlInput) {
      urlInput.type = visible ? 'text' : 'password';
    }
    setSecretButton('toggleBackendKeyBtn', visible, '显示独立 Backend Key', '隐藏独立 Backend Key');
    setSecretButton('toggleBackendUrlBtn', visible, '显示兼容 API 地址', '隐藏兼容 API 地址');
    window.clearTimeout(state.maskTimers.backend);
    state.maskTimers.backend = 0;
    if (visible) {
      state.maskTimers.backend = window.setTimeout(function () {
        setBackendVisible(false);
      }, SECRET_REVEAL_MS);
    }
  }

  // toggleBackendVisible 在明文与掩码之间切换独立凭据的可见性。
  function toggleBackendVisible() {
    var keyInput = el('backendKeyInput');
    setBackendVisible(!!keyInput && keyInput.type !== 'text');
  }

  // clearBackendSensitive 立即清理界面与内存中的独立 Backend Key，保留非敏感的域名与公开分享源。
  function clearBackendSensitive() {
    state.backend.key = '';
    var keyInput = el('backendKeyInput');
    if (keyInput) {
      keyInput.value = '';
    }
    var urlInput = el('backendUrlInput');
    if (urlInput) {
      urlInput.value = '';
    }
    var error = el('backendError');
    if (error) {
      error.hidden = true;
      error.textContent = '';
    }
    setBackendVisible(false);
  }

  function hideGlobalSecrets() {
    setBackendVisible(false);
    clearBackendSensitive();
    setTokenShortVisible(false);
    setTokenPathVisible(false);
    setExportGrantVisible(false);
    setSharePersonalVisible(false);
    clearQrCanvas('tokenPathQrCanvas', 'tokenPathQrWrap');
    clearQrCanvas('exportGrantQrCanvas', 'exportGrantQrWrap');
    clearQrCanvas('clientQrCanvas', 'clientQrWrap');
    clearQrCanvas('sharePersonalQrCanvas', 'sharePersonalQrWrap');
    hideClientFallback();
    window.clearTimeout(state.maskTimers.clientQr);
    state.maskTimers.clientQr = 0;
    window.clearTimeout(state.maskTimers.clientLink);
    state.maskTimers.clientLink = 0;
    window.clearTimeout(state.maskTimers.sharePersonal);
    state.maskTimers.sharePersonal = 0;
    window.clearTimeout(state.maskTimers.sharePersonalQr);
    state.maskTimers.sharePersonalQr = 0;
  }

  // hostOf 提取域名与可选端口，无法解析时返回空串。
  function hostOf(value) {
    var text = typeof value === 'string' ? value.trim() : '';
    if (!text) {
      return '';
    }
    try {
      var parsed = new URL(text.indexOf('//') !== -1 ? text : 'https:' + '//' + text);
      return parsed.host.toLowerCase();
    } catch (ignored) {
      return '';
    }
  }

  // validPublicOrigin 校验公开分享源，仅接受空值回退或与可信工作台同源且无凭据、路径的 http/https 源。
  function validPublicOrigin(origin) {
    var text = typeof origin === 'string' ? origin.trim() : '';
    if (!text) {
      return '';
    }
    var parsed;
    try {
      parsed = new URL(text);
    } catch (ignored) {
      return '';
    }
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      return '';
    }
    if (parsed.username || parsed.password || parsed.search || parsed.hash) {
      return '';
    }
    if (parsed.pathname !== '/' && parsed.pathname !== '') {
      return '';
    }
    var legacyHost = hostOf(state.backend.host);
    if (legacyHost && parsed.host.toLowerCase() === legacyHost) {
      return '';
    }
    if (parsed.origin !== location.origin) {
      return '';
    }
    return parsed.origin;
  }

  // publicShareOrigin 返回公开分享使用的源：优先使用校验过的 publicOrigin，未设置或非法时回退可信同源。
  function publicShareOrigin() {
    return validPublicOrigin(state.backend.publicOrigin) || location.origin;
  }

  // setTokenShortVisible 控制新签发短链接的显示与掩码，显示后 30 秒自动隐藏。
  function setTokenShortVisible(visible) {
    var input = el('tokenShortValue');
    if (!input) {
      return;
    }
    input.type = visible ? 'text' : 'password';
    setSecretButton('tokenShortToggleBtn', visible, '显示短链接', '隐藏短链接');
    window.clearTimeout(state.maskTimers.tokenShort);
    state.maskTimers.tokenShort = 0;
    if (visible) {
      state.maskTimers.tokenShort = window.setTimeout(function () {
        setTokenShortVisible(false);
      }, SECRET_REVEAL_MS);
    }
  }

  // renderTokenShort 用校验过的公开分享源渲染服务端返回的短路径，未提供短路径时隐藏区域。
  function renderTokenShort(shortPath) {
    var wrap = el('tokenShortWrap');
    var value = el('tokenShortValue');
    if (!wrap || !value) {
      return;
    }
    var raw = typeof shortPath === 'string' ? shortPath.trim() : '';
    if (!raw) {
      state.issuedShort = '';
      value.value = '';
      wrap.hidden = true;
      return;
    }
    // 服务端短路径约定为 /share/s/{alias}/{token}，这里只拼接校验过的公开分享源。
    if (raw.charAt(0) !== '/') {
      raw = '/' + raw;
    }
    var full = publicShareOrigin() + raw;
    state.issuedShort = full;
    value.value = full;
    wrap.hidden = false;
    setTokenShortVisible(false);
  }

  // setTokenPathVisible 控制令牌页专属订阅链接的显示与掩码，显示后 30 秒自动隐藏并清除二维码。
  function setTokenPathVisible(visible) {
    var input = el('tokenPathValue');
    if (!input) {
      return;
    }
    input.type = visible ? 'text' : 'password';
    setSecretButton('tokenPathToggleBtn', visible, '显示订阅链接', '隐藏订阅链接');
    window.clearTimeout(state.maskTimers.tokenPath);
    state.maskTimers.tokenPath = 0;
    if (visible) {
      state.maskTimers.tokenPath = window.setTimeout(function () {
        setTokenPathVisible(false);
        clearQrCanvas('tokenPathQrCanvas', 'tokenPathQrWrap');
      }, SECRET_REVEAL_MS);
    }
  }

  // renderTokenPath 用校验过的公开分享源渲染服务端返回的同源专属订阅路径，非相对路径一律拒绝。
  function renderTokenPath(path) {
    var wrap = el('tokenPathWrap');
    var value = el('tokenPathValue');
    if (!wrap || !value) {
      return;
    }
    var raw = typeof path === 'string' ? path.trim() : '';
    if (!raw || raw.charAt(0) !== '/' || raw.charAt(1) === '/') {
      state.issuedPath = '';
      value.value = '';
      wrap.hidden = true;
      clearQrCanvas('tokenPathQrCanvas', 'tokenPathQrWrap');
      return;
    }
    var full = publicShareOrigin() + raw;
    state.issuedPath = full;
    value.value = full;
    wrap.hidden = false;
    clearQrCanvas('tokenPathQrCanvas', 'tokenPathQrWrap');
    setTokenPathVisible(false);
  }

  // toggleTokenPathQr 按需在本机绘制专属链接二维码，再次点击或自动隐藏时清除画布。
  function toggleTokenPathQr() {
    if (!state.issuedPath) {
      return;
    }
    var wrap = el('tokenPathQrWrap');
    if (!wrap) {
      return;
    }
    if (!wrap.hidden) {
      clearQrCanvas('tokenPathQrCanvas', 'tokenPathQrWrap');
      return;
    }
    var errorBox = el('tokenError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    if (drawQrToCanvas('tokenPathQrCanvas', 'tokenPathQrWrap', state.issuedPath, errorBox)) {
      setTokenPathVisible(true);
    }
  }

  // clearTokenSensitive 清除仅交付一次的令牌明文、短链接与专属链接，切换视图、退出登录或离开令牌视图时调用。
  function clearTokenSensitive() {
    state.issuedToken = '';
    state.issuedShort = '';
    state.issuedPath = '';
    var wrap = el('tokenResultWrap');
    if (wrap) {
      wrap.hidden = true;
    }
    var value = el('tokenResultValue');
    if (value) {
      value.value = '';
    }
    var shortWrap = el('tokenShortWrap');
    if (shortWrap) {
      shortWrap.hidden = true;
    }
    var shortValue = el('tokenShortValue');
    if (shortValue) {
      shortValue.value = '';
      shortValue.type = 'password';
    }
    var pathWrap = el('tokenPathWrap');
    if (pathWrap) {
      pathWrap.hidden = true;
    }
    var pathValue = el('tokenPathValue');
    if (pathValue) {
      pathValue.value = '';
      pathValue.type = 'password';
    }
    clearQrCanvas('tokenPathQrCanvas', 'tokenPathQrWrap');
    window.clearTimeout(state.maskTimers.tokenShort);
    state.maskTimers.tokenShort = 0;
    window.clearTimeout(state.maskTimers.tokenPath);
    state.maskTimers.tokenPath = 0;
    setSecretButton('tokenShortToggleBtn', false, '显示短链接', '隐藏短链接');
    setSecretButton('tokenPathToggleBtn', false, '显示订阅链接', '隐藏订阅链接');
  }

  function editorSecretInputId(field) {
    return field === 'urls' ? 'specUrls' : 'specHeaders';
  }

  function editorSecretButtonId(field) {
    return field === 'urls' ? 'specUrlsToggleBtn' : 'specHeadersToggleBtn';
  }

  function renderEditorSecret(field) {
    var cfg = state.editorSecrets[field];
    var input = el(editorSecretInputId(field));
    var btn = el(editorSecretButtonId(field));
    if (!cfg || !input || !btn) {
      return;
    }
    if (cfg.masked) {
      input.value = MASK_TEXT;
      input.readOnly = true;
      btn.hidden = false;
      btn.textContent = '展开查看编辑';
      btn.setAttribute('aria-expanded', 'false');
      return;
    }
    input.value = cfg.value;
    input.readOnly = false;
    btn.hidden = cfg.value === '';
    btn.textContent = '隐藏';
    btn.setAttribute('aria-expanded', 'true');
  }

  function resetEditorSecrets() {
    state.editorSecrets = { urls: { masked: false, value: '' }, headers: { masked: false, value: '' } };
    ['urls', 'headers'].forEach(function (field) {
      var input = el(editorSecretInputId(field));
      if (input) {
        input.value = '';
        input.readOnly = false;
      }
      var btn = el(editorSecretButtonId(field));
      if (btn) {
        btn.hidden = true;
        btn.textContent = '展开查看编辑';
        btn.setAttribute('aria-expanded', 'false');
      }
    });
  }

  function toggleEditorSecret(field) {
    var cfg = state.editorSecrets[field];
    var input = el(editorSecretInputId(field));
    if (!cfg || !input) {
      return;
    }
    if (cfg.masked) {
      cfg.masked = false;
      renderEditorSecret(field);
      input.focus();
      return;
    }
    cfg.value = input.value;
    cfg.masked = cfg.value !== '';
    renderEditorSecret(field);
  }

  function readEditorSecret(field) {
    var cfg = state.editorSecrets[field];
    var input = el(editorSecretInputId(field));
    if (!cfg || !input) {
      return '';
    }
    return cfg.masked ? cfg.value : input.value;
  }

  // applyBackendPayload 合并 GET/PUT /backend 返回的裸 JSON，保存独立 API 域、启用状态、公开分享源与 Backend Key。
  function applyBackendPayload(data) {
    var raw = data && typeof data === 'object' ? data : {};
    state.backend.host = typeof raw.host === 'string' ? raw.host.trim() : '';
    state.backend.enabled = raw.enabled === true;
    state.backend.publicOrigin = typeof raw.publicOrigin === 'string' ? raw.publicOrigin.trim() : '';
    state.backend.key = typeof raw.key === 'string' ? raw.key : '';
    state.backend.loaded = true;
  }

  // applyBackendMeta 只更新非敏感的公开分享源与启用状态，忽略响应中的 Backend Key。
  function applyBackendMeta(data) {
    var raw = data && typeof data === 'object' ? data : {};
    state.backend.host = typeof raw.host === 'string' ? raw.host.trim() : '';
    state.backend.enabled = raw.enabled === true;
    state.backend.publicOrigin = typeof raw.publicOrigin === 'string' ? raw.publicOrigin.trim() : '';
    state.backend.loaded = state.backend.loaded || !!raw.host || !!raw.publicOrigin || raw.enabled === true || raw.enabled === false;
  }

  // renderBackend 渲染独立凭据面板；includeKey 为假时不回显 Backend Key 与兼容地址。
  function renderBackend(includeKey) {
    var info = el('backendInfo');
    if (info) {
      if (!state.backend.loaded) {
        info.textContent = '尚未读取凭据。';
      } else if (includeKey && state.backend.key) {
        info.textContent = state.backend.enabled ? '独立 API 已启用，凭据已读取。' : '独立 API 未启用，凭据已读取。';
      } else {
        info.textContent = state.backend.enabled ? '独立 API 已启用。' : '独立 API 未启用或未配置独立密钥。';
      }
    }
    var hostInput = el('backendHostValue');
    if (hostInput) {
      hostInput.value = state.backend.host;
    }
    var originInput = el('backendPublicOriginValue');
    if (originInput) {
      originInput.value = state.backend.publicOrigin;
    }
    var keyInput = el('backendKeyInput');
    if (keyInput) {
      keyInput.value = includeKey ? (state.backend.key || '') : '';
    }
    var urlInput = el('backendUrlInput');
    if (urlInput) {
      urlInput.value = includeKey ? buildCompatURL(state.backend.host, state.backend.key) : '';
    }
    setBackendVisible(false);
  }

  // resetBackendState 清空独立凭据面板的内存状态与输入框，退出登录或重置数据时调用。
  function resetBackendState() {
    state.backend = { host: '', key: '', enabled: false, publicOrigin: '', loaded: false };
    renderBackend(false);
  }

  // loadBackendMeta 读取非敏感的公开分享源与启用状态，不展示 Backend Key。
  async function loadBackendMeta() {
    try {
      var data = await request('/backend');
      applyBackendMeta(data);
      renderBackend(false);
    } catch (ignored) {
      // 会话失效或接口暂不可用时保留同源回退，不阻塞工作台渲染
    }
  }

  // loadBackend 按需读取独立凭据并在面板中掩码展示，失败时显示错误。
  async function loadBackend() {
    var errorBox = el('backendError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    try {
      var data = await request('/backend');
      applyBackendPayload(data);
      renderBackend(true);
    } catch (error) {
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      renderBackend(false);
      handleError(error, errorBox);
    }
  }

  // saveBackendKey 提交自定义独立 Backend Key 并热更新，成功后重新读取。
  async function saveBackendKey() {
    var errorBox = el('backendError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    var key = el('backendKeyInput').value.trim();
    if (!validBackendKey(key)) {
      showToast('密钥需为 32–128 位字母、数字、下划线或连字符', 'error');
      return;
    }
    try {
      var data = await request('/backend', { method: 'PUT', body: { key: key } });
      if (data && typeof data === 'object' && typeof data.key === 'string') {
        applyBackendPayload(data);
        renderBackend(true);
      } else {
        await loadBackend();
      }
      showToast('独立 Backend Key 已保存', 'success');
    } catch (error) {
      handleError(error, errorBox);
    }
  }

  // rotateBackendKey 触发服务端热轮换独立 Backend Key，旧密钥立即失效。
  async function rotateBackendKey() {
    var ok = await askConfirm('确定一键轮换独立 Backend Key？旧密钥将立即失效。', '确认轮换');
    if (!ok) {
      return;
    }
    var errorBox = el('backendError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    try {
      var data = await request('/backend', { method: 'PUT', body: { rotate: true } });
      if (data && typeof data === 'object' && typeof data.key === 'string') {
        applyBackendPayload(data);
        renderBackend(true);
      } else {
        await loadBackend();
      }
      showToast('独立 Backend Key 已轮换', 'success');
    } catch (error) {
      handleError(error, errorBox);
    }
  }

  function resetVersionsState() {
    state.versions = null;
    state.versionsSeq += 1;
    closeDialog('versionsDialog');
    clearNode(el('versionList'));
    el('versionsError').hidden = true;
    el('versionsError').textContent = '';
    el('versionListState').textContent = '';
    el('versionListState').hidden = true;
  }

  function clearApiTokenSensitive() {
    state.apiTokenIssued = null;
    var wrap = el('apiTokenResultWrap');
    if (wrap) {
      wrap.hidden = true;
    }
    var value = el('apiTokenResultValue');
    if (value) {
      value.value = '';
    }
  }

  function clearNotifySensitive() {
    ['notifyWebhookUrl', 'notifyTelegramToken', 'notifyTelegramChatId'].forEach(function (id) {
      var input = el(id);
      if (input) {
        input.value = '';
      }
    });
    var error = el('notifyError');
    if (error) {
      error.textContent = '';
      error.hidden = true;
    }
  }

  function clearDeviceHealthSensitive() {
    state.deviceHealthIssued = null;
    var wrap = el('deviceHealthResultWrap');
    if (wrap) {
      wrap.hidden = true;
    }
    var value = el('deviceHealthResultValue');
    if (value) {
      value.value = '';
    }
    var name = el('deviceHealthName');
    if (name) {
      name.value = '';
    }
    var error = el('deviceHealthError');
    if (error) {
      error.textContent = '';
      error.hidden = true;
    }
  }

  function clearPasskeySensitive() {
    // 切换视图或退出登录后清除重新输入的管理密钥、名称与错误提示，避免敏感输入残留。
    var keyInput = el('passkeyAdminKey');
    if (keyInput) {
      keyInput.value = '';
    }
    var nameInput = el('passkeyName');
    if (nameInput) {
      nameInput.value = '';
    }
    var error = el('passkeyError');
    if (error) {
      error.textContent = '';
      error.hidden = true;
    }
  }

  function resetData() {
    state.sessionEpoch += 1;
    resetVersionsState();
    resetEditorSecrets();
    closeNodesDialog();
    hideGlobalSecrets();
    resetBackendState();
    state.items = { subscriptions: [], collections: [], files: [], tokens: [] };
    state.sessions = [];
    state.apiTokens = [];
    state.accessLog = [];
    state.notifications = { enabled: false, webhookConfigured: false, telegramConfigured: false, threshold: 3 };
    state.deviceHealth = [];
    state.passkeys = [];
    // 退出登录或重置时递增序号，丢弃旧会话尚未返回的异步响应。
    var prevApiTokenSeq = state.seq.apiTokenSeq || 0;
    var prevAccessLogSeq = state.seq.accessLogSeq || 0;
    var prevOverviewSeq = state.seq.overview || 0;
    var prevNotifySeq = state.seq.notifySeq || 0;
    var prevDeviceHealthSeq = state.seq.deviceHealthSeq || 0;
    var prevPasskeySeq = state.seq.passkeySeq || 0;
    state.loading = { subscriptions: false, collections: false, files: false, tokens: false, sessions: false, apiTokens: false, accessLog: false, deviceHealth: false, passkeys: false };
    state.seq = { subscriptions: 0, collections: 0, files: 0, tokens: 0, sessions: 0, overview: prevOverviewSeq + 1, apiTokenSeq: prevApiTokenSeq + 1, accessLogSeq: prevAccessLogSeq + 1, notifySeq: prevNotifySeq + 1, deviceHealthSeq: prevDeviceHealthSeq + 1, passkeySeq: prevPasskeySeq + 1 };
    state.filters = { subscriptions: '', files: '' };
    state.editing = null;
    state.pendingExclude = null;
    state.collectionEditing = null;
    state.preview = null;
    state.previewSeq += 1;
    state.personalCopySeq = (state.personalCopySeq || 0) + 1;
    clearClientSensitive();
    clearShareSensitive();
    state.flowSeq += 1;
    clearTokenSensitive();
    state.issuedPath = '';
    clearExportSensitive();
    resetRestorePreview();
    var prevAuditSeq = state.audit && state.audit.seq ? state.audit.seq : 0;
    state.audit = { items: [], loading: false, loaded: false, seq: prevAuditSeq + 1, error: '' };
    clearApiTokenSensitive();
    clearNotifySensitive();
    clearDeviceHealthSensitive();
    clearPasskeySensitive();
    renderCounts();
    var ids = ['subList', 'colList', 'fileList', 'tokenList', 'sessionList', 'apiTokenList', 'accessLogList', 'deviceHealthList', 'passkeyList', 'auditList', 'overviewCounts', 'overviewLastRefresh', 'overviewMetrics', 'overviewIssues', 'configCheckIssues'];
    for (var i = 0; i < ids.length; i += 1) {
      clearNode(el(ids[i]));
    }
    resetOverviewMessages();
    var notifyStatus = el('notifyStatus');
    if (notifyStatus) {
      notifyStatus.textContent = '尚未读取通知设置。';
    }
    var auditState = el('auditListState');
    if (auditState) {
      auditState.textContent = '尚未加载操作审计。';
      auditState.hidden = false;
    }
    var deviceState = el('deviceHealthListState');
    if (deviceState) {
      deviceState.textContent = '正在加载设备健康…';
      deviceState.hidden = false;
    }
    var passkeyState = el('passkeyStatus');
    if (passkeyState) {
      passkeyState.textContent = '正在加载通行密钥…';
      passkeyState.hidden = false;
    }
    var sessionError = el('sessionError');
    if (sessionError) {
      sessionError.textContent = '';
      sessionError.hidden = true;
    }
    var apiTokenError = el('apiTokenError');
    if (apiTokenError) {
      apiTokenError.textContent = '';
      apiTokenError.hidden = true;
    }
    var gistResult = el('gistResult');
    if (gistResult) {
      gistResult.textContent = '';
    }
  }

  async function logoutSession() {
    try {
      await request('/auth/logout', { method: 'POST' });
    } catch (ignored) {
      // 退出时即使会话已失效也继续清理本地界面状态
    }
  }

  async function lockSession(message, skipLogout) {
    if (!skipLogout) {
      await logoutSession();
    }
    state.key = '';
    resetData();
    closeAllDialogs();
    state.confirm = null;
    el('apiKeyInput').value = '';
    el('subSearchInput').value = '';
    el('fileSearchInput').value = '';
    el('authView').hidden = false;
    el('appView').hidden = true;
    hideBanner();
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
    if (state.view === 'tokens' && view !== 'tokens') {
      clearApiTokenSensitive();
      clearTokenSensitive();
    }
    if (state.view === 'system' && view !== 'system') {
      clearPasskeySensitive();
      clearBackendSensitive();
    }
    if (state.view === 'subscriptions' && view !== 'subscriptions') {
      closeNodesDialog();
    }
    if (state.export) {
      closeExportDialog();
    }
    if (state.client || el('clientDialog').open) {
      closeClientDialog();
    }
    closeAllCardLayers();
    if (state.share || el('shareDialog').open) {
      closeShareDialog();
    }
    state.personalCopySeq = (state.personalCopySeq || 0) + 1;
    hideGlobalSecrets();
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
      case 'overview':
        loadOverview(false);
        break;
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
        loadSessions(false);
        loadApiTokens(false);
        loadAccessLog(false);
        loadApiTokenResources();
        loadDeviceHealth(false);
        break;
      case 'system':
        loadSystem();
        loadPasskeys(false);
        break;
      default:
        break;
    }
  }

  function resetOverviewMessages() {
    var overviewError = el('overviewError');
    if (overviewError) {
      overviewError.textContent = '';
      overviewError.hidden = true;
    }
    var overviewState = el('overviewIssuesState');
    if (overviewState) {
      overviewState.textContent = '正在加载概览…';
      overviewState.hidden = false;
    }
    var configError = el('configCheckError');
    if (configError) {
      configError.textContent = '';
      configError.hidden = true;
    }
    var configState = el('configCheckState');
    if (configState) {
      configState.textContent = '尚未检查';
      configState.hidden = false;
    }
    var configStatus = el('configCheckStatus');
    if (configStatus) {
      configStatus.textContent = '尚未检查';
    }
  }

  function overviewKindLabel(kind) {
    if (kind === 'collections') {
      return '组合订阅';
    }
    if (kind === 'files') {
      return '文件';
    }
    return '订阅';
  }

  function overviewResourceName(kind, id) {
    var list = state.items[kind];
    if (Array.isArray(list)) {
      for (var i = 0; i < list.length; i += 1) {
        var item = list[i];
        if (item && item.id === id && typeof item.name === 'string' && item.name) {
          return item.name;
        }
      }
    }
    return id ? String(id) : '未知资源';
  }

  function renderOverviewCounts() {
    var container = el('overviewCounts');
    clearNode(container);
    container.appendChild(metricRow('订阅', String(state.items.subscriptions.length)));
    container.appendChild(metricRow('组合订阅', String(state.items.collections.length)));
    container.appendChild(metricRow('文件', String(state.items.files.length)));
    container.appendChild(metricRow('分享令牌', String(state.items.tokens.length)));
  }

  function renderOverviewRefresh(statuses) {
    var container = el('overviewLastRefresh');
    clearNode(container);
    var latestSuccess = '';
    var latestAttempt = '';
    var nextRun = '';
    (Array.isArray(statuses) ? statuses : []).forEach(function (row) {
      if (!row || typeof row !== 'object') {
        return;
      }
      if (row.lastSuccess && (!latestSuccess || String(row.lastSuccess) > latestSuccess)) {
        latestSuccess = String(row.lastSuccess);
      }
      if (row.lastAttempt && (!latestAttempt || String(row.lastAttempt) > latestAttempt)) {
        latestAttempt = String(row.lastAttempt);
      }
      if (row.nextRun && (!nextRun || String(row.nextRun) < nextRun)) {
        nextRun = String(row.nextRun);
      }
    });
    container.appendChild(metricRow('最近成功刷新', latestSuccess ? formatTime(latestSuccess) : '暂未刷新'));
    container.appendChild(metricRow('最近刷新尝试', latestAttempt ? formatTime(latestAttempt) : '暂未刷新'));
    container.appendChild(metricRow('最近待执行时间', nextRun ? formatTime(nextRun) : '暂无待执行'));
  }

  function renderOverviewMetrics(metrics) {
    var container = el('overviewMetrics');
    clearNode(container);
    if (!metrics || typeof metrics !== 'object') {
      container.appendChild(make('p', 'muted', '暂无指标数据'));
      return;
    }
    var labels = {
      sourceMisses: '上游请求',
      fetchErrors: '下载失败',
      staleResponses: '过期结果回退',
      exportErrors: '导出失败'
    };
    Object.keys(labels).forEach(function (key) {
      container.appendChild(metricRow(labels[key], String(Number(metrics[key]) || 0)));
    });
  }

  function createOverviewRow(label, detail, kind) {
    var row = make('div', 'overview-item');
    row.appendChild(make('span', 'overview-label', label));
    row.appendChild(make('span', 'overview-detail', detail));
    row.appendChild(button('前往' + overviewKindLabel(kind), 'ghost', function () {
      switchView(kind, false);
    }));
    return row;
  }

  function renderOverviewIssues(statuses) {
    var list = el('overviewIssues');
    var stateBox = el('overviewIssuesState');
    clearNode(list);
    var rows = Array.isArray(statuses) ? statuses : [];
    var count = 0;
    rows.forEach(function (row) {
      if (!row || typeof row !== 'object') {
        return;
      }
      var kind = row.kind === 'files' ? 'files' : 'subscriptions';
      var name = overviewResourceName(kind, row.id);
      var prefix = overviewKindLabel(kind) + ' · ' + name;
      if (row.error) {
        count += 1;
        list.appendChild(createOverviewRow(prefix, '刷新异常：' + String(row.error), kind));
      }
      if (row.nextRun) {
        count += 1;
        list.appendChild(createOverviewRow(prefix, '待处理刷新：' + formatTime(row.nextRun), kind));
      }
    });
    stateBox.textContent = count ? '共 ' + count + ' 项异常或待处理' : '暂无异常与待处理项';
    stateBox.hidden = false;
  }

  // 概览仅读取本地管理接口与运行状态，不会自动拉取远程源。
  async function loadOverview(silent) {
    state.seq.overview += 1;
    var seq = state.seq.overview;
    var errorBox = el('overviewError');
    if (!silent) {
      errorBox.hidden = true;
      errorBox.textContent = '';
      setListState('overviewIssuesState', '正在加载概览…', true);
    }
    var results = await Promise.all([
      safeRequest('/subscriptions'),
      safeRequest('/collections'),
      safeRequest('/files'),
      safeRequest('/tokens'),
      safeRequest('/status'),
      safeRequest('/metrics')
    ]);
    if (seq !== state.seq.overview) {
      return;
    }
    for (var i = 0; i < results.length; i += 1) {
      if (!results[i].ok && results[i].error && results[i].error.status === 401) {
        lockSession(describeError(results[i].error));
        return;
      }
    }
    var errors = [];
    if (results[0].ok) {
      state.items.subscriptions = normalizeList(results[0].data);
    } else {
      errors.push('订阅列表：' + describeError(results[0].error));
    }
    if (results[1].ok) {
      state.items.collections = normalizeGroups(results[1].data);
    } else {
      errors.push('组合列表：' + describeError(results[1].error));
    }
    if (results[2].ok) {
      state.items.files = normalizeList(results[2].data);
    } else {
      errors.push('文件列表：' + describeError(results[2].error));
    }
    if (results[3].ok) {
      state.items.tokens = normalizeTokens(results[3].data);
    } else {
      errors.push('令牌列表：' + describeError(results[3].error));
    }
    renderCounts();
    renderOverviewCounts();
    if (results[4].ok) {
      renderOverviewRefresh(results[4].data);
      renderOverviewIssues(results[4].data);
    } else {
      renderOverviewRefresh([]);
      renderOverviewIssues([]);
      el('overviewIssuesState').textContent = '运行状态读取失败';
      errors.push('运行状态：' + describeError(results[4].error));
    }
    if (results[5].ok) {
      renderOverviewMetrics(results[5].data);
    } else {
      clearNode(el('overviewMetrics'));
      el('overviewMetrics').appendChild(make('p', 'muted', '读取失败'));
      errors.push('运行指标：' + describeError(results[5].error));
    }
    if (errors.length) {
      errorBox.textContent = errors.join('；');
      errorBox.hidden = false;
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

  // iconSVG 创建同源本地 SVG sprite 图标，使用 createElementNS 与 /studio/icons.svg#ID，兼容严格 CSP。
  function iconSVG(name, className) {
    var ns = 'http' + '://www.w3.org/2000/svg';
    var svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('class', 'icon' + (className ? ' ' + className : ''));
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('focusable', 'false');
    var use = document.createElementNS(ns, 'use');
    use.setAttribute('href', '/studio/icons.svg#' + name);
    svg.appendChild(use);
    return svg;
  }

  // iconButton 生成纯图标按钮，aria-label 与 title 提供可访问名称。
  function iconButton(iconName, label, className, handler) {
    var node = document.createElement('button');
    node.type = 'button';
    node.className = 'icon-btn' + (className ? ' ' + className : '');
    node.setAttribute('aria-label', label);
    node.title = label;
    node.appendChild(iconSVG(iconName));
    if (handler) {
      node.addEventListener('click', handler);
    }
    return node;
  }

  // cardIconName 返回卡片左侧资源图标 ID：订阅用品牌标，组合用组合标，文件用文件标。
  function cardIconName(kind) {
    if (kind === 'collection') {
      return 'collection';
    }
    return kind === 'files' ? 'file' : 'brand';
  }

  // cardSubtitle 生成卡片单行来源副标题，替代旧的 ID/更新时间元信息。
  function cardSubtitle(kind, item) {
    var parts = [];
    if (kind === 'subscriptions') {
      parts.push(item && item.source === 'remote' ? '远程订阅' : '本地订阅');
      if (item && item.shared) {
        parts.push('已分享');
      }
      if (item && item.spec && item.spec.refresh && item.spec.refresh.enabled) {
        parts.push('定时刷新');
      }
    } else if (kind === 'collection') {
      var subs = item && Array.isArray(item.subscriptions) ? item.subscriptions : [];
      parts.push(subs.length + ' 个订阅');
      if (item && item.shared) {
        parts.push('已分享');
      }
    } else {
      parts.push(item && item.source === 'remote' ? '远程文件' : '本地文件');
      if (item && item.shared) {
        parts.push('已分享');
      }
    }
    return parts.join(' · ');
  }

  // buildCardFrame 构造紧凑卡片骨架：左标 + 粗体名 + 来源副标题 + 右侧图标，并挂载两层操作容器。
  function buildCardFrame(kind, item, context, editHandler, interactive) {
    var card = make('article', 'resource-card compact-card');
    card.setAttribute('data-kind', kind);
    var row = make('div', 'card-row');
    var main = make('div', 'card-main');
    var iconWrap = make('span', 'card-icon');
    iconWrap.appendChild(iconSVG(cardIconName(kind)));
    main.appendChild(iconWrap);
    var text = make('span', 'card-text');
    var titleNode = make('strong', 'card-title', (item && item.name) || '未命名资源');
    titleNode.title = (item && item.name) || '未命名资源';
    text.appendChild(titleNode);
    text.appendChild(make('span', 'card-subtitle', cardSubtitle(kind, item)));
    main.appendChild(text);
    row.appendChild(interactive === false ? main : bindCardMain(main, context));
    var tools = make('div', 'card-tools');
    var moreBtn = iconButton('more', '更多操作', 'card-more-toggle');
    var editBtn = iconButton('edit', '编辑', 'card-edit-toggle', editHandler);
    var expandBtn = iconButton('expand', '展开快捷操作', 'card-expand-toggle');
    tools.appendChild(moreBtn);
    tools.appendChild(editBtn);
    tools.appendChild(expandBtn);
    row.appendChild(tools);
    var layer2Collapse = iconButton('collapse', '收起快捷操作', 'card-layer2-collapse');
    layer2Collapse.hidden = true;
    row.appendChild(layer2Collapse);
    card.appendChild(row);
    var layer1 = make('div', 'card-layer card-layer1 card-more');
    layer1.hidden = true;
    card.appendChild(layer1);
    var layer2 = make('div', 'card-layer card-layer2');
    layer2.hidden = true;
    row.appendChild(layer2);
    bindCardLayers(row, layer1, layer2, moreBtn, expandBtn);
    return { card: card, layer1: layer1, layer2: layer2 };
  }

  // setLayer2Open 原位水平展开或收起第二层圆形操作，卡片高度不变且主内容向左退场。
  function setLayer2Open(card, layer1, layer2, moreBtn, expandBtn, collapseBtn, open) {
    layer2.hidden = !open;
    expandBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
    if (collapseBtn) {
      collapseBtn.hidden = !open;
    }
    if (card && card.classList) {
      card.classList.toggle('is-revealed', open);
    }
    if (open) {
      layer1.hidden = true;
      moreBtn.setAttribute('aria-expanded', 'false');
    }
  }

  // bindCardLayers 绑定第一层/第二层切换与触控横滑；层内容为文档流内展开，不使用绝对定位浮层。
  function bindCardLayers(row, layer1, layer2, moreBtn, expandBtn) {
    var card = row.parentNode;
    var collapseBtn = row.querySelector('.card-layer2-collapse');
    function toggleLayer2() {
      setLayer2Open(card, layer1, layer2, moreBtn, expandBtn, collapseBtn, layer2.hidden);
    }
    moreBtn.addEventListener('click', function () {
      layer1.hidden = !layer1.hidden;
      moreBtn.setAttribute('aria-expanded', layer1.hidden ? 'false' : 'true');
    });
    expandBtn.addEventListener('click', toggleLayer2);
    if (collapseBtn) {
      collapseBtn.addEventListener('click', function () {
        setLayer2Open(card, layer1, layer2, moreBtn, expandBtn, collapseBtn, false);
      });
    }
    var startX = 0;
    var startY = 0;
    var tracking = false;
    row.addEventListener('touchstart', function (event) {
      var touch = event.changedTouches && event.changedTouches[0];
      if (!touch) {
        return;
      }
      startX = touch.clientX;
      startY = touch.clientY;
      tracking = true;
    }, { passive: true });
    row.addEventListener('touchend', function (event) {
      if (!tracking) {
        return;
      }
      tracking = false;
      var touch = event.changedTouches && event.changedTouches[0];
      if (!touch) {
        return;
      }
      var dx = touch.clientX - startX;
      var dy = touch.clientY - startY;
      if (Math.abs(dx) > 40 && Math.abs(dy) < 30) {
        toggleLayer2();
      }
    }, { passive: true });
  }

  // closeAllCardLayers 收起全部卡片操作层，供 Esc 与切换视图时清理。
  function closeAllCardLayers() {
    var layers = document.querySelectorAll('.card-layer');
    for (var i = 0; i < layers.length; i += 1) {
      layers[i].hidden = true;
    }
    var toggles = document.querySelectorAll('.card-more-toggle, .card-expand-toggle');
    for (var j = 0; j < toggles.length; j += 1) {
      toggles[j].setAttribute('aria-expanded', 'false');
    }
    var revealed = document.querySelectorAll('.resource-card.is-revealed');
    for (var k = 0; k < revealed.length; k += 1) {
      revealed[k].classList.remove('is-revealed');
    }
    var collapses = document.querySelectorAll('.card-layer2-collapse');
    for (var m = 0; m < collapses.length; m += 1) {
      collapses[m].hidden = true;
    }
  }

  // fillCardLayer1 填充第一层行内图标操作（含收起），保持原有全部能力入口。
  function fillCardLayer1(frame, moreBtn, defs) {
    frame.layer1.appendChild(iconButton('collapse', '收起', 'card-collapse-btn', function () {
      frame.layer1.hidden = true;
      moreBtn.setAttribute('aria-expanded', 'false');
    }));
    for (var i = 0; i < defs.length; i += 1) {
      frame.layer1.appendChild(iconButton(defs[i][0], defs[i][1], 'card-layer-btn', defs[i][2]));
    }
  }

  // fillCardLayer2 填充第二层圆形操作：蓝=克隆副本、绿=导出配置 JSON、红=删除。
  function fillCardLayer2(frame, context, deleteHandler) {
    var cloneBtn = iconButton('clone', '克隆副本', 'card-act clone', function () { cloneResource(context); });
    var exportBtn = iconButton('export', '导出配置 JSON', 'card-act export', function () { downloadConfigExport(context); });
    var trashBtn = iconButton('trash', '删除', 'card-act trash', deleteHandler);
    frame.layer2.appendChild(cloneBtn);
    frame.layer2.appendChild(exportBtn);
    frame.layer2.appendChild(trashBtn);
  }

  // clonePayload 按克隆接口契约构造 {type, resource}，订阅/文件用 ID，组合用名称。
  function clonePayload(context) {
    if (!context) {
      return null;
    }
    if (context.kind === 'subscriptions' && context.id) {
      return { type: 'sub', resource: context.id };
    }
    if (context.kind === 'collection' && context.name) {
      return { type: 'col', resource: context.name };
    }
    if (context.kind === 'files' && context.id) {
      return { type: 'file', resource: context.id };
    }
    return null;
  }

  // cloneItemsFor 返回对应资源类型的当前列表，用于生成不冲突的新名称。
  function cloneItemsFor(kind) {
    if (kind === 'subscriptions') {
      return state.items.subscriptions;
    }
    if (kind === 'collection') {
      return state.items.collections;
    }
    return state.items.files;
  }

  // uniqueCloneName 生成不重名的新资源名称，避免覆盖既有资源。
  function uniqueCloneName(kind, base) {
    var items = cloneItemsFor(kind) || [];
    var used = {};
    for (var i = 0; i < items.length; i += 1) {
      if (items[i] && items[i].name) {
        used[items[i].name] = true;
      }
    }
    var clean = String(base || '资源').trim() || '资源';
    var candidate = clean + ' 副本';
    var index = 2;
    while (used[candidate]) {
      candidate = clean + ' 副本 ' + index;
      index += 1;
    }
    return candidate;
  }

  // cloneResource 调用 POST /api/v1/clone 创建副本并刷新对应列表。
  async function cloneResource(context) {
    var payload = clonePayload(context);
    if (!payload) {
      showToast('当前资源不支持克隆', 'error');
      return false;
    }
    var epoch = state.sessionEpoch;
    var name = uniqueCloneName(context.kind, context.name || context.id);
    try {
      await request('/clone', { method: 'POST', body: { type: payload.type, resource: payload.resource, name: name } });
      if (epoch !== state.sessionEpoch) {
        return false;
      }
      showToast('已克隆为 ' + name, 'success');
      if (context.kind === 'subscriptions') {
        loadSubscriptions(false);
      } else if (context.kind === 'collection') {
        loadCollections(false);
      } else {
        loadFiles(false);
      }
      return true;
    } catch (error) {
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return false;
      }
      showToast(describeError(error), 'error');
      return false;
    }
  }

  // safeConfigFilename 清理资源名生成安全的配置 JSON 下载文件名。
  function safeConfigFilename(name) {
    var cleaned = String(name || '').replace(/[\u0000-\u001f\u007f]/g, '').replace(/[\\/:*?"<>|]/g, '_').replace(/\s+/g, ' ').trim();
    cleaned = cleaned.replace(/^\.+|\.+$/g, '');
    if (cleaned.length > 64) {
      cleaned = cleaned.slice(0, 64);
    }
    if (!cleaned) {
      cleaned = 'stepout-config';
    }
    return cleaned + '.json';
  }

  // triggerBlobDownload 以安全文件名触发浏览器下载并回收对象 URL。
  function triggerBlobDownload(blob, filename) {
    var objectURL = URL.createObjectURL(blob);
    var link = document.createElement('a');
    link.href = objectURL;
    link.download = filename;
    link.rel = 'noopener';
    document.body.appendChild(link);
    link.click();
    document.body.removeChild(link);
    window.setTimeout(function () {
      URL.revokeObjectURL(objectURL);
    }, 1000);
  }

  // downloadConfigExport 调用 GET /api/v1/config-export 下载单资源配置 JSON，不携带凭据与历史。
  async function downloadConfigExport(context) {
    var payload = clonePayload(context);
    if (!payload) {
      showToast('当前资源不支持导出配置', 'error');
      return false;
    }
    var epoch = state.sessionEpoch;
    var url = API_BASE + '/config-export?type=' + encodeURIComponent(payload.type) + '&resource=' + encodeURIComponent(payload.resource);
    try {
      var blob = await requestURL(url, { blob: true });
      if (epoch !== state.sessionEpoch) {
        return false;
      }
      var filename = safeConfigFilename(context.name || context.id);
      triggerBlobDownload(blob, filename);
      showToast('已开始下载 ' + filename, 'success');
      return true;
    } catch (error) {
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return false;
      }
      showToast(describeError(error), 'error');
      return false;
    }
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
    var context = { kind: 'subscriptions', id: item.id, name: item.name || item.id, shared: !!item.shared };
    var frame = buildCardFrame('subscriptions', item, context, function () { openEditor('subscriptions', item); }, true);
    fillCardLayer1(frame, frame.card.querySelector('.card-more-toggle'), [
      ['share', '专属分享授权', function () { openShare(context); }],
      ['copy', '复制通用链接', function () { copyGenericLink(context); }],
      ['refresh', '刷新', function () { refreshResource('subscriptions', item); }],
      ['eye', '预览', function () { openPreview(context); }],
      ['nodes', '节点', function () { openNodes(item); }],
      ['history', '历史版本', function () { openVersions('subscriptions', item); }],
      ['flow', '流量查询', function () { openFlow(item); }],
      ['download', '高级导出', function () { openExport(context); }]
    ]);
    fillCardLayer2(frame, context, function () { confirmDeleteResource('subscriptions', item); });
    return frame.card;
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
    var context = { kind: 'files', id: item.id, name: item.name || item.id, shared: !!item.shared };
    var frame = buildCardFrame('files', item, context, function () { openEditor('files', item); }, false);
    fillCardLayer1(frame, frame.card.querySelector('.card-more-toggle'), [
      ['share', '分享', function () { openShare(context); }],
      ['eye', '预览', function () { openPreview(context); }],
      ['history', '历史版本', function () { openVersions('files', item); }]
    ]);
    fillCardLayer2(frame, context, function () { confirmDeleteResource('files', item); });
    return frame.card;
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

  function parseJSONText(text) {
    if (!text) {
      return null;
    }
    try {
      return unwrap(JSON.parse(text));
    } catch (error) {
      if (error instanceof ApiError) {
        throw error;
      }
      throw new ApiError(400, '服务端返回了无法解析的数据');
    }
  }

  function normalizeVersions(data) {
    if (!Array.isArray(data)) {
      return [];
    }
    return data.filter(function (item) {
      return item && typeof item === 'object';
    });
  }

  function openVersions(kind, item) {
    state.versionsSeq += 1;
    state.versions = {
      kind: kind,
      id: item.id,
      name: item.name || item.id,
      etag: '',
      items: [],
      loading: false,
      restoring: false
    };
    el('versionsTitle').textContent = '历史版本';
    el('versionsSubtitle').textContent = state.versions.name;
    el('versionsError').hidden = true;
    el('versionsError').textContent = '';
    clearNode(el('versionList'));
    el('versionListState').textContent = '正在加载历史版本…';
    el('versionListState').hidden = false;
    showDialog('versionsDialog');
    loadVersions();
  }

  async function loadVersions() {
    var ctx = state.versions;
    if (!ctx) {
      return;
    }
    state.versionsSeq += 1;
    var seq = state.versionsSeq;
    ctx.loading = true;
    el('versionsError').hidden = true;
    el('versionsError').textContent = '';
    el('versionListState').textContent = '正在加载历史版本…';
    el('versionListState').hidden = false;
    clearNode(el('versionList'));
    try {
      var result = await request('/' + ctx.kind + '/' + encodeURIComponent(ctx.id) + '/versions', { text: true });
      if (seq !== state.versionsSeq || state.versions !== ctx) {
        return;
      }
      ctx.etag = result.headers.get('ETag') || '';
      ctx.items = normalizeVersions(parseJSONText(result.text));
      ctx.loading = false;
      renderVersions();
    } catch (error) {
      if (seq !== state.versionsSeq || state.versions !== ctx) {
        return;
      }
      ctx.loading = false;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      el('versionListState').hidden = true;
      el('versionsError').textContent = describeError(error);
      el('versionsError').hidden = false;
    }
  }

  function renderVersions() {
    var ctx = state.versions;
    var list = el('versionList');
    clearNode(list);
    if (!ctx) {
      return;
    }
    if (ctx.loading) {
      el('versionListState').textContent = '正在加载历史版本…';
      el('versionListState').hidden = false;
      return;
    }
    if (ctx.items.length === 0) {
      el('versionListState').textContent = '暂无历史版本';
      el('versionListState').hidden = false;
      return;
    }
    el('versionListState').hidden = true;
    ctx.items.forEach(function (item) {
      list.appendChild(createVersionItem(item));
    });
  }

  function createVersionItem(item) {
    var row = make('article', 'version-item');
    var main = make('div', 'version-main');
    var title = make('div', 'version-title');
    title.appendChild(make('span', 'version-name', item.name || '未命名版本'));
    title.appendChild(make('span', 'badge' + (item.current ? ' current' : ''), item.current ? '当前版本' : '历史版本'));
    main.appendChild(title);
    var meta = make('dl', 'card-meta');
    meta.appendChild(metaRow('时间', formatTime(item.createdAt)));
    meta.appendChild(metaRow('大小', formatBytes(item.bytes)));
    meta.appendChild(metaRow('版本', String(item.version)));
    main.appendChild(meta);
    row.appendChild(main);
    if (!item.current) {
      var actions = make('div', 'version-actions');
      var output = make('div', 'field-hint');
      output.setAttribute('role', 'status');
      main.appendChild(output);
      var compare = button('比较差异', 'ghost', function () { previewVersionDiff(item, output, compare); });
      actions.appendChild(compare);
      actions.appendChild(button('恢复', 'ghost', function () { restoreVersion(item); }));
      row.appendChild(actions);
    }
    return row;
  }

  async function previewVersionDiff(item, output, trigger) {
    var ctx = state.versions;
    if (!ctx || !item.version) return;
    var seq = state.versionsSeq;
    trigger.disabled = true;
    output.textContent = '正在比较…';
    try {
      var path = '/' + ctx.kind + '/' + encodeURIComponent(ctx.id) + '/versions/' + encodeURIComponent(item.version) + '/diff';
      var result = await request(path, { text: true });
      if (state.versions !== ctx || seq !== state.versionsSeq) return;
      if (!ctx.etag || result.headers.get('ETag') !== ctx.etag) {
        output.textContent = '当前配置已更新，请刷新历史后再比较。';
        return;
      }
      var diff = parseJSONText(result.text);
      var fields = diff.changedFields || [];
      output.textContent = fields.length ? '与当前版本不同的字段有' + fields.join('、') + '。' : '配置相同。';
      if (diff.addedLines || diff.removedLines) {
        output.textContent += '正文变化区间从所选版本的 ' + diff.removedLines + ' 行变为当前的 ' + diff.addedLines + ' 行。';
      }
    } catch (error) {
      if (state.versions === ctx && seq === state.versionsSeq) output.textContent = describeError(error);
    } finally {
      trigger.disabled = false;
    }
  }

  function versionConflict(error) {
    return !!error && (error.status === 409 || error.status === 412 || error.status === 428);
  }

  async function restoreVersion(item) {
    var ctx = state.versions;
    if (!ctx || !item || item.current || ctx.restoring) {
      return;
    }
    if (!ctx.etag) {
      el('versionsError').textContent = '缺少版本标识，请刷新历史后重试';
      el('versionsError').hidden = false;
      return;
    }
    ctx.restoring = true;
    var ok = await askConfirm('确定恢复到该历史版本？当前内容将被替换。', '确认恢复');
    if (!ok || state.versions !== ctx) {
      if (state.versions === ctx) {
        ctx.restoring = false;
      }
      return;
    }
    el('versionsError').hidden = true;
    el('versionsError').textContent = '';
    try {
      await request('/' + ctx.kind + '/' + encodeURIComponent(ctx.id) + '/versions/' + encodeURIComponent(String(item.version)) + '/restore', {
        method: 'POST',
        headers: { 'If-Match': ctx.etag }
      });
      if (state.versions !== ctx) {
        return;
      }
      ctx.restoring = false;
      showToast('已恢复到所选历史版本', 'success');
      if (ctx.kind === 'subscriptions') {
        loadSubscriptions(true);
      } else {
        loadFiles(true);
      }
      await loadVersions();
    } catch (error) {
      if (state.versions !== ctx) {
        return;
      }
      ctx.restoring = false;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      el('versionsError').textContent = versionConflict(error) ? '历史版本已变化，请点击“刷新历史”后重试' : describeError(error);
      el('versionsError').hidden = false;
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
    var context = { kind: 'collection', name: item.name, title: item.name, shared: false };
    var frame = buildCardFrame('collection', item, context, function () { openCollectionEditor(item); }, true);
    fillCardLayer1(frame, frame.card.querySelector('.card-more-toggle'), [
      ['share', '专属分享授权', function () { openShare(context); }],
      ['copy', '复制通用链接', function () { copyGenericLink(context); }],
      ['eye', '多目标预览', function () { openPreview(context); }],
      ['download', '高级导出', function () { openExport(context); }]
    ]);
    fillCardLayer2(frame, context, function () { confirmDeleteCollection(item); });
    return frame.card;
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
      meta.appendChild(metaRow('设备', item.deviceName || '未标注'));
      if (item.alias) {
        meta.appendChild(metaRow('短链别名', String(item.alias)));
      }
      var countText = Number(item.count) > 0 ? String(item.used || 0) + ' / ' + String(item.count) + ' 次' : '不限次数';
      meta.appendChild(metaRow('已用/上限', countText));
      meta.appendChild(metaRow('最近使用', Number(item.lastUsedAt) > 0 ? formatUnix(item.lastUsedAt) : '尚未使用'));
      meta.appendChild(metaRow('到期', formatUnix(item.expires)));
      card.appendChild(meta);

      var actions = make('div', 'card-actions');
      actions.appendChild(button('撤销', 'danger', function () { revokeTokenItem(item); }));
      card.appendChild(actions);
      list.appendChild(card);
    });
  }

  function syncTokenFields() {
    var mode = el('tokenMode').value;
    el('tokenDurationField').hidden = mode !== 'duration';
    el('tokenCountField').hidden = mode !== 'count';
    el('tokenDatetimeField').hidden = mode !== 'datetime';
    var type = el('tokenType') ? el('tokenType').value : 'sub';
    var targetSelect = el('tokenTarget');
    var formatSelect = el('tokenFormat');
    if (targetSelect) {
      targetSelect.disabled = type === 'file';
      if (type === 'file') {
        targetSelect.value = '';
      }
    }
    if (formatSelect) {
      formatSelect.disabled = type === 'file';
      if (type === 'file') {
        formatSelect.value = '';
      }
    }
  }

  // tokenGrantContext 按令牌页填写的资源名或 ID 解析管理导出兼容检查所需的上下文。
  function tokenGrantContext(type, name) {
    if (type === 'col') {
      for (var c = 0; c < state.items.collections.length; c += 1) {
        if (state.items.collections[c].name === name) {
          return { kind: 'collection', name: name };
        }
      }
      return null;
    }
    if (type === 'sub') {
      for (var s = 0; s < state.items.subscriptions.length; s += 1) {
        var item = state.items.subscriptions[s];
        if (item.name === name || item.id === name) {
          return { kind: 'subscriptions', id: item.id, name: item.name || item.id };
        }
      }
    }
    return null;
  }

  // resolveTokenGrantContext 在本地资源列表尚未加载时按需读取列表，用于签发前兼容检查的上下文解析。
  async function resolveTokenGrantContext(type, name) {
    var ctx = tokenGrantContext(type, name);
    if (ctx || (type !== 'sub' && type !== 'col')) {
      return ctx;
    }
    try {
      if (type === 'col') {
        var cols = await request('/collections');
        state.items.collections = normalizeGroups(cols);
      } else {
        var subs = await request('/subscriptions');
        state.items.subscriptions = normalizeList(subs);
      }
    } catch (ignored) {
      return null;
    }
    return tokenGrantContext(type, name);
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
    var target = el('tokenTarget') ? el('tokenTarget').value : '';
    var format = el('tokenFormat') ? el('tokenFormat').value : '';
    if (type === 'file' && (target || format)) {
      err.textContent = '文件资源不支持客户端或内容类型选择';
      err.hidden = false;
      return;
    }
    var options = { mode: mode };
    var payload = { type: type, name: name, options: options };
    if (target) {
      payload.target = target;
    }
    if (format) {
      payload.format = format;
    }
    var custom = el('tokenCustom').value.trim();
    if (custom) {
      payload.token = custom;
      options.token = custom;
    }
    var deviceName = el('tokenDeviceName').value.trim();
    if (deviceName) {
      payload.deviceName = deviceName;
    }
    var alias = el('tokenAlias').value.trim();
    if (alias && !/^[a-z0-9][a-z0-9-]{1,30}[a-z0-9]$/.test(alias)) {
      err.textContent = '别名需为 3–32 位小写字母、数字或连字符，且首尾为字母或数字';
      err.hidden = false;
      return;
    }
    if (alias) {
      payload.alias = alias;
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
      var epoch = state.sessionEpoch;
      if (target || format) {
        var checkContext = await resolveTokenGrantContext(type, name);
        if (epoch !== state.sessionEpoch) {
          return;
        }
        if (checkContext) {
          var checkResult = await requestCheck(exportURL(checkContext, target, format, true));
          if (epoch !== state.sessionEpoch) {
            return;
          }
          if (checkResult.status === 401) {
            lockSession('管理密钥无效或已失效，请重新输入');
            return;
          }
          var checkBody = checkResult.body || {};
          if (checkResult.status !== 200 || checkBody.ok !== true) {
            var reason = checkBody && typeof checkBody.message === 'string' && checkBody.message ? checkBody.message : exportCheckFallback(checkResult.status, checkBody);
            err.textContent = '兼容性检查未通过：' + reason;
            err.hidden = false;
            return;
          }
        }
      }
      var data = await request('/token', { method: 'POST', body: payload });
      if (epoch !== state.sessionEpoch) {
        return;
      }
      var token = data && typeof data.token === 'string' ? data.token : '';
      state.issuedToken = token;
      if (token) {
        el('tokenResultValue').value = token;
        el('tokenResultWrap').hidden = false;
      }
      renderTokenShort(data && typeof data.shortPath === 'string' ? data.shortPath : '');
      renderTokenPath(data && typeof data.path === 'string' ? data.path : '');
      showToast('令牌已签发', 'success');
      el('tokenCustom').value = '';
      el('tokenDeviceName').value = '';
      el('tokenAlias').value = '';
      loadTokens(true);
    } catch (error) {
      handleError(error, err);
    } finally {
      submit.disabled = false;
    }
  }

  async function revokeTokenItem(item) {
    if (!item || !item.id) {
      revokeToken('', true);
      return;
    }
    var label = item.name || '该令牌';
    var ok = await askConfirm('确定撤销“' + label + '”的令牌？撤销后所有使用该令牌的链接将立即失效。', '确认撤销');
    if (!ok) {
      return;
    }
    try {
      await request('/tokens/' + encodeURIComponent(item.id), { method: 'DELETE' });
      showToast('令牌已撤销', 'success');
      loadTokens(true);
    } catch (error) {
      handleError(error);
    }
  }

  async function loadSessions(silent) {
    state.seq.sessions += 1;
    var seq = state.seq.sessions;
    state.loading.sessions = true;
    if (state.view === 'tokens') {
      renderSessions();
    }
    var errorBox = el('sessionError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    try {
      var data = await request('/auth/sessions');
      if (seq !== state.seq.sessions) {
        return;
      }
      state.sessions = normalizeSessions(data);
      state.loading.sessions = false;
      if (state.view === 'tokens') {
        renderSessions();
      }
    } catch (error) {
      if (seq !== state.seq.sessions) {
        return;
      }
      state.loading.sessions = false;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      if (state.view === 'tokens') {
        setListState('sessionListState', '加载登录设备失败：' + describeError(error), true);
        clearNode(el('sessionList'));
      } else if (!silent) {
        showToast(describeError(error), 'error');
      }
    }
  }

  function renderSessions() {
    var list = el('sessionList');
    if (!list) {
      return;
    }
    clearNode(list);
    if (state.loading.sessions) {
      setListState('sessionListState', '正在加载登录设备…', true);
      return;
    }
    var items = state.sessions;
    if (items.length === 0) {
      setListState('sessionListState', '暂无登录设备记录。', true);
      return;
    }
    setListState('sessionListState', '', false);
    items.forEach(function (item) {
      var card = make('article', 'resource-card');
      var head = make('div', 'card-head');
      var titleWrap = make('div');
      titleWrap.appendChild(make('h2', 'card-title', item.device || '未知设备'));
      var badges = make('div', 'card-badges');
      if (item.current) {
        badges.appendChild(make('span', 'badge shared', '本机'));
      }
      titleWrap.appendChild(badges);
      head.appendChild(titleWrap);
      card.appendChild(head);

      var meta = make('dl', 'card-meta');
      meta.appendChild(metaRow('登录时间', formatTime(item.createdAt)));
      meta.appendChild(metaRow('到期时间', formatTime(item.expiresAt)));
      card.appendChild(meta);

      var actions = make('div', 'card-actions');
      if (item.current) {
        actions.appendChild(button('退出当前设备', 'danger', function () { logoutCurrentDevice(); }));
      } else {
        actions.appendChild(button('退出其他设备', 'danger', function () { revokeOtherSession(item); }));
      }
      card.appendChild(actions);
      list.appendChild(card);
    });
  }

  async function logoutCurrentDevice() {
    var errorBox = el('sessionError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    var ok = await askConfirm('确定退出当前设备的登录？', '确认退出');
    if (!ok) {
      return;
    }
    try {
      await request('/auth/logout', { method: 'POST' });
    } catch (error) {
      handleError(error, errorBox);
      return;
    }
    await lockSession('', true);
    showToast('已退出当前设备', 'success');
  }

  async function revokeOtherSession(item) {
    if (!item || !item.id) {
      return;
    }
    var errorBox = el('sessionError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    var label = item.device || '该设备';
    var ok = await askConfirm('确定远程退出“' + label + '”？该设备需要重新登录。', '确认退出');
    if (!ok) {
      return;
    }
    try {
      await request('/auth/sessions/' + encodeURIComponent(item.id), { method: 'DELETE' });
      showToast('已退出其他设备', 'success');
      await loadSessions(true);
    } catch (error) {
      handleError(error, errorBox);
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
        setTokenPathVisible(false);
        renderTokenPath('');
      }
      el('revokeTokenInput').value = '';
      loadTokens(true);
    } catch (error) {
      handleError(error);
    }
  }

  function syncApiTokenResourceOptions() {
    var kindSelect = el('apiTokenKind');
    var select = el('apiTokenResource');
    if (!kindSelect || !select) {
      return;
    }
    var kind = kindSelect.value === 'files' ? 'files' : 'subscriptions';
    var items = kind === 'files' ? state.items.files : state.items.subscriptions;
    var previous = select.value;
    clearNode(select);
    if (!items.length) {
      var empty = make('option', '', '暂无可用资源');
      empty.value = '';
      select.appendChild(empty);
      return;
    }
    items.forEach(function (item) {
      var option = make('option', '', item.name || item.id);
      option.value = item.id;
      select.appendChild(option);
    });
    for (var i = 0; i < items.length; i += 1) {
      if (items[i].id === previous) {
        select.value = previous;
        return;
      }
    }
  }

  function loadApiTokenResources() {
    Promise.all([loadSubscriptions(true), loadFiles(true)]).then(function () {
      if (state.view === 'tokens') {
        syncApiTokenResourceOptions();
      }
    });
  }

  async function loadApiTokens(silent) {
    state.seq.apiTokenSeq += 1;
    var seq = state.seq.apiTokenSeq;
    state.loading.apiTokens = true;
    if (state.view === 'tokens') {
      renderApiTokens();
    }
    try {
      var data = await request('/api-tokens');
      if (seq !== state.seq.apiTokenSeq) {
        return;
      }
      state.apiTokens = normalizeApiTokens(data);
      state.loading.apiTokens = false;
      if (state.view === 'tokens') {
        renderApiTokens();
      }
    } catch (error) {
      if (seq !== state.seq.apiTokenSeq) {
        return;
      }
      state.loading.apiTokens = false;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      if (state.view === 'tokens') {
        setListState('apiTokenListState', '加载自动化令牌失败：' + describeError(error), true);
        clearNode(el('apiTokenList'));
      } else if (!silent) {
        showToast(describeError(error), 'error');
      }
    }
  }

  function renderApiTokens() {
    var list = el('apiTokenList');
    if (!list) {
      return;
    }
    clearNode(list);
    if (state.loading.apiTokens) {
      setListState('apiTokenListState', '正在加载自动化令牌…', true);
      return;
    }
    var items = state.apiTokens;
    if (items.length === 0) {
      setListState('apiTokenListState', '暂无自动化令牌。', true);
      return;
    }
    setListState('apiTokenListState', '', false);
    items.forEach(function (item) {
      var card = make('article', 'resource-card');
      var head = make('div', 'card-head');
      var titleWrap = make('div');
      titleWrap.appendChild(make('h2', 'card-title', item.name || '未命名令牌'));
      var badges = make('div', 'card-badges');
      badges.appendChild(make('span', 'badge local', item.kind === 'files' ? '文件' : '订阅'));
      badges.appendChild(make('span', 'badge', item.permission === 'write' ? '读写' : '只读'));
      if (item.used) {
        badges.appendChild(make('span', 'badge shared', '已使用'));
      }
      titleWrap.appendChild(badges);
      head.appendChild(titleWrap);
      card.appendChild(head);

      var meta = make('dl', 'card-meta');
      meta.appendChild(metaRow('资源 ID', item.resourceId || '—', item.resourceId || ''));
      meta.appendChild(metaRow('到期时间', formatTime(item.expiresAt)));
      meta.appendChild(metaRow('最近使用', item.lastUsedAt ? formatTime(item.lastUsedAt) : '尚未使用'));
      var usedText = typeof item.used === 'number' ? String(item.used) : (item.used ? '已使用' : '未使用');
      meta.appendChild(metaRow('使用情况', usedText));
      card.appendChild(meta);

      var actions = make('div', 'card-actions');
      actions.appendChild(button('撤销', 'danger', function () { revokeApiToken(item); }));
      card.appendChild(actions);
      list.appendChild(card);
    });
  }

  async function submitApiToken(event) {
    event.preventDefault();
    var err = el('apiTokenError');
    err.hidden = true;
    err.textContent = '';
    var name = el('apiTokenName').value.trim();
    var kind = el('apiTokenKind').value === 'files' ? 'files' : 'subscriptions';
    var resourceId = el('apiTokenResource').value;
    var permission = el('apiTokenPermission').value === 'write' ? 'write' : 'read';
    var days = Number(el('apiTokenDays').value);
    if (!name) {
      err.textContent = '请填写令牌名称';
      err.hidden = false;
      return;
    }
    if (!resourceId) {
      err.textContent = '请选择可用的资源';
      err.hidden = false;
      return;
    }
    if (!Number.isInteger(days) || days < 1 || days > 365) {
      err.textContent = '有效天数需为 1–365 的整数';
      err.hidden = false;
      return;
    }
    var submit = el('apiTokenSubmitBtn');
    submit.disabled = true;
    submit.textContent = '正在签发…';
    try {
      var data = await request('/api-tokens', {
        method: 'POST',
        body: { name: name, kind: kind, resourceId: resourceId, permission: permission, days: days }
      });
      var token = data && typeof data.token === 'string' ? data.token : '';
      if (!token) {
        throw new ApiError(500, '服务端未返回自动化令牌');
      }
      state.apiTokenIssued = { id: data && typeof data.id === 'string' ? data.id : '', token: token };
      el('apiTokenResultValue').value = token;
      el('apiTokenResultWrap').hidden = false;
      el('apiTokenName').value = '';
      showToast('自动化令牌已签发，明文仅显示一次', 'success');
      loadApiTokens(true);
    } catch (error) {
      handleError(error, err);
    } finally {
      submit.disabled = false;
      submit.textContent = '签发自动化令牌';
    }
  }

  async function revokeApiToken(item) {
    if (!item || !item.id) {
      showToast('缺少令牌 ID，无法撤销', 'error');
      return;
    }
    var label = item.name || '该自动化令牌';
    var ok = await askConfirm('确定撤销“' + label + '”？撤销后使用该令牌的自动化任务将立即失效。', '确认撤销');
    if (!ok) {
      return;
    }
    try {
      await request('/api-tokens/' + encodeURIComponent(item.id), { method: 'DELETE' });
      showToast('自动化令牌已撤销', 'success');
      if (state.apiTokenIssued && state.apiTokenIssued.id === item.id) {
        clearApiTokenSensitive();
      }
      loadApiTokens(true);
    } catch (error) {
      handleError(error);
    }
  }

  async function loadAccessLog(silent) {
    state.seq.accessLogSeq += 1;
    var seq = state.seq.accessLogSeq;
    state.loading.accessLog = true;
    if (state.view === 'tokens') {
      renderAccessLog();
    }
    try {
      var data = await request('/access-log');
      if (seq !== state.seq.accessLogSeq) {
        return;
      }
      state.accessLog = normalizeAccessLog(data);
      state.loading.accessLog = false;
      if (state.view === 'tokens') {
        renderAccessLog();
      }
    } catch (error) {
      if (seq !== state.seq.accessLogSeq) {
        return;
      }
      state.loading.accessLog = false;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      if (state.view === 'tokens') {
        setListState('accessLogListState', '加载最近访问失败：' + describeError(error), true);
        clearNode(el('accessLogList'));
      } else if (!silent) {
        showToast(describeError(error), 'error');
      }
    }
  }

  function renderAccessLog() {
    var list = el('accessLogList');
    if (!list) {
      return;
    }
    clearNode(list);
    if (state.loading.accessLog) {
      setListState('accessLogListState', '正在加载最近访问…', true);
      return;
    }
    var items = state.accessLog.slice(0, 100);
    if (items.length === 0) {
      setListState('accessLogListState', '暂无命名下载鉴权记录。', true);
      return;
    }
    setListState('accessLogListState', '', false);
    items.forEach(function (item) {
      var card = make('article', 'resource-card');
      var head = make('div', 'card-head');
      var titleWrap = make('div');
      titleWrap.appendChild(make('h2', 'card-title', item.name || '未命名资源'));
      var badges = make('div', 'card-badges');
      badges.appendChild(make('span', 'badge local', item.kind === 'files' ? '文件' : (item.kind === 'subscriptions' ? '订阅' : (item.kind || '资源'))));
      badges.appendChild(make('span', 'badge ' + (item.allowed ? 'shared' : 'warn'), item.allowed ? '允许' : '拒绝'));
      titleWrap.appendChild(badges);
      head.appendChild(titleWrap);
      card.appendChild(head);

      var meta = make('dl', 'card-meta');
      meta.appendChild(metaRow('时间', formatTime(item.time)));
      meta.appendChild(metaRow('类型', item.kind === 'files' ? '文件' : (item.kind === 'subscriptions' ? '订阅' : (item.kind || '—'))));
      meta.appendChild(metaRow('结果', item.allowed ? '允许' : '拒绝'));
      card.appendChild(meta);
      list.appendChild(card);
    });
  }

  // exportTargetLabel 返回导出目标的中文标签，未知值原样回显。
  function exportTargetLabel(target) {
    return EXPORT_TARGET_LABELS[target] || target || '未知目标';
  }

  // exportFormatLabel 返回内容类型的中文标签，空值表示旧行为。
  function exportFormatLabel(format) {
    if (!format) {
      return '默认（旧行为）';
    }
    return EXPORT_FORMAT_LABELS[format] || format;
  }

  // exportURL 构造管理域导出/下载/兼容检查路径，不经过分享路由，也不含管理密钥。
  function exportURL(context, target, format, check) {
    var params = [];
    if (target) {
      params.push('target=' + encodeURIComponent(target));
    }
    if (format) {
      params.push('format=' + encodeURIComponent(format));
    }
    if (check) {
      params.push('check=1');
    }
    var query = params.length ? '?' + params.join('&') : '';
    if (context.kind === 'subscriptions') {
      return '/subscriptions/' + encodeURIComponent(context.id) + '/export' + query;
    }
    return '/download/collection/' + encodeURIComponent(context.name) + query;
  }

  // exportApplySelection 在既有相对分享路径上替换 target/format 查询参数，保留令牌与其他参数，拒绝非相对路径。
  function exportApplySelection(rawPath, target, format) {
    var raw = typeof rawPath === 'string' ? rawPath.trim() : '';
    if (!raw || raw.charAt(0) !== '/' || raw.charAt(1) === '/') {
      return '';
    }
    var parts = raw.split('?');
    var pathPart = parts[0];
    var queryPart = parts.length > 1 ? parts.slice(1).join('?') : '';
    var kept = [];
    if (queryPart) {
      var pairs = queryPart.split('&');
      for (var i = 0; i < pairs.length; i += 1) {
        var pair = pairs[i];
        if (!pair) {
          continue;
        }
        var eq = pair.indexOf('=');
        var key = eq === -1 ? pair : pair.slice(0, eq);
        if (key === 'target' || key === 'format') {
          continue;
        }
        kept.push(pair);
      }
    }
    if (target) {
      kept.push('target=' + encodeURIComponent(target));
    }
    if (format) {
      kept.push('format=' + encodeURIComponent(format));
    }
    return pathPart + (kept.length ? '?' + kept.join('&') : '');
  }

  // personalLinkBody 构造个人长期链接固定 API 请求体，仅订阅与组合可生成。
  function personalLinkBody(context) {
    if (!context || typeof context !== 'object') {
      return null;
    }
    if (context.kind === 'subscriptions' && typeof context.id === 'string' && context.id) {
      return { type: 'sub', resource: context.id };
    }
    if (context.kind === 'collection' && typeof context.name === 'string' && context.name) {
      return { type: 'col', resource: context.name };
    }
    return null;
  }

  // personalLinkURL 校验个人链接相对路径并只追加同源客户端 target 与 format=nodes。
  function personalLinkURL(rawPath, target) {
    var raw = typeof rawPath === 'string' ? rawPath.trim() : '';
    if (!raw || !/^\/share\/p\/[^\/?#\s]+\/[^\/?#\s]+/.test(raw)) {
      return '';
    }
    var value = typeof target === 'string' ? target.trim() : '';
    if (!value) {
      value = 'auto';
    }
    if (!/^[a-z0-9][a-z0-9-]*$/.test(value)) {
      return '';
    }
    var relative = exportApplySelection(raw, value, 'nodes');
    return relative.indexOf('/share/p/') === 0 ? relative : '';
  }

  // requestPersonalLink 在用户显式点击复制或二维码时获取个人长期链接路径。
  async function requestPersonalLink(context) {
    var body = personalLinkBody(context);
    if (!body) {
      throw new ApiError(400, '当前资源不支持个人长期链接');
    }
    var data = await request('/personal-links', { method: 'POST', body: body });
    var path = data && typeof data.path === 'string' ? data.path.trim() : '';
    if (!path) {
      throw new ApiError(0, '服务端未返回可用的个人链接路径');
    }
    return path;
  }

  // exportRuleText 给出当前契约下目标与内容类型的本地规则说明，条件不满足时明确指出原因。
  function exportRuleText(context, target, format) {
    var pieces = [];
    if (format === 'profile') {
      if (target === 'auto') {
        pieces.push('自动识别仅支持“节点列表”（nodes）；完整配置需明确选择客户端。');
      } else if (context.kind === 'collection') {
        if (target === 'surge') {
          pieces.push('组合订阅的完整配置仅支持 Surge。');
        } else {
          pieces.push('组合订阅的完整配置仅支持 Surge；请改用 Surge 或选择“节点列表”。');
        }
      } else if (target === 'clash' || target === 'mihomo' || target === 'stash') {
        pieces.push('完整配置需要订阅已配置完整模板（含 proxies 之外段落）；没有完整模板时检查会明确提示不兼容。');
      } else if (target !== 'surge') {
        pieces.push('当前客户端不支持完整配置导出；请选择“节点列表”，或改用 Surge / 带完整模板的 Clash、Mihomo、Stash。');
      }
    }
    if (target === 'auto' && format !== 'profile') {
      pieces.push('自动识别按访问设备的 User-Agent 推断客户端（未知回退 Clash）；检查与预览按当前浏览器 UA 判断，实际结果以访问设备的 UA 为准。');
    }
    if (format === 'nodes' && (target === 'clash' || target === 'mihomo' || target === 'stash' || target === 'egern')) {
      pieces.push('节点列表只输出 proxies 节点内容，不含策略组与规则。');
    }
    return pieces.join(' ');
  }

  // exportLocalInvalid 按共同契约在本地预判必然不兼容的组合，最终仍以服务端 check=1 结果为准。
  function exportLocalInvalid(context, target, format) {
    if (format !== 'profile') {
      return false;
    }
    if (target === 'auto') {
      return true;
    }
    if (!EXPORT_PROFILE_TARGETS[target]) {
      return true;
    }
    return context.kind === 'collection' && target !== 'surge';
  }

  // exportSelectionKey 标识当前资源与目标/格式组合，用于阻止异步响应串到其他选择。
  function exportSelectionKey(context, target, format) {
    var id = context.kind === 'subscriptions' ? context.id : context.name;
    return context.kind + '|' + id + '|' + target + '|' + format;
  }

  // exportCheckFallback 生成兼容检查的通用中文错误，不包含凭据或节点信息。
  function exportCheckFallback(status, body) {
    if (body && typeof body.message === 'string' && body.message) {
      return body.message;
    }
    if (status === 200) {
      return '兼容性检查返回了无法解析的结果';
    }
    return mapStatus(status, '');
  }

  // requestCheck 读取管理 GET + check=1 的裸 JSON 响应，不抛 422，便于展示安全分类与中文提示。
  async function requestCheck(url) {
    var headers = { Accept: 'application/json' };
    if (state.key) {
      headers.Authorization = 'Bearer ' + state.key;
    }
    var response;
    try {
      response = await fetch(API_BASE + url, {
        method: 'GET',
        headers: headers,
        cache: 'no-store',
        credentials: 'same-origin'
      });
    } catch (networkError) {
      throw new ApiError(0, '无法连接服务，请检查网络后重试');
    }
    var raw = await response.text();
    var body = null;
    if (raw) {
      try {
        body = JSON.parse(raw);
      } catch (ignored) {
        body = null;
      }
    }
    return { status: response.status, body: body };
  }

  // renderExportCheck 展示不核销的兼容性检查状态、解析后目标与安全分类。
  function renderExportCheck() {
    var ctx = state.export;
    var box = el('exportCheckState');
    var codeBox = el('exportCheckCode');
    var ruleBox = el('exportRuleHint');
    if (!ctx || !box) {
      return;
    }
    var target = ctx.target;
    var format = ctx.format;
    var check = ctx.check || { status: 'idle' };
    if (ruleBox) {
      var rule = exportRuleText(ctx.context, target, format);
      ruleBox.textContent = rule || '选择客户端与内容类型后会自动执行不核销的兼容性检查。';
    }
    box.className = 'export-check';
    if (codeBox) {
      codeBox.hidden = true;
      codeBox.textContent = '';
    }
    if (check.status === 'loading') {
      box.className = 'export-check loading';
      box.textContent = '正在检查兼容性（不核销、不生成链接）…';
    } else if (check.status === 'ok') {
      box.className = 'export-check ok';
      if (target === 'auto') {
        box.textContent = '兼容：已按当前设备识别为 ' + exportTargetLabel(check.resolvedTarget) + '；实际结果以访问设备的 UA 为准。';
      } else {
        box.textContent = '兼容：当前选择可导出 ' + exportTargetLabel(target) + ' · ' + exportFormatLabel(format) + '。';
      }
    } else if (check.status === 'error') {
      box.className = 'export-check error';
      box.textContent = '不兼容：' + (check.message || '当前选择与客户端不兼容');
      if (codeBox && check.code) {
        codeBox.hidden = false;
        codeBox.textContent = '分类：' + check.code;
      }
    } else {
      box.textContent = '尚未检查兼容性。';
    }
  }

  // exportCanUse 判断当前选择是否已通过服务端检查且满足本地契约，用于控制预览/下载/签发按钮。
  function exportCanUse(ctx) {
    if (!ctx || !ctx.check || ctx.check.status !== 'ok') {
      return false;
    }
    var target = el('exportTarget').value;
    var format = el('exportFormat').value;
    if (ctx.check.selectionKey !== exportSelectionKey(ctx.context, target, format)) {
      return false;
    }
    return !exportLocalInvalid(ctx.context, target, format);
  }

  // updateExportActionState 同步导出弹窗按钮、掩码状态、链接陈旧提示与生成按钮文案。
  function updateExportActionState() {
    var ctx = state.export;
    if (!ctx) {
      return;
    }
    var canUse = exportCanUse(ctx);
    var loading = ctx.check && ctx.check.status === 'loading';
    var previewBtn = el('exportPreviewBtn');
    if (previewBtn) {
      previewBtn.disabled = loading || !canUse;
    }
    var downloadBtn = el('exportDownloadBtn');
    if (downloadBtn) {
      downloadBtn.disabled = loading || !canUse || !!ctx.downloading;
    }
    var checkBtn = el('exportCheckBtn');
    if (checkBtn) {
      checkBtn.disabled = !!loading;
    }
    var granted = ctx.granted;
    var stale = !!ctx.grantStale;
    var generateBtn = el('exportGrantGenerateBtn');
    if (generateBtn) {
      generateBtn.disabled = !!loading || !canUse || !!ctx.issuing || !!(granted && !stale);
      if (ctx.issuing) {
        generateBtn.textContent = ctx.issuingStage === 'check' ? '正在检查兼容性…' : '正在签发链接…';
      } else if (granted) {
        generateBtn.textContent = stale ? '重新签发订阅链接' : '已签发订阅链接';
      } else {
        generateBtn.textContent = '生成订阅链接';
      }
    }
    var currentPath = granted && granted.currentPath ? granted.currentPath : '';
    var blocked = !granted || stale || !canUse;
    var copyBtn = el('exportGrantCopyBtn');
    if (copyBtn) {
      copyBtn.disabled = blocked || !currentPath;
    }
    var toggleBtn = el('exportGrantToggleBtn');
    if (toggleBtn) {
      toggleBtn.disabled = blocked || !currentPath;
    }
    var qrBtn = el('exportGrantQrBtn');
    if (qrBtn) {
      qrBtn.disabled = blocked || !currentPath;
    }
    var revokeBtn = el('exportGrantRevokeBtn');
    if (revokeBtn) {
      revokeBtn.disabled = !granted || !!ctx.revoking;
    }
    var notice = el('exportGrantNotice');
    if (notice) {
      if (granted && stale) {
        notice.textContent = '授权条件已变更：当前链接仍按旧条件有效，需要重新签发后才会应用新条件。';
        notice.hidden = false;
      } else {
        notice.textContent = '';
        notice.hidden = true;
      }
    }
    var pathInput = el('exportGrantPath');
    if (pathInput && currentPath) {
      pathInput.value = currentPath;
    }
  }

  // runExportCheck 对当前管理 GET 执行 check=1 兼容检查，并用序号隔离旧响应。
  async function runExportCheck() {
    var ctx = state.export;
    if (!ctx) {
      return;
    }
    var target = el('exportTarget').value;
    var format = el('exportFormat').value;
    ctx.target = target;
    ctx.format = format;
    var seq = (state.exportCheckSeq += 1);
    var selectionKey = exportSelectionKey(ctx.context, target, format);
    ctx.check = { status: 'loading', code: '', message: '', resolvedTarget: '', selectionKey: selectionKey };
    renderExportCheck();
    updateExportActionState();
    var url = exportURL(ctx.context, target, format, true);
    try {
      var result = await requestCheck(url);
      if (state.export !== ctx || seq !== state.exportCheckSeq) {
        return;
      }
      if (result.status === 401) {
        lockSession('管理密钥无效或已失效，请重新输入');
        return;
      }
      var body = result.body || {};
      if (result.status === 200 && body.ok === true) {
        ctx.check = {
          status: 'ok',
          code: '',
          message: '',
          resolvedTarget: typeof body.target === 'string' && body.target ? body.target : target,
          selectionKey: selectionKey
        };
      } else if (result.status === 422 && body.ok === false) {
        ctx.check = {
          status: 'error',
          code: typeof body.code === 'string' ? body.code : '',
          message: typeof body.message === 'string' && body.message ? body.message : '当前选择与客户端不兼容',
          resolvedTarget: '',
          selectionKey: selectionKey
        };
      } else {
        ctx.check = {
          status: 'error',
          code: '',
          message: exportCheckFallback(result.status, body),
          resolvedTarget: '',
          selectionKey: selectionKey
        };
      }
    } catch (error) {
      if (state.export !== ctx || seq !== state.exportCheckSeq) {
        return;
      }
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      ctx.check = {
        status: 'error',
        code: '',
        message: describeError(error),
        resolvedTarget: '',
        selectionKey: selectionKey
      };
    }
    renderExportCheck();
    updateExportActionState();
  }

  // loadExportPreview 通过管理 GET 导出接口加载预览文本，不核销也不使用分享链接。
  async function loadExportPreview() {
    var ctx = state.export;
    if (!ctx || !exportCanUse(ctx)) {
      return;
    }
    var target = el('exportTarget').value;
    var format = el('exportFormat').value;
    var seq = (state.exportPreviewSeq += 1);
    var errorBox = el('exportPreviewError');
    var textBox = el('exportPreviewText');
    var loading = el('exportPreviewLoading');
    errorBox.hidden = true;
    errorBox.textContent = '';
    loading.hidden = false;
    textBox.textContent = '';
    try {
      var result = await requestURL(API_BASE + exportURL(ctx.context, target, format, false), { text: true });
      if (state.export !== ctx || seq !== state.exportPreviewSeq) {
        return;
      }
      loading.hidden = true;
      textBox.textContent = result.text || '';
    } catch (error) {
      if (state.export !== ctx || seq !== state.exportPreviewSeq) {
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

  // safeExportFilename 由资源名与解析后的目标生成安全下载文件名，去除路径分隔符与控制字符。
  function safeExportFilename(context, target, format, resolvedTarget) {
    var rawName = context && typeof context.name === 'string' ? context.name : '';
    var cleaned = rawName.replace(/[\u0000-\u001f\u007f]/g, '').replace(/[\\/:*?"<>|]/g, '_').replace(/\s+/g, ' ').trim();
    cleaned = cleaned.replace(/^\.+|\.+$/g, '');
    if (cleaned.length > 64) {
      cleaned = cleaned.slice(0, 64);
    }
    if (!cleaned) {
      cleaned = 'stepout-export';
    }
    var resolved = target === 'auto' ? resolvedTarget : target;
    resolved = typeof resolved === 'string' && /^[a-z0-9]+$/.test(resolved) ? resolved : 'auto';
    var ext = EXPORT_EXTENSIONS[resolved] || 'txt';
    var suffix = format === 'profile' ? '-profile' : '-nodes';
    return cleaned + '-' + resolved + suffix + '.' + ext;
  }

  // downloadExport 通过管理 GET 导出接口下载文件并触发浏览器安全文件名保存。
  async function downloadExport() {
    var ctx = state.export;
    if (!ctx || !exportCanUse(ctx) || ctx.downloading) {
      return;
    }
    var target = el('exportTarget').value;
    var format = el('exportFormat').value;
    var selectionKey = exportSelectionKey(ctx.context, target, format);
    state.exportDownloadSeq += 1;
    ctx.downloading = true;
    updateExportActionState();
    var errorBox = el('exportError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    try {
      var blob = await requestURL(API_BASE + exportURL(ctx.context, target, format, false), { blob: true });
      if (state.export !== ctx || ctx.downloading !== true) {
        return;
      }
      if (exportSelectionKey(ctx.context, el('exportTarget').value, el('exportFormat').value) !== selectionKey) {
        return;
      }
      var resolved = target === 'auto' && ctx.check && ctx.check.resolvedTarget ? ctx.check.resolvedTarget : target;
      var filename = safeExportFilename(ctx.context, target, format, resolved);
      var objectURL = URL.createObjectURL(blob);
      var link = document.createElement('a');
      link.href = objectURL;
      link.download = filename;
      link.rel = 'noopener';
      document.body.appendChild(link);
      link.click();
      document.body.removeChild(link);
      window.setTimeout(function () {
        URL.revokeObjectURL(objectURL);
      }, 1000);
      showToast('已开始下载 ' + filename, 'success');
    } catch (error) {
      if (state.export !== ctx) {
        return;
      }
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      errorBox.textContent = describeError(error);
      errorBox.hidden = false;
    } finally {
      if (state.export === ctx) {
        ctx.downloading = false;
        updateExportActionState();
      }
    }
  }

  // syncExportGrantFields 根据授权条件显示期限、次数或到期时间输入框。
  function syncExportGrantFields() {
    var mode = el('exportGrantMode') ? el('exportGrantMode').value : 'duration';
    var durationField = el('exportGrantDurationField');
    if (durationField) {
      durationField.hidden = mode !== 'duration';
    }
    var countField = el('exportGrantCountField');
    if (countField) {
      countField.hidden = mode !== 'count';
    }
    var datetimeField = el('exportGrantDatetimeField');
    if (datetimeField) {
      datetimeField.hidden = mode !== 'datetime';
    }
  }

  // exportGrantAuthFromForm 读取授权条件表单原始值，用于生成待提交参数与陈旧比对键。
  function exportGrantAuthFromForm() {
    return {
      mode: el('exportGrantMode') ? el('exportGrantMode').value : 'duration',
      count: el('exportGrantCount') ? el('exportGrantCount').value : '',
      durationValue: el('exportGrantDurationValue') ? el('exportGrantDurationValue').value : '',
      durationUnit: el('exportGrantDurationUnit') ? el('exportGrantDurationUnit').value : 'd',
      datetime: el('exportGrantDatetime') ? el('exportGrantDatetime').value : '',
      deviceName: el('exportGrantDeviceName') ? el('exportGrantDeviceName').value.trim() : '',
      alias: el('exportGrantAlias') ? el('exportGrantAlias').value.trim() : ''
    };
  }

  // exportGrantAuthKey 生成授权条件比对键，条件变化时提示需要重新签发。
  function exportGrantAuthKey(auth) {
    return [auth.mode, auth.count, auth.durationValue, auth.durationUnit, auth.datetime, auth.deviceName, auth.alias].join('|');
  }

  // collectExportGrantAuth 校验表单授权条件，失败时在错误区给出中文提示。
  function collectExportGrantAuth(errorBox) {
    var auth = exportGrantAuthFromForm();
    if (auth.alias && !/^[a-z0-9][a-z0-9-]{1,30}[a-z0-9]$/.test(auth.alias)) {
      errorBox.textContent = '别名需为 3–32 位小写字母、数字或连字符，且首尾为字母或数字';
      errorBox.hidden = false;
      return null;
    }
    if (auth.mode === 'duration') {
      var value = Number(auth.durationValue);
      if (!Number.isFinite(value) || value <= 0) {
        errorBox.textContent = '有效时长必须大于 0';
        errorBox.hidden = false;
        return null;
      }
    } else if (auth.mode === 'count') {
      var count = Number(auth.count);
      if (!Number.isInteger(count) || count <= 0) {
        errorBox.textContent = '最多访问次数必须为正整数';
        errorBox.hidden = false;
        return null;
      }
    } else if (auth.mode === 'datetime') {
      var ms = auth.datetime ? new Date(auth.datetime).getTime() : NaN;
      if (!Number.isFinite(ms) || ms <= Date.now()) {
        errorBox.textContent = '请选择未来的到期时间';
        errorBox.hidden = false;
        return null;
      }
    }
    return auth;
  }

  // buildExportGrantPayload 组装现有 /token 签发请求，显式携带 target 与 format。
  function buildExportGrantPayload(context, target, format, auth) {
    var payload = {
      type: context.kind === 'collection' ? 'col' : 'sub',
      name: context.name,
      target: target,
      format: format,
      options: { mode: auth.mode }
    };
    if (auth.deviceName) {
      payload.deviceName = auth.deviceName;
    }
    if (auth.alias) {
      payload.alias = auth.alias;
    }
    if (auth.mode === 'duration') {
      payload.options.expiresUnit = auth.durationUnit;
      payload.options.expiresValue = Number(auth.durationValue);
    } else if (auth.mode === 'count') {
      payload.count = Number(auth.count);
      payload.options.count = Number(auth.count);
    } else if (auth.mode === 'datetime') {
      var ms = new Date(auth.datetime).getTime();
      payload.exp = ms;
      payload.options.exp = ms;
    }
    return payload;
  }

  // renderExportGrant 根据已签发路径与当前 target/format 更新专属链接，不重复签发。
  function renderExportGrant() {
    var ctx = state.export;
    if (!ctx) {
      return;
    }
    var granted = ctx.granted;
    var wrap = el('exportGrantResultWrap');
    if (!granted) {
      if (wrap) {
        wrap.hidden = true;
      }
      var emptyInput = el('exportGrantPath');
      if (emptyInput) {
        emptyInput.value = '';
      }
      clearQrCanvas('exportGrantQrCanvas', 'exportGrantQrWrap');
      updateExportActionState();
      return;
    }
    var target = el('exportTarget').value;
    var format = el('exportFormat').value;
    var relative = exportApplySelection(granted.basePath, target, format);
    granted.currentPath = relative ? publicShareOrigin() + relative : '';
    if (wrap) {
      wrap.hidden = false;
    }
    var pathInput = el('exportGrantPath');
    if (pathInput) {
      pathInput.value = granted.currentPath;
    }
    clearQrCanvas('exportGrantQrCanvas', 'exportGrantQrWrap');
    setExportGrantVisible(false);
    syncExportGrantStale();
  }

  // syncExportGrantStale 比较当前授权条件与已签发条件，条件变化时提示需要重新签发并停用复制/二维码。
  function syncExportGrantStale() {
    var ctx = state.export;
    if (!ctx) {
      return;
    }
    if (!ctx.granted) {
      ctx.grantStale = false;
      updateExportActionState();
      return;
    }
    var stale = exportGrantAuthKey(exportGrantAuthFromForm()) !== ctx.granted.authKey;
    if (stale !== ctx.grantStale) {
      ctx.grantStale = stale;
      if (stale) {
        clearQrCanvas('exportGrantQrCanvas', 'exportGrantQrWrap');
        setExportGrantVisible(false);
      }
    }
    updateExportActionState();
  }

  // setExportGrantVisible 控制导出弹窗专属链接的显示与掩码，显示后 30 秒自动隐藏并清除二维码。
  function setExportGrantVisible(visible) {
    var input = el('exportGrantPath');
    if (!input) {
      return;
    }
    input.type = visible ? 'text' : 'password';
    setSecretButton('exportGrantToggleBtn', visible, '显示订阅链接', '隐藏订阅链接');
    window.clearTimeout(state.maskTimers.exportGrant);
    state.maskTimers.exportGrant = 0;
    if (visible) {
      state.maskTimers.exportGrant = window.setTimeout(function () {
        setExportGrantVisible(false);
        clearQrCanvas('exportGrantQrCanvas', 'exportGrantQrWrap');
      }, SECRET_REVEAL_MS);
    }
  }

  // clearExportSensitive 清空导出弹窗中的令牌链接、二维码与异步状态，关闭弹窗或退出登录时调用。
  function clearExportSensitive() {
    state.export = null;
    state.exportCheckSeq += 1;
    state.exportPreviewSeq += 1;
    state.exportGrantSeq += 1;
    state.exportDownloadSeq += 1;
    var errorBox = el('exportError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    var wrap = el('exportGrantResultWrap');
    if (wrap) {
      wrap.hidden = true;
    }
    var input = el('exportGrantPath');
    if (input) {
      input.value = '';
      input.type = 'password';
    }
    clearQrCanvas('exportGrantQrCanvas', 'exportGrantQrWrap');
    window.clearTimeout(state.maskTimers.exportGrant);
    state.maskTimers.exportGrant = 0;
    setSecretButton('exportGrantToggleBtn', false, '显示订阅链接', '隐藏订阅链接');
    var previewText = el('exportPreviewText');
    if (previewText) {
      previewText.textContent = '';
    }
    var previewLoading = el('exportPreviewLoading');
    if (previewLoading) {
      previewLoading.hidden = true;
    }
    var previewError = el('exportPreviewError');
    if (previewError) {
      previewError.hidden = true;
      previewError.textContent = '';
    }
    var notice = el('exportGrantNotice');
    if (notice) {
      notice.hidden = true;
      notice.textContent = '';
    }
  }

  // closeExportDialog 关闭统一导出弹窗并立即清除其中的敏感链接与二维码。
  function closeExportDialog() {
    closeDialog('exportDialog');
    clearExportSensitive();
  }

  // clearQrCanvas 清空指定画布像素并隐藏外层容器，避免残留旧二维码。
  function clearQrCanvas(canvasId, wrapId) {
    var canvas = el(canvasId);
    var wrap = el(wrapId);
    if (canvas) {
      if (window.StepoutQR && typeof window.StepoutQR.clear === 'function') {
        try {
          window.StepoutQR.clear(canvas);
        } catch (ignored) {
          canvas.width = 0;
          canvas.height = 0;
        }
      } else {
        canvas.width = 0;
        canvas.height = 0;
      }
    }
    if (wrap) {
      wrap.hidden = true;
    }
  }

  // drawQrToCanvas 使用本地 StepoutQR 在 canvas 上绘制二维码，失败时清理画布并显示中文错误。
  function drawQrToCanvas(canvasId, wrapId, text, errorBox) {
    var canvas = el(canvasId);
    var wrap = el(wrapId);
    if (!canvas || !wrap) {
      return false;
    }
    if (!window.StepoutQR || typeof window.StepoutQR.draw !== 'function') {
      if (errorBox) {
        errorBox.textContent = '二维码组件未加载，无法本机生成二维码';
        errorBox.hidden = false;
      }
      return false;
    }
    try {
      window.StepoutQR.draw(canvas, text);
      wrap.hidden = false;
      return true;
    } catch (error) {
      clearQrCanvas(canvasId, wrapId);
      if (errorBox) {
        errorBox.textContent = error && error.message ? error.message : '二维码生成失败';
        errorBox.hidden = false;
      }
      return false;
    }
  }

  // toggleExportGrantQr 按需在本地生成导出弹窗专属链接二维码，再次点击或超时后清除。
  function toggleExportGrantQr() {
    var ctx = state.export;
    if (!ctx || !ctx.granted || ctx.grantStale) {
      return;
    }
    var wrap = el('exportGrantQrWrap');
    if (!wrap) {
      return;
    }
    if (!wrap.hidden) {
      clearQrCanvas('exportGrantQrCanvas', 'exportGrantQrWrap');
      return;
    }
    var full = ctx.granted.currentPath || '';
    if (!full) {
      return;
    }
    var errorBox = el('exportError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    if (drawQrToCanvas('exportGrantQrCanvas', 'exportGrantQrWrap', full, errorBox)) {
      setExportGrantVisible(true);
    }
  }

  // handleExportSelectionChange 在客户端或内容类型变化时只更新链接与检查状态，不重复签发。
  function handleExportSelectionChange() {
    var ctx = state.export;
    if (!ctx) {
      return;
    }
    ctx.target = el('exportTarget').value;
    ctx.format = el('exportFormat').value;
    ctx.grantEpoch = (ctx.grantEpoch || 0) + 1;
    if (ctx.issuing) {
      ctx.issuing = false;
      ctx.issuingStage = '';
    }
    state.exportPreviewSeq += 1;
    var errorBox = el('exportError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    var previewText = el('exportPreviewText');
    if (previewText) {
      previewText.textContent = '';
    }
    var previewError = el('exportPreviewError');
    if (previewError) {
      previewError.hidden = true;
      previewError.textContent = '';
    }
    var previewLoading = el('exportPreviewLoading');
    if (previewLoading) {
      previewLoading.hidden = true;
    }
    clearQrCanvas('exportGrantQrCanvas', 'exportGrantQrWrap');
    if (ctx.granted) {
      renderExportGrant();
    } else {
      updateExportActionState();
    }
    runExportCheck();
  }

  // handleExportGrantAuthChange 在授权条件变化时标记已签发链接需要重新签发，并作废在途请求。
  function handleExportGrantAuthChange() {
    var ctx = state.export;
    if (!ctx) {
      return;
    }
    ctx.grantEpoch = (ctx.grantEpoch || 0) + 1;
    syncExportGrantStale();
  }

  // issueExportGrant 显式签发专属订阅链接：先执行 check=1 兼容检查，再调用既有 /token 接口。
  async function issueExportGrant() {
    var ctx = state.export;
    if (!ctx || ctx.issuing) {
      return;
    }
    var target = el('exportTarget').value;
    var format = el('exportFormat').value;
    var errorBox = el('exportError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    if (!exportCanUse(ctx)) {
      errorBox.textContent = '当前选择未通过兼容性检查，无法签发订阅链接';
      errorBox.hidden = false;
      return;
    }
    if (ctx.granted && !ctx.grantStale) {
      return;
    }
    var auth = collectExportGrantAuth(errorBox);
    if (!auth) {
      return;
    }
    var epoch = ctx.grantEpoch;
    ctx.issuing = true;
    ctx.issuingStage = 'check';
    updateExportActionState();
    try {
      var checkResult = await requestCheck(exportURL(ctx.context, target, format, true));
      if (state.export !== ctx || ctx.grantEpoch !== epoch) {
        return;
      }
      if (checkResult.status === 401) {
        lockSession('管理密钥无效或已失效，请重新输入');
        return;
      }
      var body = checkResult.body || {};
      if (checkResult.status !== 200 || body.ok !== true) {
        var message = body && typeof body.message === 'string' && body.message ? body.message : exportCheckFallback(checkResult.status, body);
        ctx.check = {
          status: 'error',
          code: body && typeof body.code === 'string' ? body.code : '',
          message: message,
          resolvedTarget: '',
          selectionKey: exportSelectionKey(ctx.context, target, format)
        };
        renderExportCheck();
        updateExportActionState();
        errorBox.textContent = '签发前检查未通过：' + message;
        errorBox.hidden = false;
        return;
      }
      ctx.check = {
        status: 'ok',
        code: '',
        message: '',
        resolvedTarget: typeof body.target === 'string' && body.target ? body.target : target,
        selectionKey: exportSelectionKey(ctx.context, target, format)
      };
      ctx.issuingStage = 'issue';
      renderExportCheck();
      updateExportActionState();
      var payload = buildExportGrantPayload(ctx.context, target, format, auth);
      var data = await request('/token', { method: 'POST', body: payload });
      if (state.export !== ctx || ctx.grantEpoch !== epoch) {
        return;
      }
      var path = data && typeof data.path === 'string' ? data.path : '';
      var basePath = exportApplySelection(path, '', '');
      if (!basePath) {
        errorBox.textContent = '服务端未返回可用的同源订阅链接路径';
        errorBox.hidden = false;
        return;
      }
      ctx.granted = {
        id: data && typeof data.id === 'string' ? data.id : '',
        token: data && typeof data.token === 'string' ? data.token : '',
        path: data.path,
        basePath: basePath,
        authKey: exportGrantAuthKey(exportGrantAuthFromForm()),
        name: ctx.context.name || ''
      };
      ctx.grantStale = false;
      renderExportGrant();
      showToast('订阅链接已签发', 'success');
    } catch (error) {
      if (state.export !== ctx) {
        return;
      }
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      handleError(error, errorBox);
    } finally {
      if (state.export === ctx) {
        ctx.issuing = false;
        ctx.issuingStage = '';
        updateExportActionState();
      }
    }
  }

  // revokeExportGrant 撤销当前弹窗内已签发的专属链接，复用现有授权撤销接口。
  async function revokeExportGrant() {
    var ctx = state.export;
    if (!ctx || !ctx.granted || ctx.revoking) {
      return;
    }
    var granted = ctx.granted;
    var ok = await askConfirm('确定撤销该专属订阅链接？撤销后所有使用该链接的访问将立即失效。', '确认撤销');
    if (!ok || state.export !== ctx || ctx.granted !== granted) {
      return;
    }
    ctx.revoking = true;
    updateExportActionState();
    var errorBox = el('exportError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    try {
      if (granted.id) {
        await request('/tokens/' + encodeURIComponent(granted.id), { method: 'DELETE' });
      } else if (granted.token) {
        await request('/token/' + encodeURIComponent(granted.token), { method: 'DELETE' });
      }
      if (state.export !== ctx || ctx.granted !== granted) {
        return;
      }
      ctx.granted = null;
      ctx.grantStale = false;
      renderExportGrant();
      showToast('订阅链接已撤销', 'success');
    } catch (error) {
      if (state.export !== ctx) {
        return;
      }
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      handleError(error, errorBox);
    } finally {
      if (state.export === ctx) {
        ctx.revoking = false;
        updateExportActionState();
      }
    }
  }

  // clientOptionExtras 按固定顺序收集客户端弹窗参数开关：includeUnsupportedProxy、prettyYaml、noFlow，默认全部省略。
  function clientOptionExtras() {
    var parts = [];
    if (el('clientOptUnsupported') && el('clientOptUnsupported').checked) {
      parts.push('includeUnsupportedProxy=true');
    }
    if (el('clientOptPretty') && el('clientOptPretty').checked) {
      parts.push('prettyYaml=true');
    }
    if (el('clientOptNoFlow') && el('clientOptNoFlow').checked) {
      parts.push('noFlow=true');
    }
    return parts;
  }

  // appendQuery 在已有相对路径上按序追加查询参数，不改变原路径与既有查询。
  function appendQuery(path, parts) {
    if (!parts || !parts.length) {
      return path;
    }
    return path + (path.indexOf('?') === -1 ? '?' : '&') + parts.join('&');
  }

  // clientLinkURL 在个人链接基础上按开关追加参数，供复制与二维码共用。
  function clientLinkURL(path, target) {
    var relative = personalLinkURL(path, target);
    if (!relative) {
      return '';
    }
    return appendQuery(relative, clientOptionExtras());
  }

  // clientWebPreviewEnabled 读取「在网页中预览」开关，默认开启。
  function clientWebPreviewEnabled() {
    var box = el('clientOptWebPreview');
    return !box || box.checked !== false;
  }

  // resetClientOptions 每次打开弹窗恢复默认：仅「在网页中预览」开启，其余三个参数开关关闭。
  function resetClientOptions() {
    var ids = ['clientOptUnsupported', 'clientOptPretty', 'clientOptNoFlow'];
    for (var i = 0; i < ids.length; i += 1) {
      var box = el(ids[i]);
      if (box) {
        box.checked = false;
      }
    }
    var web = el('clientOptWebPreview');
    if (web) {
      web.checked = true;
    }
    var hint = el('clientHint');
    if (hint) {
      hint.open = false;
    }
  }

  // setClientMode 切换行右侧为复制链接或二维码模式，并清理上一模式的二维码与兜底输入。
  function setClientMode(mode) {
    if (!state.client) {
      return;
    }
    state.client.mode = mode === 'qr' ? 'qr' : 'link';
    hideClientFallback();
    clearClientQr();
    var linkBtn = el('clientModeLink');
    var qrBtn = el('clientModeQr');
    if (linkBtn && linkBtn.classList) {
      linkBtn.classList.toggle('active', state.client.mode === 'link');
      linkBtn.setAttribute('aria-pressed', state.client.mode === 'link' ? 'true' : 'false');
    }
    if (qrBtn && qrBtn.classList) {
      qrBtn.classList.toggle('active', state.client.mode === 'qr');
      qrBtn.setAttribute('aria-pressed', state.client.mode === 'qr' ? 'true' : 'false');
    }
    renderClientList();
  }

  // clearClientError 清空客户端列表错误提示，避免旧错误残留到下一次操作。
  function clearClientError() {
    var box = el('clientError');
    if (box) {
      box.hidden = true;
      box.textContent = '';
    }
  }

  // showClientError 在客户端列表展示安全中文错误，不写入凭据或令牌。
  function showClientError(message) {
    var box = el('clientError');
    if (box) {
      box.textContent = message;
      box.hidden = false;
    }
  }

  // showClientStatus 展示按需兼容检查或剪贴板兜底状态，tone 对应兼容/不兼容样式。
  function showClientStatus(message, tone) {
    var box = el('clientStatus');
    if (box) {
      box.className = 'export-check' + (tone ? ' ' + tone : '');
      box.textContent = message;
      box.hidden = false;
    }
  }

  // clearClientStatus 隐藏客户端列表状态条并重置样式。
  function clearClientStatus() {
    var box = el('clientStatus');
    if (box) {
      box.className = 'export-check';
      box.textContent = '';
      box.hidden = true;
    }
  }

  // hideClientFallback 清空剪贴板失败兜底输入框并取消自动隐藏定时器。
  function hideClientFallback() {
    window.clearTimeout(state.maskTimers.clientLink);
    state.maskTimers.clientLink = 0;
    var input = el('clientFallbackLink');
    if (input) {
      input.value = '';
    }
    var wrap = el('clientFallbackWrap');
    if (wrap) {
      wrap.hidden = true;
    }
  }

  // showClientFallback 在浏览器拦截异步剪贴板时展示可选中的合成链接并 30 秒后清除。
  function showClientFallback(full) {
    var wrap = el('clientFallbackWrap');
    if (wrap) {
      wrap.hidden = false;
    }
    var input = el('clientFallbackLink');
    if (input) {
      input.value = full;
      if (typeof input.focus === 'function') {
        input.focus();
      }
      if (typeof input.select === 'function') {
        input.select();
      }
      if (typeof input.scrollIntoView === 'function') {
        input.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      }
    }
    window.clearTimeout(state.maskTimers.clientLink);
    state.maskTimers.clientLink = window.setTimeout(function () {
      hideClientFallback();
    }, SECRET_REVEAL_MS);
  }

  // handleClientError 统一处理客户端列表错误，401 时锁定会话并清理。
  function handleClientError(error) {
    if (error && error.status === 401) {
      lockSession(describeError(error));
      return;
    }
    showClientError(describeError(error));
  }

  // clearClientQr 清理客户端列表二维码画布、标签与定时器，避免二维码或链接残留。
  function clearClientQr() {
    window.clearTimeout(state.maskTimers.clientQr);
    state.maskTimers.clientQr = 0;
    clearQrCanvas('clientQrCanvas', 'clientQrWrap');
    var label = el('clientQrLabel');
    if (label) {
      label.hidden = true;
      label.textContent = '';
    }
    var ctx = state.client;
    if (ctx) {
      ctx.qrTarget = '';
      ctx.qrOpen = false;
    }
  }

  // scheduleClientQrClear 在二维码展示 30 秒后自动清理本地画布。
  function scheduleClientQrClear() {
    window.clearTimeout(state.maskTimers.clientQr);
    state.maskTimers.clientQr = window.setTimeout(function () {
      clearClientQr();
    }, SECRET_REVEAL_MS);
  }

  // clearClientSensitive 清空客户端列表状态、旧异步序号、兜底链接与二维码，关闭/切换/退出时调用。
  function clearClientSensitive() {
    state.clientSeq += 1;
    state.client = null;
    hideClientFallback();
    clearClientQr();
    clearClientError();
    clearClientStatus();
    var list = el('clientList');
    if (list) {
      clearNode(list);
    }
    var subtitle = el('clientSubtitle');
    if (subtitle) {
      subtitle.textContent = '';
    }
  }

  // closeClientDialog 关闭客户端列表弹窗并立即清理其中的敏感链接与二维码。
  function closeClientDialog() {
    closeDialog('clientDialog');
    clearClientSensitive();
  }

  // createClientRow 生成客户端列表单行：本地图标 + 名称 + 眼睛 + 复制或二维码图标（单行 39–44px）。
  function createClientRow(client) {
    var row = make('div', 'client-row');
    row.id = 'client-row-' + client.target;
    row.setAttribute('data-client-target', client.target);
    row.setAttribute('role', 'listitem');
    var iconWrap = make('span', 'client-row-icon');
    iconWrap.appendChild(iconSVG('client-' + client.target));
    row.appendChild(iconWrap);
    row.appendChild(make('span', 'client-row-name', client.name));
    if (client.target === 'surgemac' || client.target === 'quantumultx') {
      var info = make('span', 'client-row-info-icon');
      info.appendChild(iconSVG('info'));
      info.title = client.hint || '';
      info.setAttribute('aria-label', client.hint || client.name);
      row.appendChild(info);
    }
    var actions = make('div', 'client-row-actions');
    var viewBtn = iconButton('eye', client.name + '：预览或下载', 'client-row-view', function () { viewClient(client); });
    viewBtn.id = 'client-view-' + client.target;
    actions.appendChild(viewBtn);
    var mode = state.client && state.client.mode === 'qr' ? 'qr' : 'link';
    if (mode === 'qr') {
      var qrBtn = iconButton('qr', client.name + '：生成二维码', 'primary client-row-qr', function () { toggleClientQr(client); });
      qrBtn.id = 'client-qr-' + client.target;
      actions.appendChild(qrBtn);
    } else {
      var copyBtn = iconButton('copy', client.name + '：复制订阅链接', 'primary client-row-copy', function () { copyClientLink(client); });
      copyBtn.id = 'client-copy-' + client.target;
      actions.appendChild(copyBtn);
    }
    row.appendChild(actions);
    return row;
  }

  // renderClientList 按固定 16 行顺序渲染客户端列表，不触发任何网络请求。
  function renderClientList() {
    var list = el('clientList');
    if (!list) {
      return;
    }
    clearNode(list);
    var clients = clientCatalog();
    for (var i = 0; i < clients.length; i += 1) {
      list.appendChild(createClientRow(clients[i]));
    }
  }

  // openClientList 打开客户端列表弹窗；不批量检查、不预签发个人链接。
  function openClientList(context) {
    if (!context) {
      return;
    }
    clearClientSensitive();
    state.client = { context: context, mode: 'link', qrTarget: '', qrOpen: false, copySeq: 0, qrSeq: 0, viewSeq: 0, downloadSeq: 0 };
    resetClientOptions();
    var subtitle = el('clientSubtitle');
    if (subtitle) {
      subtitle.textContent = context.name || context.title || '';
    }
    setClientMode('link');
    showDialog('clientDialog');
    var body = el('clientDialogBody');
    if (body) {
      body.scrollTop = 0;
    }
  }

  // bindCardMain 让卡片主体可点击、可键盘聚焦并按 Enter/空格打开客户端列表。
  function bindCardMain(main, context) {
    main.setAttribute('role', 'button');
    main.setAttribute('tabindex', '0');
    main.setAttribute('aria-label', '打开客户端列表：' + (context.name || context.title || ''));
    main.addEventListener('click', function () { openClientList(context); });
    main.addEventListener('keydown', function (event) {
      var key = event && event.key;
      if (key === 'Enter' || key === ' ' || key === 'Spacebar') {
        if (typeof event.preventDefault === 'function') {
          event.preventDefault();
        }
        openClientList(context);
      }
    });
    return main;
  }

  // buildMoreMenu 生成「更多」折叠菜单，收纳其余原有能力且保持键盘可操作。
  function buildMoreMenu(items) {
    var details = make('details', 'card-more');
    var summary = make('summary', 'btn ghost card-more-summary', '更多');
    summary.setAttribute('aria-label', '更多操作');
    details.appendChild(summary);
    var menu = make('div', 'card-more-menu');
    for (var i = 0; i < items.length; i += 1) {
      menu.appendChild(button(items[i][0], items[i][1], items[i][2]));
    }
    details.appendChild(menu);
    return details;
  }

  // copyClientLink 在显式复制时获取个人链接并复制同源客户端 URL，失败时展示手动兜底。
  async function copyClientLink(client) {
    var ctx = state.client;
    if (!ctx || !client) {
      return false;
    }
    var epoch = state.sessionEpoch;
    var seq = (ctx.copySeq = (ctx.copySeq || 0) + 1);
    clearClientError();
    try {
      var path = await requestPersonalLink(ctx.context);
      if (state.client !== ctx || epoch !== state.sessionEpoch || ctx.copySeq !== seq) {
        return false;
      }
      var relative = clientLinkURL(path, client.target);
      if (!relative) {
        showClientError('服务端未返回可用的个人链接路径');
        return false;
      }
      var full = publicShareOrigin() + relative;
      var copied = await copyText(full);
      if (state.client !== ctx || epoch !== state.sessionEpoch || ctx.copySeq !== seq) {
        return false;
      }
      if (!copied) {
        showClientFallback(full);
        showClientStatus('浏览器拦截了自动复制，请手动选择并复制链接。', 'error');
      } else {
        hideClientFallback();
      }
      return copied;
    } catch (error) {
      if (state.client === ctx && epoch === state.sessionEpoch) {
        handleClientError(error);
      }
      return false;
    }
  }

  // copyGenericLink 让卡片一键复制通用订阅链接（auto + nodes），仅点击时获取个人链接。
  async function copyGenericLink(context) {
    var epoch = state.sessionEpoch;
    var seq = (state.personalCopySeq = (state.personalCopySeq || 0) + 1);
    try {
      var path = await requestPersonalLink(context);
      if (epoch !== state.sessionEpoch || state.personalCopySeq !== seq) {
        return false;
      }
      var relative = personalLinkURL(path, 'auto');
      if (!relative) {
        showToast('服务端未返回可用的个人链接', 'error');
        return false;
      }
      var full = publicShareOrigin() + relative;
      var copied = await copyText(full);
      if (epoch !== state.sessionEpoch || state.personalCopySeq !== seq) {
        return false;
      }
      if (!copied) {
        if (!state.client || state.client.context !== context) {
          openClientList(context);
        }
        showClientFallback(full);
        showClientStatus('浏览器拦截了自动复制，请手动选择并复制链接。', 'error');
      }
      return copied;
    } catch (error) {
      if (epoch === state.sessionEpoch) {
        showToast(describeError(error), 'error');
      }
      return false;
    }
  }

  // toggleClientQr 在显式点击时获取个人链接并本地绘制二维码，再次点击只清理不重复请求。
  async function toggleClientQr(client) {
    var ctx = state.client;
    if (!ctx || !client) {
      return false;
    }
    if (ctx.qrOpen && ctx.qrTarget === client.target) {
      clearClientQr();
      return false;
    }
    clearClientQr();
    var epoch = state.sessionEpoch;
    var seq = (ctx.qrSeq = (ctx.qrSeq || 0) + 1);
    clearClientError();
    try {
      var path = await requestPersonalLink(ctx.context);
      if (state.client !== ctx || epoch !== state.sessionEpoch || ctx.qrSeq !== seq) {
        return false;
      }
      var relative = clientLinkURL(path, client.target);
      if (!relative) {
        showClientError('服务端未返回可用的个人链接路径');
        return false;
      }
      var full = publicShareOrigin() + relative;
      if (!drawQrToCanvas('clientQrCanvas', 'clientQrWrap', full, el('clientError'))) {
        return false;
      }
      ctx.qrTarget = client.target;
      ctx.qrOpen = true;
      var label = el('clientQrLabel');
      if (label) {
        label.textContent = '二维码：' + client.name + '（30 秒后自动清除）';
        label.hidden = false;
      }
      scheduleClientQrClear();
      return true;
    } catch (error) {
      if (state.client === ctx && epoch === state.sessionEpoch) {
        handleClientError(error);
      }
      return false;
    }
  }

  // downloadClientTarget 在关闭「在网页中预览」时通过管理 GET 下载当前客户端导出文件，不核销分享令牌。
  async function downloadClientTarget(client) {
    var ctx = state.client;
    if (!ctx || !client) {
      return false;
    }
    var epoch = state.sessionEpoch;
    var seq = (ctx.downloadSeq = (ctx.downloadSeq || 0) + 1);
    clearClientError();
    var url = appendQuery(exportURL(ctx.context, client.target, 'nodes', false), clientOptionExtras());
    try {
      var blob = await requestURL(API_BASE + url, { blob: true });
      if (state.client !== ctx || epoch !== state.sessionEpoch || ctx.downloadSeq !== seq) {
        return false;
      }
      var filename = safeExportFilename(ctx.context, client.target, 'nodes', client.target);
      triggerBlobDownload(blob, filename);
      showClientStatus('已开始下载 ' + filename, 'ok');
      return true;
    } catch (error) {
      if (state.client === ctx && epoch === state.sessionEpoch) {
        handleClientError(error);
      }
      return false;
    }
  }

  // viewClient 按「在网页中预览」开关分支：开启走不核销兼容检查与预览，关闭走管理下载。
  async function viewClient(client) {
    var ctx = state.client;
    if (!ctx || !client) {
      return false;
    }
    if (!clientWebPreviewEnabled()) {
      return downloadClientTarget(client);
    }
    var epoch = state.sessionEpoch;
    var seq = (ctx.viewSeq = (ctx.viewSeq || 0) + 1);
    clearClientError();
    showClientStatus('正在按需检查 ' + client.name + ' 兼容性…', 'loading');
    try {
      var result = await requestCheck(appendQuery(exportURL(ctx.context, client.target, 'nodes', true), clientOptionExtras()));
      if (state.client !== ctx || epoch !== state.sessionEpoch || ctx.viewSeq !== seq) {
        return false;
      }
      if (result.status === 401) {
        lockSession('管理密钥无效或已失效，请重新输入');
        return false;
      }
      var body = result.body || {};
      if (result.status === 200 && body.ok === true) {
        showClientStatus('兼容：' + client.name + ' · 节点列表（nodes）。', 'ok');
        var context = ctx.context;
        closeClientDialog();
        openPreview(context, client.target, 'nodes');
        return true;
      }
      var message = typeof body.message === 'string' && body.message ? body.message : '当前客户端与内容不兼容';
      var code = typeof body.code === 'string' && body.code ? '（分类：' + body.code + '）' : '';
      showClientStatus('不兼容：' + message + code, 'error');
      return false;
    } catch (error) {
      if (state.client === ctx && epoch === state.sessionEpoch) {
        handleClientError(error);
      }
      return false;
    }
  }

  // openExport 打开统一导出弹窗并执行首次不核销兼容检查；此函数不签发令牌。
  function openExport(context) {
    clearExportSensitive();
    state.export = {
      context: context,
      target: 'auto',
      format: 'nodes',
      check: { status: 'idle', code: '', message: '', resolvedTarget: '', selectionKey: '' },
      granted: null,
      grantStale: false,
      issuing: false,
      issuingStage: '',
      revoking: false,
      downloading: false,
      grantEpoch: 0
    };
    el('exportTitle').textContent = context.kind === 'collection' ? '导出组合订阅' : '导出订阅';
    el('exportSubtitle').textContent = context.name || '';
    el('exportTarget').value = 'auto';
    el('exportFormat').value = 'nodes';
    el('exportGrantMode').value = 'duration';
    el('exportGrantDurationValue').value = '30';
    el('exportGrantDurationUnit').value = 'd';
    el('exportGrantCount').value = '10';
    el('exportGrantDatetime').value = '';
    el('exportGrantDeviceName').value = '';
    el('exportGrantAlias').value = '';
    var errorBox = el('exportError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    syncExportGrantFields();
    renderExportCheck();
    updateExportActionState();
    showDialog('exportDialog');
    runExportCheck();
  }

  function previewURL(context, target, force, format) {
    var params = ['target=' + encodeURIComponent(target)];
    if (format && context.kind !== 'files') {
      params.push('format=' + encodeURIComponent(format));
    }
    if (force) {
      params.push('refresh=true');
    }
    var query = '?' + params.join('&');
    if (context.kind === 'subscriptions') {
      return '/subscriptions/' + encodeURIComponent(context.id) + '/export' + query;
    }
    if (context.kind === 'files') {
      return '/files/' + encodeURIComponent(context.id) + '/export?target=text' + (force ? '&refresh=true' : '');
    }
    return '/download/collection/' + encodeURIComponent(context.name) + query;
  }

  function openPreview(context, target, format) {
    state.preview = {
      context: context,
      target: target || (context.kind === 'files' ? 'text' : 'clash'),
      format: format || ''
    };
    el('previewTitle').textContent = context.kind === 'collection' ? '组合订阅多目标预览' : '多目标导出预览';
    el('previewSubtitle').textContent = context.name || '';
    el('previewTargetWrap').hidden = context.kind === 'files';
    el('previewTarget').value = state.preview.target;
    if (el('previewFormatWrap')) {
      el('previewFormatWrap').hidden = context.kind === 'files';
    }
    if (el('previewFormat')) {
      el('previewFormat').value = state.preview.format;
    }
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
    var format = state.preview.format || '';
    state.previewSeq += 1;
    var seq = state.previewSeq;
    var loading = el('previewLoading');
    var errorBox = el('previewError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    loading.hidden = false;
    el('previewText').textContent = '';
    try {
      var result = await request(previewURL(context, target, force, format), { text: true });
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

  // clearSharePersonalQr 清除专属分享弹窗中的个人二维码与定时器。
  function clearSharePersonalQr() {
    window.clearTimeout(state.maskTimers.sharePersonalQr);
    state.maskTimers.sharePersonalQr = 0;
    clearQrCanvas('sharePersonalQrCanvas', 'sharePersonalQrWrap');
  }

  // clearSharePersonalResult 清空个人长期链接展示、掩码、二维码与定时器，关闭/撤销时调用。
  function clearSharePersonalResult() {
    clearSharePersonalQr();
    window.clearTimeout(state.maskTimers.sharePersonal);
    state.maskTimers.sharePersonal = 0;
    if (state.share) {
      state.share.personalPath = '';
    }
    var wrap = el('sharePersonalResult');
    if (wrap) {
      wrap.hidden = true;
    }
    var input = el('sharePersonalPath');
    if (input) {
      input.value = '';
      input.type = 'password';
    }
    setSecretButton('sharePersonalToggleBtn', false, '显示个人链接', '隐藏个人链接');
  }

  // setSharePersonalVisible 控制个人链接显示与掩码，显示 30 秒后自动隐藏并清除二维码。
  function setSharePersonalVisible(visible) {
    var input = el('sharePersonalPath');
    if (!input) {
      return;
    }
    input.type = visible ? 'text' : 'password';
    setSecretButton('sharePersonalToggleBtn', visible, '显示个人链接', '隐藏个人链接');
    window.clearTimeout(state.maskTimers.sharePersonal);
    state.maskTimers.sharePersonal = 0;
    if (visible) {
      state.maskTimers.sharePersonal = window.setTimeout(function () {
        setSharePersonalVisible(false);
        clearSharePersonalQr();
      }, SECRET_REVEAL_MS);
    }
  }

  // renderSharePersonal 根据个人链接相对路径与当前客户端选择渲染默认掩码的同源地址。
  function renderSharePersonal() {
    var share = state.share;
    var wrap = el('sharePersonalResult');
    var input = el('sharePersonalPath');
    if (!share || !share.personalPath) {
      if (wrap) {
        wrap.hidden = true;
      }
      if (input) {
        input.value = '';
        input.type = 'password';
      }
      return;
    }
    var target = el('shareTarget') && el('shareTarget').value ? el('shareTarget').value : 'auto';
    var relative = personalLinkURL(share.personalPath, target);
    var full = relative ? publicShareOrigin() + relative : '';
    if (input) {
      input.value = full;
    }
    if (wrap) {
      wrap.hidden = !full;
    }
    clearSharePersonalQr();
    setSharePersonalVisible(false);
  }

  // clearShareSensitive 清空专属分享弹窗状态、链接、二维码、定时器与旧异步序号。
  function clearShareSensitive() {
    state.shareSeq += 1;
    state.share = null;
    clearSharePersonalResult();
    var errorBox = el('shareError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    var result = el('shareResult');
    if (result) {
      result.hidden = true;
    }
    var pathInput = el('sharePath');
    if (pathInput) {
      pathInput.value = '';
    }
    var pending = el('sharePending');
    if (pending) {
      pending.hidden = true;
    }
    var notice = el('shareNotice');
    if (notice) {
      notice.hidden = true;
      notice.textContent = '';
    }
  }

  // closeShareDialog 关闭专属分享授权弹窗并立即清理其中的链接与二维码。
  function closeShareDialog() {
    closeDialog('shareDialog');
    clearShareSensitive();
  }

  // renderSharePath 根据当前客户端与内容类型选择更新分享链接展示，只改 URL 不重新生成分享令牌。
  function renderSharePath() {
    if (!state.share) {
      return;
    }
    var target = el('shareTarget') ? el('shareTarget').value : '';
    var format = el('shareFormat') ? el('shareFormat').value : '';
    var full = '';
    if (state.share.path) {
      if (!target && !format) {
        full = publicShareOrigin() + state.share.path;
      } else {
        full = publicShareOrigin() + exportApplySelection(state.share.path, target, format);
      }
    }
    el('sharePath').value = full;
  }

  // syncShareSelection 规范分享弹窗的客户端与内容类型选择：自动识别仅允许 nodes，并同步中文提示。
  function syncShareSelection() {
    var target = el('shareTarget') ? el('shareTarget').value : '';
    var formatSelect = el('shareFormat');
    if (target === 'auto' && formatSelect && !formatSelect.value) {
      formatSelect.value = 'nodes';
    }
    var hint = el('shareSelectionHint');
    if (hint) {
      var text = '默认保持旧行为；选择客户端或内容类型后会追加 target 与 format 查询参数，只更新链接，不会重新生成分享令牌。分享链接不执行兼容性检查（不接受 check 参数），不兼容的选择在访问时会返回 422。';
      if (target === 'auto' && (!formatSelect || formatSelect.value !== 'nodes')) {
        text += ' 自动识别仅支持节点列表（nodes），当前选择在访问时会返回 422。';
      }
      hint.textContent = text;
    }
    renderSharePath();
    if (state.share && state.share.personalPath) {
      renderSharePersonal();
    }
  }

  // updateShareDialogState 同步专属分享弹窗的旧分享/个人链接区块、确认提示与按钮文案。
  function updateShareDialogState() {
    var share = state.share;
    if (!share) {
      return;
    }
    var context = share.context || {};
    var isCollection = context.kind === 'collection';
    var isFile = context.kind === 'files';
    var legacy = el('shareLegacyBlock');
    if (legacy) {
      legacy.hidden = isCollection;
    }
    var personal = el('sharePersonalWrap');
    if (personal) {
      personal.hidden = isFile;
    }
    var notice = el('shareNotice');
    if (notice) {
      var text = '打开窗口不会自动生成分享；只有点击“生成分享”才会创建，不会影响既有分享。';
      if (isCollection) {
        text = '组合订阅不使用旧分享接口：请使用个人长期链接，或到“分享与令牌”签发限时/限次令牌。';
      } else if (share.shared) {
        text = '已有分享链接：当前窗口不自动重发，替换旧链接前会要求明确确认。';
      }
      notice.textContent = text;
      notice.hidden = false;
    }
    var gen = el('regenerateShareBtn');
    if (gen) {
      gen.hidden = isCollection;
      gen.disabled = isCollection || !!share.busy;
      gen.textContent = share.shared || share.path ? '替换现有分享' : '生成分享';
    }
    var revoke = el('revokeShareBtn');
    if (revoke) {
      revoke.hidden = isCollection;
      revoke.disabled = isCollection || (!share.shared && !share.path) || !!share.busy;
    }
    var result = el('shareResult');
    if (result) {
      result.hidden = !share.path;
    }
  }

  function openShare(context) {
    clearShareSensitive();
    state.share = {
      context: context,
      path: '',
      shared: !!(context && context.shared),
      personalPath: '',
      busy: false,
      revoking: false,
      seq: state.shareSeq
    };
    el('shareTitle').textContent = '专属分享授权';
    el('shareSubtitle').textContent = context.name || context.title || '';
    var errorBox = el('shareError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    if (el('shareTarget')) {
      el('shareTarget').value = '';
    }
    if (el('shareFormat')) {
      el('shareFormat').value = '';
    }
    clearSharePersonalResult();
    syncShareSelection();
    updateShareDialogState();
    showDialog('shareDialog');
  }

  async function generateShare() {
    var share = state.share;
    if (!share || !share.context || share.busy) {
      return;
    }
    var context = share.context;
    if (context.kind === 'collection') {
      showToast('组合订阅请使用个人长期链接，或到“分享与令牌”签发令牌', 'error');
      return;
    }
    var errorBox = el('shareError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    if (share.shared || share.path) {
      var ok = await askConfirm('已有分享链接，替换后旧链接将立即失效。确定替换吗？', '确认替换');
      if (!ok || state.share !== share) {
        return;
      }
    }
    var epoch = state.sessionEpoch;
    var seq = (share.seq = (share.seq || 0) + 1);
    share.busy = true;
    updateShareDialogState();
    var pending = el('sharePending');
    if (pending) {
      pending.hidden = false;
    }
    var result = el('shareResult');
    if (result) {
      result.hidden = true;
    }
    try {
      var data = await request('/' + context.kind + '/' + encodeURIComponent(context.id) + '/share', { method: 'POST', body: {} });
      if (state.share !== share || epoch !== state.sessionEpoch || share.seq !== seq) {
        return;
      }
      share.path = data && typeof data.path === 'string' ? data.path : '';
      share.shared = true;
      if (pending) {
        pending.hidden = true;
      }
      if (state.backend && !state.backend.loaded) {
        await loadBackendMeta();
      }
      if (state.share !== share || epoch !== state.sessionEpoch || share.seq !== seq) {
        return;
      }
      renderSharePath();
      updateShareDialogState();
      showToast('分享链接已生成', 'success');
      loadView(state.view);
    } catch (error) {
      if (state.share !== share) {
        return;
      }
      if (pending) {
        pending.hidden = true;
      }
      handleError(error, errorBox);
    } finally {
      if (state.share === share) {
        share.busy = false;
        updateShareDialogState();
      }
    }
  }

  async function revokeShare() {
    var share = state.share;
    if (!share || !share.context) {
      return;
    }
    var context = share.context;
    if (context.kind === 'collection') {
      showToast('组合订阅不使用旧分享接口，请在个人长期链接中撤销', 'error');
      return;
    }
    var ok = await askConfirm('确定撤销该资源的分享？已分发的链接将立即失效。', '确认撤销');
    if (!ok || state.share !== share) {
      return;
    }
    var epoch = state.sessionEpoch;
    var errorBox = el('shareError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    try {
      await request('/' + context.kind + '/' + encodeURIComponent(context.id) + '/share', { method: 'DELETE' });
      if (state.share !== share || epoch !== state.sessionEpoch) {
        return;
      }
      share.path = '';
      share.shared = false;
      var pathInput = el('sharePath');
      if (pathInput) {
        pathInput.value = '';
      }
      var result = el('shareResult');
      if (result) {
        result.hidden = true;
      }
      updateShareDialogState();
      showToast('分享已撤销', 'success');
      loadView(state.view);
    } catch (error) {
      handleError(error, errorBox);
    }
  }

  // copySharePersonalLink 在显式点击时获取个人长期链接并复制同源客户端地址。
  async function copySharePersonalLink() {
    var share = state.share;
    if (!share || !share.context) {
      return false;
    }
    var epoch = state.sessionEpoch;
    var seq = (share.personalCopySeq = (share.personalCopySeq || 0) + 1);
    var errorBox = el('shareError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    try {
      var path = await requestPersonalLink(share.context);
      if (state.share !== share || epoch !== state.sessionEpoch || share.personalCopySeq !== seq) {
        return false;
      }
      var target = el('shareTarget') && el('shareTarget').value ? el('shareTarget').value : 'auto';
      var relative = personalLinkURL(path, target);
      if (!relative) {
        handleError(new ApiError(0, '服务端未返回可用的个人链接路径'), errorBox);
        return false;
      }
      share.personalPath = path;
      renderSharePersonal();
      var copied = await copyText(publicShareOrigin() + relative);
      if (state.share !== share || epoch !== state.sessionEpoch || share.personalCopySeq !== seq) {
        return false;
      }
      if (!copied) {
        setSharePersonalVisible(true);
        var input = el('sharePersonalPath');
        if (input && typeof input.select === 'function') {
          input.select();
        }
        if (errorBox) {
          errorBox.textContent = '浏览器拦截了自动复制，请手动选择并复制个人链接。';
          errorBox.hidden = false;
        }
      }
      return copied;
    } catch (error) {
      if (state.share === share && epoch === state.sessionEpoch) {
        handleError(error, errorBox);
      }
      return false;
    }
  }

  // toggleSharePersonalQr 在显式点击时获取个人链接并本地绘制二维码，再次点击只清理。
  async function toggleSharePersonalQr() {
    var share = state.share;
    if (!share || !share.context) {
      return false;
    }
    var wrap = el('sharePersonalQrWrap');
    if (wrap && !wrap.hidden) {
      clearSharePersonalQr();
      return false;
    }
    var epoch = state.sessionEpoch;
    var seq = (share.personalQrSeq = (share.personalQrSeq || 0) + 1);
    var errorBox = el('shareError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    try {
      var path = await requestPersonalLink(share.context);
      if (state.share !== share || epoch !== state.sessionEpoch || share.personalQrSeq !== seq) {
        return false;
      }
      var target = el('shareTarget') && el('shareTarget').value ? el('shareTarget').value : 'auto';
      var relative = personalLinkURL(path, target);
      if (!relative) {
        handleError(new ApiError(0, '服务端未返回可用的个人链接路径'), errorBox);
        return false;
      }
      share.personalPath = path;
      renderSharePersonal();
      if (!drawQrToCanvas('sharePersonalQrCanvas', 'sharePersonalQrWrap', publicShareOrigin() + relative, errorBox)) {
        return false;
      }
      setSharePersonalVisible(false);
      window.clearTimeout(state.maskTimers.sharePersonalQr);
      state.maskTimers.sharePersonalQr = window.setTimeout(function () {
        clearSharePersonalQr();
      }, SECRET_REVEAL_MS);
      return true;
    } catch (error) {
      if (state.share === share && epoch === state.sessionEpoch) {
        handleError(error, errorBox);
      }
      return false;
    }
  }

  // revokeSharePersonal 撤销个人长期链接前必须显式确认，再以同 JSON 调用 DELETE。
  async function revokeSharePersonal() {
    var share = state.share;
    if (!share || !share.context || share.revoking) {
      return false;
    }
    var body = personalLinkBody(share.context);
    if (!body) {
      showToast('当前资源不支持个人长期链接', 'error');
      return false;
    }
    var epoch = state.sessionEpoch;
    var ok = await askConfirm('确定撤销个人长期链接？撤销后所有使用该链接的客户端将立即失效。', '确认撤销');
    if (!ok || state.share !== share || epoch !== state.sessionEpoch) {
      return false;
    }
    share.revoking = true;
    var errorBox = el('shareError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    try {
      await request('/personal-links', { method: 'DELETE', body: body });
      if (state.share !== share || epoch !== state.sessionEpoch) {
        return false;
      }
      clearSharePersonalResult();
      updateShareDialogState();
      showToast('个人链接已撤销', 'success');
      return true;
    } catch (error) {
      if (state.share === share && epoch === state.sessionEpoch) {
        handleError(error, errorBox);
      }
      return false;
    } finally {
      if (state.share === share) {
        share.revoking = false;
      }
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

  function resetNodesState() {
    state.nodesSeq += 1;
    state.nodes = { open: false, resourceId: '', resourceName: '', page: 1, pageSize: 50, q: '', protocol: '', source: '', stage: '', steps: [], data: null };
  }

  function closeNodesDialog() {
    resetNodesState();
    closeDialog('nodesDialog');
  }

  function resetNodesSelect(selectId) {
    var select = el(selectId);
    if (!select) {
      return;
    }
    while (select.options.length > 1) {
      select.remove(1);
    }
    select.value = '';
  }

  function fillNodesSelect(selectId, values, labelFn) {
    var select = el(selectId);
    if (!select) {
      return;
    }
    var current = select.value;
    while (select.options.length > 1) {
      select.remove(1);
    }
    values.forEach(function (value) {
      var option = document.createElement('option');
      option.value = String(value);
      option.textContent = labelFn(value);
      select.appendChild(option);
    });
    select.value = current;
    if (select.value !== current) {
      select.value = '';
    }
  }

  function buildNodesQuery() {
    var params = ['page=' + encodeURIComponent(String(state.nodes.page)), 'pageSize=50'];
    if (state.nodes.q) {
      params.push('q=' + encodeURIComponent(state.nodes.q));
    }
    if (state.nodes.protocol) {
      params.push('protocol=' + encodeURIComponent(state.nodes.protocol));
    }
    if (state.nodes.source !== '') {
      params.push('source=' + encodeURIComponent(state.nodes.source));
    }
    if (state.nodes.stage) {
      params.push('stage=' + encodeURIComponent(state.nodes.stage));
    }
    return params.join('&');
  }

  function nodesCount(value) {
    var num = Number(value);
    return isFinite(num) ? String(num) : '0';
  }

  function renderNodesSummary(data) {
    var box = el('nodesSummary');
    clearNode(box);
    [['原始', data.raw], ['过滤移除', data.filtered], ['去重移除', data.duplicates], ['最终', data.final]].forEach(function (pair) {
      var row = make('div', 'metric-row');
      row.appendChild(make('span', '', pair[0]));
      row.appendChild(make('strong', '', nodesCount(pair[1])));
      box.appendChild(row);
    });
  }

  function escapeRegexLiteral(text) {
    return String(text).replace(/[.*+?^$(){}|\[\]\\]/g, '\\$&');
  }

  function exactExcludePattern(name) {
    return '^(?:' + escapeRegexLiteral(String(name || '').trim()) + ')$';
  }

  function appendExcludePattern(current, name) {
    var pattern = exactExcludePattern(name);
    if (pattern === '^(?:)$') {
      return typeof current === 'string' ? current : '';
    }
    var existing = typeof current === 'string' ? current : '';
    if (existing === '') {
      return pattern;
    }
    if (existing.indexOf(pattern) !== -1) {
      return existing;
    }
    return existing + '|' + pattern;
  }

  function renderNodesSteps(payload) {
    var box = el('nodesSteps');
    var select = el('nodesStageSelect');
    if (!box || !select) {
      return;
    }
    if (Array.isArray(payload.steps)) {
      state.nodes.steps = payload.steps.filter(function (step) {
        return step && typeof step === 'object' && typeof step.id === 'string' && step.id !== '';
      });
    }
    var steps = state.nodes.steps;
    while (select.options.length > 1) {
      select.remove(1);
    }
    steps.forEach(function (step) {
      var option = document.createElement('option');
      option.value = step.id;
      option.textContent = step.id + (step.enabled === false ? '（已停用）' : '（启用）');
      select.appendChild(option);
    });
    var matched = false;
    steps.forEach(function (step) {
      if (step.id === state.nodes.stage) {
        matched = true;
      }
    });
    if (matched) {
      select.value = state.nodes.stage;
    } else {
      state.nodes.stage = '';
      select.value = '';
    }
    clearNode(box);
    if (steps.length === 0) {
      box.hidden = true;
      el('nodesStageHint').hidden = true;
      return;
    }
    steps.forEach(function (step) {
      var card = make('div', 'nodes-step' + (step.id === state.nodes.stage ? ' active' : ''));
      card.appendChild(make('span', 'nodes-step-id', String(step.id)));
      card.appendChild(make('span', 'nodes-step-state', step.enabled === false ? '已停用' : '启用'));
      card.appendChild(make('span', 'nodes-step-count', '前 ' + nodesCount(step.before) + ' → 后 ' + nodesCount(step.after)));
      box.appendChild(card);
    });
    box.hidden = false;
    el('nodesStageHint').hidden = state.nodes.stage === '';
  }

  function appendNodesCell(row, label, value) {
    var cell = make('td', '', value);
    cell.setAttribute('data-label', label);
    row.appendChild(cell);
  }

  function renderNodesRows(nodes) {
    var body = el('nodesTableBody');
    clearNode(body);
    nodes.forEach(function (node) {
      var item = node && typeof node === 'object' ? node : {};
      var row = make('tr');
      var sourceNum = Number(item.source);
      appendNodesCell(row, '序号', item.index === undefined || item.index === null ? '—' : String(item.index));
      appendNodesCell(row, '名称', item.name === undefined || item.name === null || item.name === '' ? '未命名' : String(item.name));
      appendNodesCell(row, '协议', item.protocol ? String(item.protocol) : '未知');
      appendNodesCell(row, '来源', sourceNum === 0 || !isFinite(sourceNum) ? '未知' : String(sourceNum));
      appendNodesCell(row, '倍率', item.rate === undefined || item.rate === null || item.rate === '' ? '—' : String(item.rate));
      var actionCell = make('td');
      actionCell.setAttribute('data-label', '操作');
      var nodeName = item.name === undefined || item.name === null ? '' : String(item.name);
      var excludeBtn = button('排除此节点', 'ghost node-exclude-btn', function () {
        excludeNodeToEditor(nodeName);
      });
      excludeBtn.disabled = nodeName === '';
      actionCell.appendChild(excludeBtn);
      row.appendChild(actionCell);
      body.appendChild(row);
    });
  }

  function nodesTotalPages(data) {
    var total = Number(data && data.total);
    if (!isFinite(total) || total <= 0) {
      return 1;
    }
    var size = Number(data && data.pageSize);
    if (!isFinite(size) || size <= 0) {
      size = state.nodes.pageSize;
    }
    return Math.max(1, Math.ceil(total / size));
  }

  function renderNodesPagination(data) {
    var pagination = el('nodesPagination');
    var total = Number(data && data.total);
    if (!isFinite(total) || total <= 0) {
      pagination.hidden = true;
      return;
    }
    var page = Number(data.page) > 0 ? Number(data.page) : state.nodes.page;
    var totalPages = nodesTotalPages(data);
    state.nodes.page = page;
    el('nodesPageInfo').textContent = '第 ' + page + ' / ' + totalPages + ' 页 · 共 ' + total + ' 个节点';
    el('nodesPrevBtn').disabled = page <= 1;
    el('nodesNextBtn').disabled = page >= totalPages;
    pagination.hidden = false;
  }

  function renderNodes(data) {
    var payload = data && typeof data === 'object' ? data : {};
    var nodes = Array.isArray(payload.nodes) ? payload.nodes : [];
    var protocols = Array.isArray(payload.protocols) ? payload.protocols : [];
    var sources = Array.isArray(payload.sources) ? payload.sources : [];
    fillNodesSelect('nodesProtocolSelect', protocols, function (value) { return String(value); });
    fillNodesSelect('nodesSourceSelect', sources, function (value) { return Number(value) === 0 ? '未知来源' : '来源 ' + value; });
    state.nodes.protocol = el('nodesProtocolSelect').value;
    state.nodes.source = el('nodesSourceSelect').value;
    renderNodesSteps(payload);
    renderNodesSummary(payload);
    el('nodesState').hidden = true;
    el('nodesTableWrap').hidden = nodes.length === 0;
    el('nodesEmpty').hidden = nodes.length > 0;
    if (nodes.length === 0) {
      var hasFilter = state.nodes.q !== '' || state.nodes.protocol !== '' || state.nodes.source !== '';
      el('nodesEmpty').textContent = hasFilter ? '没有符合条件的节点。' : '暂无节点。';
      clearNode(el('nodesTableBody'));
    } else {
      renderNodesRows(nodes);
    }
    renderNodesPagination(payload);
  }

  async function loadNodes(page) {
    if (!state.nodes.open || !state.nodes.resourceId) {
      return;
    }
    state.nodes.page = page || 1;
    state.nodesSeq += 1;
    var seq = state.nodesSeq;
    var resourceId = state.nodes.resourceId;
    el('nodesError').hidden = true;
    el('nodesError').textContent = '';
    el('nodesState').textContent = '正在加载节点…';
    el('nodesState').hidden = false;
    el('nodesEmpty').hidden = true;
    el('nodesTableWrap').hidden = true;
    el('nodesPagination').hidden = true;
    try {
      var data = await request('/subscriptions/' + encodeURIComponent(resourceId) + '/nodes?' + buildNodesQuery());
      if (seq !== state.nodesSeq || !state.nodes.open || state.nodes.resourceId !== resourceId) {
        return;
      }
      state.nodes.data = data;
      renderNodes(data);
    } catch (error) {
      if (seq !== state.nodesSeq || !state.nodes.open || state.nodes.resourceId !== resourceId) {
        return;
      }
      el('nodesState').hidden = true;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      el('nodesError').textContent = '节点读取失败：' + describeError(error);
      el('nodesError').hidden = false;
    }
  }

  function openNodes(item) {
    if (!item || !item.id) {
      return;
    }
    resetNodesState();
    state.nodes.open = true;
    state.nodes.resourceId = item.id;
    state.nodes.resourceName = item.name || item.id;
    el('nodesTitle').textContent = '节点列表';
    el('nodesSubtitle').textContent = state.nodes.resourceName + ' · ' + item.id;
    el('nodesQueryInput').value = '';
    resetNodesSelect('nodesProtocolSelect');
    resetNodesSelect('nodesSourceSelect');
    resetNodesSelect('nodesStageSelect');
    clearNode(el('nodesSteps'));
    el('nodesSteps').hidden = true;
    el('nodesStageHint').hidden = true;
    state.nodes.stage = '';
    state.nodes.steps = [];
    clearNode(el('nodesSummary'));
    clearNode(el('nodesTableBody'));
    el('nodesError').hidden = true;
    el('nodesError').textContent = '';
    el('nodesState').textContent = '正在加载节点…';
    el('nodesState').hidden = false;
    el('nodesEmpty').hidden = true;
    el('nodesTableWrap').hidden = true;
    el('nodesPagination').hidden = true;
    showDialog('nodesDialog');
    loadNodes(1);
  }

  function submitNodesQuery(event) {
    if (event) {
      event.preventDefault();
    }
    if (!state.nodes.open) {
      return;
    }
    state.nodes.q = el('nodesQueryInput').value.trim();
    state.nodes.protocol = el('nodesProtocolSelect').value;
    state.nodes.source = el('nodesSourceSelect').value;
    state.nodes.stage = el('nodesStageSelect').value || '';
    loadNodes(1);
  }

  function resetNodesQuery() {
    if (!state.nodes.open) {
      return;
    }
    el('nodesQueryInput').value = '';
    resetNodesSelect('nodesProtocolSelect');
    resetNodesSelect('nodesSourceSelect');
    resetNodesSelect('nodesStageSelect');
    state.nodes.q = '';
    state.nodes.protocol = '';
    state.nodes.source = '';
    state.nodes.stage = '';
    loadNodes(1);
  }

  function changeNodesStage() {
    if (!state.nodes.open) {
      return;
    }
    state.nodes.stage = el('nodesStageSelect').value || '';
    loadNodes(1);
  }

  function findSubscriptionItem(id, name) {
    var items = state.items.subscriptions;
    for (var i = 0; i < items.length; i += 1) {
      if (items[i] && items[i].id === id) {
        return items[i];
      }
    }
    return { id: id, name: name };
  }

  async function excludeNodeToEditor(name) {
    var trimmed = typeof name === 'string' ? name.trim() : '';
    if (!trimmed || !state.nodes.resourceId) {
      return;
    }
    var item = findSubscriptionItem(state.nodes.resourceId, state.nodes.resourceName);
    state.pendingExclude = { resourceId: state.nodes.resourceId, name: trimmed };
    closeNodesDialog();
    await openEditor('subscriptions', item);
  }

  function changeNodesPage(delta) {
    if (!state.nodes.open) {
      return;
    }
    var data = state.nodes.data && typeof state.nodes.data === 'object' ? state.nodes.data : {};
    var totalPages = nodesTotalPages(data);
    var next = state.nodes.page + delta;
    if (next < 1 || next > totalPages) {
      return;
    }
    loadNodes(next);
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

  var STEP_FIELD_IDS = [
    ['filter', 'Filter'],
    ['rename', 'Rename'],
    ['deduplicate', 'Deduplicate'],
    ['template', 'Template'],
    ['sort', 'Sort'],
    ['script', 'Script']
  ];

  function applyDisabledSteps(prefix, disabled) {
    var list = Array.isArray(disabled) ? disabled : [];
    STEP_FIELD_IDS.forEach(function (pair) {
      var input = el(prefix + pair[1]);
      if (input) {
        input.checked = list.indexOf(pair[0]) === -1;
      }
    });
  }

  function readDisabledSteps(prefix) {
    var out = [];
    STEP_FIELD_IDS.forEach(function (pair) {
      var input = el(prefix + pair[1]);
      if (input && !input.checked) {
        out.push(pair[0]);
      }
    });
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

  function renderTemplateFileOptions(files, selectedId) {
    var select = el('specTemplateFile');
    if (!select) {
      return;
    }
    var list = Array.isArray(files) ? files : [];
    while (select.options.length > 1) {
      select.remove(1);
    }
    var found = selectedId === '';
    list.forEach(function (file) {
      if (!file || !file.id) {
        return;
      }
      var option = document.createElement('option');
      option.value = String(file.id);
      option.textContent = (file.name || '未命名文件') + ' · ' + file.id;
      select.appendChild(option);
      if (String(file.id) === selectedId) {
        found = true;
      }
    });
    if (!found && selectedId !== '') {
      var missing = document.createElement('option');
      missing.value = selectedId;
      missing.textContent = '缺失文件 · ' + selectedId;
      select.appendChild(missing);
    }
    select.value = selectedId;
    el('specTemplateFileMissing').hidden = found || selectedId === '';
  }

  function syncTemplateFileField() {
    var select = el('specTemplateFile');
    var inline = el('specTemplate');
    if (!select || !inline) {
      return;
    }
    var selected = select.value !== '';
    inline.disabled = selected;
    el('templateInlineField').classList.toggle('step-disabled', selected);
  }

  function applyPendingExclude(resourceId) {
    var pending = state.pendingExclude;
    state.pendingExclude = null;
    if (!pending || !resourceId || pending.resourceId !== resourceId) {
      return;
    }
    var input = el('specExclude');
    input.value = appendExcludePattern(input.value, pending.name);
    var hint = el('specExcludePending');
    if (hint) {
      hint.textContent = '已按精确名称追加待确认排除：' + pending.name + '（保存后生效，未自动保存）';
      hint.hidden = false;
    }
  }

  function fillEditor(kind, spec, item) {
    var isSubscription = kind === 'subscriptions';
    var saved = !!(item && item.id);
    resetEditorSecrets();
    el('editorTitle').textContent = item ? '编辑' + (isSubscription ? '订阅' : '文件') : '新建' + (isSubscription ? '订阅' : '文件');
    el('editorSubtitle').textContent = item ? '资源 ID：' + item.id : '填写资源信息，保存后即可预览与分享。';
    var data = spec || {};
    el('specName').value = typeof data.name === 'string' ? data.name : '';
    el('specSource').value = data.source === 'remote' ? 'remote' : 'local';
    el('specContent').value = typeof data.content === 'string' ? data.content : '';
    var urlsText = Array.isArray(data.urls) ? data.urls.join('\n') : '';
    var headers = data.headers && typeof data.headers === 'object' ? data.headers : {};
    var headersText = Object.keys(headers).length ? JSON.stringify(headers, null, 2) : '';
    state.editorSecrets.urls = { masked: saved && urlsText !== '', value: urlsText };
    state.editorSecrets.headers = { masked: saved && headersText !== '', value: headersText };
    renderEditorSecret('urls');
    renderEditorSecret('headers');
    var processing = data.processing && typeof data.processing === 'object' ? data.processing : {};
    el('specInclude').value = typeof processing.include === 'string' ? processing.include : '';
    el('specExclude').value = typeof processing.exclude === 'string' ? processing.exclude : '';
    el('specNameTemplate').value = typeof processing.nameTemplate === 'string' ? processing.nameTemplate : '';
    el('specDeduplicate').checked = !!processing.deduplicate;
    el('specSort').checked = !!processing.sort;
    var disabledSteps = Array.isArray(processing.disabledSteps) ? processing.disabledSteps : [];
    var stepFields = [
      ['filter', 'specStepFilter'],
      ['rename', 'specStepRename'],
      ['deduplicate', 'specStepDeduplicate'],
      ['template', 'specStepTemplate'],
      ['sort', 'specStepSort'],
      ['script', 'specStepScript']
    ];
    stepFields.forEach(function (pair) {
      var stepInput = el(pair[1]);
      if (stepInput) {
        stepInput.checked = disabledSteps.indexOf(pair[0]) === -1;
      }
    });
    el('specExcludePending').hidden = true;
    el('specExcludePending').textContent = '';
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
    var maxDropPercent = Number(refresh.maxDropPercent);
    el('specRefreshMaxDropPercent').value = Number.isInteger(maxDropPercent) && maxDropPercent >= 0 && maxDropPercent <= 99 ? String(maxDropPercent) : '0';
    var maxStaleSeconds = Number(refresh.maxStaleSeconds);
    el('specRefreshMaxStaleSeconds').value = Number.isInteger(maxStaleSeconds) && maxStaleSeconds >= 0 ? String(maxStaleSeconds) : '0';
    var chosen = Array.isArray(refresh.targets) && refresh.targets.length ? refresh.targets : ['shadowrocket', 'loon', 'egern'];
    var checks = el('specRefreshTargets').querySelectorAll('input[type="checkbox"]');
    for (var i = 0; i < checks.length; i += 1) {
      checks[i].checked = chosen.indexOf(checks[i].value) !== -1;
    }
    el('specScript').value = isSubscription && typeof data.script === 'string' ? data.script : '';
    el('specTemplate').value = isSubscription && typeof data.template === 'string' ? data.template : '';
    renderTemplateFileOptions(state.items.files, isSubscription && typeof data.templateFileId === 'string' ? data.templateFileId : '');
    syncTemplateFileField();
    el('editorError').hidden = true;
    el('editorError').textContent = '';
    syncEditorFields();
  }

  async function openEditor(kind, item) {
    var epoch = state.sessionEpoch;
    var record = { id: null, kind: kind, spec: { name: '', source: 'local', processing: {}, refresh: {} } };
    if (item && item.id) {
      try {
        var data = await request('/' + kind + '/' + encodeURIComponent(item.id));
        if (data && typeof data === 'object') {
          record = data;
        }
      } catch (error) {
        if (state.sessionEpoch !== epoch) {
          return;
        }
        state.pendingExclude = null;
        handleError(error);
        return;
      }
    }
    if (state.sessionEpoch !== epoch) {
      return;
    }
    if (kind === 'subscriptions') {
      try {
        var files = await request('/files');
        if (state.sessionEpoch !== epoch) {
          return;
        }
        state.items.files = normalizeList(files);
      } catch (ignored) {
        if (state.sessionEpoch !== epoch) {
          return;
        }
      }
    }
    state.editing = { kind: kind, id: item && item.id ? item.id : null, version: record.version || '', record: record };
    fillEditor(kind, record.spec || {}, item && item.id ? { id: item.id } : null);
    applyPendingExclude(record.id || (item && item.id ? item.id : ''));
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
      var urls = readEditorSecret('urls').split('\n').map(function (line) { return line.trim(); }).filter(Boolean);
      if (urls.length === 0) {
        throw new Error('请至少填写一个远程链接');
      }
      spec.urls = urls;
      var rawHeaders = readEditorSecret('headers').trim();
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
      var processing = {
        include: el('specInclude').value,
        exclude: el('specExclude').value,
        deduplicate: el('specDeduplicate').checked,
        sort: el('specSort').checked,
        rename: collectRenames('specRenameList')
      };
      var nameTemplate = el('specNameTemplate').value.trim();
      if (nameTemplate) {
        processing.nameTemplate = nameTemplate;
      }
      var disabledSteps = [];
      var stepFields = [
        ['filter', 'specStepFilter'],
        ['rename', 'specStepRename'],
        ['deduplicate', 'specStepDeduplicate'],
        ['template', 'specStepTemplate'],
        ['sort', 'specStepSort'],
        ['script', 'specStepScript']
      ];
      stepFields.forEach(function (pair) {
        var stepInput = el(pair[1]);
        if (stepInput && !stepInput.checked) {
          disabledSteps.push(pair[0]);
        }
      });
      if (disabledSteps.length > 0) {
        processing.disabledSteps = disabledSteps;
      }
      spec.processing = processing;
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
      var maxDropRaw = el('specRefreshMaxDropPercent').value.trim();
      var maxDropPercent = maxDropRaw === '' ? 0 : Number(maxDropRaw);
      if (!Number.isInteger(maxDropPercent) || maxDropPercent < 0 || maxDropPercent > 99) {
        throw new Error('节点降幅保护需为 0–99 的整数');
      }
      var maxStaleRaw = el('specRefreshMaxStaleSeconds').value.trim();
      var maxStaleSeconds = maxStaleRaw === '' ? 0 : Number(maxStaleRaw);
      if (!Number.isInteger(maxStaleSeconds) || maxStaleSeconds < 0) {
        throw new Error('回退缓存上限需为非负整数');
      }
      spec.refresh = {
        enabled: enabled,
        intervalSeconds: interval,
        targets: targets,
        maxDropPercent: maxDropPercent,
        maxStaleSeconds: maxStaleSeconds
      };
      spec.script = el('specScript').value;
      var templateFileId = el('specTemplateFile').value;
      if (templateFileId) {
        spec.templateFileId = templateFileId;
      } else {
        spec.template = el('specTemplate').value;
      }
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
      resetEditorSecrets();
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
      container.appendChild(make('p', 'muted', '暂无订阅，请先创建订阅。'));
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
    var baseGroup = JSON.parse(JSON.stringify(group));
    state.collectionEditing = { originalName: item && item.name ? item.name : null, group: baseGroup };
    el('collectionTitle').textContent = item ? '编辑组合订阅' : '新建组合订阅';
    el('collectionSubtitle').textContent = item ? '组合名称：' + item.name : '选择来源订阅并配置节点处理与脚本。';
    el('colName').value = group.name || '';
    renderCollectionSubscriptionOptions(group.subscriptions);
    var processing = group.processing && typeof group.processing === 'object' ? group.processing : {};
    el('colInclude').value = typeof processing.include === 'string' ? processing.include : '';
    el('colExclude').value = typeof processing.exclude === 'string' ? processing.exclude : '';
    el('colNameTemplate').value = typeof processing.nameTemplate === 'string' ? processing.nameTemplate : '';
    applyDisabledSteps('colStep', processing.disabledSteps);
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
    var base = state.collectionEditing && state.collectionEditing.group && typeof state.collectionEditing.group === 'object'
      ? JSON.parse(JSON.stringify(state.collectionEditing.group))
      : {};
    var processing = base.processing && typeof base.processing === 'object' && !Array.isArray(base.processing) ? base.processing : {};
    processing.include = el('colInclude').value;
    processing.exclude = el('colExclude').value;
    processing.deduplicate = el('colDeduplicate').checked;
    processing.sort = el('colSort').checked;
    processing.rename = collectRenames('colRenameList');
    var nameTemplate = el('colNameTemplate').value.trim();
    if (nameTemplate) {
      processing.nameTemplate = nameTemplate;
    } else {
      delete processing.nameTemplate;
    }
    var disabledSteps = readDisabledSteps('colStep');
    if (disabledSteps.length > 0) {
      processing.disabledSteps = disabledSteps;
    } else {
      delete processing.disabledSteps;
    }
    base.name = name;
    base.subscriptions = subscriptions;
    base.processing = processing;
    base.script = el('colScript').value;
    return base;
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

  function configCheckIssueRow(issue) {
    var isError = issue.severity === 'error';
    var line = Number(issue.line);
    var lineText = Number.isInteger(line) && line > 0 ? '第 ' + line + ' 行' : '第 1 行';
    var row = make('div', 'overview-item ' + (isError ? 'severity-error' : 'severity-warning'));
    row.appendChild(make('span', 'overview-label', lineText + ' · ' + (isError ? '错误' : '提示')));
    row.appendChild(make('span', 'overview-detail', typeof issue.message === 'string' && issue.message ? issue.message : '未知问题'));
    return row;
  }

  function renderConfigCheck(result) {
    var list = el('configCheckIssues');
    var stateBox = el('configCheckState');
    clearNode(list);
    var data = result && typeof result === 'object' ? result : {};
    var issues = Array.isArray(data.issues) ? data.issues : [];
    var valid = !!data.valid;
    el('configCheckStatus').textContent = valid ? '检查通过' : '检查未通过';
    if (issues.length === 0) {
      stateBox.textContent = valid ? '检查通过，未发现问题' : '检查未通过，但未返回具体问题';
      stateBox.hidden = false;
      return;
    }
    issues.forEach(function (issue) {
      if (issue && typeof issue === 'object') {
        list.appendChild(configCheckIssueRow(issue));
      }
    });
    var summary = (valid ? '检查通过（仅提示）' : '检查未通过') + ' · 共 ' + issues.length + ' 条问题';
    if (data.truncated) {
      summary += '，问题过多仅显示前 ' + issues.length + ' 条';
    }
    stateBox.textContent = summary;
    stateBox.hidden = false;
  }

  async function submitConfigCheck(event) {
    event.preventDefault();
    var err = el('configCheckError');
    err.hidden = true;
    err.textContent = '';
    var format = el('configCheckFormat').value === 'rules' ? 'rules' : 'mihomo';
    var content = el('configCheckContent').value;
    if (!content.trim()) {
      err.textContent = '请填写待检查内容';
      err.hidden = false;
      return;
    }
    var submit = el('configCheckSubmitBtn');
    submit.disabled = true;
    el('configCheckStatus').textContent = '正在检查…';
    try {
      var result = await request('/config-check', { method: 'POST', body: { format: format, content: content } });
      renderConfigCheck(result);
    } catch (error) {
      el('configCheckStatus').textContent = '检查失败';
      clearNode(el('configCheckIssues'));
      setListState('configCheckState', '检查失败', true);
      handleError(error, err);
    } finally {
      submit.disabled = false;
    }
  }

  function clearConfigCheck() {
    el('configCheckContent').value = '';
    el('configCheckError').hidden = true;
    el('configCheckError').textContent = '';
    el('configCheckStatus').textContent = '尚未检查';
    setListState('configCheckState', '尚未检查', true);
    clearNode(el('configCheckIssues'));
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

  function notifyChannelSummary(data) {
    var parts = [];
    parts.push(data.enabled ? '通知已启用' : '通知已禁用');
    parts.push(data.webhookConfigured ? 'Webhook 已配置' : 'Webhook 未配置');
    parts.push(data.telegramConfigured ? 'Telegram 已配置' : 'Telegram 未配置');
    parts.push('失败阈值 ' + String(data.threshold));
    return parts.join(' · ');
  }

  function renderNotifications(data) {
    var info = data && typeof data === 'object' ? data : {};
    state.notifications = {
      enabled: !!info.enabled,
      webhookConfigured: !!info.webhookConfigured,
      telegramConfigured: !!info.telegramConfigured,
      threshold: Number(info.threshold) || 3
    };
    var status = el('notifyStatus');
    if (status) {
      status.textContent = notifyChannelSummary(state.notifications);
    }
    el('notifyEnabled').checked = state.notifications.enabled;
    el('notifyThreshold').value = String(state.notifications.threshold);
  }

  async function loadNotifications() {
    var seq = state.seq.notifySeq;
    var errorBox = el('notifyError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    try {
      var data = await request('/notifications');
      if (seq !== state.seq.notifySeq) {
        return;
      }
      renderNotifications(data);
    } catch (error) {
      if (seq !== state.seq.notifySeq) {
        return;
      }
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      errorBox.textContent = describeError(error);
      errorBox.hidden = false;
    }
  }

  function buildNotifyPayload() {
    var threshold = Number(el('notifyThreshold').value);
    if (!Number.isInteger(threshold) || threshold < 1 || threshold > 6) {
      throw new ApiError(400, '通知阈值需为 1–6 的整数');
    }
    var payload = { enabled: !!el('notifyEnabled').checked, threshold: threshold };
    var webhook = el('notifyWebhookUrl').value.trim();
    var token = el('notifyTelegramToken').value.trim();
    var chatId = el('notifyTelegramChatId').value.trim();
    if (webhook) {
      payload.webhookUrl = webhook;
    }
    if (token) {
      payload.telegramBotToken = token;
    }
    if (chatId) {
      payload.telegramChatId = chatId;
    }
    var hasChannel = state.notifications.webhookConfigured || state.notifications.telegramConfigured || !!webhook || (!!token && !!chatId);
    if (payload.enabled && !hasChannel) {
      throw new ApiError(400, '启用通知前至少配置一个渠道');
    }
    return payload;
  }

  async function submitNotifySettings(event) {
    event.preventDefault();
    var errorBox = el('notifyError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    var seq = state.seq.notifySeq;
    var payload;
    try {
      payload = buildNotifyPayload();
    } catch (error) {
      handleError(error, errorBox);
      return;
    }
    var btn = el('notifySaveBtn');
    btn.disabled = true;
    try {
      var data = await request('/notifications', { method: 'PATCH', body: payload });
      if (seq !== state.seq.notifySeq) {
        return;
      }
      clearNotifySensitive();
      renderNotifications(data);
      showToast('通知设置已保存', 'success');
    } catch (error) {
      if (seq !== state.seq.notifySeq) {
        return;
      }
      handleError(error, errorBox);
    } finally {
      btn.disabled = false;
    }
  }

  async function clearNotifyChannel(kind) {
    var isWebhook = kind === 'webhook';
    var label = isWebhook ? 'Webhook 地址' : 'Telegram 凭据';
    var ok = await askConfirm('确认清除' + label + '？显式清除后该渠道将不再可用。', '确认清除');
    if (!ok) {
      return;
    }
    var seq = state.seq.notifySeq;
    var errorBox = el('notifyError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    var payload = isWebhook ? { webhookUrl: '' } : { telegramBotToken: '', telegramChatId: '' };
    try {
      var data = await request('/notifications', { method: 'PATCH', body: payload });
      if (seq !== state.seq.notifySeq) {
        return;
      }
      clearNotifySensitive();
      renderNotifications(data);
      showToast(label + '已清除', 'success');
    } catch (error) {
      if (seq !== state.seq.notifySeq) {
        return;
      }
      handleError(error, errorBox);
    }
  }

  function deviceHealthRate(item) {
    if (!item || !item.checks) {
      return '—';
    }
    return Math.round((item.successes / item.checks) * 100) + '%';
  }

  function deviceHealthHistoryTable(history) {
    var wrap = make('div', 'health-history');
    var head = make('div', 'health-day-row health-head');
    head.appendChild(make('span', '', '日期'));
    head.appendChild(make('span', '', '检查'));
    head.appendChild(make('span', '', '成功'));
    head.appendChild(make('span', '', '中位延迟'));
    wrap.appendChild(head);
    var rows = Array.isArray(history) ? history : [];
    for (var i = 0; i < rows.length; i += 1) {
      var day = rows[i] || {};
      var row = make('div', 'health-day-row');
      row.appendChild(make('span', '', day.day || '—'));
      row.appendChild(make('span', '', String(day.checks || 0)));
      row.appendChild(make('span', '', String(day.successes || 0)));
      row.appendChild(make('span', '', String(day.medianMs || 0) + ' ms'));
      wrap.appendChild(row);
    }
    return wrap;
  }

  function createDeviceHealthItem(item) {
    var card = make('article', 'resource-card');
    var head = make('div', 'card-head');
    var titleWrap = make('div', 'card-title-wrap');
    titleWrap.appendChild(make('h2', 'card-title', item.name || '未命名设备'));
    var badges = make('div', 'card-badges');
    badges.appendChild(make('span', 'badge', '7 天统计'));
    titleWrap.appendChild(badges);
    head.appendChild(titleWrap);
    card.appendChild(head);
    var meta = make('dl', 'card-meta');
    meta.appendChild(metaRow('设备 ID', item.id || '—'));
    meta.appendChild(metaRow('最近上报', item.lastSeenAt ? formatTime(item.lastSeenAt) : '从未上报'));
    meta.appendChild(metaRow('检查 / 成功', String(item.checks || 0) + ' / ' + String(item.successes || 0)));
    meta.appendChild(metaRow('成功率', deviceHealthRate(item)));
    meta.appendChild(metaRow('中位延迟', String(item.medianMs || 0) + ' ms'));
    card.appendChild(meta);
    card.appendChild(deviceHealthHistoryTable(item.history));
    var actions = make('div', 'card-actions');
    actions.appendChild(button('撤销设备', 'danger', function () { revokeDeviceHealth(item.id, item.name); }));
    card.appendChild(actions);
    return card;
  }

  function renderDeviceHealth(items) {
    var list = el('deviceHealthList');
    var stateBox = el('deviceHealthListState');
    clearNode(list);
    state.deviceHealth = Array.isArray(items) ? items : [];
    if (!state.deviceHealth.length) {
      stateBox.textContent = '暂无设备健康记录';
      stateBox.hidden = false;
      return;
    }
    stateBox.hidden = true;
    stateBox.textContent = '';
    for (var i = 0; i < state.deviceHealth.length; i += 1) {
      list.appendChild(createDeviceHealthItem(state.deviceHealth[i]));
    }
  }

  async function loadDeviceHealth() {
    var seq = state.seq.deviceHealthSeq;
    var stateBox = el('deviceHealthListState');
    stateBox.hidden = false;
    stateBox.textContent = '正在加载设备健康…';
    try {
      var data = await request('/health-devices');
      if (seq !== state.seq.deviceHealthSeq) {
        return;
      }
      renderDeviceHealth(data);
    } catch (error) {
      if (seq !== state.seq.deviceHealthSeq) {
        return;
      }
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      stateBox.textContent = '读取失败：' + describeError(error);
      stateBox.hidden = false;
    }
  }

  async function submitDeviceHealth(event) {
    event.preventDefault();
    var errorBox = el('deviceHealthError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    var name = el('deviceHealthName').value.trim();
    if (!name) {
      errorBox.textContent = '请填写设备名称';
      errorBox.hidden = false;
      return;
    }
    var seq = state.seq.deviceHealthSeq;
    var btn = el('deviceHealthCreateBtn');
    btn.disabled = true;
    try {
      var data = await request('/health-devices', { method: 'POST', body: { name: name } });
      if (seq !== state.seq.deviceHealthSeq) {
        return;
      }
      state.deviceHealthIssued = data || null;
      el('deviceHealthResultValue').value = data && data.token ? data.token : '';
      el('deviceHealthResultWrap').hidden = !(data && data.token);
      el('deviceHealthName').value = '';
      showToast('设备令牌已签发，明文仅显示一次', 'success');
      await loadDeviceHealth();
    } catch (error) {
      if (seq !== state.seq.deviceHealthSeq) {
        return;
      }
      handleError(error, errorBox);
    } finally {
      btn.disabled = false;
    }
  }

  async function revokeDeviceHealth(id, name) {
    if (!id) {
      return;
    }
    var ok = await askConfirm('确认撤销设备“' + (name || id) + '”的健康反馈令牌？撤销后该设备无法继续上报。', '确认撤销');
    if (!ok) {
      return;
    }
    var seq = state.seq.deviceHealthSeq;
    try {
      await request('/health-devices/' + encodeURIComponent(String(id)), { method: 'DELETE' });
      if (seq !== state.seq.deviceHealthSeq) {
        return;
      }
      if (state.deviceHealthIssued && state.deviceHealthIssued.id === id) {
        clearDeviceHealthSensitive();
      }
      showToast('设备令牌已撤销', 'success');
      await loadDeviceHealth();
    } catch (error) {
      if (seq !== state.seq.deviceHealthSeq) {
        return;
      }
      handleError(error, el('deviceHealthError'));
    }
  }

  function normalizePasskeys(data) {
    if (!Array.isArray(data)) {
      return [];
    }
    return data.filter(function (item) {
      return item && typeof item === 'object' && typeof item.id === 'string' && item.id;
    });
  }

  function passkeySupported() {
    return typeof window !== 'undefined' &&
      !!window.PublicKeyCredential &&
      typeof window.PublicKeyCredential.parseCreationOptionsFromJSON === 'function' &&
      typeof window.PublicKeyCredential.parseRequestOptionsFromJSON === 'function' &&
      typeof window.PublicKeyCredential.prototype.toJSON === 'function' &&
      !!navigator.credentials &&
      typeof navigator.credentials.create === 'function' &&
      typeof navigator.credentials.get === 'function';
  }

  function isPasskeyCancel(error) {
    return !!(error && (error.name === 'NotAllowedError' || error.name === 'AbortError'));
  }

  function syncPasskeyLoginUI() {
    var btn = el('passkeyLoginBtn');
    var hint = el('passkeyLoginHint');
    if (!passkeySupported()) {
      if (btn) {
        btn.disabled = true;
      }
      if (hint) {
        hint.textContent = '当前浏览器不支持通行密钥（WebAuthn），请保留管理密钥登录。';
      }
    }
  }

  function renderPasskeys(items) {
    var list = el('passkeyList');
    var statusBox = el('passkeyStatus');
    clearNode(list);
    state.passkeys = normalizePasskeys(items);
    if (!state.passkeys.length) {
      statusBox.textContent = '尚未注册通行密钥';
      statusBox.hidden = false;
      return;
    }
    statusBox.hidden = true;
    statusBox.textContent = '';
    state.passkeys.forEach(function (item) {
      var card = make('article', 'resource-card');
      var head = make('div', 'card-head');
      var titleWrap = make('div');
      titleWrap.appendChild(make('h2', 'card-title', item.name || '未命名通行密钥'));
      var badges = make('div', 'card-badges');
      badges.appendChild(make('span', 'badge shared', '主管理'));
      titleWrap.appendChild(badges);
      head.appendChild(titleWrap);
      card.appendChild(head);
      var meta = make('dl', 'card-meta');
      meta.appendChild(metaRow('密钥 ID', item.id || '—'));
      meta.appendChild(metaRow('注册时间', formatTime(item.createdAt)));
      card.appendChild(meta);
      var actions = make('div', 'card-actions');
      actions.appendChild(button('撤销通行密钥', 'danger', function () { revokePasskey(item); }));
      card.appendChild(actions);
      list.appendChild(card);
    });
  }

  async function loadPasskeys(silent) {
    var seq = state.seq.passkeySeq;
    var statusBox = el('passkeyStatus');
    if (!silent) {
      statusBox.hidden = false;
      statusBox.textContent = '正在加载通行密钥…';
    }
    state.loading.passkeys = true;
    try {
      var data = await request('/passkeys');
      if (seq !== state.seq.passkeySeq) {
        return;
      }
      state.loading.passkeys = false;
      renderPasskeys(data);
    } catch (error) {
      if (seq !== state.seq.passkeySeq) {
        return;
      }
      state.loading.passkeys = false;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      statusBox.textContent = '读取失败：' + describeError(error);
      statusBox.hidden = false;
    }
  }

  async function revokePasskey(item) {
    if (!item || !item.id) {
      return;
    }
    var errorBox = el('passkeyError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    var ok = await askConfirm('确定撤销通行密钥“' + (item.name || item.id) + '”？撤销后该设备无法再用通行密钥登录。', '确认撤销');
    if (!ok) {
      return;
    }
    try {
      await request('/passkeys/' + encodeURIComponent(item.id), { method: 'DELETE' });
      showToast('通行密钥已撤销', 'success');
      await loadPasskeys(true);
    } catch (error) {
      handleError(error, errorBox);
    }
  }

  async function submitPasskeyRegister(event) {
    event.preventDefault();
    var errorBox = el('passkeyError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    var name = el('passkeyName').value.trim();
    var adminKey = el('passkeyAdminKey').value.trim();
    // 重新输入的管理密钥读取后立即清空，仅用于本次注册请求，不保存到任何浏览器存储。
    el('passkeyAdminKey').value = '';
    if (!name) {
      errorBox.textContent = '请填写通行密钥名称';
      errorBox.hidden = false;
      return;
    }
    if (!adminKey) {
      errorBox.textContent = '请重新输入管理密钥';
      errorBox.hidden = false;
      return;
    }
    if (!passkeySupported()) {
      errorBox.textContent = '当前浏览器不支持通行密钥（WebAuthn）';
      errorBox.hidden = false;
      return;
    }
    var btn = el('passkeyRegisterBtn');
    btn.disabled = true;
    try {
      var begin = await request('/passkeys/register/begin', { method: 'POST', body: { name: name, key: adminKey } });
      adminKey = '';
      if (!begin || !begin.challengeId || !begin.publicKey) {
        throw new ApiError(400, '服务端未返回有效的注册参数');
      }
      var options = window.PublicKeyCredential.parseCreationOptionsFromJSON(begin.publicKey);
      var credential;
      try {
        credential = await navigator.credentials.create({ publicKey: options });
      } catch (createError) {
        if (isPasskeyCancel(createError)) {
          errorBox.textContent = '已取消通行密钥注册';
          errorBox.hidden = false;
          return;
        }
        throw createError;
      }
      if (!credential || typeof credential.toJSON !== 'function') {
        throw new ApiError(400, '浏览器未返回可用的通行密钥凭据');
      }
      await request('/passkeys/register/finish', {
        method: 'POST',
        body: { challengeId: begin.challengeId, credential: credential.toJSON() }
      });
      showToast('通行密钥已注册', 'success');
      el('passkeyName').value = '';
      await loadPasskeys(true);
    } catch (error) {
      if (isPasskeyCancel(error)) {
        errorBox.textContent = '已取消通行密钥注册';
        errorBox.hidden = false;
        return;
      }
      handleError(error, errorBox);
    } finally {
      btn.disabled = false;
      adminKey = '';
    }
  }

  async function submitPasskeyLogin() {
    clearAuthError();
    var btn = el('passkeyLoginBtn');
    if (!passkeySupported()) {
      showAuthError('当前浏览器不支持通行密钥（WebAuthn），请保留管理密钥登录');
      return;
    }
    btn.disabled = true;
    var remember = !!(el('rememberLogin') && el('rememberLogin').checked);
    try {
      var begin = await request('/passkeys/login/begin', { method: 'POST', body: {} });
      if (!begin || !begin.challengeId || !begin.publicKey) {
        throw new ApiError(400, '服务端未返回有效的登录参数');
      }
      var options = window.PublicKeyCredential.parseRequestOptionsFromJSON(begin.publicKey);
      var credential;
      try {
        credential = await navigator.credentials.get({ publicKey: options });
      } catch (getError) {
        if (isPasskeyCancel(getError)) {
          showAuthError('已取消通行密钥登录');
          return;
        }
        throw getError;
      }
      if (!credential || typeof credential.toJSON !== 'function') {
        throw new ApiError(400, '浏览器未返回可用的通行密钥凭据');
      }
      await request('/passkeys/login/finish', {
        method: 'POST',
        body: { challengeId: begin.challengeId, credential: credential.toJSON(), remember: remember }
      });
      el('apiKeyInput').value = '';
      await probeSession();
      showWorkbench();
    } catch (error) {
      if (isPasskeyCancel(error)) {
        showAuthError('已取消通行密钥登录');
      } else if (error && error.status === 401) {
        showAuthError(describeError(error));
      } else {
        handleError(error, el('authError'));
      }
    } finally {
      btn.disabled = false;
    }
  }

  // auditActorLabel 将操作审计中的操作者角色转换为中文显示。
  function auditActorLabel(actor) {
    if (actor === 'admin') {
      return '管理员';
    }
    if (actor === 'automation') {
      return '自动化';
    }
    return actor ? String(actor) : '未知来源';
  }

  // renderAudit 渲染操作审计列表，覆盖加载中、失败与空态。
  function renderAudit() {
    var list = el('auditList');
    if (!list) {
      return;
    }
    clearNode(list);
    var audit = state.audit;
    if (audit.loading) {
      setListState('auditListState', '正在加载操作审计…', true);
      return;
    }
    if (audit.error) {
      setListState('auditListState', '操作审计加载失败：' + audit.error, true);
      return;
    }
    var items = Array.isArray(audit.items) ? audit.items.slice() : [];
    if (items.length === 0) {
      setListState('auditListState', '暂无操作审计记录。', true);
      return;
    }
    setListState('auditListState', '', false);
    items.sort(function (left, right) {
      return String(right && right.at ? right.at : '').localeCompare(String(left && left.at ? left.at : ''));
    });
    items.forEach(function (item) {
      var row = make('article', 'audit-item');
      var head = make('div', 'audit-head');
      var method = item && item.method ? String(item.method).toUpperCase() : '';
      head.appendChild(make('span', 'badge local', method || '请求'));
      head.appendChild(make('span', 'audit-action', item && item.action ? String(item.action) : '未知操作'));
      var status = Number(item && item.status);
      var ok = Number.isFinite(status) && status >= 200 && status < 400;
      head.appendChild(make('span', 'audit-status ' + (ok ? 'ok' : 'fail'), Number.isFinite(status) ? String(status) : '—'));
      row.appendChild(head);
      var meta = make('div', 'audit-meta');
      meta.appendChild(make('span', '', formatTime(item && item.at)));
      meta.appendChild(make('span', '', auditActorLabel(item && item.actor)));
      row.appendChild(meta);
      list.appendChild(row);
    });
  }

  // loadAudit 按需读取最近操作审计；force 为真时忽略已加载结果强制刷新。
  async function loadAudit(force) {
    if (!force && state.audit.loaded) {
      return;
    }
    var seq = state.audit.seq + 1;
    state.audit.seq = seq;
    state.audit.loading = true;
    state.audit.error = '';
    renderAudit();
    try {
      var data = await request('/audit');
      if (state.audit.seq !== seq) {
        return;
      }
      state.audit.items = data && Array.isArray(data.items) ? data.items : [];
      state.audit.loading = false;
      state.audit.loaded = true;
      state.audit.error = '';
      renderAudit();
    } catch (error) {
      if (state.audit.seq !== seq) {
        return;
      }
      state.audit.loading = false;
      state.audit.loaded = true;
      if (error && error.status === 401) {
        lockSession(describeError(error));
        return;
      }
      state.audit.error = describeError(error);
      renderAudit();
    }
  }

  async function loadSystem() {
    var errorBox = el('systemError');
    errorBox.hidden = true;
    errorBox.textContent = '';
    loadNotifications();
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
    var auditPanel = el('systemGroupAudit');
    if (auditPanel && auditPanel.open) {
      loadAudit(false);
    }
    renderBackend(false);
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

  // resetRestorePreview 关闭恢复预检对话框并释放挂起确认，退出登录时立即失效。
  function resetRestorePreview() {
    var pending = state.restore;
    state.restore = null;
    state.restoreSeq += 1;
    closeDialog('restorePreviewDialog');
    if (pending && pending.confirm) {
      var resolve = pending.confirm;
      pending.confirm = null;
      resolve(false);
    }
    var errorBox = el('restorePreviewError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    var input = el('restoreFile');
    if (input) {
      input.value = '';
    }
  }

  // finishRestorePreview 结束恢复预检确认，向等待中的恢复流程返回用户选择。
  function finishRestorePreview(ok) {
    var pending = state.restore;
    closeDialog('restorePreviewDialog');
    if (pending && pending.confirm) {
      var resolve = pending.confirm;
      pending.confirm = null;
      resolve(ok);
    }
  }

  // showRestorePreview 渲染预检差异并等待用户在对话框中确认或取消。
  function showRestorePreview(preview) {
    var data = preview && typeof preview === 'object' ? preview : {};
    var fields = { restorePreviewSubscriptions: data.subscriptions, restorePreviewFiles: data.files, restorePreviewAdded: data.added, restorePreviewChanged: data.changed, restorePreviewRemoved: data.removed, restorePreviewUnchanged: data.unchanged };
    Object.keys(fields).forEach(function (id) {
      var node = el(id);
      if (node) {
        node.textContent = String(Number(fields[id]) || 0);
      }
    });
    var fingerprint = el('restorePreviewFingerprint');
    if (fingerprint) {
      fingerprint.textContent = typeof data.fingerprint === 'string' ? data.fingerprint : '';
    }
    var errorBox = el('restorePreviewError');
    if (errorBox) {
      errorBox.hidden = true;
      errorBox.textContent = '';
    }
    showDialog('restorePreviewDialog');
    return new Promise(function (resolve) {
      if (state.restore) {
        state.restore.confirm = resolve;
      } else {
        resolve(false);
      }
    });
  }

  async function restoreBackup(file) {
    if (!file) {
      return;
    }
    if (file.size > 64 * 1024 * 1024) {
      showToast('备份文件超过 64 MiB', 'error');
      el('restoreFile').value = '';
      return;
    }
    var seq = state.restoreSeq + 1;
    state.restoreSeq = seq;
    var epoch = state.sessionEpoch;
    state.restore = { file: file, seq: seq, confirm: null };
    var btn = el('chooseRestoreBtn');
    if (btn) {
      btn.disabled = true;
    }
    try {
      var preview = await request('/restore/preview', { method: 'POST', rawBody: file, contentType: 'application/gzip' });
      if (state.restoreSeq !== seq || state.sessionEpoch !== epoch) {
        return;
      }
      var ok = await showRestorePreview(preview);
      if (state.restoreSeq !== seq || state.sessionEpoch !== epoch) {
        return;
      }
      if (!ok) {
        state.restore = null;
        el('restoreFile').value = '';
        return;
      }
      var data = await request('/restore', { method: 'POST', rawBody: file, contentType: 'application/gzip' });
      if (state.restoreSeq !== seq || state.sessionEpoch !== epoch) {
        return;
      }
      state.restore = null;
      showToast('已恢复 ' + (data && data.restored !== undefined ? data.restored : 0) + ' 个资源', 'success');
      el('restoreFile').value = '';
      await loadSystem();
      loadView(state.view === 'system' ? 'system' : state.view);
    } catch (error) {
      if (state.restoreSeq !== seq || state.sessionEpoch !== epoch) {
        return;
      }
      state.restore = null;
      el('restoreFile').value = '';
      handleError(error, el('systemError'));
      showToast('恢复预检或恢复失败，已取消操作：' + describeError(error), 'error');
    } finally {
      if (btn) {
        btn.disabled = false;
      }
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
    renderCounts();
    switchView('overview', true);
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
    try {
      await request('/auth/login', {
        method: 'POST',
        body: { key: raw, remember: remember }
      });
      el('apiKeyInput').value = '';
      await probeSession();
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

  // probeSession 使用已有主权限的订阅列表接口探测会话是否有效，替代旧空间接口。
  async function probeSession() {
    await request('/subscriptions');
  }

  async function restoreSession() {
    try {
      await probeSession();
      state.key = '';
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

  function bindEvents() {
    el('authForm').addEventListener('submit', submitAuth);
    el('passkeyLoginBtn').addEventListener('click', submitPasskeyLogin);
    el('toggleKeyBtn').addEventListener('click', toggleKeyVisibility);
    el('lockBtn').addEventListener('click', function () { lockSession(''); });
    el('toggleBackendKeyBtn').addEventListener('click', toggleBackendVisible);
    el('toggleBackendUrlBtn').addEventListener('click', toggleBackendVisible);
    el('specUrlsToggleBtn').addEventListener('click', function () { toggleEditorSecret('urls'); });
    el('specHeadersToggleBtn').addEventListener('click', function () { toggleEditorSecret('headers'); });
    document.addEventListener('visibilitychange', function () {
      if (document.hidden) {
        hideGlobalSecrets();
      }
    });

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
          } else if (id === 'restorePreviewDialog') {
            finishRestorePreview(false);
          } else if (id === 'exportDialog') {
            closeExportDialog();
          } else if (id === 'clientDialog') {
            closeClientDialog();
          } else if (id === 'shareDialog') {
            closeShareDialog();
          } else {
            closeDialog(id);
          }
        });
      })(closeButtons[j]);
    }

    el('backendLoadBtn').addEventListener('click', loadBackend);
    var accessPanel = el('systemGroupAccess');
    if (accessPanel) {
      accessPanel.addEventListener('toggle', function () {
        if (accessPanel.open) {
          loadBackend();
        }
      });
    }
    el('versionRefreshBtn').addEventListener('click', loadVersions);
    el('versionsDialog').addEventListener('close', function () {
      state.versions = null;
      state.versionsSeq += 1;
    });
    el('nodesQueryForm').addEventListener('submit', submitNodesQuery);
    el('nodesStageSelect').addEventListener('change', changeNodesStage);
    el('nodesResetBtn').addEventListener('click', resetNodesQuery);
    el('nodesPrevBtn').addEventListener('click', function () { changeNodesPage(-1); });
    el('nodesNextBtn').addEventListener('click', function () { changeNodesPage(1); });
    el('nodesDialog').addEventListener('close', resetNodesState);
    el('editorDialog').addEventListener('close', function () {
      resetEditorSecrets();
      state.pendingExclude = null;
    });
    el('specTemplateFile').addEventListener('change', syncTemplateFileField);
    el('specTemplateGoFilesBtn').addEventListener('click', function () {
      closeDialog('editorDialog');
      switchView('files', false);
      showToast('请在文件管理中新建本地文件保存模板，或点击“历史”回滚版本', 'success');
    });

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
    el('previewFormat').addEventListener('change', function () {
      if (state.preview) {
        state.preview.format = el('previewFormat').value;
        loadPreview(false);
      }
    });
    el('reloadPreviewBtn').addEventListener('click', function () { loadPreview(true); });
    el('copyPreviewBtn').addEventListener('click', function () { copyText(el('previewText').textContent); });
    el('copyShareBtn').addEventListener('click', function () { copyText(el('sharePath').value); });
    el('regenerateShareBtn').addEventListener('click', generateShare);
    el('revokeShareBtn').addEventListener('click', revokeShare);
    el('shareTarget').addEventListener('change', syncShareSelection);
    el('shareFormat').addEventListener('change', syncShareSelection);
    el('clientModeLink').addEventListener('click', function () { setClientMode('link'); });
    el('clientModeQr').addEventListener('click', function () { setClientMode('qr'); });
    var clientOptionIds = ['clientOptUnsupported', 'clientOptPretty', 'clientOptNoFlow', 'clientOptWebPreview'];
    for (var coi = 0; coi < clientOptionIds.length; coi += 1) {
      var optionBox = el(clientOptionIds[coi]);
      if (optionBox) {
        optionBox.addEventListener('change', function () {
          hideClientFallback();
          clearClientQr();
        });
      }
    }
    document.addEventListener('keydown', function (event) {
      if (event.key !== 'Escape') {
        return;
      }
      var openDialogs = document.querySelectorAll('dialog[open]');
      if (openDialogs.length === 0) {
        closeAllCardLayers();
      }
    });
    el('clientFallbackSelectBtn').addEventListener('click', function () {
      var input = el('clientFallbackLink');
      if (input && typeof input.select === 'function') {
        input.select();
      }
    });
    el('clientAdvancedBtn').addEventListener('click', function () {
      if (!state.client) {
        return;
      }
      var context = state.client.context;
      closeClientDialog();
      openExport(context);
    });
    el('clientShareBtn').addEventListener('click', function () {
      if (!state.client) {
        return;
      }
      var context = state.client.context;
      closeClientDialog();
      openShare(context);
    });
    el('clientDialog').addEventListener('close', function () {
      var dialog = el('clientDialog');
      if (!dialog || !dialog.open) {
        clearClientSensitive();
      }
    });
    el('sharePersonalToggleBtn').addEventListener('click', function () {
      setSharePersonalVisible(el('sharePersonalPath').type !== 'text');
    });
    el('sharePersonalCopyBtn').addEventListener('click', copySharePersonalLink);
    el('sharePersonalQrBtn').addEventListener('click', toggleSharePersonalQr);
    el('sharePersonalRevokeBtn').addEventListener('click', revokeSharePersonal);
    el('shareDialog').addEventListener('close', function () {
      var dialog = el('shareDialog');
      if (!dialog || !dialog.open) {
        clearShareSensitive();
      }
    });

    el('exportTarget').addEventListener('change', handleExportSelectionChange);
    el('exportFormat').addEventListener('change', handleExportSelectionChange);
    el('exportCheckBtn').addEventListener('click', runExportCheck);
    el('exportPreviewBtn').addEventListener('click', loadExportPreview);
    el('exportDownloadBtn').addEventListener('click', downloadExport);
    el('exportForm').addEventListener('submit', function (event) {
      event.preventDefault();
      runExportCheck();
    });
    el('exportGrantMode').addEventListener('change', function () {
      syncExportGrantFields();
      handleExportGrantAuthChange();
    });
    var grantAuthIds = ['exportGrantDurationValue', 'exportGrantDurationUnit', 'exportGrantCount', 'exportGrantDatetime', 'exportGrantDeviceName', 'exportGrantAlias'];
    for (var egi = 0; egi < grantAuthIds.length; egi += 1) {
      var authInput = el(grantAuthIds[egi]);
      if (authInput) {
        authInput.addEventListener('input', handleExportGrantAuthChange);
        authInput.addEventListener('change', handleExportGrantAuthChange);
      }
    }
    el('exportGrantGenerateBtn').addEventListener('click', issueExportGrant);
    el('exportGrantCopyBtn').addEventListener('click', function () { copyText(el('exportGrantPath').value); });
    el('exportGrantToggleBtn').addEventListener('click', function () {
      setExportGrantVisible(el('exportGrantPath').type !== 'text');
    });
    el('exportGrantQrBtn').addEventListener('click', toggleExportGrantQr);
    el('exportGrantRevokeBtn').addEventListener('click', revokeExportGrant);
    el('exportDialog').addEventListener('close', function () {
      var dialog = el('exportDialog');
      if (!dialog || !dialog.open) {
        clearExportSensitive();
      }
    });

    el('tokenForm').addEventListener('submit', submitToken);
    el('tokenMode').addEventListener('change', syncTokenFields);
    el('tokenType').addEventListener('change', syncTokenFields);
    el('tokenRefreshBtn').addEventListener('click', function () { loadTokens(false); });
    el('sessionRefreshBtn').addEventListener('click', function () { loadSessions(false); });
    el('apiTokenForm').addEventListener('submit', submitApiToken);
    el('apiTokenKind').addEventListener('change', syncApiTokenResourceOptions);
    el('apiTokenRefreshBtn').addEventListener('click', function () { loadApiTokens(false); });
    el('accessLogRefreshBtn').addEventListener('click', function () { loadAccessLog(false); });
    el('notifyForm').addEventListener('submit', submitNotifySettings);
    el('notifyRefreshBtn').addEventListener('click', loadNotifications);
    el('notifyClearWebhookBtn').addEventListener('click', function () { clearNotifyChannel('webhook'); });
    el('notifyClearTelegramBtn').addEventListener('click', function () { clearNotifyChannel('telegram'); });
    el('deviceHealthForm').addEventListener('submit', submitDeviceHealth);
    el('deviceHealthRefreshBtn').addEventListener('click', loadDeviceHealth);
    el('deviceHealthCopyBtn').addEventListener('click', function () { copyText(el('deviceHealthResultValue').value); });
    el('apiTokenCopyBtn').addEventListener('click', function () { copyText(el('apiTokenResultValue').value); });
    el('apiTokenRevokeBtn').addEventListener('click', function () { revokeApiToken(state.apiTokenIssued); });
    el('tokenCopyResultBtn').addEventListener('click', function () { copyText(el('tokenResultValue').value); });
    el('tokenShortCopyBtn').addEventListener('click', function () { copyText(el('tokenShortValue').value); });
    el('tokenShortToggleBtn').addEventListener('click', function () {
      setTokenShortVisible(el('tokenShortValue').type !== 'text');
    });
    el('tokenPathCopyBtn').addEventListener('click', function () { copyText(el('tokenPathValue').value); });
    el('tokenPathToggleBtn').addEventListener('click', function () {
      setTokenPathVisible(el('tokenPathValue').type !== 'text');
    });
    el('tokenPathQrBtn').addEventListener('click', toggleTokenPathQr);
    el('restorePreviewConfirmBtn').addEventListener('click', function () { finishRestorePreview(true); });
    el('restorePreviewCancelBtn').addEventListener('click', function () { finishRestorePreview(false); });
    el('restorePreviewDialog').addEventListener('close', function () {
      if (state.restore && state.restore.confirm) {
        var resolve = state.restore.confirm;
        state.restore.confirm = null;
        resolve(false);
      }
    });
    var auditPanel = el('systemGroupAudit');
    if (auditPanel) {
      auditPanel.addEventListener('toggle', function () {
        if (auditPanel.open) {
          loadAudit(false);
        }
      });
    }
    el('auditRefreshBtn').addEventListener('click', function () { loadAudit(true); });
    el('tokenRevokeResultBtn').addEventListener('click', function () { revokeToken(el('tokenResultValue').value, false); });
    el('revokeTokenBtn').addEventListener('click', function () { revokeToken(el('revokeTokenInput').value.trim(), false); });

    el('overviewRefreshBtn').addEventListener('click', function () { loadOverview(false); });
    var gotoButtons = document.querySelectorAll('[data-goto]');
    for (var g = 0; g < gotoButtons.length; g += 1) {
      (function (btn) {
        btn.addEventListener('click', function () {
          switchView(btn.getAttribute('data-goto'), false);
        });
      })(gotoButtons[g]);
    }
    el('configCheckForm').addEventListener('submit', submitConfigCheck);
    el('configCheckClearBtn').addEventListener('click', clearConfigCheck);

    el('systemRefreshBtn').addEventListener('click', loadSystem);
    el('passkeyForm').addEventListener('submit', submitPasskeyRegister);
    el('passkeyRefreshBtn').addEventListener('click', function () { loadPasskeys(false); });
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
    el('copyBackendKeyBtn').addEventListener('click', function () { copyText(el('backendKeyInput').value); });
    el('saveBackendKeyBtn').addEventListener('click', saveBackendKey);
    el('rotateBackendKeyBtn').addEventListener('click', rotateBackendKey);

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
  syncPasskeyLoginUI();
  renderBackend(false);
  restoreSession();
})();
