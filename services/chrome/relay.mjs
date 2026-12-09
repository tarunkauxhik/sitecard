import { spawn } from 'node:child_process';
import { lookup } from 'node:dns/promises';
import { mkdtempSync, rmSync } from 'node:fs';
import { createServer } from 'node:net';

const { address } = await lookup('chrome-cdp', { family: 4 });
let active;
const server = createServer({ allowHalfOpen: true }, (socket) => {
  if (active) { socket.destroy(); return; }
  const profile = mkdtempSync('/tmp/chrome-');
  const chrome = spawn('/opt/chrome/chrome', [
    // Docker's default security profile leaves Chrome without a usable sandbox.
    '--headless', '--no-sandbox', '--remote-debugging-pipe', `--user-data-dir=${profile}`, 'about:blank',
    '--proxy-server=http://egress-proxy:4750', '--proxy-bypass-list=<-loopback>',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE egress-proxy',
    '--disable-quic', '--force-webrtc-ip-handling-policy=disable_non_proxied_udp', '--dns-prefetch-disable',
    '--disable-background-networking', '--disable-extensions', '--disable-sync', '--disable-component-update',
    '--disable-breakpad', '--disable-crash-reporter', '--no-report-upload', '--no-first-run', '--no-default-browser-check',
  ], { detached: true, env: { ...process.env, HOME: profile }, stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe'] });

  function stop() {
    if (!chrome.pid) return;
    try { process.kill(-chrome.pid, 'SIGKILL'); }
    catch (error) { if (error.code !== 'ESRCH') throw error; }
  }

  active = stop;
  socket.setTimeout(25_000, stop);
  const deadline = setTimeout(stop, 45_000);
  chrome.once('close', () => {
    stop();
    clearTimeout(deadline);
    socket.destroy();
    rmSync(profile, { recursive: true, force: true });
    active = undefined;
  });
  chrome.once('error', () => socket.destroy());
  chrome.stdio[3].once('error', stop);
  chrome.stdio[4].once('error', stop);
  socket.once('error', stop);
  socket.once('close', stop);
  socket.once('end', stop);
  socket.pipe(chrome.stdio[3]);
  chrome.stdio[4].pipe(socket);
});

process.once('SIGTERM', () => { server.close(); active?.(); });
server.listen(9222, address);
