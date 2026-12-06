'use strict';

const byId = (id) => document.getElementById(id);
const targets = [...document.querySelectorAll('input[name="client"]')];
const sessionToken = document.querySelector('meta[name="aixim-session"]')?.content;
const names = { codex: 'Codex', claude: 'Claude Code' };
const form = byId('configuration');
const keyField = byId('key');
const modelField = byId('model');
const pathField = byId('target-path');
const status = byId('status');
const controls = {
  detect: byId('detect'),
  check: byId('check'),
  install: byId('install'),
  apply: byId('apply'),
  open: byId('open'),
  restore: byId('restore'),
  restoreYes: byId('restore-yes'),
  restoreNo: byId('restore-no'),
  browseTarget: byId('browse-target'),
  resetTarget: byId('reset-target'),
  usePath: byId('use-path'),
  targetCandidates: byId('target-candidates'),
  manualTarget: byId('manual-target-details')
};
const endpoints = {
  codex: 'https://api.aixim.cc/v1',
  claude: 'https://api.aixim.cc'
};
let clients = new Map();
let selected = '';
let models = [];
let modelsTargetId = '';
let busy = false;
let restoreConfirm = false;
let detected = false;
let platform = '';
let environment = 'native';
let revision = 0;
const sourceNames = {
  process_env: '进程环境变量',
  launchd: 'launchd 启动配置',
  shell: 'Shell 环境',
  windows_user: 'Windows 当前用户配置',
  official_default: '官方默认位置',
  manual: '手动指定的位置',
  previous: '上次已配置的位置'
};
const applied = new Set();

function showStatus(message, kind = '') {
  status.textContent = message;
  status.dataset.kind = kind;
}

function clearModels() {
  models = [];
  modelsTargetId = '';
  modelField.replaceChildren(new Option('请先检查可用模型', ''));
}

function clearSensitiveState() {
  keyField.value = '';
  clearModels();
  pathField.value = '';
  restoreConfirm = false;
}

function invalidateCurrentLocation() {
  const client = clients.get(selected);
  if (client) clients.set(selected, { ...client, location: null, canConfigure: false, canRestore: false, canOpen: false, launchHint: '' });
  if (selected) applied.delete(selected);
  clearSensitiveState();
}

function locationPath(location) {
  return location?.resolvedPath || location?.path || '';
}

function sameLocation(left, right) {
  if (!left || !right) return false;
  if (left.targetId && right.targetId && left.targetId !== right.targetId) return false;
  const a = locationPath(left), b = locationPath(right);
  if (a && b && a !== b) return false;
  return Boolean((left.targetId && right.targetId && left.targetId === right.targetId) || (a && b && a === b));
}

function sourceLabel(source) {
  return sourceNames[source] || '其他来源';
}

function fileState(exists) {
  return exists === true ? '文件已存在' : exists === false ? '文件尚不存在' : '文件状态未知';
}

function currentLocation() {
  return clients.get(selected)?.location || null;
}

function locationReady(client) {
  return client?.location?.state === 'ready' && Boolean(client.location.targetId);
}

function configurationReady(client) {
  return Boolean(locationReady(client) && client?.canConfigure === true);
}

function environmentLabel() {
  const platforms = { darwin: 'macOS', windows: 'Windows', linux: 'Linux' };
  const platformName = platforms[platform] || '未知平台';
  return environment === 'wsl' ? `${platformName} · WSL` : `${platformName} · 原生环境`;
}

function describeLocation(client) {
  const location = client?.location;
  if (!location) return '尚未检测到配置位置。';
  if (location.state === 'ready' && location.targetId && client?.canConfigure === true) return '已确认可配置位置';
  if (location.state === 'ready' && location.targetId) return '路径已解析，但尚未满足安全配置条件。';
  if (location.state === 'choose') return '检测到多个候选位置，请先选择一个。';
  if (location.state === 'blocked') return '暂时无法确认可安全写入的位置。';
  return '配置位置尚未确认。';
}

function appendText(parent, tag, text, className = '') {
  const element = document.createElement(tag);
  if (className) element.className = className;
  element.textContent = text;
  parent.append(element);
  return element;
}

