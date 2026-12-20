'use strict';

// Resolves, downloads and verifies the prebuilt `orchestrai` binary that the
// GitHub release for this package version ships.

const crypto = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const pkg = require('../package.json');

const REPO = 'OrchestrAIio/orchestrai';
const TAG_PREFIX = 'ork-v';

const PLATFORMS = { linux: 'linux', darwin: 'darwin', win32: 'windows' };
const ARCHES = { x64: 'amd64', arm64: 'arm64' };

function target(platform = process.platform, arch = process.arch) {
  const os = PLATFORMS[platform];
  const cpu = ARCHES[arch];
  if (!os || !cpu) {
    throw new Error(
      `@orchestrai/cli has no prebuilt binary for ${platform}/${arch}. ` +
        'Supported: linux, macOS and Windows on x64 or arm64.'
    );
  }
  return { os, cpu, exe: os === 'windows' ? '.exe' : '' };
}

function assetName(version, platform, arch) {
  const t = target(platform, arch);
  return `orchestrai_${version}_${t.os}_${t.cpu}${t.exe}`;
}

function checksumsName(version) {
  return `orchestrai_${version}_checksums.txt`;
}

const MAX_REDIRECTS = 5;
const FETCH_TIMEOUT_MS = 30_000;
const MAX_DOWNLOAD_BYTES = 100 * 1024 * 1024; // 100 MiB
const MAX_CHECKSUMS_BYTES = 1 * 1024 * 1024; // 1 MiB

function isLoopbackHost(hostname) {
  const h = (hostname || '').toLowerCase();
  return h === '127.0.0.1' || h === 'localhost' || h === '::1' || h === '[::1]';
}

function validateDownloadUrl(rawUrl, allowInsecureLocal = process.env.ORCHESTRAI_CLI_ALLOW_INSECURE_LOCAL_DOWNLOAD === '1') {
  let parsed;
  try {
    parsed = new URL(rawUrl);
  } catch {
    throw new Error(`Invalid download URL: ${rawUrl}`);
  }
  if (parsed.username || parsed.password) {
    throw new Error(`Refusing download URL with embedded credentials: ${rawUrl}`);
  }
  if (parsed.protocol === 'https:') {
    return parsed;
  }
  if (parsed.protocol === 'http:' && allowInsecureLocal && isLoopbackHost(parsed.hostname)) {
    return parsed;
  }
  throw new Error(`Refusing insecure download URL ${rawUrl}: https: is required`);
}

function defaultDownloadBase(version) {
  return `https://github.com/${REPO}/releases/download/${TAG_PREFIX}${version}`;
}

function downloadBase(version) {
  const override = process.env.ORCHESTRAI_CLI_DOWNLOAD_BASE;
  if (override) {
    const cleaned = override.replace(/\/+$/, '');
    validateDownloadUrl(cleaned);
    return cleaned;
  }
  return defaultDownloadBase(version);
}

// loadBundledChecksums reads optional lib/checksums.json shipped inside the npm package.
function loadBundledChecksums(checksumsFile = path.join(__dirname, 'checksums.json')) {
  try {
    if (!fs.existsSync(checksumsFile)) return null;
    const raw = JSON.parse(fs.readFileSync(checksumsFile, 'utf8'));
    if (!raw || typeof raw !== 'object') return null;
    const entries = raw.checksums && typeof raw.checksums === 'object' ? raw.checksums : raw;
    const map = new Map();
    for (const [name, hash] of Object.entries(entries)) {
      if (typeof hash === 'string' && /^[a-f0-9]{64}$/i.test(hash.trim())) {
        map.set(name, hash.trim().toLowerCase());
      }
    }
    return map.size > 0 ? map : null;
  } catch {
    return null;
  }
}

// parseChecksums reads `sha256sum` output: "<hex>  <file>" per line.
function parseChecksums(text) {
  const sums = new Map();
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (!line) continue;
    const m = /^([a-f0-9]{64})\s+\*?(.+)$/i.exec(line);
    if (!m) throw new Error(`malformed checksums line: ${line}`);
    sums.set(m[2].trim(), m[1].toLowerCase());
  }
  return sums;
}

function sha256(buf) {
  return crypto.createHash('sha256').update(buf).digest('hex');
}

function vendorDir() {
  return path.join(__dirname, '..', 'vendor');
}

