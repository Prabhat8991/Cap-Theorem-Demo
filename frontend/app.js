const nodesInput = document.getElementById('nodes');
const targetNode = document.getElementById('target-node');
const partitionNode = document.getElementById('partition-node');
const blockedPeers = document.getElementById('blocked-peers');
const statusGrid = document.getElementById('status-grid');
const eventsBody = document.getElementById('events');
const logView = document.getElementById('log');

function log(msg) {
  const line = `[${new Date().toLocaleTimeString()}] ${msg}`;
  logView.textContent = `${line}\n${logView.textContent}`.trim();
}

function nodeList() {
  return nodesInput.value
    .split(',')
    .map((s) => s.trim().replace(/\/$/, ''))
    .filter(Boolean);
}

async function call(url, method = 'GET', body) {
  const res = await fetch(url, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: body ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) {
    const text = await res.text();
    throw new Error(`${method} ${url} failed: ${res.status} ${text}`);
  }
  return res.json();
}

function syncNodeSelectors() {
  const nodes = nodeList();
  targetNode.innerHTML = '';
  partitionNode.innerHTML = '';
  nodes.forEach((n) => {
    targetNode.add(new Option(n, n));
    partitionNode.add(new Option(n, n));
  });
  autofillBlockedPeers();
}

function autofillBlockedPeers() {
  const selected = partitionNode.value;
  blockedPeers.value = nodeList().filter((n) => n !== selected).join(',');
}

async function refresh() {
  const nodes = nodeList();
  syncNodeSelectors();
  const states = await Promise.all(
    nodes.map(async (n) => {
      try {
        return await call(`${n}/status`);
      } catch (err) {
        return { node: n, error: err.message, store: {} };
      }
    })
  );

  statusGrid.innerHTML = states
    .map((s) => {
      if (s.error) {
        return `<div class="card"><h3>${s.node}</h3><span class="badge danger">UNREACHABLE</span><div>${s.error}</div></div>`;
      }
      const modeClass = s.mode === 'CP' ? 'warn' : 'ok';
      const partClass = s.partitioned ? 'danger' : 'ok';
      return `
        <div class="card">
          <h3>${s.node}</h3>
          <span class="badge ${modeClass}">Mode ${s.mode}</span>
          <span class="badge ${partClass}">${s.partitioned ? 'Partitioned' : 'Healthy'}</span>
          <div><strong>Blocked:</strong> ${(s.blocked_peers || []).join(', ') || '-'}</div>
          <div><strong>Store:</strong> <code>${JSON.stringify(s.store || {})}</code></div>
        </div>
      `;
    })
    .join('');

  await refreshEvents(nodes[0]);
}

async function refreshEvents(nodeUrl) {
  if (!nodeUrl) return;
  try {
    const data = await call(`${nodeUrl}/events`);
    eventsBody.innerHTML = (data.events || [])
      .map(
        (e) => `<tr>
          <td>${e.id}</td>
          <td>${e.node}</td>
          <td>${e.type}</td>
          <td>${e.key || ''}</td>
          <td>${e.value || ''}</td>
          <td>${e.details || ''}</td>
          <td>${new Date(e.created_at).toLocaleString()}</td>
        </tr>`
      )
      .join('');
  } catch (err) {
    log(`events fetch failed: ${err.message}`);
  }
}

async function setMode(mode) {
  for (const n of nodeList()) {
    await call(`${n}/mode/${mode}`, 'POST');
  }
  log(`mode set to ${mode} on all nodes`);
  await refresh();
}

async function healAll() {
  for (const n of nodeList()) {
    await call(`${n}/heal`, 'POST');
  }
  log('heal requested on all nodes');
  await refresh();
}

async function writeValue() {
  const key = document.getElementById('write-key').value.trim();
  const value = document.getElementById('write-value').value.trim();
  if (!key || !value) {
    log('write requires key and value');
    return;
  }
  const node = targetNode.value;
  await call(`${node}/write`, 'POST', { key, value });
  log(`write ${key}=${value} on ${node}`);
  await refresh();
}

async function applyPartition() {
  const node = partitionNode.value;
  const peers = blockedPeers.value
    .split(',')
    .map((s) => s.trim().replace(/\/$/, ''))
    .filter(Boolean);
  await call(`${node}/partition`, 'POST', { enabled: true, blocked_peers: peers });
  log(`partition applied on ${node}, blocked: ${peers.join(', ')}`);
  await refresh();
}

async function healNode() {
  const node = partitionNode.value;
  await call(`${node}/heal`, 'POST');
  log(`heal requested on ${node}`);
  await refresh();
}

document.getElementById('refresh').addEventListener('click', () => refresh().catch((e) => log(e.message)));
document.getElementById('set-ap').addEventListener('click', () => setMode('AP').catch((e) => log(e.message)));
document.getElementById('set-cp').addEventListener('click', () => setMode('CP').catch((e) => log(e.message)));
document.getElementById('heal-all').addEventListener('click', () => healAll().catch((e) => log(e.message)));
document.getElementById('write-btn').addEventListener('click', () => writeValue().catch((e) => log(e.message)));
document.getElementById('partition-btn').addEventListener('click', () => applyPartition().catch((e) => log(e.message)));
document.getElementById('heal-btn').addEventListener('click', () => healNode().catch((e) => log(e.message)));
partitionNode.addEventListener('change', autofillBlockedPeers);

syncNodeSelectors();
refresh().catch((e) => log(e.message));
setInterval(() => refresh().catch((e) => log(e.message)), 5000);