function renderCandidates(location) {
  const list = controls.targetCandidates;
  list.replaceChildren();
  const candidates = Array.isArray(location?.candidates) ? location.candidates : [];
  list.hidden = candidates.length === 0 || !['choose', 'blocked'].includes(location?.state);
  for (const candidate of candidates) {
    const item = document.createElement('li');
    const heading = document.createElement('div');
    appendText(heading, 'strong', candidate.name || sourceLabel(candidate.source));
    const choose = document.createElement('button');
    choose.type = 'button';
    choose.className = 'secondary';
    choose.textContent = '使用此位置';
    choose.dataset.candidateId = typeof candidate.id === 'string' ? candidate.id : '';
    choose.disabled = busy || candidate.selectable !== true || !choose.dataset.candidateId;
    heading.append(choose);
    item.append(heading);
    appendText(item, 'code', candidate.path || '未提供路径');
    if (candidate.resolvedPath && candidate.resolvedPath !== candidate.path) {
      appendText(item, 'p', `实际解析路径：${candidate.resolvedPath}`);
    }
    appendText(item, 'p', `${sourceLabel(candidate.source)} · ${fileState(candidate.exists)}`);
    if (candidate.evidence) appendText(item, 'p', `判据：${candidate.evidence}`);
    if (candidate.reason) appendText(item, 'p', candidate.reason);
    if (candidate.canRestore === true) appendText(item, 'p', '此位置有可恢复配置');
    list.append(item);
  }
}

function render() {
  const client = clients.get(selected);
  const location = client?.location;
  const candidates = Array.isArray(location?.candidates) ? location.candidates : [];
  const hasSelectableCandidate = candidates.some(candidate => candidate?.selectable === true);
  const hasExistingCandidate = candidates.some(candidate => candidate?.selectable === true && candidate.exists === true);
  const canConfigure = configurationReady(client);
  const canRestore = locationReady(client) && client?.canRestore === true;
  const canOpen = locationReady(client) && client?.canOpen === true && (applied.has(selected) || canRestore);
  const missing = detected && Boolean(selected) && client?.installed === false && !canConfigure &&
    !location?.exists && !hasExistingCandidate && (!location || location.state === 'blocked' || location.source === 'official_default');
  const showInstall = detected && Boolean(selected) && client?.installed === false && (missing || canConfigure || hasExistingCandidate);
  const modelsReady = Boolean(models.length && modelsTargetId && modelsTargetId === location?.targetId);
  for (const radio of targets) {
    const entry = clients.get(radio.value);
    radio.checked = radio.value === selected;
    radio.disabled = busy;
    byId(radio.value + '-detail').textContent = detected
      ? entry?.installed ? '已安装' : entry?.canConfigure ? '可配置' : '未检测到'
      : busy ? '检测中…' : '检测未完成';
  }
  byId('endpoint').querySelector('code').textContent = endpoints[selected] || 'https://api.aixim.cc';
  byId('location-section').hidden = !detected || !selected;
  byId('environment-detail').textContent = environmentLabel() + (environment === 'wsl' ? '。仅使用下方显示的位置，不自动跨到 Windows 主机。' : '。');
  byId('location-state').textContent = describeLocation(client);
  byId('location-reason').textContent = location?.reason || '';
  byId('location-reason').hidden = !location?.reason;
  byId('location-launch-hint').textContent = locationReady(client) && client.launchHint ? client.launchHint : '';
  byId('location-launch-hint').hidden = !(locationReady(client) && client.launchHint);
  byId('location-details').hidden = !location;
  byId('location-path').textContent = location?.path || '未提供';
  byId('resolved-row').hidden = !location?.resolvedPath || location.resolvedPath === location.path;
  byId('location-resolved').textContent = location?.resolvedPath || '';
  byId('location-source').textContent = sourceLabel(location?.source);
  byId('evidence-row').hidden = !location?.evidence;
  byId('location-evidence').textContent = location?.evidence || '';
  byId('location-exists').textContent = fileState(location?.exists);
  byId('restore-row').hidden = client?.canRestore !== true;
  const warnings = byId('location-warnings');
  warnings.replaceChildren();
  const locationWarnings = Array.isArray(location?.warnings) ? location.warnings : [];
  for (const warning of locationWarnings) appendText(warnings, 'li', warning);
  warnings.hidden = locationWarnings.length === 0;
  renderCandidates(location);
  controls.browseTarget.hidden = !selected || !client;
  controls.browseTarget.textContent = location?.state === 'ready' ? '更换位置' : '选择文件夹';
  controls.browseTarget.disabled = busy || !selected || !client;
  controls.resetTarget.hidden = !location || location.source === 'official_default';
  controls.resetTarget.disabled = busy || !selected;
  controls.usePath.disabled = busy || !selected || !pathField.value.trim();
  controls.manualTarget.hidden = !selected || !client;
  byId('install-row').hidden = !showInstall;
  byId('install-hint').textContent = !showInstall ? '' : canConfigure
    ? `可继续配置。如尚未安装 ${names[selected]}，可打开官方下载页。`
    : hasExistingCandidate
      ? `请选择已检测到的位置继续配置。如尚未安装 ${names[selected]}，可打开官方下载页。`
    : `安装 ${names[selected]} 后，返回此处重新检测。`;
  controls.install.className = canConfigure || hasExistingCandidate ? 'quiet' : 'secondary';
  byId('result').hidden = !canRestore && !canOpen;
  byId('restore-confirm').hidden = !restoreConfirm || !canRestore;
  controls.open.hidden = !canOpen;
  controls.restore.hidden = !canRestore || restoreConfirm;
  controls.detect.disabled = busy;
  controls.install.disabled = busy || !showInstall;
  controls.check.disabled = busy || !canConfigure || !keyField.value.trim();
  byId('key-section').hidden = !canConfigure;
  byId('model-section').hidden = !canConfigure;
  byId('apply-section').hidden = !canConfigure;
  modelField.disabled = busy || !modelsReady;
  keyField.disabled = busy;
  controls.apply.disabled = busy || !canConfigure || !modelsReady || !models.includes(modelField.value) || !keyField.value.trim();
  controls.open.disabled = busy;
  controls.restore.disabled = busy;
  controls.restoreYes.disabled = busy;
  controls.restoreNo.disabled = busy;
  form.setAttribute('aria-busy', String(busy));
}

