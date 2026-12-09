import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { fallbackReport } from '../src/report.ts';
import type { Finding } from '../src/report.ts';

export async function startMockEndpoint() {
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
      const findings: Finding[] = JSON.parse(content.split('\n')[1]);
      const report = fallbackReport(findings);
      response.writeHead(200, { 'content-type': 'application/json' }).end(JSON.stringify({
        choices: [{ message: { content: JSON.stringify(report) } }],
        usage: { prompt_tokens: 100, completion_tokens: 50 },
      }));
    } catch {
      response.writeHead(400).end();
    }
  });
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  const { address, port } = server.address() as AddressInfo;
  const baseURL = 'http://' + address + ':' + port + '/v1';
  return { baseURL, close: () => server.close() };
}