function cacheDir(version = pkg.version, platform = process.platform, env = process.env) {
  let base;
  if (platform === 'win32') {
    base = env.LOCALAPPDATA || env.APPDATA || os.tmpdir();
  } else if (platform === 'darwin') {
    base = path.join(os.homedir(), 'Library', 'Caches');
  } else {
    base = env.XDG_CACHE_HOME || path.join(os.homedir(), '.cache');
  }
  return path.join(base, 'orchestrai', 'cli', version);
}

function binaryName(platform = process.platform) {
  return platform === 'win32' ? 'orchestrai.exe' : 'orchestrai';
}

function cacheBinaryPath(version = pkg.version, platform = process.platform, env = process.env) {
  return path.join(cacheDir(version, platform, env), binaryName(platform));
}

function binaryPath(platform = process.platform) {
  if (process.env.ORCHESTRAI_CLI_BINARY_PATH) {
    return process.env.ORCHESTRAI_CLI_BINARY_PATH;
  }
  const vendorBin = path.join(vendorDir(), binaryName(platform));
  if (fs.existsSync(vendorBin)) {
    return vendorBin;
  }
  const cachedBin = cacheBinaryPath(pkg.version, platform);
  if (fs.existsSync(cachedBin)) {
    return cachedBin;
  }
  return vendorBin;
}

async function cancelBody(res) {
  try {
    if (res && res.body && typeof res.body.cancel === 'function') {
      await res.body.cancel();
    }
  } catch {
    // ignore body cancellation errors
  }
}

async function readBoundedResponse(res, url, maxBytes = MAX_DOWNLOAD_BYTES) {
  const contentLength = res.headers.get('content-length');
  if (contentLength !== null) {
    const parsedLen = Number.parseInt(contentLength, 10);
    if (Number.isFinite(parsedLen) && parsedLen > maxBytes) {
      await cancelBody(res);
      throw new Error(`GET ${url} exceeds maximum allowed size of ${maxBytes} bytes`);
    }
  }
  if (!res.body || typeof res.body.getReader !== 'function') {
    const buf = Buffer.from(await res.arrayBuffer());
    if (buf.byteLength > maxBytes) {
      throw new Error(`GET ${url} exceeds maximum allowed size of ${maxBytes} bytes`);
    }
    return buf;
  }
  const reader = res.body.getReader();
  const chunks = [];
  let total = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      total += value.byteLength;
      if (total > maxBytes) {
        await reader.cancel();
        throw new Error(`GET ${url} exceeds maximum allowed size of ${maxBytes} bytes`);
      }
      chunks.push(Buffer.from(value.buffer, value.byteOffset, value.byteLength));
    }
  } finally {
    reader.releaseLock();
  }
  return Buffer.concat(chunks, total);
}

async function fetchBuffer(initialUrl, maxBytes = MAX_DOWNLOAD_BYTES) {
  let currentUrl = validateDownloadUrl(initialUrl).toString();
  for (let hops = 0; hops <= MAX_REDIRECTS; hops++) {
    const res = await fetch(currentUrl, {
      redirect: 'manual',
      signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
    });
    if (res.status >= 300 && res.status < 400) {
      const loc = res.headers.get('location');
      await cancelBody(res);
      if (!loc) {
        throw new Error(`GET ${currentUrl} returned redirect HTTP ${res.status} without Location`);
      }
      if (hops >= MAX_REDIRECTS) {
        throw new Error(`GET ${initialUrl} exceeded maximum redirects (${MAX_REDIRECTS})`);
      }
      const nextUrl = new URL(loc, currentUrl).toString();
      currentUrl = validateDownloadUrl(nextUrl).toString();
      continue;
    }
    if (!res.ok) {
      await cancelBody(res);
      throw new Error(`GET ${currentUrl} failed: HTTP ${res.status}`);
    }
    return readBoundedResponse(res, currentUrl, maxBytes);
  }
  throw new Error(`GET ${initialUrl} exceeded maximum redirects (${MAX_REDIRECTS})`);
}

function atomicInstallFile(tmp, dest) {
  try {
    fs.renameSync(tmp, dest);
    return;
  } catch (err) {
    // On Windows, renaming over an existing or transiently locked binary can raise EPERM/EACCES/EBUSY.
    if (process.platform !== 'win32' || !['EPERM', 'EACCES', 'EBUSY', 'EEXIST'].includes(err && err.code)) {
      throw err;
    }
    const backup = `${dest}.${process.pid}.${crypto.randomBytes(8).toString('hex')}.old`;
    let movedOld = false;
    try {
      if (fs.existsSync(dest)) {
        fs.renameSync(dest, backup);
        movedOld = true;
      }
      fs.renameSync(tmp, dest);
      if (movedOld) {
        try {
          fs.unlinkSync(backup);
        } catch {
          // Best-effort cleanup of old Windows binary.
        }
      }
    } catch (winErr) {
      if (movedOld && !fs.existsSync(dest) && fs.existsSync(backup)) {
        try {
          fs.renameSync(backup, dest);
        } catch {
          // ignore restore failure
        }
      }
      throw winErr;
    }
  }
}