async function request(path, payload) {
  if (!sessionToken) throw new Error('本机配置会话已失效，请重新打开 AIXIM 配置工具。');
  const options = { cache: 'no-store', redirect: 'error', headers: { 'X-AIXIM-Session': sessionToken } };
  if (payload) {
    options.method = 'POST';
    options.headers['Content-Type'] = 'application/json';
    options.body = JSON.stringify(payload);
  }
  let response;
  try {
    response = await fetch('/api/' + path, options);
  } catch {
    throw new Error('无法连接本机配置工具。请确认窗口仍在运行后重试。');
  }
  const result = await response.json().catch(() => null);
  if (!response.ok || !result) {
    const secret = payload?.key || keyField.value.trim();
    const detail = typeof result?.error === 'string' ? result.error : '';
    const cleaned = detail.split(sessionToken).join('••••');
    const safe = secret ? cleaned.split(secret).join('••••') : cleaned;
    const error = new Error(safe || `本机工具返回错误（${response.status}）。`);
    error.status = response.status;
    throw error;
  }
  return result;
}

async function run(message, task) {
  if (busy) return;
  busy = true;
  showStatus(message);
  render();
  try {
    await task();
  } catch (error) {
    if (error?.status === 409) {
      const oldClientId = selected;
      const oldLocation = currentLocation();
      clearSensitiveState();
      const expectedRevision = ++revision;
      let refreshed = false;
      try { refreshed = await readStatus(expectedRevision); } catch { /* The old location must remain invalid. */ }
      if (!refreshed) invalidateCurrentLocation();
      else if (!sameLocation(oldLocation, clients.get(oldClientId)?.location)) applied.delete(oldClientId);
      showStatus(refreshed
        ? `${error.message} 已重新读取配置位置，请核对后重试。`
        : `${error.message} 当前配置位置已失效，请重新检测。`, 'error');
      return;
    }
    showStatus(error.message, 'error');
  } finally {
    busy = false;
    render();
  }
}

async function readStatus(expectedRevision = revision) {
  const result = await request('status');
  if (expectedRevision !== revision) return false;
  if (!Array.isArray(result.clients)) throw new Error('无法读取本机客户端状态。');
  clients = new Map(result.clients.filter((entry) => entry && Object.hasOwn(names, entry.id)).map((entry) => [entry.id, entry]));
  platform = typeof result.platform === 'string' ? result.platform : '';
  environment = result.environment === 'wsl' ? 'wsl' : 'native';
  detected = true;
  if (selected && !clients.has(selected)) selected = '';
  const installed = [...clients.values()].filter((entry) => entry.installed);
  const configurable = [...clients.values()].filter((entry) => entry.canConfigure === true && locationReady(entry));
  if (!selected && configurable.length === 1) selected = configurable[0].id;
  if (!selected && installed.length === 1) selected = installed[0].id;
  if (!configurationReady(clients.get(selected))) clearModels();
  return true;
}

async function perform(action, payload) {
  const result = await request(action, payload);
  if (result.ok !== true) throw new Error('本机工具未确认操作完成。');
}

