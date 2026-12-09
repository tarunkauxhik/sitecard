import { createConnection } from 'node:net';
import { once } from 'node:events';
import puppeteer from 'puppeteer-core';
import type { ConnectionTransport } from 'puppeteer-core';

export async function connectBrowser() {
  const socket = createConnection({ host: 'chrome-cdp', port: 9222 });
  await once(socket, 'connect');
  const transport: ConnectionTransport = {
    send(message) { socket.write(`${message}\0`); },
    close() { socket.end(); },
  };
  // Chrome's DevTools pipe sends NUL-terminated UTF-8 messages.
  let pending = '';
  socket.setEncoding('utf8');
  socket.on('data', (chunk: string) => {
    const messages = (pending + chunk).split('\0');
    pending = messages.pop() ?? '';
    for (const message of messages) transport.onmessage?.(message);
  });
  socket.on('error', () => socket.destroy());
  socket.on('close', () => transport.onclose?.());
  try {
    return await puppeteer.connect({ transport, defaultViewport: null, protocolTimeout: 45_000 });
  } catch (error) {
    socket.destroy();
    throw error;
  }
}
