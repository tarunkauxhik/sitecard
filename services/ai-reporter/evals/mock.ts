import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { setTimeout as sleep } from 'node:timers/promises';
import { fallbackReport, maxModelFixes } from '../src/report.ts';
import type { Finding } from '../src/report.ts';

export interface MockRequest {
  findings: Finding[];
  jsonMode: boolean;
}

export interface MockReply {
  status?: number;
  headers?: Record<string, string>;
  // A raw response body, used for errors and malformed envelopes.
  body?: string;
  // The assistant message content inside a well-formed envelope.
  content?: string;
  finishReason?: string;
  delayMs?: number;
  drop?: boolean;
}

export type MockHandler = (request: MockRequest) => MockReply | Promise<MockReply>;

const answer: MockHandler = ({ findings }) => {
  const { summary, fixes } = fallbackReport(findings);
  return { content: JSON.stringify({ summary, fixes: fixes.slice(0, maxModelFixes) }) };
};

export async function startMockEndpoint(handler: MockHandler = answer) {
  const server = createServer(async (request, response) => {
    try {
      if (request.method !== 'POST' || request.url !== '/v1/chat/completions' || request.headers.authorization) {
        response.writeHead(400).end();
        return;
      }
      const chunks: Buffer[] = [];
      for await (const chunk of request) chunks.push(chunk);
      const input = JSON.parse(Buffer.concat(chunks).toString());
      const content: string = input.messages.find((message: { role: string }) => message.role === 'user').content;
      const reply = await handler({ findings: JSON.parse(content.split('\n')[1]), jsonMode: !!input.response_format });
      if (reply.delayMs) await sleep(reply.delayMs);
      if (reply.drop) {
        request.socket.destroy();
        return;
      }
      const status = reply.status ?? 200;
      const body = reply.body ?? (status === 200 ? JSON.stringify({
        choices: [{ message: { content: reply.content ?? '' }, finish_reason: reply.finishReason ?? 'stop' }],
        usage: { prompt_tokens: 100, completion_tokens: 50 },
      }) : '');
      response.writeHead(status, { 'content-type': 'application/json', ...reply.headers }).end(body);
    } catch {
      if (!response.headersSent && !response.destroyed) response.writeHead(400).end();
    }
  });
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  const { address, port } = server.address() as AddressInfo;
  const baseURL = 'http://' + address + ':' + port + '/v1';
  return {
    baseURL,
    close: () => {
      server.closeAllConnections();
      server.close();
    },
  };
}