function describeSelection() {
  if (!selected) return '请选择要配置的客户端。';
  const client = clients.get(selected);
  if (!client?.installed && !client?.canConfigure) return `未检测到 ${names[selected]} 或可用配置位置。`;
  if (!locationReady(client)) return client?.location?.reason || describeLocation(client);
  if (!client.canConfigure) return client?.location?.reason || describeLocation(client);
  return '粘贴 API Key 后，检查可用模型。';
}

function scan() {
  if (busy) return;
  const oldClient = clients.get(selected);
  const oldLocation = oldClient?.location;
  const oldClientId = selected;
  const expectedRevision = ++revision;
  applied.clear();
  clearSensitiveState();
  clients = new Map();
  detected = false;
  platform = '';
  environment = 'native';
  showStatus('正在检测客户端与配置位置…');
  render();
  return run('正在检测客户端…', async () => {
    const fresh = await readStatus(expectedRevision);
    if (!fresh) return;
    const nextLocation = clients.get(oldClientId)?.location;
    const refreshedClient = clients.get(oldClientId);
    if (oldClientId && (!sameLocation(oldLocation, nextLocation) || !configurationReady(refreshedClient))) applied.delete(oldClientId);
    showStatus(describeSelection());
  });
}

async function checkModels() {
  if (controls.check.disabled) return;
  const clientId = selected;
  const client = clients.get(clientId);
  const targetId = client?.location?.targetId;
  const expectedRevision = revision;
  if (!configurationReady(client) || !targetId) return;
  clearModels();
  const key = keyField.value.trim();
  await run('正在检查可用模型…', async () => {
    const response = await request('models', { client: clientId, key, targetId });
    if (expectedRevision !== revision || selected !== clientId) return;
    if (response.targetId !== targetId) {
      clearSensitiveState();
      const refreshRevision = ++revision;
      try { await readStatus(refreshRevision); } catch { /* The model result is stale; the user can redetect. */ }
      showStatus('模型目录对应的位置已变化。请确认位置后重新检查。', 'error');
      return;
    }
    if (!Array.isArray(response.models)) throw new Error('目录响应无法读取。');
    models = [...new Set(response.models.filter((id) => typeof id === 'string' && id.trim() && !id.includes(key)))];
    modelsTargetId = targetId;
    if (!models.length) {
      modelField.replaceChildren(new Option('没有兼容模型', ''));
      showStatus(`此密钥没有可用于 ${names[clientId]} 的模型，请检查密钥所属分组。`, 'error');
      return;
    }
    modelField.replaceChildren(...models.map((id) => new Option(id, id)));
    showStatus(`已找到 ${models.length} 个可用模型。`, 'success');
  });
}

function statusSnapshot() {
  return { message: status.textContent || '', kind: status.dataset.kind || '' };
}

function restoreStatus(snapshot) {
  showStatus(snapshot.message, snapshot.kind);
}

function locationDescription(location) {
  if (!location) return '未返回配置位置';
  const path = location.path || location.resolvedPath || '未提供路径';
  if (location.path && location.resolvedPath && location.path !== location.resolvedPath) {
    return `${location.path}（实际解析到 ${location.resolvedPath}）`;
  }
  return path;
}

function applyTargetResponse(clientId, result, previousLocation, previousStatus) {
  if (result.cancelled === true && !result.location) {
    restoreStatus(previousStatus);
    return;
  }
  if (!result.location || typeof result.location !== 'object') throw new Error('本机工具未返回配置位置。');
  const same = sameLocation(previousLocation, result.location);
  const old = clients.get(clientId) || {};
  const updated = {
    ...old,
    location: result.location,
    canConfigure: result.canConfigure === true,
    canRestore: result.canRestore === true,
    canOpen: result.canOpen === true,
    launchHint: typeof result.launchHint === 'string' ? result.launchHint : ''
  };
  clients.set(clientId, updated);
  const preserveInputs = same && configurationReady(updated);
  if (!preserveInputs) {
    revision++;
    clearSensitiveState();
    applied.delete(clientId);
    showStatus(configurationReady(updated)
      ? `已切换到 ${names[clientId]} 的新位置。请重新检查模型。`
      : describeSelection(), configurationReady(updated) ? '' : 'error');
  } else {
    restoreStatus(previousStatus);
  }
}

async function changeTarget(payload, busyMessage) {
  if (busy || !selected) return;
  const clientId = selected;
  const previousLocation = clients.get(clientId)?.location;
  const previousStatus = statusSnapshot();
  const expectedRevision = revision;
  await run(busyMessage, async () => {
    const result = await request('target', { client: clientId, ...payload });
    if (expectedRevision !== revision || selected !== clientId) return;
    applyTargetResponse(clientId, result, previousLocation, previousStatus);
  });
}