function writeBinaryAtomically(dest, bin) {
  fs.mkdirSync(path.dirname(dest), { recursive: true });
  const rand = crypto.randomBytes(8).toString('hex');
  const tmp = `${dest}.${process.pid}.${rand}.tmp`;
  try {
    fs.writeFileSync(tmp, bin, { mode: 0o755, flag: 'wx' });
    atomicInstallFile(tmp, dest);
  } finally {
    try {
      fs.unlinkSync(tmp);
    } catch (err) {
      if (!err || err.code !== 'ENOENT') {
        // ignore cleanup error after rename/failure
      }
    }
  }
}

// install downloads the binary for this platform, verifies its sha256
// against bundled or release checksums, and installs it atomically.
async function install({ version = pkg.version, log = () => {}, bundledChecksumsFile } = {}) {
  const asset = assetName(version);
  const base = downloadBase(version);
  if (process.env.ORCHESTRAI_CLI_DOWNLOAD_BASE && base !== defaultDownloadBase(version)) {
    log(`Warning: using custom ORCHESTRAI_CLI_DOWNLOAD_BASE=${base}`);
  }
  const bundled = loadBundledChecksums(bundledChecksumsFile);
  const bundledExpected = bundled ? bundled.get(asset) : undefined;
  log(`Downloading ${asset}…`);
  let expected = bundledExpected;
  let bin;
  if (expected) {
    bin = await fetchBuffer(`${base}/${asset}`, MAX_DOWNLOAD_BYTES);
  } else {
    const [sumsText, downloadedBin] = await Promise.all([
      fetchBuffer(`${base}/${checksumsName(version)}`, MAX_CHECKSUMS_BYTES).then(b => b.toString('utf8')),
      fetchBuffer(`${base}/${asset}`, MAX_DOWNLOAD_BYTES),
    ]);
    expected = parseChecksums(sumsText).get(asset);
    if (!expected) {
      throw new Error(`${checksumsName(version)} has no entry for ${asset}`);
    }
    bin = downloadedBin;
  }
  const actual = sha256(bin);
  if (actual !== expected) {
    throw new Error(
      `checksum mismatch for ${asset}: expected ${expected}, got ${actual}. Refusing to install.`
    );
  }
  const primaryDest = process.env.ORCHESTRAI_CLI_BINARY_PATH
    ? process.env.ORCHESTRAI_CLI_BINARY_PATH
    : path.join(vendorDir(), binaryName());
  try {
    writeBinaryAtomically(primaryDest, bin);
    return primaryDest;
  } catch (err) {
    if (
      process.env.ORCHESTRAI_CLI_BINARY_PATH ||
      !err ||
      !['EACCES', 'EPERM', 'EROFS'].includes(err.code)
    ) {
      throw err;
    }
    const fallbackDest = cacheBinaryPath(version);
    log(`Vendor directory is not writable (${err.code}); caching binary at ${fallbackDest}`);
    writeBinaryAtomically(fallbackDest, bin);
    return fallbackDest;
  }
}

/**
 * How the user ran the CLI, for the hints it prints: "npx @orchestrai/cli"
 * when it runs through npx / npm exec (the bin is not on PATH then), else the
 * bin name that was invoked ("ork" or "orchestrai").
 */
function invokedAs(env = process.env, scriptPath = process.argv[1] || '') {
  const npx =
    env.npm_command === 'exec' ||
    env.npm_lifecycle_event === 'npx' ||
    /[\\/]_npx[\\/]/.test(scriptPath);
  if (npx) {
    return 'npx @orchestrai/cli';
  }
  const base = (scriptPath.split(/[\\/]/).pop() || '').replace(/\.(?:js|cmd|ps1|exe)$/i, '');
  return base.toLowerCase() === 'ork' ? 'ork' : 'orchestrai';
}

module.exports = {
  MAX_CHECKSUMS_BYTES,
  assetName,
  invokedAs,
  binaryPath,
  cacheBinaryPath,
  checksumsName,
  downloadBase,
  install,
  loadBundledChecksums,
  parseChecksums,
  sha256,
  target,
};