for (const radio of targets) {
  radio.addEventListener('change', () => {
    if (busy || !radio.checked || selected === radio.value) return;
    selected = radio.value;
    revision++;
    applied.clear();
    clearSensitiveState();
    showStatus(describeSelection());
    render();
  });
}
controls.targetCandidates.addEventListener('click', (event) => {
  const button = event.target.closest('button[data-candidate-id]');
  if (!button || button.disabled || !button.dataset.candidateId) return;
  void changeTarget({ candidateId: button.dataset.candidateId }, `正在确认 ${names[selected]} 配置位置…`);
});
controls.browseTarget.addEventListener('click', () => {
  void changeTarget({ browse: true }, '正在打开文件夹选择器…');
});
controls.resetTarget.addEventListener('click', () => {
  void changeTarget({ reset: true }, '正在重置为自动检测的位置…');
});
controls.usePath.addEventListener('click', () => {
  const path = pathField.value.trim();
  if (!path || controls.usePath.disabled) return;
  void changeTarget({ path }, '正在确认手动指定的位置…');
});
pathField.addEventListener('input', render);
keyField.addEventListener('input', () => {
  clearModels();
  showStatus(describeSelection());
  render();
});
modelField.addEventListener('change', render);
controls.detect.addEventListener('click', scan);
controls.check.addEventListener('click', checkModels);
controls.install.addEventListener('click', () => run('正在打开官方下载页…', async () => {
  const clientId = selected;
  await perform('install', { client: clientId });
  showStatus(`已打开 ${names[clientId]} 官方下载页。安装后可返回重新检测。`, 'success');
}));

form.addEventListener('submit', (event) => {
  event.preventDefault();
  if (controls.apply.disabled) return;
  const clientId = selected;
  const client = clients.get(clientId);
  const location = client?.location;
  const targetId = location?.targetId;
  const locationText = locationDescription(location);
  const model = modelField.value;
  const key = keyField.value.trim();
  const expectedRevision = revision;
  void run(`正在应用 ${names[clientId]} 配置…`, async () => {
    await perform('apply', { client: clientId, targetId, key, model });
    if (expectedRevision !== revision || selected !== clientId) return;
    keyField.value = '';
    clearModels();
    restoreConfirm = false;
    applied.add(clientId);
    try {
      await readStatus(expectedRevision);
      if (!sameLocation(location, clients.get(clientId)?.location)) applied.delete(clientId);
      showStatus(`已将 ${names[clientId]} 配置为使用 ${model}，写入位置：${locationText}。如果客户端正在运行，请按所示位置正常启动。`, 'success');
    } catch {
      showStatus(`已将 ${names[clientId]} 配置写入 ${locationText}。位置状态未能刷新，请重新检测。`, 'success');
    }
  });
});

controls.open.addEventListener('click', () => {
  if (controls.open.disabled) return;
  const clientId = selected;
  const targetId = clients.get(clientId)?.location?.targetId;
  const locationText = locationDescription(clients.get(clientId)?.location);
  void run(`正在打开 ${names[clientId]}…`, async () => {
    await perform('open', { client: clientId, targetId });
    showStatus(`已请求打开 ${names[clientId]}，对应位置：${locationText}。`, 'success');
  });
});
controls.restore.addEventListener('click', () => {
  if (controls.restore.disabled) return;
  restoreConfirm = true;
  render();
  controls.restoreYes.focus();
});
controls.restoreNo.addEventListener('click', () => {
  restoreConfirm = false;
  render();
  controls.restore.focus();
});
controls.restoreYes.addEventListener('click', () => {
  if (controls.restoreYes.disabled) return;
  const clientId = selected;
  const location = clients.get(clientId)?.location;
  const targetId = location?.targetId;
  const locationText = locationDescription(location);
  const expectedRevision = revision;
  void run(`正在恢复 ${names[clientId]} 配置…`, async () => {
    await perform('restore', { client: clientId, targetId });
    if (expectedRevision !== revision || selected !== clientId) return;
    clearSensitiveState();
    applied.delete(clientId);
    restoreConfirm = false;
    try {
      await readStatus(expectedRevision);
      showStatus(`已恢复 ${names[clientId]} 的上次配置，位置：${locationText}。`, 'success');
    } catch {
      showStatus(`已恢复 ${names[clientId]} 在 ${locationText} 的上次配置。位置状态未能刷新，请重新检测。`, 'success');
    }
  });
});

render();
void scan();
